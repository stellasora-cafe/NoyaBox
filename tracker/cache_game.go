package tracker

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const gameCacheLimit = 8 << 20

var errCacheTooLarge = errors.New("缓存过大，请到对应页面重新读取")

func gameCachePath(root, uid, kind string) string {
	if !archiveUID.MatchString(uid) {
		uid = "unverified"
	}
	return filepath.Join(root, uid+"_"+kind+".json")
}
func loadCacheBytes(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, gameCacheLimit+1))
	if len(b) > gameCacheLimit {
		return nil, errCacheTooLarge
	}
	return bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), err
}

type cacheHeader struct {
	Version   int    `json:"version"`
	UID       string `json:"uid"`
	UpdatedAt string `json:"updatedAt"`
}

func newCacheHeader(uid string) (cacheHeader, error) {
	if uid != "" && !archiveUID.MatchString(uid) {
		return cacheHeader{}, errors.New("无效的缓存 UID")
	}
	return cacheHeader{1, uid, time.Now().Format(time.RFC3339)}, nil
}
func updateAffinityRatio(row *AffinityEntry) {
	row.Ratio = 0
	if row.Need > 0 {
		v := max(0., min(1., float64(row.Exp)/float64(row.Need)))
		row.Ratio, _ = strconv.ParseFloat(strconv.FormatFloat(v, 'f', 4, 64), 64)
	}
}
func (tx *storageTx) saveAffinity(uid string, rows []AffinityEntry) (AffinityData, error) {
	if err := tx.disableUploadPreferences(); err != nil {
		return AffinityData{}, err
	}
	header, err := newCacheHeader(uid)
	if err != nil {
		return AffinityData{}, err
	}
	entries := append([]AffinityEntry{}, rows...)
	for i := range entries {
		updateAffinityRatio(&entries[i])
	}
	p := AffinityData{Version: 1, UID: uid, UpdatedAt: header.UpdatedAt, Entries: entries, Path: gameCachePath(tx.root, uid, "affinity")}
	return p, writeDiskJSON(p.Path, struct {
		cacheHeader
		Entries []AffinityEntry `json:"entries"`
	}{header, entries})
}

// Older clients saved the fallback label when a traveler was not yet in
// the catalog. Resolve only missing names, leaving the saved snapshot intact.
func cachedTravelerName(cat catalogLookup, id int, name string) string {
	if strings.TrimSpace(name) != "" && name != travelerPlaceholder(id) {
		return name
	}
	if cat != nil {
		return cat.TravelerName(id)
	}
	return travelerPlaceholder(id)
}

func readAffinityCache(path string, cat catalogLookup) (AffinityData, error) {
	b, err := loadCacheBytes(path)
	if err != nil {
		return AffinityData{}, err
	}
	var doc struct {
		cacheHeader
		Entries []json.RawMessage
	}
	doc.Version = 1
	if err = json.Unmarshal(b, &doc); err != nil {
		return AffinityData{}, err
	}
	if doc.Version != 1 || doc.Entries == nil {
		return AffinityData{}, errors.New("好感度缓存格式无效")
	}
	p := AffinityData{UID: doc.UID, UpdatedAt: doc.UpdatedAt, Path: path, Entries: []AffinityEntry{}}
	for _, raw := range doc.Entries {
		var fields map[string]any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&fields) != nil || fields["id"] == nil || fields["level"] == nil || fields["exp"] == nil {
			continue
		}
		delete(fields, "ratio")
		for _, k := range []string{"id", "level", "exp", "need"} {
			if value, ok := fields[k]; ok {
				fields[k] = cacheInteger(value)
			}
		}
		b, _ := json.Marshal(fields)
		var row AffinityEntry
		if json.Unmarshal(b, &row) != nil {
			continue
		}
		row.Name = cachedTravelerName(cat, row.ID, row.Name)
		updateAffinityRatio(&row)
		p.Entries = append(p.Entries, row)
	}
	return p, nil
}
func (tx *storageTx) loadAffinity(cat catalogLookup) (AffinityData, error) {
	a, _ := tx.account("")
	if a.UID != "" {
		if p, err := readAffinityCache(gameCachePath(tx.root, a.UID, "affinity"), cat); err == nil && p.UID == a.UID {
			return p, nil
		}
	}
	paths, err := latestDiskFiles(tx.root, "*_affinity.json")
	if err != nil {
		return AffinityData{}, err
	}
	for _, path := range paths {
		if p, err := readAffinityCache(path, cat); err == nil {
			return p, nil
		}
	}
	return AffinityData{Entries: []AffinityEntry{}, Path: gameCachePath(tx.root, "", "affinity")}, nil
}
func (tx *storageTx) saveRoster(uid string, rows []Character) (RosterData, error) {
	if err := tx.disableUploadPreferences(); err != nil {
		return RosterData{}, err
	}
	header, err := newCacheHeader(uid)
	if err != nil {
		return RosterData{}, err
	}
	if rows == nil {
		rows = []Character{}
	}
	p := RosterData{Version: 1, UID: uid, UpdatedAt: header.UpdatedAt, Characters: rows, Path: gameCachePath(tx.root, uid, "roster")}
	b, err := encodeDiskJSON(struct {
		cacheHeader
		Characters []Character `json:"characters"`
	}{header, rows})
	if err != nil {
		return RosterData{}, err
	}
	if len(b) > gameCacheLimit {
		return RosterData{}, errors.New("角色缓存过大")
	}
	return p, writeDiskFile(p.Path, b)
}

func cacheInteger(value any) any {
	switch v := value.(type) {
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
			return n
		}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if n, err := v.Float64(); err == nil {
			return int64(n)
		}
	}
	return value // The typed decoder rejects an invalid row.
}
func cacheText(value any) string {
	s, _ := value.(string)
	if len(s) <= 10000 {
		return s
	}
	r := []rune(s)
	return string(r[:min(len(r), 10000)])
}

// Older caches contain numeric strings and sparse character/emblem fields.
// Normalize bounded lists before decoding into the renderer DTO.
func normalizeRosterFields(obj map[string]any) {
	for key, value := range obj {
		if value == nil {
			delete(obj, key)
			continue
		}
		switch key {
		case "id", "level", "advance", "max", "index", "preset", "slot", "type", "gemId", "generateId", "refreshId", "unlockLevel", "attrId", "typeId", "tag", "potentialId":
			obj[key] = cacheInteger(value)
		case "active":
			if _, ok := obj["slot"]; !ok {
				obj[key] = cacheInteger(value)
			}
		case "value", "cfgValue":
			if s, ok := value.(string); ok {
				if n, err := strconv.ParseFloat(s, 64); err == nil {
					obj[key] = n
				}
			}
		case "talent":
			if child, ok := value.(map[string]any); ok {
				normalizeRosterFields(child)
			} else {
				delete(obj, key)
			}
		case "potentials":
			groups, ok := value.(map[string]any)
			if !ok {
				delete(obj, key)
				continue
			}
			for group, v := range groups {
				list, ok := v.([]any)
				if !ok {
					delete(groups, group)
					continue
				}
				names := list[:min(len(list), 2000)]
				for i, v := range names {
					names[i] = cacheText(v)
				}
				groups[group] = names
			}
		case "emblems", "slots", "attrs", "skillAffixes", "potentialAffixes":
			list, _ := value.([]any)
			rows := []map[string]any{}
			for _, v := range list[:min(len(list), 2000)] {
				if child, ok := v.(map[string]any); ok {
					normalizeRosterFields(child)
					rows = append(rows, child)
				}
			}
			obj[key] = rows
		case "skills", "nodes", "fate", "upgrades", "alterUpgrades", "affixes", "alterAffixes", "names", "descs", "affixNames":
			list, _ := value.([]any)
			rows := make([]any, min(len(list), 2000))
			for i := range rows {
				if key == "names" || key == "descs" || key == "affixNames" {
					rows[i] = cacheText(list[i])
				} else {
					rows[i] = cacheInteger(list[i])
				}
			}
			obj[key] = rows
		case "name", "slotName", "typeName", "desc", "icon", "category", "potentialName":
			obj[key] = cacheText(value)
		}
	}
}
func loadRosterCache(path string, cat catalogLookup) (RosterData, error) {
	b, err := loadCacheBytes(path)
	if err != nil {
		return RosterData{}, err
	}
	var doc struct {
		cacheHeader
		Characters []json.RawMessage
	}
	doc.Version = 1
	if err = json.Unmarshal(b, &doc); err != nil {
		return RosterData{}, err
	}
	if doc.Version != 1 || doc.Characters == nil || (doc.UID != "" && !archiveUID.MatchString(doc.UID)) {
		return RosterData{}, errors.New("角色缓存格式无效")
	}
	p := RosterData{UID: doc.UID, UpdatedAt: doc.UpdatedAt, Path: path, Characters: []Character{}}
	for _, raw := range doc.Characters[:min(len(doc.Characters), 2000)] {
		var obj map[string]any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if decoder.Decode(&obj) != nil || obj["id"] == nil {
			continue
		}
		normalizeRosterFields(obj)
		data, err := json.Marshal(obj)
		if err != nil {
			continue
		}
		row := Character{Skills: []int{}, Talent: Talent{Nodes: []int{}, Fate: []int{}, Names: []string{}, Descs: []string{}}, Slots: []Slot{}, Emblems: []Emblem{}, Potentials: map[string][]string{}}
		if list, ok := obj["emblems"].([]map[string]any); ok {
			for range list {
				row.Emblems = append(row.Emblems, Emblem{Slot: 1, SlotName: "尖章", TypeName: "尖章", Upgrades: []int{}, AlterUpgrades: []int{}, Affixes: []int{}, AlterAffixes: []int{}, SkillAffixes: []SkillAffix{}, PotentialAffixes: []PotentialAffix{}, AffixNames: []string{}, Attrs: []EmblemAttr{}})
			}
		}
		if json.Unmarshal(data, &row) != nil {
			continue
		}
		if slices.ContainsFunc(row.Emblems, func(e Emblem) bool { return e.Slot < 1 || e.Slot > 3 }) {
			continue
		}
		row.Name = cachedTravelerName(cat, row.ID, row.Name)
		p.Characters = append(p.Characters, row)
	}
	return p, nil
}
func (tx *storageTx) loadRoster(cat catalogLookup) (RosterData, error) {
	a, _ := tx.account("")
	path := gameCachePath(tx.root, a.UID, "roster")
	if p, err := loadRosterCache(path, cat); err == nil && p.UID == a.UID {
		return p, nil
	}
	return RosterData{UID: a.UID, Path: path, Characters: []Character{}}, nil
}
func cachedGameSummary(root, uid, kind string, cat catalogLookup) CacheSummary {
	empty := CacheSummary{Portraits: []Portrait{}}
	out := empty
	path := gameCachePath(root, uid, kind)
	var err error
	var owner string
	switch kind {
	case "roster":
		var p RosterData
		p, err = loadRosterCache(path, cat)
		owner = p.UID
		out.UpdatedAt = p.UpdatedAt
		for _, row := range p.Characters {
			out.Emblems += len(row.Emblems)
			out.Portraits = append(out.Portraits, Portrait{row.ID, row.Name, row.Level})
		}
	case "affinity":
		var p AffinityData
		p, err = readAffinityCache(path, cat)
		owner = p.UID
		out.UpdatedAt = p.UpdatedAt
		for _, row := range p.Entries {
			out.Portraits = append(out.Portraits, Portrait{row.ID, row.Name, row.Level})
		}
	default:
		return empty
	}
	if errors.Is(err, fs.ErrNotExist) {
		return empty
	}
	if err != nil || owner != uid {
		empty.Error = "缓存损坏或 UID 不匹配，请重新读取"
		if errors.Is(err, errCacheTooLarge) {
			empty.Error = err.Error()
		}
		return empty
	}
	slices.SortFunc(out.Portraits, func(a, b Portrait) int {
		if d := cmp.Compare(b.Level, a.Level); d != 0 {
			return d
		}
		return cmp.Compare(a.ID, b.ID)
	})
	out.Available = true
	out.Count = len(out.Portraits)
	out.Portraits = out.Portraits[:min(out.Count, 3)]
	if out.Count > 0 {
		out.HighestLevel = out.Portraits[0].Level
	}
	return out
}
