// SPDX-License-Identifier: MIT

package jploc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// TWTextResult describes an offline check against a single reviewed TW client.
type TWTextResult struct {
	Game, Resource, BackupRoot string
	Targets, Patched, Changed  int
	Managed                    bool
	BackupWarning              string `json:",omitempty"`
	transactionID              string
	missingBackups             int
}

func (r TWTextResult) Installed() bool { return r.Managed && r.Targets > 0 && r.Patched == r.Targets }

type twSession struct {
	lock       twLock
	m          *Manager
	dir        string
	restoreFor string
}

func newTWSession(lock twLock, dataDir, dir string) (*twSession, error) {
	if !filepath.IsAbs(dataDir) || !filepath.IsAbs(dir) {
		return nil, errors.New("请选择完整的台服和备份目录")
	}
	p, err := lock.profile()
	if err != nil {
		return nil, err
	}
	dir, err = p.gameRoot(dir)
	if err != nil {
		return nil, err
	}
	// Every installation has independent state. Do not depend on the basename
	// of a shared executable to distinguish clients.
	p.Namespace = filepath.Join(p.Namespace, twDirID(dir))
	if err = checkTWDataRoot(dir, dataDir, p.Namespace); err != nil {
		return nil, err
	}
	return &twSession{lock: lock, m: NewManagerWithProfile(dataDir, p), dir: dir}, nil
}

// Check the nearest existing ancestor before creating a cache. An alias or a
// junction must not redirect the patch state into the game itself.
func checkTWDataRoot(dir, dataDir, namespace string) error {
	for _, root := range []string{dataDir, filepath.Join(dataDir, namespace)} {
		base := filepath.Clean(root)
		var suffix string
		for {
			actual, err := filepath.EvalSymlinks(base)
			if err == nil {
				dst := filepath.Join(actual, suffix)
				if rel, e := filepath.Rel(dir, dst); e == nil && filepath.IsLocal(rel) {
					return errors.New("请在游戏目录外保存简体化工具和备份")
				}
				break
			}
			if !os.IsNotExist(err) || filepath.Dir(base) == base {
				return err
			}
			suffix = filepath.Join(filepath.Base(base), suffix)
			base = filepath.Dir(base)
		}
	}
	return nil
}

func twDirID(dir string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dir)))))[:32]
}

// Hold the original local metadata open without write/delete sharing for the
// whole transaction. No request falls back to a JP probe or a remote catalog.
func (s *twSession) pin(ctx context.Context, action string, hot *twHotfix) (func(), error) {
	var locked []*os.File
	closeAll := func() {
		for _, f := range locked {
			f.Close()
		}
	}
	r := s.lock.Review
	inputs := map[string]string{
		"game-launcher-config.json": "", "prefs.dat": "", "manifest.json": "",
		twCatalogPath: r.Catalog,
		twInstall + "install_resource_manifest.mani": r.InstallCatalog,
	}
	if action != "restore" {
		for path, sum := range s.lock.ReadOnly {
			inputs[path] = sum
		}
	}
	for name, sum := range inputs {
		if err := ctx.Err(); err != nil {
			return closeAll, err
		}
		path, err := unlinkedPath(s.dir, name)
		if err != nil {
			return closeAll, err
		}
		f, err := readLock(path)
		if err != nil {
			return closeAll, err
		}
		locked = append(locked, f)
		if sum != "" {
			h, err := fileSHA(f)
			if err == nil && h != sum && name == twCatalogPath && (action == "restore" || action == "guard") {
				hot.hint = true
				continue
			}
			if err != nil || h != sum {
				return closeAll, fmt.Errorf("台服原件与已审核版本不一致，已停止操作。请核对 %s", name)
			}
		}
	}
	var manifest struct{ Name, Version string }
	b, err := os.ReadFile(filepath.Join(s.dir, "manifest.json"))
	if err != nil || json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &manifest) != nil ||
		manifest.Name != twGameTag || manifest.Version != r.Client {
		return closeAll, errors.New("请使用台服官方安装清单和对应的客户端版本")
	}
	local, err := localInfo(s.dir, false)
	if err != nil || local.Tag != r.Tag || local.LauncherVersion != r.Client || local.ClientVersion != r.Client ||
		local.GameVersion != r.Game || local.PrefsGameVersion != r.Game ||
		(!hot.hint && (local.ResVer != r.Res || local.ServerRevision != r.Revision || local.DiffNo != r.Diff)) {
		return closeAll, fmt.Errorf("此包仅适用于台服 %s（资源 %s）。请完成对应版本的游戏内更新", r.Game, r.Res)
	}
	if _, err := os.Lstat(filepath.Join(s.dir, ".camp-stella-install")); !os.IsNotExist(err) {
		return closeAll, errors.New("请先完成游戏安装或维护")
	}
	if hot.hint {
		if err := hot.validate(s.dir, local, r); err != nil {
			return closeAll, err
		}
	}
	return closeAll, nil
}

func (s *twSession) inspect(ctx context.Context, hot twHotfix, launchOnly bool) (TWTextResult, InstallStatus, error) {
	r := s.lock.Review
	result := TWTextResult{Game: r.Game, Resource: r.Res, Targets: len(r.Files), BackupRoot: s.m.BackupRoot()}
	if hot.res != "" {
		result.Resource = hot.res
	}
	st := InstallStatus{Files: map[string]string{}, BackupComplete: true}
	state, err := s.m.state()
	if err != nil {
		return result, st, err
	}
	st.State = state
	result.transactionID = state.TransactionID
	result.Managed = state.GameDir != ""
	if result.Managed && (!sameDir(s.dir, state.GameDir) || state.ReleaseID != r.ID ||
		state.ResVer != r.Res || state.GameVersion != r.Game || len(state.Files) != len(r.Files)) {
		return result, st, errors.New("台服简体化记录与当前版本不符，请用原工具核对备份")
	}
	for _, f := range r.Files {
		if err = ctx.Err(); err != nil {
			return result, st, err
		}
		if result.Managed {
			saved, ok := state.Files[f.Path]
			if !ok || saved.File != f.File || saved.BackupResVer != r.Res || saved.Module != twModule {
				return result, st, fmt.Errorf("台服备份记录不一致 %s", f.Path)
			}
		}
		path, err := s.m.Profile().target(s.dir, f.Path)
		if err != nil {
			return result, st, err
		}
		h, err := fileHash(path)
		if err != nil {
			return result, st, err
		}
		if _, updated := hot.files[f.Path]; updated && h != f.PatchedSHA256 {
			// Leave already updated files untouched even if they differ from the old stock file.
			if err = hot.check(f.Path, path, h); err != nil {
				return result, st, err
			}
			st.Files[f.Path] = "original"
			continue
		}
		switch h {
		case f.OriginalSHA256:
			st.Files[f.Path] = "original"
		case f.PatchedSHA256:
			if !result.Managed {
				return result, st, errors.New("检测到简体化文件，但未找到对应备份。请使用原安装工具还原")
			}
			result.Patched++
			backup, err := s.m.verifiedBackup(s.dir, state.Files[f.Path])
			if err != nil {
				// Missing recovery material is not a broken game. Only the
				// exact current build can launch with a warning, and we must
				// still verify every other live target before allowing it.
				if launchOnly && !hot.hint {
					result.missingBackups++
					st.BackupComplete = false
					st.Files[f.Path] = "patched"
					result.BackupWarning = "台服简体化文件完整，原版备份缺失或损坏。请在更新前找回备份。"
					continue
				}
				return result, st, err
			}
			if err = hot.check(f.Path, backup, f.OriginalSHA256); err != nil {
				return result, st, err
			}
			st.Files[f.Path] = "patched"
		default:
			return result, st, fmt.Errorf("文件已更新或被其他工具修改，未覆盖 %s", f.Path)
		}
	}
	return result, st, nil
}

// An interrupted transaction can be replayed only for these exact paths and
// hashes, never across an official update or with a hand-edited journal.
func (s *twSession) pending(ctx context.Context, write bool, hot twHotfix) error {
	raw, err := os.ReadFile(s.m.path("pending_tx.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !write {
		return errors.New("上次简体化操作中断，请选择还原以恢复事务")
	}
	var tx pendingTransaction
	if json.Unmarshal(raw, &tx) != nil || !sameDir(s.dir, tx.GameDir) || len(tx.Files) == 0 {
		return errors.New("无法核对中断的台服事务")
	}
	expected := map[string]File{}
	for _, r := range s.lock.Review.Files {
		expected[r.Path] = r.File
	}
	for _, item := range tx.Files {
		orig, ok := expected[item.Path]
		before, after := orig.OriginalSHA256, orig.PatchedSHA256
		if tx.ClearsState {
			before, after = after, before
		}
		if !ok || item.Before != before || item.After != after {
			return errors.New("中断事务包含未经审核的路径或内容")
		}
		delete(expected, item.Path)
	}
	if hot.hint {
		if !tx.ClearsState {
			return errors.New("上次安装中断后台服已更新，不能跨版本回放，请保留备份并核对资源")
		}
		// Resume an interrupted removal by keeping completed official files.
		// First verify all remaining backups against the new catalog. Never
		// write an old patched file back over a newly updated game.
		if _, _, err = s.inspect(ctx, hot, false); err != nil {
			return err
		}
		return s.m.finishPending(s.dir, true)
	}
	return s.m.recoverPending(s.dir)
}

func (s *twSession) run(ctx context.Context, action, packagePath string) (TWTextResult, error) {
	var empty TWTextResult
	write := action == "apply" || action == "restore"
	if !write && action != "check" && action != "verify" && action != "guard" {
		return empty, errors.New("未知台服文本操作")
	}
	name, err := windows.UTF16PtrFromString(`Local\NoyaBox-TWText-` + twDirID(s.dir))
	if err != nil {
		return empty, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if h != 0 {
		defer windows.CloseHandle(h)
	}
	if err != nil {
		return empty, errors.New("另一个台服简体化操作正在进行，请稍后重试")
	}
	engineMu.Lock()
	defer engineMu.Unlock()
	if write {
		if err = checkStoppedFor(s.dir, s.m.Profile().Executable); err != nil {
			return empty, err
		}
	}
	tracked, err := twTracked(s.m.path())
	if err != nil {
		return empty, err
	}
	if tracked {
		empty.Managed = true
		empty.BackupRoot = s.m.BackupRoot()
	}
	var hot twHotfix
	evidence.Phase(ctx, "patch", "hotfix")
	release, err := s.pin(ctx, action, &hot)
	defer release()
	if err != nil {
		return empty, err
	}
	if err = s.pending(ctx, write && s.restoreFor == "", hot); err != nil {
		return empty, err
	}
	current, st, err := s.inspect(ctx, hot, action == "guard")
	if err != nil {
		return current, err
	}
	var changed int
	switch action {
	case "guard":
		if current.Patched == 0 {
			return current, nil
		}
		if hot.hint || !current.Installed() {
			return current, errors.New("检测到台服热更或部分还原。请先在「台服简体化」中还原剩余文件")
		}
		return current, nil
	case "check", "verify":
		if (current.Managed || action == "verify") && !current.Installed() {
			return current, errors.New("未完整安装台服简体化")
		}
		return current, nil
	case "apply":
		if !filepath.IsAbs(packagePath) {
			return current, errors.New("请选择完整的台服 .twp 离线包路径")
		}
		evidence.Phase(ctx, "patch", "import")
		file, err := readLock(packagePath)
		if err != nil {
			return current, err
		}
		defer file.Close()
		src := twSource{lock: s.lock, profile: s.m.Profile(), root: s.dir}
		evidence.Phase(ctx, "patch", "parse")
		if err = src.open(file); err != nil {
			return current, err
		}
		if current.Installed() {
			evidence.Note(ctx, evidence.Step{Phase: "apply", Result: "skipped", Detail: "已经安装"})
			return current, nil
		}
		if current.Managed {
			return current, errors.New("已有部分还原的台服补丁，请先完整还原")
		}
		r, err := s.m.apply(ctx, ApplyRequest{GameDir: s.dir, Source: src, Modules: []string{twModule}}, false)
		if err != nil {
			return current, err
		}
		changed = r.Changed
	case "restore":
		if s.restoreFor != "" && (hot.hint || !current.Installed() || current.transactionID != s.restoreFor) {
			return current, errors.New("台服简体化状态已变化，请重新启动检查")
		}
		if !current.Managed {
			return current, nil
		}
		r, err := s.m.restore(ctx, s.dir, st)
		if err != nil {
			return current, err
		}
		changed = r.Changed
	}
	// Once committed always read back the actual installation, even if a UI
	// caller cancels its context or leaves the page immediately afterward.
	result, _, err := s.inspect(context.WithoutCancel(ctx), hot, false)
	result.Changed = changed
	if err == nil && (result.Installed() != (action == "apply") || result.Managed != (action == "apply")) {
		err = errors.New("台服文本写入后复验未通过，请保留备份")
	}
	return result, err
}

// RunTWText supports check, apply, verify and restore. Only apply needs a pack.
func RunTWText(ctx context.Context, dataDir, dir, action, packagePath string) (TWTextResult, error) {
	if action == "guard" {
		return TWTextResult{}, errors.New("未知台服文本操作")
	}
	return runTWText(ctx, dataDir, dir, action, packagePath)
}

func runTWText(ctx context.Context, dataDir, dir, action, packagePath string) (TWTextResult, error) {
	evidence.Phase(ctx, "patch", "inspect")
	lock, err := reviewedTW()
	if err != nil {
		return TWTextResult{}, err
	}
	session, err := newTWSession(lock, dataDir, dir)
	if err != nil {
		return TWTextResult{}, err
	}
	evidence.Phase(ctx, "patch", action)
	return session.run(ctx, action, packagePath)
}

// TWInstallTextFiles returns only the pinned installation files for an
// active, fully verified transaction. A filename alone never grants an
// exception to the launcher's official file check.
func TWInstallTextFiles(ctx context.Context, dataDir, dir string) (InstallStatus, error) {
	return twCheckedTextFiles(ctx, dataDir, dir, false)
}

// TWLaunchTextFiles is only for the short launch check. GuardTWText verifies
// every live target. Its original warning for missing backups still applies.
func TWLaunchTextFiles(ctx context.Context, dataDir, dir string) (InstallStatus, error) {
	return twCheckedTextFiles(ctx, dataDir, dir, true)
}

func twCheckedTextFiles(ctx context.Context, dataDir, dir string, launch bool) (InstallStatus, error) {
	active, err := GuardTWText(ctx, dataDir, dir, false)
	if err != nil || !active.Installed() {
		return InstallStatus{}, err
	}
	if !launch && active.BackupWarning != "" {
		return InstallStatus{}, errors.New(active.BackupWarning)
	}
	lock, err := reviewedTW()
	if err != nil {
		return InstallStatus{}, err
	}
	s := InstallStatus{Files: make(map[string]string), HasPatchedFiles: true}
	for _, f := range lock.Review.Files {
		if f.installationFile() {
			s.Files[f.Path] = "patched"
		}
	}
	return s, nil
}

// GuardTWText leaves unmanaged installations alone, including clients newer
// than this offline pack. It never downloads, repairs or replaces files.
func GuardTWText(ctx context.Context, dataDir, dir string, maintenance bool) (TWTextResult, error) {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return TWTextResult{}, err
	}
	tracked, err := twTracked(filepath.Join(dataDir, "twtext", twDirID(base)))
	if err != nil || !tracked {
		return TWTextResult{}, err
	}
	if maintenance {
		return TWTextResult{Managed: true}, errors.New("请先在「台服简体化」中还原原版，再更新、修复或卸载游戏")
	}
	return runTWText(ctx, dataDir, dir, "guard", "")
}

func twTracked(root string) (bool, error) {
	for _, name := range []string{"pending_tx.json", "state.json"} {
		_, err := os.Lstat(filepath.Join(root, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}
