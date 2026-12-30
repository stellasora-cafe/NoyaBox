// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"hash"
	"hash/crc64"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/stellasora-cafe/noyabox/jploc"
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
	Tag             string    `json:"tag"`
	Name            string    `json:"name"`
	Params          *[]string `json:"params,omitempty"`
	Version         string    `json:"version"`
	UninstallScript *string   `json:"gameUninstallScript,omitempty"`
	VC              string    `json:"vc,omitempty"`
}

// Launcher 1.8 includes two more fields in the local checksum. These are
// metadata only. Never run a script or accept arguments from a local file.
func (c gameConfig) checksum() string {
	if c.Params != nil && c.UninstallScript != nil {
		return validationCode(c.Tag, c.Name, strings.Join(*c.Params, ","), c.Version, *c.UninstallScript)
	}
	return validationCode(c.Tag, c.Name, c.Version)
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
		validHash := hashErr == nil && len(f.Hash) <= 20
		if profile.id == regionBili {
			_, err := hex.DecodeString(f.Hash)
			validHash = err == nil && len(f.Hash) == md5.Size*2
		}
		if name == "." || pathErr != nil || !validHash || f.Size < 0 || seen[key] ||
			strings.ContainsAny(name, `\:`) || key == configName || key == manifestName ||
			key == pendingName || key == downloadsDir || strings.HasPrefix(key, downloadsDir+"/") {
			return fmt.Errorf("游戏清单包含无效文件 %q", f.Path)
		}
		seen[key] = true
	}
	if profile.id == regionBili && (!seen["xtlr_data/app.info"] || !seen["pc_package_info.txt"] || !validBiliBasis(m.Version, m.Basis)) {
		return errors.New("B服清单缺少渠道或版本信息")
	}
	if !seen[strings.ToLower(profile.executable)] {
		return errors.New("游戏清单缺少 " + profile.executable)
	}
	return nil
}

func (profile regionProfile) localManifest(root *os.Root) (manifest, error) {
	if profile.id == regionBili {
		version, err := jploc.BiliVersion(root)
		if err != nil {
			return manifest{}, err
		}
		if m, e := profile.savedManifest(root); e == nil && m.Version == version {
			return m, nil
		}
		return manifest{Name: profile.tag, Version: version}, nil
	}
	if jploc.IsBiliApp(root) {
		return manifest{}, errors.New("所选目录属于 B服，请切换区服")
	}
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
	if (config.Params == nil) != (config.UninstallScript == nil) || config.VC != config.checksum() {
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

// Each worker owns its buffer and hash for the whole batch. A metadata-only
// scan (including normal launch) allocates neither.
type fileVerifier struct {
	missing bool
	actual  string
	size    int64
	buf     []byte
	hash    hash.Hash64
}

func (v *fileVerifier) buffer() []byte {
	if v.buf == nil {
		v.buf = make([]byte, 256<<10)
	}
	return v.buf
}

// Only validated Bilibili entries have a 32-digit hex digest. Decimal
// CRC64 values on the other channels have at most 20 digits.
func (f gameFile) checksumName() string {
	if len(f.Hash) == 2*md5.Size {
		return "MD5"
	}
	return "CRC64"
}

func (v *fileVerifier) matches(ctx context.Context, file *os.File, f gameFile) (bool, error) {
	if f.checksumName() == "MD5" {
		h := md5.New()
		n, err := io.CopyBuffer(h, cancellableReader{ctx, file}, v.buffer())
		v.actual = hex.EncodeToString(h.Sum(nil))
		v.size = n
		return err == nil && n == f.Size && strings.EqualFold(v.actual, f.Hash), err
	}
	if v.hash == nil {
		v.hash = crc64.New(checksumTable)
	}
	v.hash.Reset()
	n, err := io.CopyBuffer(v.hash, cancellableReader{ctx, file}, v.buffer())
	v.size = n
	v.actual = strconv.FormatUint(v.hash.Sum64(), 10)
	return err == nil && n == f.Size && v.actual == f.Hash, err
}

func (v *fileVerifier) check(ctx context.Context, root *os.Root, f gameFile, verifyHash bool) (bool, error) {
	v.missing = false
	name := filepath.FromSlash(f.name())
	var info fs.FileInfo
	var file *os.File
	var err error
	if verifyHash {
		file, err = root.Open(name)
		if err == nil {
			defer file.Close()
			info, err = file.Stat()
		}
	} else {
		info, err = root.Stat(name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		v.missing = true
		if evidence.From(ctx) != nil {
			evidence.Note(ctx, evidence.Step{Phase: "scan", Result: "observed", Detail: "缺失", File: &evidence.File{Path: f.name(), ExpectedBytes: evidence.Size(f.Size), Algorithm: f.checksumName(), Expected: f.Hash}})
		}
		return false, nil
	}
	if err != nil {
		return false, evidence.WithFile(err, evidence.File{Path: f.name()})
	}
	if !info.Mode().IsRegular() || info.Size() != f.Size {
		if evidence.From(ctx) != nil {
			evidence.Note(ctx, evidence.Step{Phase: "scan", Detail: "大小或类型异常", File: &evidence.File{Path: f.name(), ActualBytes: evidence.Size(info.Size()), ExpectedBytes: evidence.Size(f.Size)}})
		}
		return false, nil
	}
	if !verifyHash {
		return true, nil
	}
	ok, err := v.matches(ctx, file, f)
	if !ok && err == nil && evidence.From(ctx) != nil {
		file := v.comparison(f)
		evidence.Note(ctx, evidence.Step{Phase: "scan", Detail: "哈希不符", File: &file})
	}
	return ok, err
}

func checkFile(ctx context.Context, root *os.Root, f gameFile, verifyHash bool) (bool, error) {
	var v fileVerifier
	return v.check(ctx, root, f, verifyHash)
}

func findDamaged(ctx context.Context, root *os.Root, files []gameFile, hashes bool, progress func(int, int)) ([]gameFile, error) {
	return uncheckedFiles(ctx, files, progress, func(v *fileVerifier, f gameFile) (bool, error) {
		return v.check(ctx, root, f, hashes)
	})
}

// Keep callbacks serialized and return failures in manifest order, even when
// a later file finishes first. Stop claiming work on the first read error.
func uncheckedFiles(ctx context.Context, files []gameFile, progress func(int, int), check func(*fileVerifier, gameFile) (bool, error)) ([]gameFile, error) {
	var workers sync.WaitGroup
	var mu sync.Mutex
	var next, done int
	var firstErr error
	first := len(files)
	missing := 0
	bad := make([]bool, len(files))
	for range min(4, len(files)) {
		workers.Go(func() {
			defer evidence.Guard(ctx)
			var v fileVerifier
			for {
				mu.Lock()
				if next == len(files) || firstErr != nil || ctx.Err() != nil {
					mu.Unlock()
					return
				}
				i := next
				next++
				mu.Unlock()

				ok, err := check(&v, files[i])
				bad[i] = !ok
				mu.Lock()
				if v.missing {
					missing++
				}
				if err != nil && i < first {
					first, firstErr = i, fmt.Errorf("读取 %s：%w", files[i].Path, err)
				}
				done++
				if progress != nil && firstErr == nil && ctx.Err() == nil {
					progress(done, len(files))
				}
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if firstErr != nil {
		return nil, firstErr
	}
	var damaged []gameFile
	for i, missing := range bad {
		if missing {
			damaged = append(damaged, files[i])
		}
	}
	evidence.Note(ctx, evidence.Step{Phase: "scan", Result: "ok", Metrics: map[string]int64{"files": int64(len(files)), "valid": int64(len(files) - len(damaged)), "damaged": int64(len(damaged) - missing), "missing": int64(missing)}})
	return damaged, nil
}

func (v *fileVerifier) comparison(f gameFile) evidence.File {
	return evidence.File{Path: f.name(), Algorithm: strings.ToLower(f.checksumName()), Expected: f.Hash, Actual: v.actual, ExpectedBytes: evidence.Size(f.Size), ActualBytes: evidence.Size(v.size)}
}
