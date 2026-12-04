package tracker

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
)

const defaultGachaField = "_mapGachaHistory"

var defaultGachaCompanions = []string{"_mapGachaCount", "_mapGachaTotalTimes", "_mapTotalGachaTimes", "_openedPool"}

func (l *luaReader) gachaInstance(field string, companions []string) (uint64, error) {
	regions := l.mem.Regions()
	objects := l.objects([]string{field}, regions)[field]
	if len(objects) == 0 {
		return 0, fmt.Errorf("未找到 Lua 字段字符串 %s", field)
	}
	nodes := l.keyNodes(objects, regions, true)
	headers := l.tableHeaders()
	checked := map[uint64]bool{}
	var best uint64
	bestScore, targets := -1, 0
	for _, node := range nodes {
		for _, h := range headers {
			if !h.owns(node) || checked[h.addr] {
				continue
			}
			checked[h.addr] = true
			v, _ := l.field(h.addr, field)
			if v.tag != luaTable {
				continue
			}
			targets++
			score := 0
			for _, k := range companions {
				if _, ok := l.field(h.addr, k); ok {
					score++
				}
			}
			if score > bestScore {
				bestScore, best = score, h.addr
			}
			if len(companions) > 0 && score >= min(2, len(companions)) {
				return h.addr, nil
			}
		}
	}
	if best != 0 {
		return best, nil
	}
	return 0, fmt.Errorf("找到字段 %s，但无法确认所属的 Lua 实例表。\n\n"+
		"[诊断] 字段字符串 %d 个 · 键节点 %d 个 · 候选表 %d 个 · 其中含该字段且为表的有 %d 个 · 伴随字段最高匹配 %d/%d\n\n"+
		"若“含字段为表”>0，说明命中了表但伴随字段校验没通过(可能在游戏里还没打开对应的记录页)；"+
		"若为 0，说明定位到的候选表都不含该字段——通常是游戏数据结构/字段名变化。\n\n"+
		"请按顺序操作后再试：\n1. 登录《星塔旅人》并进入游戏主界面；\n"+
		"2. 在游戏内依次打开「旅人限时 / 秘纹限时 / 旅人常驻 / 秘纹常驻」四类招募记录页面，并等待每个列表完整显示；\n"+
		"3. 回到本工具点击“刷新游戏数据”。\n\n"+
		"若已按上述步骤仍失败，很可能是游戏更新导致 Lua 数据结构变化，该工具需要匹配新版本后才能读取。",
		field, len(objects), len(nodes), len(checked), targets, max(0, bestScore), len(companions))
}

func luaPairs(value any) luaObject {
	switch v := value.(type) {
	case luaObject:
		return v
	case []any:
		out := make(luaObject, len(v))
		for i, val := range v {
			out[i] = luaPair{i + 1, val}
		}
		return out
	}
	return nil
}

func gameGroup(v any) (luaObject, bool) {
	o, ok := v.(luaObject)
	if !ok {
		return nil, false
	}
	_, gid := o.get("Gid")
	_, ids := o.get("Ids")
	return o, gid && ids
}

func flatGameGroups(v any) bool {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return false
	}
	for _, e := range list {
		if _, ok := gameGroup(e); !ok {
			return false
		}
	}
	return true
}

func collectGameGroups(v any, out *[]historyGroup) error {
	if o, ok := gameGroup(v); ok {
		gid, _ := o.get("Gid")
		stamp, _ := o.get("Time")
		ids, _ := o.get("Ids")
		g := historyGroup{Ids: []int{}}
		g.Gid, _ = luaKeyInt(gid)
		when, _ := luaKeyInt(stamp)
		g.Time = int64(when)
		for _, e := range luaPairs(ids) {
			switch e.value.(type) {
			case int64, float64, bool:
				n, _ := luaKeyInt(e.value)
				g.Ids = append(g.Ids, n)
			}
		}
		if extra, ok := o.get("NextPackage"); ok {
			raw, err := json.Marshal(extra)
			if err != nil {
				return err
			}
			g.NextPackage = raw
		}
		*out = append(*out, g)
		return nil
	}
	for _, e := range luaPairs(v) {
		if err := collectGameGroups(e.value, out); err != nil {
			return err
		}
	}
	return nil
}

func gameHistory(v any) (history, error) {
	for range 6 {
		o, ok := v.(luaObject)
		if !ok {
			break
		}
		numeric := false
		for _, e := range o {
			if _, ok := luaKeyInt(e.key); ok {
				numeric = true
				break
			}
		}
		if numeric {
			break
		}
		var nested any
		for _, name := range []string{"categories", "groups"} {
			x, _ := o.get(name)
			obj, _ := x.(luaObject)
			if len(obj) > 0 || flatGameGroups(x) {
				nested = x
				break
			}
		}
		if nested == nil {
			break
		}
		v = nested
	}
	pairs := luaPairs(v)
	if flatGameGroups(v) {
		pairs = luaObject{{1, v}}
	}
	out := history{}
	for _, p := range pairs {
		k, ok := luaKeyInt(p.key)
		if !ok {
			continue
		}
		if k != 1 && k != 2 && k != 3 && k != 4 && k != 6 {
			return nil, fmt.Errorf("不支持的抽卡分类 %d，已停止操作，原归档保留", k)
		}
		var groups []historyGroup
		if err := collectGameGroups(p.value, &groups); err != nil {
			return nil, err
		}
		if len(groups) > 0 {
			sort.SliceStable(groups, func(i, j int) bool {
				if groups[i].Time == groups[j].Time {
					return groups[i].Gid < groups[j].Gid
				}
				return groups[i].Time < groups[j].Time
			})
			out[k] = groups
		}
	}
	return out, nil
}

func (s *nativeGameSession) History(ctx context.Context, profile serverProfile) (history, error) {
	l := s.reader(ctx)
	field, companions := profile.GachaField, profile.GachaCompanions
	if field == "" {
		field = defaultGachaField
	}
	if companions == nil {
		companions = defaultGachaCompanions
	}
	instance, err := l.gachaInstance(field, companions)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	v, _ := l.field(instance, field)
	if v.tag != luaTable {
		return nil, fmt.Errorf("Lua 字段 %s 不是表", field)
	}
	l.strict = true
	decoded, err := l.decode(v, 0, nil)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("Lua 字段 %s 数据读取失败：%w", field, err)
	}
	return gameHistory(decoded)
}
