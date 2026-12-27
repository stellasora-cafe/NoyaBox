package tracker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Optional fields preserve the difference between "not loaded" and "unequipped".
type CampProfile struct {
	Nickname    string        `json:"nickname,omitempty"`
	Level       int           `json:"level,omitempty"`
	AvatarID    *int          `json:"avatarId,omitempty"`
	FrameID     *int          `json:"frameId,omitempty"`
	ShowSkinID  *int          `json:"showSkinId,omitempty"`
	TitlePrefix *int          `json:"titlePrefix,omitempty"`
	TitleSuffix *int          `json:"titleSuffix,omitempty"`
	Signature   *string       `json:"signature,omitempty"`
	Titles      *[]CampTitle  `json:"titles,omitempty"`
	Members     *[]CampMember `json:"members,omitempty"`
}
type CampTitle struct {
	ID    int `json:"id"`
	Level int `json:"level,omitempty"`
}
type CampMember struct {
	ID     int    `json:"id"`
	SkinID int    `json:"skinId,omitempty"`
	Name   string `json:"name,omitempty"`
	Level  int    `json:"level,omitempty"`
}
type CampGroup struct {
	Category int   `json:"category"`
	GID      int   `json:"gid"`
	Time     int64 `json:"time"`
	IDs      []int `json:"ids"`
}

type CampReading struct {
	UID      string
	Profile  CampProfile
	Affinity []AffinityEntry
	History  []CampGroup
}

func (p CampProfile) Complete() bool {
	return p.Nickname != "" && p.Level > 0 && p.AvatarID != nil && p.Signature != nil && p.TitlePrefix != nil && p.TitleSuffix != nil && p.Titles != nil && p.Members != nil
}

// Only the catalog is shared. Region, storage and authorization remain distinct.
func campCatalog(region string) string {
	switch region {
	case "bili":
		return "cn"
	case "kr":
		return "intl"
	}
	return region
}

func CampProcesses(ctx context.Context) ([]Process, error) {
	return (nativeGameReader{}).Processes(ctx)
}

type playerRoot struct {
	node, player, base, char, gacha uint64
	uid                             string
}

// The Base, Char and Gacha objects must belong to one PlayerData instance.
// Using independent matches for each table could upload a previous login's data.
func (l *luaReader) campRoot(node uint64) playerRoot {
	v, err := l.value(node)
	if err != nil || v.table() == 0 {
		return playerRoot{}
	}
	key, err := l.value(node + 16)
	if err != nil || !key.isString() {
		return playerRoot{}
	}
	if s, err := l.str(key.bits); err != nil || s != "PlayerData" {
		return playerRoot{}
	}
	b := l.sub(v.bits, "Base")
	if !l.isPlayer(b) {
		return playerRoot{}
	}
	id, _ := l.field(b, "_nPlayerId")
	return playerRoot{node, v.bits, b, l.sub(v.bits, "Char"), l.sub(v.bits, "Gacha"), l.uidValue(id, true)}
}

func (l *luaReader) findCampRoot() (playerRoot, error) {
	regions := heapRegions(l.mem.Regions())
	names := l.objects([]string{"PlayerData"}, regions)
	var root playerRoot
	for _, node := range l.keyNodes(names["PlayerData"], regions, true) {
		candidate := l.campRoot(node)
		if candidate.uid == "" {
			continue
		}
		if root.uid != "" && root.player != candidate.player {
			return playerRoot{}, errors.New("检测到多个玩家实例，等待账号切换完成")
		}
		root = candidate
	}
	if err := l.ctx.Err(); err != nil {
		return playerRoot{}, err
	}
	if root.uid == "" {
		return playerRoot{}, errors.New("等待登录并加载个人资料")
	}
	return root, nil
}

func (l *luaReader) campInt(addr uint64, key string) *int {
	v, ok := l.field(addr, key)
	if !ok || v.tag != luaInt || int64(v.bits) < 0 || v.bits > 2147483647 {
		return nil
	}
	i := int(v.bits)
	return &i
}

func (l *luaReader) campText(addr uint64, key string) *string {
	v, ok := l.field(addr, key)
	if !ok || !v.isString() {
		return nil
	}
	if _, err := l.stringSize(v.bits, 2048); err != nil {
		return nil
	}
	s, err := l.str(v.bits)
	if err != nil {
		return nil
	}
	return &s
}

// Return nil on a partial read, even if all three slots happen to be absent.
func (l *luaReader) campSlots(addr uint64, field string) []int {
	table := l.sub(addr, field)
	slots, err := l.slots(table)
	if table == 0 || err != nil || len(slots) > 3 {
		return nil
	}
	ids := make([]int, 0, 3)
	for _, slot := range slots {
		i, ok := slot.key.integer()
		if !ok || i < 1 || i > 3 {
			return nil
		}
		var id int
		switch slot.value.tag {
		case luaInt:
			id = int(slot.value.bits)
		case luaTable:
			n := l.campInt(slot.value.bits, "Id")
			if n == nil {
				return nil
			}
			id = *n
		default:
			return nil
		}
		if id < 0 || id > 2147483647 {
			return nil
		}
		for len(ids) < i {
			ids = append(ids, 0)
		}
		ids[i-1] = id
	}
	return ids
}

func (l *luaReader) campProfile(root playerRoot, cat catalogLookup) CampProfile {
	b := root.base
	p := CampProfile{AvatarID: l.campInt(b, "_nHeadIconId"), FrameID: l.campInt(b, "_nHeadFrameId"), ShowSkinID: l.campInt(b, "_nShowSkinId"),
		TitlePrefix: l.campInt(b, "_nTitlePrefix"), TitleSuffix: l.campInt(b, "_nTitleSuffix"), Signature: l.campText(b, "_sSignature")}
	if n := l.campText(b, "_sPlayerNickName"); n != nil {
		p.Nickname = *n
	}
	if n := l.campInt(b, "_nWorldClass"); n != nil {
		p.Level = *n
	}
	chars := l.sub(root.char, "_mapChar")
	if ids := l.campSlots(b, "_tbCoreTeam"); ids != nil {
		members := make([]CampMember, 0, 3)
		valid := true
		for _, id := range ids {
			if id == 0 {
				members = append(members, CampMember{})
				continue
			}
			data := l.entry(chars, id).table()
			level := l.campInt(data, "nLevel")
			skin := l.campInt(data, "nSkinId")
			if level == nil || *level <= 0 || skin == nil {
				valid = false
				break
			}
			members = append(members, CampMember{ID: id, Name: cat.TravelerName(id), Level: *level, SkinID: *skin})
		}
		if valid {
			p.Members = &members
		}
	}
	if ids := l.campSlots(b, "_tbHonorTitle"); ids != nil {
		levels := map[int]int{}
		for _, e := range l.entries(l.sub(b, "_tbHonorTitleList")) {
			if e.value.table() == 0 {
				continue
			}
			f := l.intFields(e.value.bits)
			if lv, ok := f["Lv"]; ok && f["Id"] > 0 {
				levels[f["Id"]] = lv
			}
		}
		titles := make([]CampTitle, 0, 3)
		for _, id := range ids {
			level, known := levels[id]
			// HonorCharacter IDs in the 112xxx series follow the traveler ID.
			if id >= 112000 && id < 113000 {
				if n := l.campInt(l.entry(chars, id-112000).table(), "nAffinityLevel"); n != nil {
					level = *n
				} else if !known {
					// The item is equipped, but neither source has loaded its rank.
					return p
				}
			}
			titles = append(titles, CampTitle{id, level})
		}
		p.Titles = &titles
	}
	return p
}

func campGroups(h history) []CampGroup {
	var groups []CampGroup
	for _, c := range archiveCategories {
		for _, g := range h[c] {
			groups = append(groups, CampGroup{c, g.Gid, g.Time, g.Ids})
		}
	}
	return groups
}

func (l *luaReader) campRead(root playerRoot, cat catalogLookup, full bool) (CampReading, error) {
	l.strict = true
	r := CampReading{UID: root.uid, Profile: l.campProfile(root, cat)}
	if strings.TrimSpace(r.Profile.Nickname) == "" || r.Profile.Level <= 0 {
		return CampReading{}, errors.New("等待玩家昵称与等级加载")
	}
	if full {
		if v, ok := l.field(root.gacha, defaultGachaField); ok && v.table() != 0 {
			if raw, err := l.decode(v, 0, nil); err == nil {
				if h, err := gameHistory(raw); err == nil {
					if h, err = normalizeCategoryKeys(h); err == nil {
						r.History = campGroups(h)
					}
				}
			}
		}
		chars := l.sub(root.char, "_mapChar")
		if rows, err := l.slots(chars); err == nil && len(rows) > 0 {
			valid := true
			for _, row := range rows {
				if l.campInt(row.value.table(), "nAffinityLevel") == nil || l.campInt(row.value.table(), "nAffinityExp") == nil {
					valid = false
					break
				}
			}
			if valid {
				entries, err := l.affinityEntries(chars, cat)
				if err == nil && len(entries) == len(rows) {
					r.Affinity = entries
				}
			}
		}
	}
	if err := l.ctx.Err(); err != nil {
		return CampReading{}, err
	}
	if l.campRoot(root.node) != root {
		return CampReading{}, errors.New("游戏账号已切换，已丢弃本次读取")
	}
	return r, nil
}

// ReadCampGame is independent of the archive currently selected in the UI.
// The caller supplies the verified executable and controls which UIDs are bound.
func ReadCampGame(ctx context.Context, proc Process, region string, allow func(string) bool) (CampReading, error) {
	profile, ok := serverProfiles[campCatalog(region)]
	if !ok || !slices.ContainsFunc(profile.ClientNames, func(s string) bool { return strings.EqualFold(s, filepath.Base(proc.Path)) }) {
		return CampReading{}, errors.New("区服与客户端不匹配")
	}
	s, err := (nativeGameReader{}).Open(ctx, proc.PID)
	if err != nil {
		return CampReading{}, err
	}
	defer s.Close()
	session := s.(*nativeGameSession)
	if err = session.verifyCampPath(proc.Path); err != nil {
		return CampReading{}, err
	}
	l := session.reader(ctx)
	root, err := l.findCampRoot()
	if err != nil {
		return CampReading{}, err
	}
	cat, err := loadCatalog("", profile)
	if err != nil {
		return CampReading{}, err
	}
	return l.campRead(root, cat, allow(root.uid))
}

func sameCampPath(a, b string) bool {
	left, e := os.Stat(a)
	right, f := os.Stat(b)
	return e == nil && f == nil && os.SameFile(left, right)
}
