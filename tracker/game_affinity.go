package tracker

import (
	"context"
	"errors"
	"sort"
	"strconv"
)

const missingCharMap = "没有在游戏内存里找到角色数据表 _mapChar。\n\n请确认：1) 游戏已登录并进入主界面；2) 工具以管理员身份运行；3) 打开过一次「角色」界面让客户端把角色数据加载进内存。"

func (l *luaReader) affinityMap() uint64 {
	regions := l.mem.Regions()
	for _, node := range l.keyNodes(l.objects([]string{"_mapChar"}, regions)["_mapChar"], regions, false) {
		v, _ := l.value(node)
		if v.tag != luaTable {
			continue
		}
		entries := l.entries(v.bits)
		for _, e := range entries[:min(8, len(entries))] {
			if _, ok := l.field(e.value.table(), "nAffinityLevel"); ok {
				return v.bits
			}
		}
	}
	return 0
}

func (l *luaReader) neighborInt(node uint64, name string) (int, int, bool) {
	for distance := 1; distance <= 16; distance++ {
		for _, step := range []int{distance, -distance} {
			addr := node + uint64(step*32)
			key, _ := l.value(addr + 16)
			if !key.isString() {
				continue
			}
			s, err := l.str(key.bits)
			if err != nil || s != name {
				continue
			}
			val, _ := l.value(addr)
			if val.tag == luaInt {
				return int(int64(val.bits)), distance, true
			}
		}
	}
	return 0, 16, false
}

func (l *luaReader) affinityNeeds() map[int]int {
	type row struct {
		level, need, step, offset int
		hasID                     bool
	}
	var rows []row
	counts := map[int]int{}
	var offsetOrder []int
	samples := 0
	regions := l.mem.Regions()
	seen := map[uint64]bool{}
	for _, node := range l.keyNodes(l.objects([]string{"NeedExp"}, regions)["NeedExp"], regions, false) {
		if seen[node] {
			continue
		}
		seen[node] = true
		val, _ := l.value(node)
		if val.tag != luaInt {
			continue
		}
		level, step, ok := l.neighborInt(node, "AffinityLevel")
		if !ok || level < 0 || level > 1000 {
			continue
		}
		id, _, hasID := l.neighborInt(node, "Id")
		offset := id - level
		rows = append(rows, row{level, int(int64(val.bits)), step, offset, hasID})
		if hasID {
			if counts[offset] == 0 {
				offsetOrder = append(offsetOrder, offset)
			}
			counts[offset]++
			samples++
		}
	}
	mode, votes := 0, 0
	for _, offset := range offsetOrder {
		if counts[offset] > votes {
			mode, votes = offset, counts[offset]
		}
	}
	best := map[int]int{}
	needs := map[int]int{}
	for _, r := range rows {
		if votes >= 2 && votes*5 >= samples*3 && (!r.hasID || r.offset != mode) {
			continue
		}
		if step, ok := best[r.level]; !ok || r.step < step {
			best[r.level] = r.step
			needs[r.level] = r.need
		}
	}
	return needs
}

func (s *nativeGameSession) Affinity(ctx context.Context, catalog catalogLookup) ([]AffinityEntry, error) {
	l := s.reader(ctx)
	chars := l.affinityMap()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if chars == 0 {
		return nil, errors.New(missingCharMap + "\n若仍失败，可能是游戏更新改了 Lua 字段名，需要适配新版本。")
	}
	return l.affinityEntries(chars, catalog)
}

func (l *luaReader) affinityEntries(chars uint64, catalog catalogLookup) ([]AffinityEntry, error) {
	ctx := l.ctx
	needs := l.affinityNeeds()
	out := []AffinityEntry{}
	for _, e := range l.entries(chars) {
		if e.value.tag != luaTable {
			continue
		}
		fields := l.intFields(e.value.bits)
		id, ok := fields["nId"]
		if !ok {
			id, ok = e.key.(int)
			if !ok {
				continue
			}
		}
		level, exp := fields["nAffinityLevel"], fields["nAffinityExp"]
		need := needs[level]
		ratio := 0.0
		if need > 0 {
			ratio = max(0.0, min(1.0, float64(exp)/float64(need)))
			// Decimal formatting rounds the original binary value, as Python round(x, 4) does.
			ratio, _ = strconv.ParseFloat(strconv.FormatFloat(ratio, 'f', 4, 64), 64)
		}
		out = append(out, AffinityEntry{
			ID: id, Name: catalog.TravelerName(id), Level: level, Exp: exp, Need: need,
			Ratio: ratio, Favorite: fields["bIsFavorite"] != 0,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Level != b.Level {
			return a.Level > b.Level
		}
		if a.Exp != b.Exp {
			return a.Exp > b.Exp
		}
		return a.ID < b.ID
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
