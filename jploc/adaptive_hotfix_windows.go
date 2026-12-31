package jploc

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

func (m *Manager) nextUpdate(ctx context.Context, n int) ([]byte, error) {
	c := m.RemoteClient
	key := m.AdaptiveInfo().Game
	if h := m.adaptiveInputs()[0].hash; key != AdaptiveVersion || h != m.legacyBase().Resources.SHA256 {
		key += "-" + h
	}
	url, err := c.resolve(fmt.Sprintf("/packages/jp-%s-r%d.json", key, n))
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	r, err := evidence.Do(c.client(6*time.Second), req, evidence.Patches)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode == 404 {
		return nil, nil
	}
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("检查日服汉化热更失败 HTTP %d", r.StatusCode)
	}
	return io.ReadAll(io.LimitReader(r.Body, 4<<20))
}

// Immutable sequential manifests avoid changing or invalidating old download URLs.
func (m *Manager) latestUpdate(ctx context.Context) (patchUpdate, error) {
	var current patchUpdate
	for n := 1; n <= 1024; n++ {
		dst := filepath.Join(m.adaptiveDir(), fmt.Sprintf("signed-r%d.json", n))
		b, err := os.ReadFile(dst)
		fresh := os.IsNotExist(err)
		if fresh {
			b, err = m.nextUpdate(ctx, n)
			if err != nil {
				return current, err
			}
			if b == nil {
				return current, nil
			}
		} else if err != nil {
			return current, err
		}
		next, err := m.verifyUpdate(b)
		if err != nil {
			return current, err
		}
		if next.Revision != n {
			return current, errors.New("热更序号不符")
		}
		if fresh {
			var env signedUpdate
			if err = json.Unmarshal(b, &env); err != nil {
				return current, err
			}
			if err = writeJSONFor(dst, env, ".jp-update-"); err != nil {
				return current, err
			}
		}
		current = next
	}
	return current, errors.New("补丁更新超出当前协议范围")
}

func (m *Manager) HotfixRevision(ctx context.Context) (int, error) {
	if m.effectiveProfile().GameTag != "StellaSora_JP" {
		return 0, nil
	}
	u, err := m.latestUpdate(ctx)
	return u.Revision, err
}
func (m *Manager) updateArchive(ctx context.Context, u patchUpdate, progress func(string, int, int)) (string, error) {
	dst := filepath.Join(m.adaptiveDir(), u.SHA256+".pack")
	if verifyPath(dst, u.SHA256) == nil {
		return dst, nil
	}
	x := adaptiveInput{"hotfix.pack", u.SHA256, u.Size}
	var streams []io.Reader
	for i, h := range u.Parts {
		progress(fmt.Sprintf("正在下载日服汉化 R%d", u.Revision), i, len(u.Parts))
		path := fmt.Sprintf("%s.%d", dst, i)
		if err := m.fetchAdaptivePart(ctx, x, i, h, path); err != nil {
			return "", err
		}
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		streams = append(streams, f)
	}
	tmp, err := stageFor(dst, io.MultiReader(streams...), u.SHA256, ".jp-update-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err = os.Rename(tmp, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func (m *Manager) updatedSource(ctx context.Context, base LocalSource, dir, tmp string, state State, modules []string, u patchUpdate, progress func(string, int, int)) (LocalSource, error) {
	p := m.effectiveProfile()
	for path, hash := range u.Common {
		name, err := p.target(dir, path)
		if err != nil {
			return base, err
		}
		if err = verifyPath(name, hash); err != nil {
			return base, fmt.Errorf("公共资源发生变化：%w", err)
		}
	}
	rel, err := base.Load(ctx)
	if err != nil {
		return base, err
	}
	index := map[string]int{}
	for i, f := range rel.Manifest.Files {
		index[f.Path] = i
	}
	fonts := "off"
	if slices.Contains(modules, "fonts_builtin") {
		fonts = "on"
	}
	needed := map[string]File{}
	for _, rule := range u.Files {
		if rule.Fonts != "" && rule.Fonts != fonts || !slices.Contains(modules, p.ModuleFor(rule.Layer)) {
			continue
		}
		original, err := p.target(dir, rule.Path)
		if err != nil {
			return base, err
		}
		if tracked, ok := state.Files[rule.Path]; ok {
			original, err = m.verifiedBackup(dir, tracked)
			if err != nil {
				return base, err
			}
		}
		if err = verifyPath(original, rule.OriginalSHA256); err != nil {
			return base, fmt.Errorf("官方资源发生变化，请等待适配：%w", err)
		}
		if i, exists := index[rule.Path]; exists {
			f := rel.Manifest.Files[i]
			if f.OriginalSHA256 != rule.OriginalSHA256 || f.PatchedSHA256 != rule.Base {
				return base, fmt.Errorf("热更基线不匹配 %s", rule.Path)
			}
			rel.Manifest.Files[i] = rule.File
		} else {
			if rule.OriginalSHA256 != rule.Base {
				return base, fmt.Errorf("热更缺少基线 %s", rule.Path)
			}
			rel.Manifest.Files = append(rel.Manifest.Files, rule.File)
		}
		if verifyPath(blobPathFor(m.DataDir, p.Namespace, rule.PatchedSHA256), rule.PatchedSHA256) != nil {
			needed[rule.Path] = rule.File
		}
	}
	if len(needed) > 0 {
		path, e := m.updateArchive(ctx, u, progress)
		if e != nil {
			return base, e
		}
		pack, e := readLock(path)
		if e != nil {
			return base, e
		}
		defer pack.Close()
		z, e := checkedZip(pack, u.SHA256)
		if e != nil {
			return base, e
		}
		for name, file := range needed {
			if e = stageUpdateFile(z, tmp, name, file); e != nil {
				return base, e
			}
		}
	}
	if err = writeJSONFor(filepath.Join(tmp, "manifest.json"), rel.Manifest, p.StagePrefix); err != nil {
		return base, err
	}
	return LocalSource{Path: tmp, ReleaseID: fmt.Sprintf("%s-hotfix%d", base.ReleaseID, u.Revision), Profile: &p}, nil
}

func stageUpdateFile(z *zip.Reader, tmp, name string, file File) error {
	f, err := z.Open("blobs/" + file.PatchedSHA256)
	if err != nil {
		return err
	}
	defer f.Close()
	dst := filepath.Join(tmp, "payload", name)
	t, err := stageFor(dst, io.LimitReader(f, file.PatchedSize+1), file.PatchedSHA256, ".jp-update-")
	if err != nil {
		return err
	}
	return os.Rename(t, dst)
}
