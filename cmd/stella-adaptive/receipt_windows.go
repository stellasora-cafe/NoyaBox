package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/stellasora-cafe/noyabox/jploc"
)

type mergeRow struct {
	jploc.File
	Mode string `json:"mode"`
}

// A later official update may already include the exact intended edit. Such a
// file must remain unmodified. Include it in coverage checks, but never give
// the installer or the restorer ownership of it.
func validateReport(p jploc.Profile, dir, report string, writes []jploc.File) ([]jploc.File, error) {
	data, err := os.ReadFile(report)
	if err != nil {
		return nil, fmt.Errorf("无法读取安装明细 %w", err)
	}
	var rows []mergeRow
	if err = json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	pending := map[string]jploc.File{}
	for _, f := range writes {
		pending[f.Path] = f
	}
	all := make([]jploc.File, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.Path] {
			return nil, fmt.Errorf("重复合并记录 %s", row.Path)
		}
		seen[row.Path] = true
		if err = p.ValidateRelativeTargetPath(row.Path); err != nil {
			return nil, err
		}
		if row.Mode == "official" {
			if row.PatchedSHA256 != row.OriginalSHA256 || !strings.HasPrefix(row.Path, "Persistent_Store/") {
				return nil, errors.New("官方已更新资源记录异常")
			}
			if err = verifyPath(filepath.Join(dir, row.Path), row.OriginalSHA256); err != nil {
				return nil, err
			}
			all = append(all, row.File)
		} else {
			f, ok := pending[row.Path]
			if !ok || f.Layer != row.Layer || f.PatchedSHA256 != row.PatchedSHA256 || f.OriginalSHA256 != row.OriginalSHA256 {
				return nil, fmt.Errorf("合并清单和安装明细不匹配 %s", row.Path)
			}
			all = append(all, f)
			delete(pending, row.Path)
		}
	}
	if len(pending) != 0 {
		return nil, errors.New("安装明细不完整")
	}
	return all, nil
}

func storeReport(root, source, id string) error {
	// Source and destination are on the same volume. Write the audit record
	// before committing so it survives an interruption after the commit.
	return os.Rename(filepath.Join(source, "merge.json"), filepath.Join(root, id+".json"))
}

func installedFiles(s jploc.InstallStatus) []jploc.File {
	files := make([]jploc.File, 0, len(s.State.Files))
	for _, f := range s.State.Files {
		files = append(files, f.File)
	}
	return files
}
