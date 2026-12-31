package jploc

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
)

// Each revision is a cumulative overlay against the original adaptive pack.
// The signed channel contains data only. It cannot replace the runtime.
const jpPublisher = "qlVZpNEdSH4XeJ2IUEuLBzSIcebVJGccSMRRM_gG_nA"

type signedUpdate struct{ Payload, Signature []byte }
type updateFile struct {
	File
	Fonts, Base string
}
type patchUpdate struct {
	Schema, Revision               int
	Region, Game, Baseline, SHA256 string
	Size                           int64
	Parts                          []string
	Common                         map[string]string
	Files                          []updateFile
}

func verifyUpdate(data []byte) (patchUpdate, error) {
	return NewManager("").verifyUpdate(data)
}
func (m *Manager) verifyUpdate(data []byte) (patchUpdate, error) {
	var env signedUpdate
	var u patchUpdate
	k, err := base64.RawURLEncoding.DecodeString(jpPublisher)
	if err != nil || json.Unmarshal(data, &env) != nil || !ed25519.Verify(k, env.Payload, env.Signature) {
		return u, errors.New("日服补丁更新签名无效")
	}
	p := JPProfile()
	if json.Unmarshal(env.Payload, &u) != nil || u.Schema != 1 || u.Revision < 1 || u.Region != "JP" || u.Game != m.AdaptiveInfo().Game || u.Baseline != m.adaptiveInputs()[0].hash || u.Size <= 0 || u.Size > 2<<30 || !digest.MatchString(u.SHA256) || int64(len(u.Parts)) != (u.Size+adaptiveChunk-1)/adaptiveChunk || len(u.Files) == 0 {
		return u, errors.New("不兼容的日服热更清单")
	}
	for _, h := range u.Parts {
		if !digest.MatchString(h) {
			return u, errors.New("无效分片")
		}
	}
	for path, h := range u.Common {
		if p.ValidateRelativeTargetPath(path) != nil || !digest.MatchString(h) {
			return u, errors.New("热更依赖无效")
		}
	}
	for _, fonts := range []string{"on", "off"} {
		files := []File{}
		for _, f := range u.Files {
			if !digest.MatchString(f.Base) || f.PatchedSize <= 0 || f.PatchedSize > 512<<20 || (f.Fonts != "" && f.Fonts != "on" && f.Fonts != "off") {
				return u, errors.New("无效热更文件")
			}
			if f.Fonts == "" || f.Fonts == fonts {
				files = append(files, f.File)
			}
		}
		if err := (Manifest{ManifestVersion: 1, GameVersion: u.Game, ResVer: "1", Files: files}).validateFor(p); err != nil {
			return u, err
		}
	}
	return u, nil
}

func updateNumber(id string) int {
	_, s, _ := strings.Cut(id, "-hotfix")
	n, _ := strconv.Atoi(s)
	return n
}

func (s State) HotfixRevision() int { return updateNumber(s.ReleaseID) }

// An offline base may include the first cumulative UI update before the
// mirror has it. Use the same publisher, base binding and immutable cache
// as latestUpdate. Later revisions still come from the normal feed.
func (m *Manager) importInitialUpdate(ctx context.Context, open func(string) (io.ReadCloser, error), progress func(string, int, int)) error {
	const name = "signed-r1.json"
	f, err := open(name)
	if os.IsNotExist(err) {
		pack, err := open("hotfix.pack")
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		pack.Close()
		return errors.New("日服离线热更缺少签名清单")
	}
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil {
		return err
	}
	if len(raw) > 4<<20 {
		return errors.New("日服热更清单过大")
	}
	u, err := m.verifyUpdate(raw)
	if err != nil {
		return err
	}
	if u.Revision != 1 {
		return errors.New("离线包的首个热更序号不符")
	}
	manifest := filepath.Join(m.adaptiveDir(), name)
	prev, err := os.ReadFile(manifest)
	if err == nil {
		old, e := m.verifyUpdate(prev)
		if e != nil || !reflect.DeepEqual(old, u) {
			return errors.New("离线热更清单与已缓存的修订不符")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	pack, err := open("hotfix.pack")
	if err != nil {
		return err
	}
	defer pack.Close()
	dst := filepath.Join(m.adaptiveDir(), u.SHA256+".pack")
	reader := &adaptiveReader{ctx: ctx, r: pack, progress: progress, total: u.Size}
	tmp, err := stageAdaptive(dst, reader, u.Size, u.SHA256, ".jp-update-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err = os.Rename(tmp, dst); err != nil {
		return err
	}
	if prev != nil {
		return nil
	}
	return writeJSONFor(manifest, json.RawMessage(raw), ".jp-update-")
}
