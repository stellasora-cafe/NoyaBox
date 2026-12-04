package tracker

import (
	"fmt"
	"sort"
)

func (l *luaReader) emblems(equipment, presets uint64, preset int, cfg rosterConfig, potentials map[string][]int) []Emblem {
	selected := l.sub(l.entry(presets, preset).table(), "tbSlot")
	result := []Emblem{}
	for _, slot := range l.entries(equipment) {
		key, ok := slot.key.(int)
		if !ok || slot.value.tag != luaTable {
			continue
		}
		equipped := 1
		if v := l.entry(selected, key); v.tag == luaInt {
			equipped = int(v.bits)
		}
		for _, instance := range l.entries(slot.value.bits) {
			index, ok := instance.key.(int)
			if !ok || instance.value.tag != luaTable {
				continue
			}
			e := l.emblem(instance.value.bits, key, preset, index, index == equipped, cfg, potentials)
			if e.Name != "" {
				result = append(result, e)
			}
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Slot != b.Slot {
			return a.Slot < b.Slot
		}
		if a.Active != b.Active {
			return a.Active
		}
		return a.Index < b.Index
	})
	return result
}

func (l *luaReader) emblem(addr uint64, slot, preset, index int, active bool, cfg rosterConfig, potentials map[string][]int) Emblem {
	name := l.stringField(addr, "sName")
	if name == "" {
		return Emblem{}
	}
	f := l.intFields(addr)
	array := func(field string) []int { return l.intArray(l.sub(addr, field)) }
	e := Emblem{Slot: slot, SlotName: rosterSlotName(slot), TypeName: rosterSlotName(slot), Index: index, Preset: preset, Active: active,
		Type: f["nType"], GemID: f["nGemId"], GenerateID: f["nGenerateId"], RefreshID: f["nRefreshId"], Locked: f["bLock"] != 0,
		Name: name, Icon: l.stringField(addr, "sIcon"), Desc: l.stringField(addr, "sDesc"),
		Upgrades: array("tbUpgradeCount"), AlterUpgrades: array("tbAlterUpgradeCount"), Affixes: array("tbAffix"), AlterAffixes: array("tbAlterAffix"),
		SkillAffixes: []SkillAffix{}, PotentialAffixes: []PotentialAffix{}, Attrs: []EmblemAttr{}, AffixNames: []string{},
	}
	skillFamilies, potentialIDs := map[int]bool{}, map[int]bool{}
	for _, entry := range l.entries(l.sub(addr, "tbSkillAffix")) {
		if entry.value.tag != luaTable {
			continue
		}
		r := l.intFields(entry.value.bits)
		skillFamilies[r["TypeId"]] = true
		level := r["Id"] % 100
		kind := cfg.text("UIText.Char_Skill_Type_%d.1", r["AttrTypeFirstSubtype"])
		if kind == "" {
			kind = "技能"
		}
		e.SkillAffixes = append(e.SkillAffixes, SkillAffix{TypeID: r["TypeId"], ID: r["Id"], Level: level, Name: fmt.Sprintf("%s等级提升 +%d级", kind, level)})
	}
	for _, entry := range l.entries(l.sub(addr, "tbPotentialAffix")) {
		if entry.value.tag != luaTable {
			continue
		}
		r := l.intFields(entry.value.bits)
		potentialIDs[r["Id"]] = true
		e.PotentialAffixes = append(e.PotentialAffixes, potentialDetail(r, cfg, potentials))
	}
	random := []EmblemAttr{}
	byFamily := map[int]EmblemAttr{}
	for _, entry := range l.entries(l.sub(addr, "tbRandomAttr")) {
		if entry.value.tag != luaTable {
			continue
		}
		table := entry.value.bits
		id := l.intFields(table)["AttrId"]
		value, _ := l.field(table, "Value")
		cfgVal, _ := l.field(table, "CfgValue")
		a := EmblemAttr{AttrID: id, Value: value.number(), CfgValue: cfgVal.number(), Name: cfg.attrName(id, slot)}
		random = append(random, a)
		if _, ok := byFamily[id/10]; !ok {
			byFamily[id/10] = a
		}
	}
	used := map[int]bool{}
	for _, id := range e.Affixes {
		if id == 0 || skillFamilies[id/100] || potentialIDs[id] {
			continue
		}
		if a, ok := byFamily[id/10]; ok && !used[a.AttrID] {
			e.Attrs = append(e.Attrs, a)
			used[a.AttrID] = true
		} else if c, ok := cfg.attrs[id]; ok {
			e.Attrs = append(e.Attrs, EmblemAttr{AttrID: id, Value: c.value, CfgValue: c.value, Name: cfg.attrName(id, slot)})
		}
	}
	for _, a := range random {
		if !used[a.AttrID] {
			e.Attrs = append(e.Attrs, a)
			used[a.AttrID] = true
		}
	}
	for _, a := range e.Attrs {
		e.AffixNames = append(e.AffixNames, a.Name)
	}
	return e
}

var potentialGroups = map[int]string{40: "master_all", 41: "master_specific", 46: "master_normal", 47: "assist_specific", 48: "assist_normal", 54: "common"}

func potentialDetail(row map[string]int, cfg rosterConfig, potentials map[string][]int) PotentialAffix {
	id, subtype := row["Id"], row["AttrTypeFirstSubtype"]
	p := PotentialAffix{SkillAffix: SkillAffix{ID: id, TypeID: row["TypeId"], Level: row["Level"]}, Tag: row["Tag"]}
	if p.Level == 0 {
		p.Level = id % 100
	}
	p.Category = cfg.text("UIText.Equipment_AttrTag_%d.1", p.Tag)
	if p.Category == "" {
		p.Category = "潜能"
	}
match:
	for _, mod := range []int{100, 1000} {
		if mod == 1000 && subtype == 0 {
			break
		}
		for _, group := range []string{"master_all", "assist_all"} {
			for _, node := range potentials[group] {
				if node%mod == subtype {
					p.PotentialID = &node
					break match
				}
			}
		}
	}
	if p.PotentialID == nil {
		group := potentials[potentialGroups[id/100]]
		if n := id%100 - 1; n >= 0 && n < len(group) {
			v := group[n]
			p.PotentialID = &v
		}
	}
	if p.PotentialID != nil && *p.PotentialID != 0 {
		p.PotentialName = cfg.text("Item.%d.1", *p.PotentialID)
	}
	name := p.PotentialName
	if name == "" {
		name = p.Category
	}
	p.Name = fmt.Sprintf("%s等级 +%d", name, p.Level)
	return p
}
