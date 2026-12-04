package tracker

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
)

const (
	charField      = "_mapChar"
	talentField    = "_tbCharTalentNode"
	fateField      = "_tbCharFateTalent"
	equipField     = "tbCharEquipment"
	slotsField     = "tbSlotControl"
	presetField    = "tbCharPreset"
	selectedField  = "tbCharSelectPreset"
	potentialField = "_tbCharPotential"
)

func topRosterEntries(entries []luaEntry) []luaEntry { return entries[:min(3, len(entries))] }
func integerEntries(entries []luaEntry) bool {
	for _, e := range entries {
		if e.value.tag != luaInt {
			return false
		}
	}
	return len(entries) > 0
}

func (l *luaReader) validRosterTable(name string, addr uint64) bool {
	entries := topRosterEntries(l.entries(addr))
	if name == selectedField {
		return integerEntries(entries)
	}
	for _, e := range entries {
		if e.value.tag != luaTable {
			continue
		}
		addr := e.value.bits
		switch name {
		case charField:
			if _, ok := l.field(addr, "nLevel"); ok {
				return true
			}
		case slotsField:
			if _, ok := l.field(addr, "UnlockLevel"); ok {
				return true
			}
		case talentField:
			for _, k := range []string{"tbActiveTalent", "nMaxNormalCount"} {
				if _, ok := l.field(addr, k); ok {
					return true
				}
			}
		case potentialField:
			for _, k := range []string{"assist", "master"} {
				if _, ok := l.field(addr, k); ok {
					return true
				}
			}
		case fateField:
			if integerEntries(topRosterEntries(l.entries(addr))) {
				return true
			}
		case equipField, presetField:
			for _, inner := range topRosterEntries(l.entries(addr)) {
				if inner.value.tag != luaTable {
					continue
				}
				if name == equipField {
					return true
				}
				if _, ok := l.field(inner.value.bits, "tbSlot"); ok {
					return true
				}
			}
		}
	}
	return false
}

func rosterSlotName(slot int) string {
	switch slot {
	case 1:
		return "尖章"
	case 2:
		return "方菱章"
	case 3:
		return "星闪章"
	}
	return fmt.Sprintf("槽位 %d", slot)
}

func (l *luaReader) rosterSlots(addr uint64) []Slot {
	slots := []Slot{}
	for _, e := range l.entries(addr) {
		key, ok := e.key.(int)
		if !ok || e.value.tag != luaTable {
			continue
		}
		slots = append(slots, Slot{Slot: key, Name: rosterSlotName(key), UnlockLevel: l.intFields(e.value.bits)["UnlockLevel"]})
	}
	sort.Slice(slots, func(i, j int) bool { return slots[i].Slot < slots[j].Slot })
	return slots
}

func (l *luaReader) talent(addr, fate uint64, cfg rosterConfig) Talent {
	fields := l.intFields(addr)
	t := Talent{Active: fields["nAllNormalCount"], Max: fields["nMaxNormalCount"], Nodes: []int{}, Names: []string{}, Descs: []string{}, Fate: l.intArray(fate)}
	for _, e := range l.entries(l.sub(addr, "tbActiveTalent")) {
		if e.value.tag != luaBool {
			continue
		}
		if n, ok := luaKeyInt(e.key); ok {
			t.Nodes = append(t.Nodes, n)
		}
	}
	slices.Sort(t.Nodes)
	for _, node := range t.Nodes {
		t.Names = append(t.Names, cfg.text("Talent.%d.1", node))
		t.Descs = append(t.Descs, cfg.text("Talent.%d.2", node))
	}
	return t
}

func (l *luaReader) potentials(addr uint64) map[string][]int {
	result := map[string][]int{}
	branches := map[string]map[int]bool{"master": {}, "assist": {}}
	for _, e := range l.entries(addr) {
		key, _ := e.key.(string)
		ids := branches[key]
		if ids == nil {
			continue
		}
		for _, group := range l.entries(e.value.table()) {
			for _, node := range l.entries(group.value.table()) {
				if id, ok := l.intFields(node.value.table())["nId"]; ok {
					ids[id] = true
				}
			}
		}
	}
	common := []int{}
	for _, branch := range []string{"master", "assist"} {
		all, unique := []int{}, []int{}
		for id := range branches[branch] {
			all = append(all, id)
			if branches["master"][id] && branches["assist"][id] {
				if branch == "master" {
					common = append(common, id)
				}
			} else {
				unique = append(unique, id)
			}
		}
		slices.Sort(all)
		slices.Sort(unique)
		limit := min(4, len(unique))
		result[branch+"_all"], result[branch+"_specific"], result[branch+"_normal"] = all, unique[:limit], unique[limit:]
	}
	slices.Sort(common)
	result["common"] = common
	return result
}

func (s *nativeGameSession) Roster(ctx context.Context, catalog catalogLookup, report func(string)) ([]Character, error) {
	if report == nil {
		report = func(string) {}
	}
	l := s.reader(ctx)
	report("正在定位角色、天赋与纹章数据表（需要几秒）")
	tables := l.fieldTables([]string{charField, talentField, fateField, equipField, slotsField, presetField, selectedField, potentialField}, l.validRosterTable)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if tables[charField] == 0 {
		return nil, errors.New(missingCharMap)
	}
	report(fmt.Sprintf("已定位 %d 张数据表，正在解析角色与纹章", len(tables)))
	report("正在加载属性与天赋文本")
	cfg := l.rosterConfig(l.registry())
	slots := l.rosterSlots(tables[slotsField])
	out := []Character{}
	totalEmblems := 0
	for _, e := range l.entries(tables[charField]) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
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
		row := Character{
			ID: id, Name: catalog.TravelerName(id),
			Level: fields["nLevel"], Advance: fields["nAdvance"], Favorite: fields["bIsFavorite"] != 0,
			Skills: l.intArray(l.sub(e.value.bits, "tbSkillLvs")), Slots: slots,
		}
		charTable := func(name string) uint64 { return l.entry(tables[name], id).table() }
		row.Talent = l.talent(charTable(talentField), charTable(fateField), cfg)
		preset := 1
		if v := l.entry(tables[selectedField], id); v.tag == luaInt {
			preset = int(int64(v.bits))
		}
		potentials := l.potentials(charTable(potentialField))
		row.Potentials = map[string][]string{}
		for k, nodes := range potentials {
			names := make([]string, len(nodes))
			for i, n := range nodes {
				names[i] = cfg.text("Item.%d.1", n)
			}
			row.Potentials[k] = names
		}
		row.Emblems = l.emblems(charTable(equipField), charTable(presetField), preset, cfg, potentials)
		totalEmblems += len(row.Emblems)
		out = append(out, row)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Level != b.Level {
			return a.Level > b.Level
		}
		if a.Advance != b.Advance {
			return a.Advance > b.Advance
		}
		return a.ID < b.ID
	})
	report(fmt.Sprintf("解析完成：%d 位旅人，%d 件纹章", len(out), totalEmblems))
	return out, nil
}
