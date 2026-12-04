package tracker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

var playerDigits = regexp.MustCompile("^[0-9]{5,15}$")
var uidLabel = regexp.MustCompile("^UID[ \t　]*[:：][ \t　]*([0-9]{5,15})[ \t　]*$")
var uidIdentifier = regexp.MustCompile("^[A-Za-z0-9_]+$")

func (l *luaReader) uidValue(v tValue, player bool) string {
	var s string
	switch {
	case v.tag == luaInt:
		s = strconv.FormatInt(int64(v.bits), 10)
	case v.isString():
		s, _ = l.str(v.bits)
	default:
		return ""
	}
	if player {
		if playerDigits.MatchString(s) {
			return s
		}
		return ""
	}
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n < 6 || n > 15 {
		return ""
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return ""
		}
	}
	return s
}

func (l *luaReader) isPlayer(addr uint64) bool {
	nick, _ := l.field(addr, "_sPlayerNickName")
	if !nick.isString() {
		return false
	}
	if _, err := l.str(nick.bits); err != nil {
		return false
	}
	for _, name := range []string{"_nWorldClass", "_nCurEnergy"} {
		v, _ := l.field(addr, name)
		if v.tag != luaInt || int64(v.bits) < 0 {
			return false
		}
	}
	return true
}

func (l *luaReader) players() map[string]bool {
	const field = "_nPlayerId"
	regions := l.mem.Regions()
	objects := l.objects([]string{field}, regions)
	var nodes []uint64
	for _, node := range l.keyNodes(objects[field], regions, true) {
		v, err := l.value(node)
		if err == nil && l.uidValue(v, true) != "" {
			nodes = append(nodes, node)
		}
	}
	result := map[string]bool{}
	if len(nodes) == 0 {
		return result
	}
	slices.Sort(nodes)
	nodes = slices.Compact(nodes)
	l.visitHeaders(regions, true, func(h luaHeader) {
		start, _ := slices.BinarySearch(nodes, h.nodes)
		for _, node := range nodes[start:] {
			if (node-h.nodes)/32 >= uint64(h.nodeCount) {
				break
			}
			if !h.owns(node) {
				continue
			}
			live, err := l.header(h.addr)
			if err != nil || live.nodes != h.nodes || live.nodeCount > 1<<16 || !live.owns(node) {
				continue
			}
			key, _ := l.value(node + 16)
			if !key.isString() {
				continue
			}
			if k, _ := l.str(key.bits); k != field {
				continue
			}
			v, _ := l.value(node)
			if uid := l.uidValue(v, true); uid != "" && l.isPlayer(live.addr) {
				result[uid] = true
			}
		}
	})
	return result
}

func wideUIDPrefix(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = little.AppendUint16(b, u)
	}
	return b
}

func (l *luaReader) labels() map[string]bool {
	var patterns [][]byte
	for _, p := range []string{"UID:", "UID：", "UID :", "UID ："} {
		patterns = append(patterns, wideUIDPrefix(p), []byte(p))
	}
	ids := map[string]bool{}
	l.scan(l.mem.Regions(), patterns, func(addr uint64, i int) bool {
		var label string
		if i%2 == 0 {
			b, err := l.bytes(addr, 128)
			if err != nil {
				return true
			}
			var units []uint16
			for j := 0; j < len(b); j += 2 {
				u := little.Uint16(b[j:])
				if u == 0 {
					break
				}
				units = append(units, u)
			}
			label = string(utf16.Decode(units))
		} else {
			b, err := l.bytes(addr, 64)
			if err != nil {
				return true
			}
			b, _, _ = bytes.Cut(b, []byte{0})
			label = string(b)
		}
		if match := uidLabel.FindStringSubmatch(label); len(match) > 0 {
			ids[match[1]] = true
		}
		return true
	})
	return ids
}

var quickUIDFields = []string{"_uid", "_sUid", "_nUid", "uid"}
var preferredUIDFields = []string{"_uid", "_sUid", "_nUid", "uid", "_userUid", "_accountUid", "_playerUid", "_roleUid", "_uidStr", "_userId", "_sUserId"}

func (l *luaReader) uidObjects() map[string][]uint64 {
	found := map[string][]uint64{}
	patterns := [][]byte{[]byte("uid"), []byte("UID"), []byte("Uid")}
	l.scan(heapRegions(l.mem.Regions()), patterns, func(hit uint64, i int) bool {
		for back := 0; back <= 8; back++ {
			addr := hit - 24 - uint64(back)
			h, err := l.bytes(addr, 24)
			if err != nil || h[8] != 4 {
				continue
			}
			n := int(h[11])
			if n > 32 || back+3 > n {
				continue
			}
			raw, err := l.bytes(addr+24, n)
			if err != nil || !bytes.Equal(raw[back:back+3], patterns[i]) || !uidIdentifier.Match(raw) {
				continue
			}
			name := string(raw)
			if !slices.Contains(found[name], addr) {
				found[name] = append(found[name], addr)
			}
			break
		}
		return true
	})
	return found
}

func (l *luaReader) genericCandidates(objects map[string][]uint64) []uidCandidate {
	var patterns [][]byte
	var fields []string
	for name, refs := range objects {
		for _, addr := range refs {
			fields = append(fields, name)
			patterns = append(patterns, luaPointer(addr))
		}
	}
	headers := l.tableHeaders()
	seen := map[uidCandidate]bool{}
	var pairs []uidCandidate
	l.scan(l.mem.Regions(), patterns, func(ref uint64, i int) bool {
		if ref < 16 || ref%8 != 0 {
			return true
		}
		key, err := l.value(ref)
		if err != nil || key.tag != luaShort || key.bits != little.Uint64(patterns[i]) {
			return true
		}
		node := ref - 16
		v, err := l.value(node)
		if err != nil {
			return true
		}
		pair := uidCandidate{fields[i], l.uidValue(v, false)}
		if pair.UID != "" && !seen[pair] && slices.ContainsFunc(headers, func(h luaHeader) bool { return h.owns(node) }) {
			seen[pair] = true
			pairs = append(pairs, pair)
		}
		return true
	})
	return pairs
}

func resolveCandidates(pairs []uidCandidate) uidSearchResult {
	result := uidSearchResult{Candidates: pairs}
	if len(pairs) > 0 {
		result.Field, result.UID = pairs[0].Field, pairs[0].UID
		for _, p := range pairs[1:] {
			if p.UID != result.UID {
				result.Ambiguous = true
				result.Field, result.UID = "", ""
				break
			}
		}
	}
	return result
}

func (l *luaReader) genericUID(hint string) uidSearchResult {
	names := slices.Clone(quickUIDFields)
	if hint != "" && !slices.Contains(names, hint) {
		names = append(names, hint)
	}
	objects := l.uidObjects()
	for field, refs := range l.objects(names, l.mem.Regions()) {
		objects[field] = refs
	}
	pairs := l.genericCandidates(objects)
	rank := func(name string) int {
		if name == hint {
			return -1
		}
		if i := slices.Index(preferredUIDFields, name); i >= 0 {
			return i
		}
		return len(preferredUIDFields)
	}
	sort.Slice(pairs, func(i, j int) bool {
		a, b := pairs[i], pairs[j]
		if rank(a.Field) != rank(b.Field) {
			return rank(a.Field) < rank(b.Field)
		}
		if a.Field != b.Field {
			return a.Field < b.Field
		}
		return a.UID < b.UID
	})
	return resolveCandidates(pairs)
}

func (u uidSearchResult) summary() string {
	switch {
	case u.UID != "" && u.Field != "":
		return fmt.Sprintf("UID %s（游戏内存字段 %s）", u.UID, u.Field)
	case u.UID != "":
		return fmt.Sprintf("UID %s（游戏内玩家表）", u.UID)
	case u.Ambiguous:
		pairs := []string{}
		for _, p := range u.Candidates[:min(4, len(u.Candidates))] {
			pairs = append(pairs, p.Field+"="+p.UID)
		}
		return "检测到多个候选 UID，需要手动确认：" + strings.Join(pairs, "、")
	case u.BudgetExceeded:
		return "UID 扫描超时，本次先跳过（下次刷新会再试）"
	default:
		return "游戏内存里没有找到账号 UID"
	}
}

func (s *nativeGameSession) VerifyUID(ctx context.Context, hint string) (identity, error) {
	created, err := s.CreationTime()
	if err != nil {
		return identity{}, err
	}
	id := identity{CreationTime: created}
	l := s.reader(ctx)
	ids := l.players()
	message := "检测到多个玩家 UID，可能存在切换账号后的缓存。请重新启动游戏后再读取，避免归档混入其他账号"
	if len(ids) == 0 {
		ids = l.labels()
		message = "检测到多个 UID，可能存在切换账号后的缓存。请重新启动游戏后再读取，避免归档混入其他账号"
	}
	if err := ctx.Err(); err != nil {
		return id, err
	}
	if len(ids) > 1 {
		id.Ambiguous = true
		id.Summary = message
		return id, errors.New(message)
	}
	var search uidSearchResult
	for uid := range ids {
		search.UID = uid
	}
	if search.UID == "" {
		search = l.genericUID(hint)
	}
	if err := ctx.Err(); err != nil {
		return id, err
	}
	id.UID, id.Field, id.Summary = search.UID, search.Field, search.summary()
	id.Found, id.Ambiguous = id.UID != "", search.Ambiguous
	if id.Ambiguous {
		return id, errors.New("UID 候选不唯一或扫描超时，已停止保存，请稍后重试")
	}
	if !id.Found {
		return id, errors.New("未找到唯一的游戏 UID，已停止保存，不会沿用手填或旧账号 UID；请先进入游戏主界面或个人资料页，再点读取重试")
	}
	return id, nil
}
