package jploc

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
)

// Keep the selected pair immutable for the duration of one download or install.
// In particular a concurrent status refresh cannot change the runtime mid-merge.
func (m *Manager) withBase(r packfeed.Release) *Manager {
	copy := *m
	copy.base = &r
	return &copy
}

func (m *Manager) baseRoot() string {
	p := m.effectiveProfile()
	if p.bili {
		p = CNUncensorProfile()
	}
	return filepath.Join(m.DataDir, p.Namespace, "adaptive")
}

func (m *Manager) baseTarget(game, client string) packfeed.Release {
	return packfeed.Release{Region: strings.TrimPrefix(m.effectiveProfile().GameTag, "StellaSora_"), Game: game, Client: client}
}

func (m *Manager) verifyBase(raw []byte) (packfeed.Release, error) {
	key := m.baseKey
	if key == nil {
		key, _ = base64.RawURLEncoding.DecodeString(packfeed.PublicKey)
	}
	r, err := packfeed.Verify(raw, key)
	if err != nil {
		return r, err
	}
	if "StellaSora_"+r.Region != m.effectiveProfile().GameTag {
		return r, errors.New("此基础包不适用于当前区服")
	}
	return r, nil
}

func readBase(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, packfeed.MaxManifest+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > packfeed.MaxManifest {
		return nil, errors.New("基础包清单过大")
	}
	return raw, nil
}

func (m *Manager) basePath(target packfeed.Release) string {
	return filepath.Join(m.baseRoot(), "manifests", target.Game+"-"+target.Client+".json")
}

func (m *Manager) cachedBase(target packfeed.Release) (packfeed.Release, error) {
	var zero packfeed.Release
	f, err := os.Open(m.basePath(target))
	if errors.Is(err, os.ErrNotExist) {
		if old := m.legacyBase(); old.Game == target.Game && old.Client == target.Client {
			return old, nil
		}
		return zero, nil
	}
	if err != nil {
		return zero, err
	}
	defer f.Close()
	raw, err := readBase(f)
	if err != nil {
		return zero, err
	}
	r, err := m.verifyBase(raw)
	if err != nil {
		return zero, err
	}
	if r.Game != target.Game || r.Client != target.Client {
		return zero, errors.New("缓存基础包的版本不匹配")
	}
	return r, nil
}

var baseCacheMu sync.Mutex

// Persist only verified envelopes, keeping the highest accepted revision for
// each game/client pair even when CN and Bilibili refresh at the same time.
func (m *Manager) rememberBase(r packfeed.Release, raw []byte) error {
	baseCacheMu.Lock()
	defer baseCacheMu.Unlock()
	prev, err := m.cachedBase(r)
	if err != nil {
		return err
	}
	if prev.Revision > r.Revision {
		return errors.New("已有更新的基础包，请刷新状态")
	}
	if prev.Revision == r.Revision {
		if !reflect.DeepEqual(prev, r) {
			return errors.New("同一修订号的基础包内容不一致")
		}
		return nil
	}
	dst := m.basePath(r)
	tmp, err := stageFor(dst, bytes.NewReader(raw), "", ".adaptive-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, dst)
}

func (m *Manager) fetchBase(ctx context.Context, target packfeed.Release) ([]byte, error) {
	c := m.RemoteClient
	u, err := c.resolve("/packages/" + target.Filename())
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := evidence.Do(c.client(6*time.Second), req, evidence.Patches)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	evidence.Change(ctx, func(p *evidence.Patch) {
		p.Manifest = evidence.HTTP(status, err)
		if err != nil || status != 200 && status != 404 {
			p.Lookup = "error"
		}
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, evidence.Status(fmt.Errorf("基础包检查失败 HTTP %d", resp.StatusCode), resp.StatusCode)
	}
	return readBase(resp.Body)
}

// SelectAdaptive follows immutable revisions. A missing next revision is
// normal. A present but invalid manifest must never select an older package.
func (m *Manager) SelectAdaptive(ctx context.Context, local LocalInfo, probe ProbeResult) (*Manager, error) {
	if local.Tag != m.effectiveProfile().GameTag || local.GameVersion == "" || local.ClientVersion == "" {
		return nil, nil
	}
	target := m.baseTarget(local.GameVersion, local.ClientVersion)
	if probe.Source == "direct" && (probe.Status == ProbeUpdate || probe.Status == ProbeMaintenance) &&
		probe.Remote.GameVersion != "" && probe.Remote.ClientVersion != "" {
		target = m.baseTarget(probe.Remote.GameVersion, probe.Remote.ClientVersion)
	}
	if !target.ValidTarget() {
		return nil, errors.New("无效的游戏或客户端版本")
	}
	evidence.Mark(ctx, "select", "lookup")
	latest, err := m.cachedBase(target)
	if err != nil {
		return nil, err
	}
	// A signed ZIP can precede the mirror. It must not skip checking the
	// same revision online: its header can be intact while a pack is damaged.
	var adjacent packfeed.Release
	if file := m.besidePath(target.Game); file != "" {
		if r, e := m.besideBase(file); e == nil && r.Game == target.Game && r.Client == target.Client && r.Revision > latest.Revision {
			adjacent = r
		}
	}
	// A view refresh must not spend minutes chasing an unbounded revision chain.
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for target.Revision = latest.Revision + 1; target.Revision <= packfeed.MaxRevision; target.Revision++ {
		raw, e := m.fetchBase(ctx, target)
		if e != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var offline *url.Error
			if (latest.Revision == 0 && adjacent.Revision == 0) || !errors.As(e, &offline) {
				return nil, e
			}
			break
		}
		if raw == nil {
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Lookup = "empty"
				if latest.Revision > 0 || adjacent.Revision > 0 {
					p.Lookup = "next_missing"
				}
			})
			break
		}
		r, e := m.verifyBase(raw)
		if e != nil {
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Lookup = "invalid"
				p.Reason = "invalid_manifest"
				if errors.Is(e, packfeed.ErrSignature) {
					p.Lookup = "signature"
					p.Reason = "signature"
				}
			})
			return nil, e
		}
		if r.Filename() != target.Filename() {
			evidence.Change(ctx, func(p *evidence.Patch) { p.Lookup = "mismatch"; p.Reason = "mismatch" })
			return nil, errors.New("基础包版本或修订号与请求不符")
		}
		if e = m.rememberBase(r, raw); e != nil {
			return nil, e
		}
		latest = r
		evidence.Change(ctx, func(p *evidence.Patch) { p.Lookup = "verified" })
	}
	// Only a successful import can commit a ZIP-only revision to disk.
	if adjacent.Revision > latest.Revision {
		return m.withBase(adjacent), nil
	}
	if latest.Revision > 0 {
		return m.withBase(latest), nil
	}
	return nil, nil
}

// AdaptiveInfo is the portion of the selected package needed by the launcher.
type AdaptiveInfo struct {
	Game, Client, Baseline string
	Revision               int
}

func (m *Manager) AdaptiveInfo() AdaptiveInfo {
	r := m.selectedBase()
	return AdaptiveInfo{r.Game, r.Client, r.Res, r.Revision}
}

func (a AdaptiveInfo) Matches(local LocalInfo) bool {
	return a.Game != "" && a.Game == local.GameVersion && a.Client == local.ClientVersion
}

func (m *Manager) AdaptiveInstalled(s InstallStatus) bool {
	id := m.adaptiveID(s.Local.ResVer)
	n := s.State.HotfixRevision()
	return s.State.ReleaseID == id || m.effectiveProfile().GameTag == "StellaSora_JP" && n > 0 && s.State.ReleaseID == fmt.Sprintf("%s-hotfix%d", id, n)
}

func (m *Manager) checkSelectedBase() error {
	info := m.AdaptiveInfo()
	latest, err := m.cachedBase(m.baseTarget(info.Game, info.Client))
	if err != nil {
		return err
	}
	if reflect.DeepEqual(latest, m.selectedBase()) {
		return nil
	}
	return errors.New("基础包已更新，请刷新状态后重试")
}
