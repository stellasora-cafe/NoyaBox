package jploc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (m *Manager) localizationFileError(issues []error, missingExternal int) error {
	sort.SliceStable(issues, func(i, j int) bool { return issues[i].Error() < issues[j].Error() })
	summary := fmt.Sprintf("%d 个文件未通过校验", len(issues))
	if missingExternal == len(issues) {
		summary = fmt.Sprintf("%d 个外部%s文件缺少备份", missingExternal, m.effectiveProfile().patchName())
	}
	page := "国服反和谐"
	if m.effectiveProfile().GameTag == "StellaSora_JP" {
		page = "日服汉化"
	} else if m.effectiveProfile().GameTag == "StellaSora_TW" {
		page = "台服简体化"
	}
	return evidence.Group(fmt.Sprintf("%s。请查看「%s」。", summary, page), issues...)
}

type change struct{ path, source, before, after, undo, stage string }

// replaceResource carries the target's mode and timestamp across a replacement.
// Windows requires clearing a read-only destination before renaming over it.
func replaceResource(source, dest string) error {
	info, err := os.Stat(dest)
	if err != nil {
		return err
	}
	if err = os.Chtimes(source, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	if err = os.Chmod(source, info.Mode().Perm()); err != nil {
		return err
	}
	readOnly := info.Mode().Perm()&0200 == 0
	if readOnly {
		if err = os.Chmod(dest, info.Mode().Perm()|0200); err != nil {
			return err
		}
	}
	err = os.Rename(source, dest)
	if err != nil && readOnly {
		return errors.Join(err, os.Chmod(dest, info.Mode().Perm()))
	}
	return err
}

func removeStage(path string) {
	if os.Remove(path) != nil {
		if os.Chmod(path, 0600) == nil {
			os.Remove(path)
		}
	}
}

func (m *Manager) stageFrom(dest, src, sha string) (string, error) {
	f, e := os.Open(src)
	if e != nil {
		return "", e
	}
	defer f.Close()
	return stageFor(dest, f, sha, m.effectiveProfile().StagePrefix)
}

type pendingFile struct {
	Path   string `json:"path"`
	Undo   string `json:"undo"`
	Stage  string `json:"stage"`
	Before string `json:"before"`
	After  string `json:"after"`
}
type pendingTransaction struct {
	ID          string        `json:"tx_id"`
	GameDir     string        `json:"game_dir"`
	ClearsState bool          `json:"clears_state"`
	Files       []pendingFile `json:"files"`
}

func (m *Manager) recoverPending(dir string) error {
	return m.finishPending(dir, false)
}

// After uninstall, discard the transaction staging files without restoring any resources.
func (m *Manager) finishPending(dir string, uninstalled bool) error {
	data, err := os.ReadFile(m.path("pending_tx.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var tx pendingTransaction
	if err = json.Unmarshal(data, &tx); err != nil {
		return err
	}
	if !sameDir(dir, tx.GameDir) {
		if uninstalled {
			return nil
		}
		return fmt.Errorf("请先恢复未完成的事务 %s", tx.GameDir)
	}
	if err = checkStoppedFor(dir, m.effectiveProfile().Executable); err != nil {
		return err
	}
	state, err := m.state()
	if err != nil {
		return err
	}
	committed := uninstalled || state.TransactionID == tx.ID || tx.ClearsState && state.GameDir == ""
	for _, f := range tx.Files {
		if !validSegment(tx.ID) || m.effectiveProfile().ValidateRelativeTargetPath(f.Path) != nil || !digest.MatchString(f.Before) || !digest.MatchString(f.After) {
			return errors.New("invalid pending transaction")
		}
		for _, name := range []string{f.Undo, f.Stage} {
			if !validSegment(name) || !strings.HasPrefix(name, m.effectiveProfile().StagePrefix) {
				return errors.New("invalid transaction backup")
			}
		}
		dest := filepath.Join(dir, filepath.FromSlash(f.Path))
		parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !sameDir(parent, filepath.Dir(dest)) {
			return fmt.Errorf("事务目标包含链接 %s", f.Path)
		}
		undo := filepath.Join(parent, f.Undo)
		_, stageErr := os.Lstat(filepath.Join(filepath.Dir(dest), f.Stage))
		if stageErr != nil && !os.IsNotExist(stageErr) {
			return stageErr
		}
		if !committed && os.IsNotExist(stageErr) {
			_, err = m.effectiveProfile().target(dir, f.Path)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			h, err := fileHash(dest)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if h == f.After {
				if err = m.rollbackFile(dir, tx.ID, f, undo, dest); err != nil {
					return err
				}
			}
		}
		removeStage(undo)
		removeStage(filepath.Join(filepath.Dir(dest), f.Stage))
	}
	return os.Remove(m.path("pending_tx.json"))
}

func (m *Manager) rollbackFile(dir, txID string, f pendingFile, undo, dest string) error {
	undoErr := verifyHash(undo, f.Before)
	if undoErr == nil {
		return replaceResource(undo, dest)
	}
	// An interrupted Apply can also have an original in its permanent backup.
	// Older journals omit the resource version, so look up the transaction in each root.
	for _, root := range m.backupSearchRoots() {
		versions, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, version := range versions {
			if !version.IsDir() || !digits.MatchString(version.Name()) {
				continue
			}
			backup, err := m.verifiedBackupIn(filepath.Join(root, version.Name(), txID), dir, f.Path, f.Before)
			if err != nil {
				continue
			}
			staged, err := m.stageFrom(dest, backup, f.Before)
			if err != nil {
				return err
			}
			defer removeStage(staged)
			return replaceResource(staged, dest)
		}
	}
	return undoErr
}

func verifyHash(path, expected string) error {
	h, err := fileHash(path)
	if err != nil {
		return err
	}
	if h != expected {
		return evidence.WithFile(errors.New("文件已变更"), evidence.SHA("", expected, h))
	}
	return nil
}
func (m *Manager) transaction(ctx context.Context, dir string, changes []change, next State, clears bool, save func() error) (err error) {
	if len(changes) == 0 {
		return save()
	}
	tx := pendingTransaction{ID: next.TransactionID, GameDir: dir, ClearsState: clears}
	if tx.ID == "" {
		tx.ID = rand.Text()
	}
	persisted := false
	defer func() {
		if persisted {
			if err != nil {
				err = evidence.Capture(err)
				rollback := evidence.Span(ctx, "patch", "rollback")
				if recoverErr := m.recoverPending(dir); recoverErr != nil {
					rollback(evidence.Step{Level: "ERROR", Result: "failed", Detail: recoverErr.Error()})
					err = errors.Join(err, evidence.Capture(recoverErr))
				} else {
					rollback(evidence.Step{Level: "INFO", Result: "ok"})
				}
			}
			return
		}
		for _, c := range changes {
			if c.undo != "" {
				removeStage(c.undo)
			}
			if c.stage != "" {
				removeStage(c.stage)
			}
		}
	}()
	for i := range changes {
		if err = ctx.Err(); err != nil {
			return err
		}
		c := &changes[i]
		c.undo, err = m.stageFrom(c.path, c.path, c.before)
		if err != nil {
			return err
		}
		c.stage, err = m.stageFrom(c.path, c.source, c.after)
		if err != nil {
			return err
		}
		p, err := filepath.Rel(dir, c.path)
		if err != nil {
			return err
		}
		tx.Files = append(tx.Files, pendingFile{filepath.ToSlash(p), filepath.Base(c.undo), filepath.Base(c.stage), c.before, c.after})
	}
	if err = checkStoppedFor(dir, m.effectiveProfile().Executable); err != nil {
		return err
	}
	if err = writeJSONFor(m.path("pending_tx.json"), tx, m.effectiveProfile().StagePrefix); err != nil {
		return err
	}
	persisted = true
	for i, c := range changes {
		if err = ctx.Err(); err != nil {
			return err
		}
		if m.beforeReplace != nil {
			if err = m.beforeReplace(i); err != nil {
				return evidence.WithFile(err, evidence.File{Path: tx.Files[i].Path})
			}
		}
		if err = verifyHash(c.path, c.before); err != nil {
			return evidence.WithFile(err, evidence.File{Path: tx.Files[i].Path})
		}
		if err = replaceResource(c.stage, c.path); err != nil {
			return evidence.WithFile(err, evidence.File{Path: tx.Files[i].Path})
		}
		evidence.Note(ctx, evidence.Step{Phase: "write", Result: "ok", File: &evidence.File{Path: tx.Files[i].Path}, Metrics: map[string]int64{"written": int64(i + 1)}})
	}
	if err = save(); err != nil {
		return err
	}
	if err = os.Remove(m.path("pending_tx.json")); err != nil {
		return err
	}
	persisted = false
	return nil
}
func (m *Manager) Apply(ctx context.Context, req ApplyRequest) (*ApplyResult, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	return m.apply(ctx, req, false)
}
func (m *Manager) Reapply(ctx context.Context, req ApplyRequest) (*ApplyResult, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	return m.apply(ctx, req, true)
}
func (m *Manager) apply(ctx context.Context, req ApplyRequest, fresh bool) (*ApplyResult, error) {
	dir, e := m.effectiveProfile().gameRoot(req.GameDir)
	if e != nil {
		return nil, e
	}
	if e = checkStoppedFor(dir, m.effectiveProfile().Executable); e != nil {
		return nil, e
	}
	if e = m.recoverPending(dir); e != nil {
		return nil, e
	}
	if req.Source == nil {
		return nil, errors.New("请选择补丁来源")
	}
	switch source := req.Source.(type) {
	case LocalSource:
		req.Source = source.withProfile(m.effectiveProfile())
	case *LocalSource:
		if source == nil {
			return nil, errors.New("请选择补丁来源")
		}
		req.Source = source.withProfile(m.effectiveProfile())
	case RemoteClient:
		req.Source = source.withProfile(m.effectiveProfile())
	case *RemoteClient:
		if source == nil {
			return nil, errors.New("请选择补丁来源")
		}
		req.Source = source.withProfile(m.effectiveProfile())
	}
	evidence.Mark(ctx, "manifest", "lookup")
	rel, e := req.Source.Load(ctx)
	if e != nil {
		evidence.Change(ctx, func(p *evidence.Patch) {
			if p.Source == "offline" && p.Revision == 0 {
				p.Stage = "import"
				p.Reason = "bad_import"
			}
		})
		return nil, e
	}
	evidence.Change(ctx, func(p *evidence.Patch) {
		p.Stage = "version"
		p.Reason = "mismatch"
		if p.Package.Game == "unknown" {
			p.Package = evidence.Public(rel.Manifest.GameVersion, "", rel.Manifest.ResVer)
		}
	})
	if e = rel.Manifest.validateFor(m.effectiveProfile()); e != nil {
		return nil, e
	}
	if !validSegment(rel.ID) {
		return nil, errors.New("invalid release ID")
	}
	l, e := localInfo(dir, m.effectiveProfile().bili)
	if e != nil {
		return nil, e
	}
	evidence.Change(ctx, func(p *evidence.Patch) { p.Local = evidence.Public(l.GameVersion, l.ClientVersion, l.ResVer) })
	if l.Tag != m.effectiveProfile().GameTag {
		return nil, fmt.Errorf("请选择%s游戏目录", regionName(m.effectiveProfile().GameTag))
	}
	if m.effectiveProfile().bili && (l.LauncherVersion != l.ClientVersion || l.PrefsGameVersion != l.GameVersion || l.GameVersion != rel.Manifest.GameVersion) {
		return nil, errors.New("B 服客户端、游戏资源与补丁版本不一致，请完成游戏内更新后重试")
	}
	if fresh {
		p := m.ProbeClient.Probe(ctx, dir)
		if p.Status != ProbeMatch {
			return nil, fmt.Errorf("无法重打%s：%s", m.effectiveProfile().patchName(), p.Detail)
		}
	} else if l.ResVer != rel.Manifest.ResVer {
		return nil, errors.New("本地资源版本与补丁不符")
	}
	evidence.Mark(ctx, "residual", "stale_patch")
	old, e := m.state()
	if e != nil {
		return nil, e
	}
	if old.GameDir != "" && !sameDir(dir, old.GameDir) {
		return nil, fmt.Errorf("请先还原已有安装 %s", old.GameDir)
	}
	enabled := map[string]bool{}
	for _, id := range req.Modules {
		enabled[id] = true
	}
	var modules []string
	for _, mod := range m.Modules() {
		if enabled[mod.ID] {
			modules = append(modules, mod.ID)
		}
	}
	if len(modules) != len(enabled) {
		return nil, errors.New("未知模块")
	}
	now := time.Now().UTC()
	tx := rand.Text()
	next := State{TransactionID: tx, GameDir: dir, ReleaseID: rel.ID, GameVersion: l.GameVersion, ResVer: l.ResVer, EnabledModules: modules, Files: map[string]InstalledFile{}, InstalledAt: old.InstalledAt, UpdatedAt: now}
	if next.InstalledAt.IsZero() {
		next.InstalledAt = now
	}
	all := map[string]File{}
	for p, f := range old.Files {
		all[p] = f.File
	}
	wanted := map[string]bool{}
	for _, f := range rel.Manifest.Files {
		if enabled[m.effectiveProfile().ModuleFor(f.Layer)] {
			wanted[f.Path] = true
		}
		all[f.Path] = f
	}
	paths := make([]string, 0, len(all))
	for p := range all {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var changes []change
	var downloads []File
	slot := func(layer string) int {
		name := m.effectiveProfile().ModuleFor(layer)
		for i, v := range m.Modules() {
			if v.ID == name {
				return i
			}
		}
		return -1
	}
	var observed evidence.Patch
	var committed [6][2]int
	evidence.Mark(ctx, "original", "changed_original")
	reason := "changed_original"
	var issues []error
	missingExternal := 0
	backup := backupManifest{GameDir: dir, GameTag: m.effectiveProfile().channelTag(), Files: map[string]string{}}
	for _, p := range paths {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		f := all[p]
		prev, tracked := old.Files[p]
		idx := slot(f.Layer)
		if wanted[p] {
			observed.Count(idx, 0, 1)
		}
		dest, err := m.effectiveProfile().target(dir, p)
		var h string
		if err == nil {
			h, err = fileHash(dest)
		}
		if !wanted[p] && !tracked {
			if h == f.PatchedSHA256 {
				missingExternal++
				reason = "no_backup"
				observed.Count(idx, 1, 1)
				issues = append(issues, evidence.WithFile(errors.New("缺少原文件备份"), evidence.File{Path: p}))
			}
			continue
		}
		if err != nil {
			observed.Count(idx, 1, 1)
			reason = "missing_original"
			issues = append(issues, evidence.WithFile(err, evidence.File{Path: p}))
			continue
		}
		if !wanted[p] {
			if h == prev.OriginalSHA256 {
				continue
			}
			if h != prev.PatchedSHA256 {
				issues = append(issues, evidence.WithFile(errors.New("原件被修改"), evidence.SHA(p, prev.PatchedSHA256, h)))
				continue
			}
			b, err := m.verifiedBackup(dir, prev)
			if err != nil {
				reason = "no_backup"
				observed.Count(idx, 1, 1)
				issues = append(issues, evidence.WithFile(err, evidence.File{Path: p}))
				continue
			}
			if idx >= 0 && idx < 6 {
				committed[idx][1]++
			}
			changes = append(changes, change{path: dest, source: b, before: h, after: prev.OriginalSHA256})
			continue
		}
		row := InstalledFile{File: f, Module: m.effectiveProfile().ModuleFor(f.Layer), BackupTxID: tx, BackupResVer: l.ResVer}
		switch {
		case h == f.OriginalSHA256:
			backup.Files[p] = h
		case !fresh && tracked && prev.OriginalSHA256 == f.OriginalSHA256 && (h == prev.PatchedSHA256 || h == f.PatchedSHA256):
			if _, err = m.verifiedBackup(dir, prev); err != nil {
				reason = "no_backup"
				observed.Count(idx, 1, 1)
				issues = append(issues, evidence.WithFile(err, evidence.File{Path: p}))
				continue
			}
			row.BackupTxID = prev.BackupTxID
			row.BackupResVer = prev.BackupResVer
		default:
			if h == f.PatchedSHA256 && !tracked {
				reason = "no_backup"
				observed.Count(idx, 1, 1)
			}
			issues = append(issues, evidence.WithFile(errors.New("原文件哈希不符或缺少可验证的备份"), evidence.SHA(p, f.OriginalSHA256, h)))
			continue
		}
		next.Files[p] = row
		if h == f.PatchedSHA256 {
			observed.Count(idx, 2, 1)
		}
		if h != f.PatchedSHA256 {
			if idx >= 0 && idx < 6 {
				committed[idx][0]++
			}
			downloads = append(downloads, f)
			changes = append(changes, change{path: dest, source: blobPathFor(m.DataDir, m.effectiveProfile().Namespace, f.PatchedSHA256), before: h, after: f.PatchedSHA256})
		}
	}
	evidence.Change(ctx, func(p *evidence.Patch) {
		p.Counts = observed.Counts
		p.Modules = observed.Modules
		p.Targets = observed.Targets
		p.Before = "pass"
		p.Stage = "original"
		p.Reason = "none"
		if len(issues) > 0 {
			p.Before = "fail"
			p.Reason = reason
		}
	})
	if len(issues) > 0 {
		return nil, m.localizationFileError(issues, missingExternal)
	}
	if !digits.MatchString(l.ResVer) {
		return nil, errors.New("invalid local resource version")
	}
	evidence.Mark(ctx, "download", "unavailable")
	if e = req.Source.Cache(ctx, m.DataDir, rel, downloads); e != nil {
		return nil, e
	}
	evidence.Mark(ctx, "backup", "write_failed")
	backupDir := filepath.Join(m.BackupRoot(), l.ResVer, tx)
	if len(backup.Files) > 0 {
		if e = os.MkdirAll(filepath.Dir(backupDir), 0755); e != nil {
			return nil, e
		}
		if e = os.Mkdir(backupDir, 0700); e != nil {
			return nil, e
		}
		kept := false
		defer func() {
			if !kept {
				os.RemoveAll(backupDir)
			}
		}()
		for p, h := range backup.Files {
			dest := m.backup(next.Files[p])
			tmp, err := m.stageFrom(dest, filepath.Join(dir, p), h)
			if err != nil {
				return nil, err
			}
			if err = os.Rename(tmp, dest); err != nil {
				return nil, err
			}
			actual, err := fileHash(dest)
			if err != nil || actual != h {
				if err == nil {
					err = errors.New("备份校验失败")
				}
				return nil, evidence.WithFile(err, evidence.SHA(p, h, actual))
			}
		}
		if e = writeJSONFor(filepath.Join(backupDir, "backup_manifest.json"), backup, m.effectiveProfile().StagePrefix); e != nil {
			return nil, e
		}
		kept = true
	}
	if e = checkStoppedFor(dir, m.effectiveProfile().Executable); e != nil {
		return nil, e
	}
	if m.effectiveProfile().bili {
		if current, err := localInfo(dir, true); err != nil || current != l {
			return nil, errors.New("安装期间 B 服客户端或资源版本发生变化，请完成游戏更新后重试")
		}
	}
	evidence.Mark(ctx, "write", "write_failed")
	e = m.transaction(ctx, dir, changes, next, len(next.Files) == 0, func() error {
		if len(next.Files) == 0 {
			return m.clear()
		}
		return writeJSONFor(m.path("state.json"), next, m.effectiveProfile().StagePrefix)
	})
	if e != nil {
		return nil, e
	}
	evidence.Change(ctx, func(p *evidence.Patch) {
		for i, pair := range committed {
			if pair[0] > 0 {
				p.Count(i, 3, pair[0])
			}
			if pair[1] > 0 {
				p.Count(i, 4, pair[1])
			}
		}
		p.Reason = "none"
		if p.Counts.Candidates == 0 {
			p.Reason = "no_candidates"
		} else if len(changes) == 0 {
			p.Reason = "unchanged"
		}
	})
	return &ApplyResult{next, len(changes)}, nil
}
func (m *Manager) clear() error {
	e := os.Remove(m.path("state.json"))
	if os.IsNotExist(e) {
		return nil
	}
	return e
}
func (m *Manager) Restore(ctx context.Context, dir string) (*RestoreResult, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	dir, e := m.effectiveProfile().gameRoot(dir)
	if e != nil {
		return nil, e
	}
	if e = m.recoverPending(dir); e != nil {
		return nil, e
	}
	s, e := m.inspect(dir)
	if e != nil {
		return nil, e
	}
	return m.restore(ctx, dir, s)
}
func (m *Manager) restore(ctx context.Context, dir string, s InstallStatus) (*RestoreResult, error) {
	dir, e := m.effectiveProfile().gameRoot(dir)
	if e != nil {
		return nil, e
	}
	if e = checkStoppedFor(dir, m.effectiveProfile().Executable); e != nil {
		return nil, e
	}
	var changes []change
	var issues []error
	var restored [6]int
	slots := m.Modules()
	missingExternal := 0
	for p, status := range s.Files {
		f, tracked := s.State.Files[p]
		if !tracked {
			if status == "patched" {
				missingExternal++
				issues = append(issues, evidence.WithFile(errors.New("缺少备份"), evidence.File{Path: p}))
			}
			continue
		}
		if status == "original" {
			continue
		}
		if status != "patched" {
			issues = append(issues, evidence.WithFile(errors.New(status), evidence.File{Path: p}))
			continue
		}
		b, err := m.verifiedBackup(dir, f)
		if err != nil {
			issues = append(issues, evidence.WithFile(err, evidence.File{Path: p}))
			continue
		}
		changes = append(changes, change{path: filepath.Join(dir, p), source: b, before: f.PatchedSHA256, after: f.OriginalSHA256})
		for i, mod := range slots {
			if i < len(restored) && mod.ID == f.Module {
				restored[i]++
				break
			}
		}
	}
	if len(issues) > 0 {
		return nil, m.localizationFileError(issues, missingExternal)
	}
	if s.State.GameDir == "" {
		return &RestoreResult{}, nil
	}
	evidence.Change(ctx, func(p *evidence.Patch) {
		if p.Stage == "restore" {
			p.Before = "pass"
			p.Stage = "write"
			p.Reason = "write_failed"
		}
	})
	if e = m.transaction(ctx, dir, changes, State{}, true, m.clear); e != nil {
		return nil, e
	}
	evidence.Change(ctx, func(p *evidence.Patch) {
		rest := len(changes)
		for i, n := range restored {
			if n > 0 {
				p.Count(i, 4, n)
				rest -= n
			}
		}
		p.Count(-1, 4, rest)
		if p.Stage == "write" {
			p.Stage = "restore"
			p.Reason = "none"
		}
	})
	return &RestoreResult{len(changes)}, nil
}
