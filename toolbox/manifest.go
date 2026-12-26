// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const manifestName = "manifest.json"
const configName = "game-launcher-config.json"

type gameFile struct {
	Path string `json:"path"`
	Hash string `json:"hash"`
	Size int64  `json:"size,string"`
	VC   string `json:"vc,omitempty"`
}

func (f gameFile) name() string { return strings.TrimPrefix(f.Path, "/") }

type manifest struct {
	Name    string     `json:"name"`
	Version string     `json:"version"`
	Basis   string     `json:"basis"`
	VC      string     `json:"vc,omitempty"`
	Files   []gameFile `json:"files"`
}

type gameConfig struct {
	Tag     string `json:"tag"`
	Name    string `json:"name"`
	Version string `json:"version"`
	VC      string `json:"vc,omitempty"`
}

func validationCode(parts ...string) string {
	sum := md5.Sum([]byte(strings.Join(parts, ";")))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func (m manifest) validate(profile regionProfile) error {
	if m.Name != profile.tag || m.Version == "" || m.Basis == "" || len(m.Files) == 0 {
		return errors.New(profile.label + "游戏清单不完整")
	}
	seen := make(map[string]bool, len(m.Files))
	for _, f := range m.Files {
		name := f.name()
		key := strings.ToLower(name)
		_, pathErr := filepath.Localize(name)
		_, hashErr := strconv.ParseUint(f.Hash, 10, 64)
		if name == "." || pathErr != nil || hashErr != nil || f.Size < 0 || seen[key] ||
			strings.ContainsAny(name, `\:`) || key == configName || key == manifestName ||
			key == pendingName || key == downloadsDir || strings.HasPrefix(key, downloadsDir+"/") {
			return fmt.Errorf("游戏清单包含无效文件 %q", f.Path)
		}
		seen[key] = true
	}
	if !seen[strings.ToLower(profile.executable)] {
		return errors.New("游戏清单缺少 " + profile.executable)
	}
	return nil
}

func (profile regionProfile) localManifest(root *os.Root) (manifest, error) {
	m, err := profile.savedManifest(root)
	if err != nil {
		return m, err
	}
	var config gameConfig
	data, err := root.ReadFile(configName)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return m, err
	}
	if config.Tag != profile.tag || config.Name != profile.gameName || config.Version != m.Version {
		return m, errors.New("游戏配置与本地清单不匹配")
	}
	if config.VC != validationCode(config.Tag, config.Name, config.Version) {
		return m, errors.New("游戏配置校验失败")
	}
	return m, nil
}

func (profile regionProfile) savedManifest(root *os.Root) (manifest, error) {
	return profile.readManifest(root, manifestName)
}

func (profile regionProfile) readManifest(root *os.Root, name string) (manifest, error) {
	var m manifest
	data, err := root.ReadFile(name)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, err
	}
	if err := m.validate(profile); err != nil {
		return m, err
	}
	if m.VC != validationCode(m.Name, m.Version, m.Basis) {
		return m, errors.New("游戏清单校验失败")
	}
	for _, f := range m.Files {
		if f.VC != validationCode(f.Path, f.Hash, strconv.FormatInt(f.Size, 10)) {
			return m, fmt.Errorf("文件清单校验失败 %s", f.Path)
		}
	}
	return m, nil
}

var checksumTable = crc64.MakeTable(crc64.ECMA)

type cancellableReader struct {
	context.Context
	io.Reader
}

func (r cancellableReader) Read(p []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func checkFile(ctx context.Context, root *os.Root, f gameFile, verifyHash bool) (bool, error) {
	name := filepath.FromSlash(f.name())
	info, err := root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() != f.Size {
		return false, nil
	}
	if !verifyHash {
		return true, nil
	}
	file, err := root.Open(name)
	if err != nil {
		return false, err
	}
	defer file.Close()
	h := crc64.New(checksumTable)
	n, err := io.Copy(h, cancellableReader{ctx, file})
	return err == nil && n == f.Size && strconv.FormatUint(h.Sum64(), 10) == f.Hash, err
}

func findDamaged(ctx context.Context, root *os.Root, files []gameFile, hashes bool, progress func(int, int)) ([]gameFile, error) {
	var damaged []gameFile
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ok, err := checkFile(ctx, root, f, hashes)
		if err != nil {
			return nil, fmt.Errorf("读取 %s：%w", f.Path, err)
		}
		if !ok {
			damaged = append(damaged, f)
		}
		progress(i+1, len(files))
	}
	return damaged, nil
}
