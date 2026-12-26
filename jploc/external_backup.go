package jploc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type externalRow struct {
	Path     string `json:"path"`
	Original string `json:"original_sha256"`
	Patch    string `json:"patch_sha256"`
}

type externalJournal struct {
	GameDir string          `json:"game_dir"`
	GameTag string          `json:"game_tag"`
	Files   json.RawMessage `json:"files"`
}

func readJournal(path string) (externalJournal, []externalRow, error) {
	var journal externalJournal
	b, err := os.ReadFile(path)
	if err != nil {
		return journal, nil, err
	}
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), &journal); err != nil {
		return journal, nil, err
	}
	rows, err := journal.rows()
	return journal, rows, err
}

func (journal externalJournal) rows() ([]externalRow, error) {
	var rows []externalRow
	if len(journal.Files) > 0 && journal.Files[0] == '[' {
		if e := json.Unmarshal(journal.Files, &rows); e != nil {
			return nil, e
		}
	} else {
		var files map[string]json.RawMessage
		if e := json.Unmarshal(journal.Files, &files); e != nil {
			return nil, e
		}
		for p, v := range files {
			row := externalRow{Path: p}
			if len(v) > 0 && v[0] == '"' {
				if e := json.Unmarshal(v, &row.Original); e != nil {
					return nil, e
				}
			} else {
				var f struct{ Original, Target string }
				if e := json.Unmarshal(v, &f); e != nil {
					return nil, e
				}
				row.Original, row.Patch = f.Original, f.Target
			}
			rows = append(rows, row)
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("备份清单没有文件")
	}
	return rows, nil
}

func (p Profile) checkBackupChannel(j externalJournal, dir string) error {
	if j.GameTag != "" {
		if !strings.EqualFold(j.GameTag, p.channelTag()) {
			return errors.New("备份与当前区服不匹配，请选择对应区服的备份")
		}
		return nil
	}
	// Older journals only identify the source by its former path. On a
	// migrated installation that path may be gone. Never require equality,
	// or follow an untrusted UNC/device path from an imported journal.
	old := filepath.Clean(j.GameDir)
	if sameDir(old, dir) || !filepath.IsAbs(old) {
		return nil
	}
	if p.otherChannel(filepath.Base(old)) {
		return errors.New("备份的原游戏目录属于其他区服")
	}
	vol := filepath.VolumeName(old)
	if len(vol) > 2 {
		return nil
	}
	base, err := os.OpenRoot(vol + string(filepath.Separator))
	if err != nil {
		return nil
	}
	defer base.Close()
	root, err := base.OpenRoot(old[len(vol)+1:])
	if err != nil {
		return nil
	}
	defer root.Close()
	if err := p.checkChannel(root); err != nil {
		return fmt.Errorf("无法确认备份来源区服：%w", err)
	}
	return nil
}

func journalPath(dir string) (string, error) {
	for _, n := range []string{"backup_manifest.json", "manifest.json"} {
		p := filepath.Join(dir, n)
		real, e := filepath.EvalSymlinks(p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if !sameDir(real, p) {
			return "", fmt.Errorf("备份清单包含链接 %s", p)
		}
		return p, nil
	}
	return "", nil
}

var txTimestamp = regexp.MustCompile(`^([0-9]{8}T[0-9]{6})([0-9]{0,7})Z(?:-|$)`)

func selectJournal(dir string) (string, error) {
	dir, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	if p, e := journalPath(dir); p != "" || e != nil {
		return p, e
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return "", e
	}
	latest, stamp := "", ""
	seen := map[string]bool{}
	for _, d := range entries {
		if !d.IsDir() {
			continue
		}
		p, e := journalPath(filepath.Join(dir, d.Name()))
		if e != nil {
			return "", e
		}
		if p == "" {
			continue
		}
		if _, _, err := readJournal(p); err != nil {
			var pathErr *os.PathError
			if errors.As(err, &pathErr) {
				return "", err
			}
			continue
		}
		key := ""
		if t := txTimestamp.FindStringSubmatch(d.Name()); t != nil {
			key = t[1] + t[2] + strings.Repeat("0", 7-len(t[2]))
		}
		if seen[key] || latest != "" && (stamp == "" || key == "") {
			return "", errors.New("请选择具体的备份事务目录")
		}
		seen[key] = true
		if latest == "" || key > stamp {
			latest, stamp = p, key
		}
	}
	if latest == "" {
		return "", errors.New("找不到备份清单")
	}
	return latest, nil
}

func (m *Manager) RestoreFromExternalBackup(ctx context.Context, gameDir, backupDir string) (*RestoreResult, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	dir, e := m.effectiveProfile().gameRoot(gameDir)
	if e != nil {
		return nil, e
	}
	if e = checkStoppedFor(dir, m.effectiveProfile().Executable); e != nil {
		return nil, e
	}
	journal, e := selectJournal(backupDir)
	if e != nil {
		return nil, e
	}
	origin, rows, e := readJournal(journal)
	if e != nil {
		return nil, e
	}
	if e = m.effectiveProfile().checkBackupChannel(origin, dir); e != nil {
		return nil, e
	}
	if e = m.recoverPending(dir); e != nil {
		return nil, e
	}
	var changes []change
	seen := map[string]bool{}
	for _, row := range rows {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		p := row.Path
		key := strings.ToLower(p)
		if e = m.effectiveProfile().ValidateRelativeTargetPath(p); e != nil {
			return nil, e
		}
		original, patch := strings.ToLower(row.Original), strings.ToLower(row.Patch)
		if seen[key] || !digest.MatchString(original) || patch != "" && !digest.MatchString(patch) {
			return nil, fmt.Errorf("备份清单条目无效 %s", p)
		}
		seen[key] = true
		source, e := unlinkedPath(filepath.Dir(journal), "files/"+p)
		if e != nil {
			return nil, e
		}
		if e = verifyHash(source, original); e != nil {
			return nil, e
		}
		dest, e := m.effectiveProfile().target(dir, p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		h, e := fileHash(dest)
		if e != nil {
			return nil, e
		}
		if h != original && (patch == "" || patch == h) {
			changes = append(changes, change{path: dest, source: source, before: h, after: original})
		}
	}
	if e = m.transaction(ctx, dir, changes, State{}, false, func() error { return nil }); e != nil {
		return nil, e
	}
	return &RestoreResult{Changed: len(changes)}, m.finishRepair(dir)
}
