package jploc

import (
	"context"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"time"
)

func (m *Manager) adaptiveProbe(ctx context.Context, dir string) (AdaptiveSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return m.effectiveProfile().CheckAdaptiveCatalog(ctx, dir)
}

// ApplyAdaptive uses the toolbox's existing backup root, state, cache and
// transaction engine. A nil result with no error means preload only.
func (m *Manager) ApplyAdaptive(ctx context.Context, dir string, modules []string, progress func(string, int, int)) (*ApplyResult, error) {
	return m.applyAdaptive(ctx, dir, modules, progress, m.adaptiveProbe)
}
func (m *Manager) applyAdaptive(ctx context.Context, dir string, modules []string, progress func(string, int, int), probe func(context.Context, string) (AdaptiveSnapshot, error)) (*ApplyResult, error) {
	evidence.Mark(ctx, "inspect", "read_failed")
	p := m.effectiveProfile()
	evidence.Phase(ctx, "patch", "running")
	dir, err := p.StoppedGame(dir)
	if err != nil {
		return nil, err
	}
	evidence.Phase(ctx, "patch", "local_version")
	state, err := m.Inspect(dir)
	if err != nil {
		return nil, err
	}
	info := m.AdaptiveInfo()
	evidence.Change(ctx, func(p *evidence.Patch) {
		p.Local = evidence.Public(state.Local.GameVersion, state.Local.ClientVersion, state.Local.ResVer)
		p.Stage = "version"
		p.Reason = "mismatch"
	})
	if !info.Matches(state.Local) {
		return nil, nil
	}
	if err = m.checkSelectedBase(); err != nil {
		return nil, err
	}
	if len(modules) == 0 {
		return nil, errors.New("请先选择需要安装的模块")
	}
	for _, s := range p.metadataFiles(dir) {
		lock, e := readLock(filepath.Join(dir, s))
		if e != nil {
			return nil, e
		}
		defer lock.Close()
	}
	progress("正在核对官方更新", 0, 5)
	evidence.Mark(ctx, "hotfix", "hotfix_failed")
	snap, err := probe(ctx, dir)
	if err != nil {
		return nil, err
	}
	progress("正在校验自适应补丁", 1, 5)
	evidence.Mark(ctx, "cache", "cache_error")
	items := m.adaptiveInputs()
	data, err := readLock(filepath.Join(m.adaptiveDir(), items[0].name))
	if err != nil {
		return nil, err
	}
	defer data.Close()
	z, err := checkedZip(data, items[0].hash)
	if err != nil {
		return nil, err
	}
	evidence.Phase(ctx, "patch", "parse")
	a, err := ReadAdaptivePlan(z, p)
	if err != nil {
		return nil, err
	}
	if r := m.selectedBase(); a.Game != r.Game || a.Client != r.Client || a.Res != r.Res || a.Catalog != r.Catalog || a.Revision != r.ServerRevision || a.Diff != r.Diff {
		return nil, errors.New("基础包计划与签名清单不一致，请重新获取基础包")
	}
	evidence.Mark(ctx, "version", "mismatch")
	if snap.Maintenance {
		evidence.Change(ctx, func(p *evidence.Patch) { p.Probe = "maintenance"; p.Reason = "maintenance" })
	}
	if err = a.gate(snap, false); err != nil {
		return nil, err
	}
	if snap.Maintenance && snap.Local.DiffNo == fmt.Sprint(a.Diff) {
		return nil, nil
	}
	if err = a.gate(snap, true); err != nil {
		return nil, err
	}
	id := m.adaptiveID(snap.Local.ResVer)
	jp := p.GameTag == "StellaSora_JP"
	installed := state.State.HotfixRevision()
	evidence.Note(ctx, evidence.Step{Detail: "已安装热更", Metrics: map[string]int64{"revision": int64(installed), "modules": int64(len(modules))}})
	if state.HasPatchedFiles && (!m.AdaptiveInstalled(state) || !state.BackupComplete) {
		evidence.Mark(ctx, "residual", "stale_patch")
		if !state.BackupComplete {
			evidence.Mark(ctx, "residual", "no_backup")
		}
		return nil, errors.New("请先用原安装工具还原上次补丁，再安装自适应包")
	}
	evidence.Mark(ctx, "cache", "cache_error")
	src := LocalSource{Profile: &p, Path: m.path("cache", "releases", id), ReleaseID: id}
	report := filepath.Join(src.Path, "merge.json")
	if state.HasPatchedFiles {
		rel, e := src.Load(ctx)
		if e != nil {
			return nil, fmt.Errorf("模块缓存不完整，请先还原后再安装。%w", e)
		}
		rows, e := validateReport(p, dir, report, rel.Manifest.Files)
		if e != nil {
			return nil, e
		}
		if e = a.checkFiles(p, rows); e != nil {
			return nil, e
		}
	} else {
		engine, e := readLock(filepath.Join(m.adaptiveDir(), items[1].name))
		if e != nil {
			return nil, e
		}
		defer engine.Close()
		runtime, e := checkedZip(engine, items[1].hash)
		if e != nil {
			return nil, e
		}
		tmp, e := os.MkdirTemp(m.adaptiveDir(), "prepare-")
		if e != nil {
			return nil, e
		}
		defer os.RemoveAll(tmp)
		progress("正在合并本机最新资源", 2, 5)
		evidence.Mark(ctx, "merge", "merge_failed")
		prepared, rel, e := m.prepareAdaptive(ctx, p, runtime, data.Name(), dir, tmp, snap, a)
		if e != nil {
			return nil, e
		}
		progress("正在缓存可选模块", 3, 5)
		evidence.Mark(ctx, "cache", "cache_error")
		if e = prepared.Cache(ctx, m.DataDir, rel, rel.Manifest.Files); e != nil {
			return nil, e
		}
		if e = os.Rename(filepath.Join(prepared.Path, "merge.json"), report); e != nil {
			return nil, e
		}
	}
	if jp {
		progress("正在核对日服汉化热更", 3, 5)
		evidence.Mark(ctx, "hotfix", "hotfix_failed")
		update, e := m.latestUpdate(ctx)
		if e != nil {
			return nil, e
		}
		if state.HasPatchedFiles && update.Revision < installed {
			return nil, errors.New("热更清单版本低于已安装版本，已保留原文件")
		}
		if update.Revision > 0 {
			evidence.Change(ctx, func(p *evidence.Patch) { p.Hotfix = min(65535, update.Revision) })
			tmp, e := os.MkdirTemp(m.adaptiveDir(), "hotfix-")
			if e != nil {
				return nil, e
			}
			defer os.RemoveAll(tmp)
			src, e = m.updatedSource(ctx, src, dir, tmp, state.State, modules, update, progress)
			if e != nil {
				return nil, e
			}
			id = src.ReleaseID
		}
	}
	progress("正在复核版本并备份原件", 4, 5)
	evidence.Mark(ctx, "version", "mismatch")
	end, err := probe(ctx, dir)
	if err != nil {
		return nil, err
	}
	if end.Local != snap.Local || end.LocalSHA256 != snap.LocalSHA256 {
		return nil, errors.New("合并期间资源版本发生变化，请重新更新并退出游戏")
	}
	if err = a.gate(end, true); err != nil {
		return nil, err
	}
	if err = m.checkSelectedBase(); err != nil {
		return nil, err
	}
	result, err := m.Apply(ctx, ApplyRequest{GameDir: dir, Source: src, Modules: modules})
	if err != nil {
		return nil, err
	}
	previous := "none"
	evidence.Change(ctx, func(p *evidence.Patch) {
		previous = p.Reason
		p.Stage = "verify"
		p.After = "fail"
		p.Reason = "verify_failed"
	})
	status, err := m.Inspect(dir)
	if err != nil {
		return nil, err
	}
	if status.verificationErr != nil {
		return nil, status.verificationErr
	}
	if !status.BackupComplete || status.State.ReleaseID != id || len(status.State.Files) == 0 {
		return nil, errors.New("补丁或备份未通过安装后验证")
	}
	for name := range status.State.Files {
		if status.Files[name] != "patched" {
			return nil, evidence.WithFile(fmt.Errorf("安装后验证失败 %s", status.Files[name]), evidence.SHA(name, status.State.Files[name].PatchedSHA256, ""))
		}
	}
	progress("已完成自适应安装与验证", 5, 5)
	evidence.Change(ctx, func(p *evidence.Patch) { p.After = "pass"; p.Reason = previous })
	return result, nil
}
