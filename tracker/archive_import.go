package tracker

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type archiveMember struct {
	name string
	raw  json.RawMessage
}

// Preserve serialized member order for Lua-style sparse Ids and legacy group maps.
func archiveMembers(raw json.RawMessage) ([]archiveMember, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil {
		return nil, err
	}
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return nil, nil
	}
	var out []archiveMember
	for d.More() {
		name := strconv.Itoa(len(out) + 1)
		if tok == json.Delim('{') {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			name = k.(string)
		}
		var child json.RawMessage
		if err = d.Decode(&child); err != nil {
			return nil, err
		}
		out = append(out, archiveMember{name, child})
	}
	return out, nil
}
func memberRaw(m []archiveMember, key string) json.RawMessage {
	for _, p := range m {
		if p.name == key {
			return p.raw
		}
	}
	return nil
}
func isArchiveGroup(m []archiveMember) bool {
	return memberRaw(m, "Gid") != nil && memberRaw(m, "Ids") != nil
}
func collectArchiveGroups(raw json.RawMessage, out *[]historyGroup) error {
	if len(raw) == 0 || (raw[0] != '{' && raw[0] != '[') {
		return nil
	}
	parts, err := archiveMembers(raw)
	if err != nil {
		return err
	}
	if raw[0] == '{' && isArchiveGroup(parts) {
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(raw, &fields); err != nil {
			return err
		}
		values, err := archiveMembers(fields["Ids"])
		if err != nil {
			return err
		}
		ids := []int{}
		for _, p := range values {
			var number json.Number
			if len(p.raw) == 0 || p.raw[0] == '"' || json.Unmarshal(p.raw, &number) != nil {
				continue
			}
			if n, e := number.Int64(); e == nil {
				ids = append(ids, int(n))
			} else if n, e := number.Float64(); e == nil {
				ids = append(ids, int(n))
			}
		}
		g := historyGroup{Ids: ids, NextPackage: fields["NextPackage"]}
		if err = json.Unmarshal(fields["Gid"], &g.Gid); err != nil {
			return err
		}
		if err = json.Unmarshal(fields["Time"], &g.Time); err != nil {
			return err
		}
		for _, k := range []string{"Gid", "Time", "Ids", "NextPackage"} {
			delete(fields, k)
		}
		if len(fields) > 0 {
			g.Extra = fields
		}
		*out = append(*out, g)
		return nil
	}
	for _, p := range parts {
		if err := collectArchiveGroups(p.raw, out); err != nil {
			return err
		}
	}
	return nil
}
func sanitizeGachaCategories(raw json.RawMessage) (history, error) {
	node := bytes.TrimSpace(raw)
	if !json.Valid(node) {
		var raw json.RawMessage
		return nil, fmt.Errorf("无效的 JSON：%w", json.Unmarshal(node, &raw))
	}
	for range 6 {
		if node[0] != '{' {
			break
		}
		m, _ := archiveMembers(node)
		numeric := false
		for _, p := range m {
			if _, err := strconv.Atoi(p.name); err == nil {
				numeric = true
				break
			}
		}
		if numeric {
			break
		}
		var nested json.RawMessage
		for _, k := range []string{"categories", "groups"} {
			r := memberRaw(m, k)
			if len(r) > 0 && (r[0] == '{' || r[0] == '[') {
				children, _ := archiveMembers(r)
				if len(children) > 0 {
					nested = r
					break
				}
			}
		}
		if nested == nil {
			break
		}
		node = nested
	}
	parts, _ := archiveMembers(node)
	out := history{}
	flat := node[0] == '[' && len(parts) > 0
	if flat {
		for _, p := range parts {
			m, _ := archiveMembers(p.raw)
			if !isArchiveGroup(m) {
				flat = false
				break
			}
		}
	}
	if flat {
		parts = []archiveMember{{"1", node}}
	}
	for _, p := range parts {
		cat, err := strconv.Atoi(p.name)
		if err != nil {
			continue
		}
		switch cat {
		case 1, 2, 3, 4, 6:
		default:
			return nil, fmt.Errorf("不支持的抽卡分类 %d", cat)
		}
		var groups []historyGroup
		if err = collectArchiveGroups(p.raw, &groups); err != nil {
			return nil, err
		}
		if len(groups) > 0 {
			out[cat] = groups
		}
	}
	if len(out) == 0 {
		var groups []historyGroup
		if err := collectArchiveGroups(node, &groups); err != nil {
			return nil, err
		}
		if len(groups) > 0 {
			out[1] = groups
		}
	}
	return normalizeCategoryKeys(out)
}
func importedUID(raw json.RawMessage) string {
	for range 6 {
		m, _ := archiveMembers(raw)
		for _, k := range []string{"uid", "UID", "Uid"} {
			value := memberRaw(m, k)
			if len(value) == 0 {
				continue
			}
			var s string
			if json.Unmarshal(value, &s) != nil {
				var n json.Number
				if json.Unmarshal(value, &n) != nil {
					continue
				}
				s = n.String()
			}
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
		raw = memberRaw(m, "categories")
		if raw == nil {
			break
		}
	}
	return ""
}
func parseArchiveCSV(b []byte) (history, error) {
	reader := csv.NewReader(bytes.NewReader(b))
	reader.FieldsPerRecord = -1
	var cols map[string]int
	type bucket struct {
		cat   int
		group string
		gid   int
		t     int64
	}
	positions := map[bucket]int{}
	out := history{}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		empty := true
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
			if row[i] != "" {
				empty = false
			}
		}
		if empty {
			continue
		}
		if cols == nil {
			cols = map[string]int{}
			for i, k := range row {
				if _, ok := cols[k]; !ok {
					cols[k] = i
				}
			}
			for _, k := range []string{"Gid", "Id"} {
				if _, ok := cols[k]; !ok {
					return nil, fmt.Errorf("CSV 缺少 %s 列", k)
				}
			}
			continue
		}
		cell := func(k string) string {
			if i, ok := cols[k]; ok && i < len(row) {
				return row[i]
			}
			return ""
		}
		number := func(k string) int64 { v, _ := strconv.ParseFloat(cell(k), 64); return int64(v) }
		id, err := strconv.Atoi(cell("Id"))
		if err != nil {
			continue
		}
		cat := int(number("category"))
		if cat == 0 {
			cat = 1
		}
		group := cell("group")
		if group == "" {
			group = "0"
		}
		key := bucket{cat, group, int(number("Gid")), number("Time")}
		i, ok := positions[key]
		if !ok {
			i = len(out[cat])
			positions[key] = i
			next, _ := json.Marshal(cell("NextPackage"))
			out[cat] = append(out[cat], historyGroup{Gid: key.gid, Time: key.t, NextPackage: next})
		}
		out[cat][i].Ids = append(out[cat][i].Ids, id)
		if k := cell(drawKey); k != "" {
			out[cat][i].Extra = map[string]json.RawMessage{drawKey: json.RawMessage(strconv.Quote(k))}
		}
	}
	return normalizeCategoryKeys(out)
}
func (tx *storageTx) importFile(path string) (ImportedFile, error) {
	var out ImportedFile
	if err := tx.disableUploadPreferences(); err != nil {
		return out, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return out, err
	}
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(b) {
		decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
		if err == nil && !bytes.Contains(decoded, []byte("�")) {
			b = decoded
		} else {
			b = bytes.ToValidUTF8(b, []byte("�"))
		}
	}
	var uid string
	var incoming history
	ext := strings.ToLower(filepath.Ext(path))
	evidence.Phase(tx.ctx, "tracker", "parse")
	evidence.Note(tx.ctx, evidence.Step{Detail: ext})
	switch ext {
	case ".csv":
		incoming, err = parseArchiveCSV(b)
	case ".json":
		incoming, err = sanitizeGachaCategories(b)
		if err == nil {
			uid = importedUID(b)
		}
	default:
		return out, errors.New("请选择 JSON 或 CSV 文件")
	}
	if err != nil {
		var parse *json.SyntaxError
		if errors.As(err, &parse) {
			evidence.Note(tx.ctx, evidence.Step{Level: "WARN", Result: "failed", Metrics: map[string]int64{"offset": parse.Offset}})
		}
		return out, evidence.Capture(err)
	}
	evidence.Phase(tx.ctx, "tracker", "database")
	if err = tx.minimizeDraws(incoming); err != nil {
		return out, err
	}
	if len(incoming) == 0 {
		return out, errors.New("未能从文件中解析到抽卡记录")
	}
	a, _ := tx.account("")
	if uid != "" {
		if !archiveUID.MatchString(uid) {
			return out, errors.New("无效的 UID")
		}
		if err = tx.checkAccountRecords(uid, incoming); err != nil {
			return out, err
		}
		a, err = tx.adoptUID(uid)
		if err != nil {
			return out, err
		}
	} else {
		uid, err = tx.archiveOwner(a)
		if err != nil {
			return out, err
		}
	}
	if _, err = tx.backup(a.Key); err != nil {
		return out, err
	}
	p, err := tx.readOwned(a, uid)
	if err != nil {
		return out, err
	}
	old, err := normalizeCategoryKeys(p.Categories)
	if err != nil {
		return out, err
	}
	merged := mergeArchiveGroups(old, incoming, ext == ".csv")
	if uid != "" {
		if err = tx.checkAccountRecords(uid, merged); err != nil {
			return out, err
		}
	}
	if err = tx.writeArchive(a, uid, merged); err != nil {
		return out, err
	}
	groups, pulls := archiveCounts(merged)
	oldGroups, oldPulls := archiveCounts(old)
	_, imported := archiveCounts(incoming)
	evidence.Note(tx.ctx, evidence.Step{Metrics: map[string]int64{"records": int64(pulls), "duplicates": int64(max(0, imported+oldPulls-pulls))}})
	return ImportedFile{Name: filepath.Base(path), UID: uid, AddedGroups: groups - oldGroups, AddedPulls: pulls - oldPulls}, nil
}
func (tx *storageTx) importFiles(paths []string) (ImportResult, error) {
	out := ImportResult{Files: []ImportedFile{}, Failures: []string{}}
	if len(paths) < 1 || len(paths) > 100 {
		return out, errors.New("请选择 1 至 100 个文件")
	}
	var failures []error
	for _, path := range paths {
		f, err := tx.importFile(path)
		if err != nil {
			failures = append(failures, evidence.Capture(err))
			evidence.Note(tx.ctx, evidence.Step{Level: "WARN", Result: "failed", Detail: err.Error()})
			out.Failures = append(out.Failures, filepath.Base(path)+": "+err.Error())
			continue
		}
		out.Files = append(out.Files, f)
	}
	if len(out.Files) == 0 {
		return out, evidence.Group("招募记录未能导入", failures...)
	}
	return out, nil
}
