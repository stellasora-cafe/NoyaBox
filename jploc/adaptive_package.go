package jploc

import (
	"archive/zip"
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
)

// Legacy unsigned ZIPs are accepted only for the original pinned pair.
const AdaptiveVersion = "2.3.0"

//go:embed baselines/*.json
var embeddedBases embed.FS

// The embedded signatures are also the pins for the original offline ZIPs.
var legacyBases = sync.OnceValue(func() map[string]packfeed.Release {
	key, _ := base64.RawURLEncoding.DecodeString(packfeed.PublicKey)
	bases := make(map[string]packfeed.Release)
	for _, region := range []string{"CN", "JP"} {
		filename := packfeed.Release{Region: region, Game: AdaptiveVersion, Client: "2.0.0", Revision: 1}.Filename()
		raw, err := embeddedBases.ReadFile("baselines/" + filename)
		if err != nil {
			panic(err)
		}
		r, err := packfeed.Verify(raw, key)
		if err != nil || r.Filename() != filename {
			panic("invalid embedded adaptive baseline: " + filename)
		}
		bases["StellaSora_"+region] = r
	}
	return bases
})

type adaptiveInput struct {
	name, hash string
	size       int64
}

func (m *Manager) legacyBase() packfeed.Release { return legacyBases()[m.effectiveProfile().GameTag] }
func (m *Manager) selectedBase() packfeed.Release {
	if m.base != nil {
		return *m.base
	}
	return m.legacyBase()
}
func (m *Manager) adaptiveInputs() []adaptiveInput {
	r := m.selectedBase()
	return []adaptiveInput{{"resources.pack", r.Resources.SHA256, r.Resources.Size}, {"runtime.pack", r.Runtime.SHA256, r.Runtime.Size}}
}

func (m *Manager) adaptiveDir() string {
	items := m.adaptiveInputs()
	key := items[0].hash[:16]
	if !samePair(m.selectedBase(), m.legacyBase()) {
		key += "-" + items[1].hash[:16] + "-" + m.AdaptiveInfo().Client
	}
	return filepath.Join(m.baseRoot(), m.AdaptiveInfo().Game, key)
}
func (m *Manager) AdaptiveCached() bool {
	for _, item := range m.adaptiveInputs() {
		if !adaptiveSize(filepath.Join(m.adaptiveDir(), item.name), item.size) {
			return false
		}
	}
	// Revisions can reuse both files. A selected sidecar still needs its
	// signature persisted before the UI may report a completed preload.
	return m.checkSelectedBase() == nil
}

func adaptiveSize(file string, size int64) bool {
	f, err := os.Lstat(file)
	return err == nil && f.Mode().IsRegular() && f.Size() == size
}

func stageAdaptive(dst string, source io.Reader, size int64, hash, prefix string) (string, error) {
	tmp, err := stageFor(dst, io.LimitReader(source, size+1), hash, prefix)
	if err == nil && !adaptiveSize(tmp, size) {
		file := evidence.File{Path: filepath.Base(dst), ExpectedBytes: evidence.Size(size)}
		st, readErr := os.Lstat(tmp)
		if readErr == nil {
			file.ActualBytes = evidence.Size(st.Size())
		}
		os.Remove(tmp)
		return "", evidence.WithFile(errors.Join(errors.New("基础包文件大小与清单不符"), readErr), file)
	}
	return tmp, err
}

type adaptiveReader struct {
	ctx                context.Context
	r                  io.Reader
	transferred, total int64
	progress           func(string, int, int)
}

func (a *adaptiveReader) Read(b []byte) (int, error) {
	if err := a.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := a.r.Read(b)
	old := a.transferred >> 20
	a.transferred += int64(n)
	if a.transferred>>20 != old {
		a.progress("正在预载自适应补丁", int(a.transferred>>20), int(a.total>>20)+1)
	}
	return n, err
}

// ImportAdaptive returns false for legacy manifest ZIPs and directories.
func (m *Manager) ImportAdaptive(ctx context.Context, src string, progress func(string, int, int)) (bool, error) {
	_, ok, err := m.ImportAdaptivePackage(ctx, src, progress)
	return ok, err
}

// ImportAdaptivePackage never extracts the installer EXE. A signed archive
// selects its own target for offline preload, subject to the same pinning rules.
func (m *Manager) ImportAdaptivePackage(ctx context.Context, src string, progress func(string, int, int)) (*Manager, bool, error) {
	if progress == nil {
		progress = func(string, int, int) {}
	}
	var selected *Manager
	ok, err := m.openAdaptive(src, func(open func(string) (io.ReadCloser, error), signed bool) error {
		var raw []byte
		var err error
		selected = m
		if signed {
			f, e := open("adaptive.json")
			if e != nil {
				return e
			}
			raw, err = readBase(f)
			f.Close()
			if err != nil {
				return err
			}
			r, e := m.verifyBase(raw)
			if e != nil {
				return e
			}
			if m.base != nil && !reflect.DeepEqual(*m.base, r) {
				return errors.New("同目录离线包与当前基础包不一致")
			}
			selected = m.withBase(r)
			prev, e := m.cachedBase(r)
			if e != nil {
				return e
			}
			if prev.Revision > r.Revision || prev.Revision == r.Revision && !reflect.DeepEqual(prev, r) {
				return errors.New("此离线包已过期或与当前修订不符")
			}
		} else {
			if e := m.checkSelectedBase(); e != nil {
				return e
			}
		}
		if err = selected.cacheAdaptive(ctx, open, progress); err != nil {
			return err
		}
		if signed {
			if selected.effectiveProfile().GameTag == "StellaSora_JP" {
				if err = selected.importInitialUpdate(ctx, open, progress); err != nil {
					return err
				}
			}
			return selected.rememberBase(*selected.base, raw)
		}
		return nil
	})
	return selected, ok, evidence.Capture(err)
}

func samePair(a, b packfeed.Release) bool {
	return a.Game == b.Game && a.Client == b.Client && a.Resources.SHA256 == b.Resources.SHA256 && a.Runtime.SHA256 == b.Runtime.SHA256
}

func (m *Manager) openAdaptive(src string, visit func(func(string) (io.ReadCloser, error), bool) error) (bool, error) {
	st, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	var open func(string) (io.ReadCloser, error)
	var signed bool
	if st.IsDir() {
		root, e := os.OpenRoot(src)
		if e != nil {
			return false, e
		}
		defer root.Close()
		_, e = root.Stat("adaptive.json")
		signed = !os.IsNotExist(e)
		if _, e = root.Stat("resources.pack"); !signed && os.IsNotExist(e) {
			return false, nil
		}
		open = func(name string) (io.ReadCloser, error) { return root.Open(name) }
	} else {
		z, e := zip.OpenReader(src)
		if e != nil {
			return false, evidence.Capture(e)
		}
		defer z.Close()
		files := map[string]*zip.File{}
		for _, f := range z.File {
			n := path.Base(f.Name)
			if n != "runtime.pack" && n != "resources.pack" && n != "adaptive.json" && n != "signed-r1.json" && n != "hotfix.pack" {
				continue
			}
			if files[n] != nil || !f.Mode().IsRegular() {
				return true, errors.New("自适应安装包条目异常")
			}
			files[n] = f
		}
		if len(files) == 0 {
			return false, nil
		}
		signed = files["adaptive.json"] != nil
		open = func(name string) (io.ReadCloser, error) {
			if files[name] == nil {
				if name == "signed-r1.json" || name == "hotfix.pack" {
					return nil, os.ErrNotExist
				}
				return nil, fmt.Errorf("缺少 %s", name)
			}
			return files[name].Open()
		}
	}
	return true, visit(open, signed)
}

const adaptiveChunk = packfeed.ChunkSize

func (x adaptiveInput) part(i int) string { return fmt.Sprintf("/packages/%s.part%d", x.hash, i) }

func (m *Manager) fetchAdaptivePart(ctx context.Context, x adaptiveInput, i int, digest, dst string) error {
	size := min(adaptiveChunk, x.size-int64(i)*adaptiveChunk)
	if adaptiveSize(dst, size) {
		if h, _ := fileHash(dst); h == digest {
			return nil
		}
	}
	c := m.RemoteClient
	address, e := c.resolve(x.part(i))
	if e != nil {
		return e
	}
	client := c.client(30 * time.Minute)
	var attempts []error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if e != nil {
				attempts = append(attempts, evidence.Capture(e))
				evidence.Note(ctx, evidence.Step{Module: "patch", Phase: "download", Result: "retry", Level: "WARN", Detail: e.Error(), Metrics: map[string]int64{"attempt": int64(attempt + 1)}})
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return err
		}
		resp, err := evidence.Do(client, req, evidence.Patches)
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		evidence.Change(ctx, func(p *evidence.Patch) { p.Parts = evidence.HTTP(code, err) })
		if err != nil {
			e = err
			continue
		}
		if resp.StatusCode != 200 || resp.ContentLength != size {
			resp.Body.Close()
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Stage = "download"
				p.Reason = "unavailable"
				if code == 404 {
					p.Reason = "missing_package"
				} else if code == 200 {
					p.Reason = "bad_length"
				}
			})
			e = evidence.WithFile(evidence.Status(fmt.Errorf("分片 %d 不可用（HTTP %d）", i, code), code), evidence.File{ExpectedBytes: evidence.Size(size), ActualBytes: evidence.Size(resp.ContentLength)})
			continue
		}
		tmp, err := stageAdaptive(dst, limitedReader{resp.Body, ctx, c.RateLimit}, size, digest, m.effectiveProfile().StagePrefix)
		resp.Body.Close()
		if err != nil {
			e = err
			continue
		}
		if e = os.Rename(tmp, dst); e != nil {
			os.Remove(tmp)
		}
		return e
	}
	return errors.Join(append(attempts, e)...)
}

// An obsolete or damaged adjacent ZIP must not block a valid mirror. Explicit
// imports still report the original error without ever starting a download.
func (m *Manager) PreloadAdaptive(ctx context.Context, progress func(string, int, int)) error {
	if m.AdaptiveCached() {
		evidence.Change(ctx, func(p *evidence.Patch) { p.Source = "cache" })
	} else {
		if file := m.AdaptiveBesideTool(); file != "" {
			if _, ok, e := m.ImportAdaptivePackage(ctx, file, progress); ok && e == nil {
				evidence.Change(ctx, func(p *evidence.Patch) { p.Source = "adjacent" })
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	return m.DownloadAdaptive(ctx, progress)
}

// DownloadAdaptive retains verified parts on interruption and commits only a verified pack.
func (m *Manager) DownloadAdaptive(ctx context.Context, progress func(string, int, int)) error {
	if err := m.checkSelectedBase(); err != nil {
		return err
	}
	r := m.selectedBase()
	hashes := map[string][]string{r.Resources.SHA256: r.Resources.Parts, r.Runtime.SHA256: r.Runtime.Parts}
	for _, x := range m.adaptiveInputs() {
		if err := m.downloadPackage(ctx, m.adaptiveDir(), x, hashes[x.hash], progress); err != nil {
			return err
		}
	}
	return nil
}

// downloadPackage is shared by the signed adaptive pair and the pinned TW delta.
// Callers supply the trusted size, digest, part list and destination.
func (m *Manager) downloadPackage(ctx context.Context, dir string, x adaptiveInput, parts []string, progress func(string, int, int)) error {
	dest := filepath.Join(dir, x.name)
	if adaptiveSize(dest, x.size) {
		if h, _ := fileHash(dest); h == x.hash {
			return nil
		}
	}
	if int64(len(parts)) != (x.size+adaptiveChunk-1)/adaptiveChunk {
		return errors.New("分片清单缺失")
	}
	paths := make([]string, len(parts))
	var mu sync.Mutex
	var failed error
	completed := 0
	sub, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	slots := make(chan struct{}, 3)
	for i, digest := range parts {
		if sub.Err() != nil {
			break
		}
		paths[i] = filepath.Join(dir, fmt.Sprintf("%s.%d.chunk", x.name, i))
		slots <- struct{}{}
		wg.Go(func() {
			defer evidence.Guard(sub)
			defer func() { <-slots }()
			span := evidence.Span(sub, "patch", "download")
			err := m.fetchAdaptivePart(sub, x, i, digest, paths[i])
			step := evidence.Step{Result: "ok", Detail: fmt.Sprintf("分片 %d", i), File: &evidence.File{Path: filepath.Base(paths[i]), Algorithm: "sha256", Expected: digest}}
			if err != nil {
				step.Result = "failed"
				step.Level = "WARN"
				err = evidence.WithFile(err, *step.File)
			}
			span(step)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if failed == nil {
					failed = err
					cancel()
				} else if !evidence.IsCanceled(err) {
					failed = errors.Join(failed, err)
				}
				return
			}
			completed++
			progress("正在下载并校验 "+x.name, completed, len(parts))
		})
	}
	wg.Wait()
	cancel()
	if failed != nil {
		return failed
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	progress("正在合并并核验 "+x.name, 0, 1)
	temp, err := func() (string, error) {
		readers := make([]io.Reader, 0, len(paths))
		for _, part := range paths {
			f, e := os.Open(part)
			if e != nil {
				return "", e
			}
			defer f.Close()
			readers = append(readers, f)
		}
		return stageAdaptive(dest, io.MultiReader(readers...), x.size, x.hash, m.effectiveProfile().StagePrefix)
	}()
	if err != nil {
		return err
	}
	if err = os.Rename(temp, dest); err != nil {
		os.Remove(temp)
		return err
	}
	for _, part := range paths {
		os.Remove(part)
	}
	return nil
}
func (m *Manager) cacheAdaptive(ctx context.Context, open func(string) (io.ReadCloser, error), progress func(string, int, int)) error {
	p := m.effectiveProfile()
	items := m.adaptiveInputs()
	counter := &adaptiveReader{ctx: ctx, progress: progress, total: items[0].size + items[1].size}
	for _, x := range items {
		dst := filepath.Join(m.adaptiveDir(), x.name)
		// Validate even when a different archive has already been cached.
		f, e := open(x.name)
		if e != nil {
			return e
		}
		counter.r = f
		tmp, e := stageAdaptive(dst, counter, x.size, x.hash, p.StagePrefix)
		f.Close()
		if e != nil {
			return fmt.Errorf("请确认是%s %s 完整自适应包。%w", regionName(p.GameTag), m.AdaptiveInfo().Game, e)
		}
		if e = os.Rename(tmp, dst); e != nil {
			os.Remove(tmp)
			return e
		}
	}
	progress("自适应补丁已缓存", 1, 1)
	return nil
}
func (m *Manager) adaptiveID(res string) string {
	items := m.adaptiveInputs()
	runtimeKey := items[1].hash[:16]
	if samePair(m.selectedBase(), m.legacyBase()) {
		runtimeKey = runtimeKey[:8]
	}
	return "adaptive-" + strings.TrimPrefix(m.effectiveProfile().GameTag, "StellaSora_") + "-" + res + "-" + items[0].hash[:16] + "-" + runtimeKey
}

func (m *Manager) besidePath(game string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	name := "StellaSora_JP_ZH_v" + game + "_Adaptive.zip"
	if m.effectiveProfile().GameTag == "StellaSora_CN" {
		name = "StellaSora_CN_Art_v" + game + "_Adaptive.zip"
	}
	file := filepath.Join(filepath.Dir(exe), name)
	if s, e := os.Lstat(file); e == nil && s.Mode().IsRegular() {
		return file
	}
	return ""
}

// A ZIP can keep the same name across multiple client versions and revisions.
// Only auto-import it when its signed metadata matches the selected pair.
func (m *Manager) besideBase(file string) (packfeed.Release, error) {
	var r packfeed.Release
	ok, err := m.openAdaptive(file, func(open func(string) (io.ReadCloser, error), signed bool) error {
		if !signed {
			r = m.legacyBase()
			return nil
		}
		f, e := open("adaptive.json")
		if e != nil {
			return e
		}
		defer f.Close()
		b, e := readBase(f)
		if e != nil {
			return e
		}
		r, e = m.verifyBase(b)
		return e
	})
	if err == nil && !ok {
		err = errors.New("未识别到自适应包")
	}
	return r, err
}

func (m *Manager) AdaptiveBesideTool() string {
	file := m.besidePath(m.AdaptiveInfo().Game)
	if file != "" && m.matchesBeside(file) {
		return file
	}
	return ""
}

func (m *Manager) matchesBeside(file string) bool {
	r, err := m.besideBase(file)
	return err == nil && reflect.DeepEqual(r, m.selectedBase())
}

// The optional cloud package has its own lane. Never replace legacy latest.json.
func (m *Manager) AdaptiveOnline(ctx context.Context) bool {
	c := m.RemoteClient
	if !m.HasRemoteURL() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, item := range m.adaptiveInputs() {
		u, e := c.resolve(item.part(int((item.size - 1) / adaptiveChunk)))
		if e != nil {
			return false
		}
		req, e := http.NewRequestWithContext(ctx, "HEAD", u, nil)
		if e != nil {
			return false
		}
		r, e := evidence.Do(c.client(4*time.Second), req, evidence.Patches)
		code := 0
		if r != nil {
			code = r.StatusCode
		}
		evidence.Change(ctx, func(p *evidence.Patch) { p.Parts = evidence.HTTP(code, e) })
		if e != nil {
			return false
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK || r.ContentLength != (item.size-1)%adaptiveChunk+1 {
			return false
		}
	}
	return true
}
