package tracker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func csvPackageValue(raw json.RawMessage, nested bool) string {
	if len(raw) == 0 || string(raw) == "null" {
		if nested {
			return "None"
		}
		return ""
	}
	switch raw[0] {
	case '"':
		var s string
		_ = json.Unmarshal(raw, &s)
		if nested {
			quote := "'"
			if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
				quote = "\""
			}
			s = strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\r", "\\r", "\t", "\\t", quote, "\\"+quote).Replace(s)
			return quote + s + quote
		}
		if len(s) > 0 && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
			return "'" + s
		}
		return s
	case 't':
		return "True"
	case 'f':
		return "False"
	case '[', '{':
		parts, _ := archiveMembers(raw)
		values := []string{}
		for _, p := range parts {
			v := csvPackageValue(p.raw, true)
			if raw[0] == '{' {
				key, _ := json.Marshal(p.name)
				v = csvPackageValue(key, true) + ": " + v
			}
			values = append(values, v)
		}
		return string(raw[0]) + strings.Join(values, ", ") + string(raw[len(raw)-1])
	}
	return string(raw)
}
func writeArchiveExport(dir, uid string, h history) (ExportResult, error) {
	base := filepath.Join(dir, "stellasora_gacha_"+time.Now().Format("20060102_150405"))
	payload := struct {
		Version    int            `json:"version"`
		UID        string         `json:"uid,omitempty"`
		Groups     []historyGroup `json:"groups"`
		Categories history        `json:"categories"`
	}{1, uid, flatArchiveGroups(h), h}
	var buf bytes.Buffer
	buf.Write([]byte{0xef, 0xbb, 0xbf})
	extra := ""
	for _, g := range payload.Groups {
		if savedDrawKey(g) != "" {
			extra = "," + drawKey
			break
		}
	}
	buf.WriteString("category,group,item,Gid,Time,Id,NextPackage" + extra + "\r\n")
	for _, cat := range archiveCategories {
		for i, g := range h[cat] {
			// Python's csv.excel dialect preserves whitespace and embedded CR/LF.
			next := csvPackageValue(g.NextPackage, false)
			if strings.ContainsAny(next, ",\"\r\n") {
				next = "\"" + strings.ReplaceAll(next, "\"", "\"\"") + "\""
			}
			if extra != "" {
				next += "," + savedDrawKey(g)
			}
			for j, id := range g.Ids {
				fmt.Fprintf(&buf, "%d,%d,%d,%d,%d,%d,%s\r\n", cat, i+1, j+1, g.Gid, g.Time, id, next)
			}
		}
	}
	data, err := encodeDiskJSON(payload)
	if err != nil {
		return ExportResult{}, err
	}
	return writeExportPair(base, data, buf.Bytes())
}

func writeExportPair(base string, data, csv []byte) (ExportResult, error) {
	for i := 1; ; i++ {
		stem := base
		if i > 1 {
			stem = fmt.Sprintf("%s_%d", base, i)
		}
		jsonPath, csvPath := stem+".json", stem+".csv"
		err := exclusiveDiskFile(jsonPath, data)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return ExportResult{}, err
		}
		if err = exclusiveDiskFile(csvPath, csv); err != nil {
			if cleanup := os.Remove(jsonPath); cleanup != nil {
				return ExportResult{}, errors.Join(err, cleanup)
			}
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return ExportResult{}, err
		}
		return ExportResult{Files: []string{jsonPath, csvPath}}, nil
	}
}
func (tx *storageTx) exportRecords(directory string) (ExportResult, error) {
	s, err := tx.snapshot()
	if err != nil {
		return ExportResult{}, err
	}
	if len(s.Groups) == 0 {
		return ExportResult{}, errors.New("暂无可导出的记录")
	}
	return writeArchiveExport(directory, s.UID, s.Categories)
}
func (tx *storageTx) exportShare(uid string) (PathResult, error) { return tx.exportShareForUID(uid) }
func (tx *storageTx) exportShareForUID(uid string) (PathResult, error) {
	uid = strings.TrimSpace(uid)
	a, _ := tx.account("")
	if uid != "" {
		if !archiveUID.MatchString(uid) {
			return PathResult{}, errors.New("无效的 UID")
		}
		if other, ok := tx.findUID(uid); ok {
			a = other
		} else if a.UID == "" {
			proposed := a
			proposed.UID = uid
			if _, err := tx.archiveOwner(proposed); err != nil {
				return PathResult{}, err
			}
			if _, err := tx.readOwned(a, uid); err != nil {
				return PathResult{}, err
			}
			if err := tx.setUID(a.Key, uid); err != nil {
				return PathResult{}, err
			}
			a.UID = uid
		} else {
			return PathResult{}, fmt.Errorf("UID %s 不对应任何账号", uid)
		}
	}
	if _, err := tx.archiveOwner(a); err != nil {
		return PathResult{}, err
	}
	if a.UID == "" {
		return PathResult{}, errors.New("还没有 UID，请先保存 UID")
	}
	p, err := tx.readOwned(a, a.UID)
	if err != nil {
		return PathResult{}, err
	}
	h, err := normalizeCategoryKeys(p.Categories)
	if err != nil {
		return PathResult{}, err
	}
	if len(h) == 0 {
		return PathResult{}, errors.New("账号还没有记录")
	}
	if err = tx.checkAccountRecords(a.UID, h); err != nil {
		return PathResult{}, err
	}
	err = tx.writeArchive(a, a.UID, h)
	return PathResult{Path: tx.archivePath(a)}, err
}
func (tx *storageTx) backup(key string) (PathResult, error) {
	a, err := tx.account(key)
	if err != nil {
		return PathResult{}, err
	}
	src := tx.archivePath(a)
	b, err := os.ReadFile(src)
	if errors.Is(err, fs.ErrNotExist) {
		b, err = os.ReadFile(filepath.Join(tx.accountDir(a.Key), legacyArchive))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return PathResult{}, nil
	}
	if err != nil {
		return PathResult{}, err
	}
	for stamp := time.Now(); ; stamp = stamp.Add(time.Microsecond) {
		name := fmt.Sprintf("%s_%s_%06d.json", a.Key, stamp.Format("20060102_150405"), stamp.Nanosecond()/1000)
		dest := filepath.Join(tx.root, "backups", name)
		err = exclusiveDiskFile(dest, b)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return PathResult{}, err
		}
		return PathResult{Path: dest}, nil
	}
}
