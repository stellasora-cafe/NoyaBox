// SPDX-License-Identifier: MIT

package jploc

import (
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A game-initiated hotfix can replace just some files. A later resource
// manifest is evidence for *removing* a patch, never for applying one.
// Never use a filename, a timestamp or a matching size by itself.
type twHotfix struct {
	res   string
	hint  bool
	files map[string]localResource
}

const twCatalogPath = "Persistent_Store/ss_win.mani"

func (hot *twHotfix) validate(dir string, l LocalInfo, r twReview) error {
	unknown := errors.New("无法核对新版台服热更清单，保留当前文件和备份。请先完成游戏内资源校验")
	got, err := strconv.ParseUint(l.ResVer, 10, 64)
	before, oldErr := strconv.ParseUint(r.Res, 10, 64)
	if err != nil || oldErr != nil || got <= before || l.ServerRevision <= r.Revision || !digits.MatchString(l.DiffNo) {
		return unknown
	}
	b, err := os.ReadFile(filepath.Join(dir, twCatalogPath))
	if err != nil {
		return err
	}
	info := fields(b)
	if info["$CLIENT_VER"] != r.Client || info["$RES_VER"] != l.ResVer || info["$GAME_VER"] != l.GameVersion {
		return unknown
	}
	if _, err = normalizedCatalog(b, l); err != nil {
		return unknown
	}
	entries := localResources(b)
	names := map[string]int{}
	for line := range strings.SplitSeq(string(b), "\n") {
		name, _, ok := strings.Cut(strings.TrimSpace(line), "|")
		if ok {
			names[strings.ToLower(name)]++
		}
	}
	hot.files = make(map[string]localResource)
	for _, f := range r.Files {
		if f.installationFile() {
			continue
		}
		row, ok := entries[strings.ToLower(f.Path)]
		if !ok || names[strings.ToLower(filepath.Base(f.Path))] != 1 || len(row.hash) != md5.Size*2 || row.size <= 0 {
			return unknown
		}
		hot.files[f.Path] = row
	}
	hot.res = l.ResVer
	return nil
}

// The MD5 is the local game's catalog checksum. The SHA-256 must also
// match the exact inspected input, or the reviewed original for a restore.
func (hot twHotfix) check(path, file, sha string) error {
	row, ok := hot.files[path]
	if !ok {
		return nil
	} // The installation catalog remains pinned separately.
	src, err := readLock(file)
	if err != nil {
		return err
	}
	defer src.Close()
	local, pinned := md5.New(), sha256.New()
	n, err := io.Copy(io.MultiWriter(local, pinned), src)
	if err != nil {
		return err
	}
	if n != row.size || !strings.EqualFold(fmt.Sprintf("%x", local.Sum(nil)), row.hash) || fmt.Sprintf("%x", pinned.Sum(nil)) != sha {
		return fmt.Errorf("旧备份或现有文件不符合台服新资源 %s，已停止操作。请先在游戏内校验 %s", hot.res, path)
	}
	return nil
}
