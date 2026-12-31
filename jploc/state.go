package jploc

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
)

type InstalledFile struct {
	File
	Module       string `json:"module"`
	BackupTxID   string `json:"backup_tx_id"`
	BackupResVer string `json:"backup_res_ver"`
}
type State struct {
	TransactionID  string                   `json:"transaction_id,omitempty"`
	GameDir        string                   `json:"game_dir"`
	ReleaseID      string                   `json:"release_id"`
	GameVersion    string                   `json:"game_version"`
	ResVer         string                   `json:"res_ver"`
	EnabledModules []string                 `json:"enabled_modules"`
	Files          map[string]InstalledFile `json:"files"`
	InstalledAt    time.Time                `json:"installed_at"`
	UpdatedAt      time.Time                `json:"updated_at"`
}
type InstallStatus struct {
	HasKnownManifests                bool
	Warnings                         []string
	Local                            LocalInfo
	State                            State
	Files                            map[string]string
	Modules                          map[string]bool
	HasPatchedFiles, BackupComplete  bool
	catalogUnavailable               bool
	verificationErr                  error
	patchedCount, missingBackupCount int
}
type Manager struct {
	profile       *Profile
	base          *packfeed.Release
	baseKey       ed25519.PublicKey
	DataDir       string
	BackupDir     string
	RemoteClient  RemoteClient
	ProbeClient   ProbeClient
	beforeReplace func(int) error
}

var engineMu sync.Mutex

func NewManager(dataDir string) *Manager {
	return NewManagerWithProfile(dataDir, JPProfile())
}
func NewManagerWithProfile(dataDir string, profile Profile) *Manager {
	return &Manager{
		DataDir: dataDir,
		profile: &profile,
		RemoteClient: RemoteClient{
			Profile: &profile,
			BaseURL: profile.DefaultBaseURL,
		},
		ProbeClient: ProbeClient{
			bili:        profile.bili,
			ExpectedTag: profile.GameTag,
			MetaAESKey:  profile.MetaAESKey,
			UpstreamURL: profile.UpstreamURL,
			CloudURL:    profile.DefaultBaseURL,
		},
	}
}

func (m *Manager) path(parts ...string) string {
	return filepath.Join(append([]string{m.DataDir, m.effectiveProfile().Namespace}, parts...)...)
}

// BackupRoot returns the directory where new localization backups are written.
func (m *Manager) BackupRoot() string {
	if m.BackupDir != "" {
		return m.BackupDir
	}
	return m.path("backups")
}

func (m *Manager) backupSearchRoots() []string {
	active, legacy := m.BackupRoot(), m.path("backups")
	if sameDir(active, legacy) {
		return []string{active}
	}
	return []string{active, legacy}
}
func gameRoot(dir string) (string, error) {
	return JPProfile().gameRoot(dir)
}
func (p Profile) gameRoot(dir string) (string, error) {
	abs, e := p.repairRoot(dir)
	if e != nil {
		return "", e
	}
	s, e := os.Stat(filepath.Join(abs, p.Executable))
	if e != nil {
		return "", e
	}
	if !s.Mode().IsRegular() {
		return "", errors.New("无效的游戏程序")
	}
	return abs, nil
}

func (p Profile) repairRoot(dir string) (string, error) {
	abs, e := repairRoot(dir)
	if e != nil {
		return "", e
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if p.bili && !IsBiliApp(root) {
		return "", errors.New("请选择包含 B 服客户端的游戏目录")
	}
	if err := p.checkChannel(root); err != nil {
		return "", err
	}
	return abs, nil
}

// The two CN channels have the same resource tag but separate installations.
func (p Profile) channelTag() string {
	if p.bili {
		return biliChannelTag
	}
	return p.GameTag
}

func (p Profile) otherChannel(tag string) bool {
	switch strings.ToLower(tag) {
	case biliChannelTag, "stellasora game":
		return !p.bili
	case "stellasora_jp", "stellasora_cn", "stellasora_tw", "stellasora_en", "stellasora_kr":
		return !strings.EqualFold(tag, p.channelTag())
	}
	return false
}

// Missing launcher metadata is normal during repairs. Positive evidence of
// another channel must block recovery before any transaction is replayed.
func (p Profile) checkChannel(root *os.Root) error {
	if !p.bili && IsBiliApp(root) {
		return errors.New("检测到 B 服客户端，请切换到 B 服")
	}
	for _, meta := range []struct{ name, field string }{
		{"game-launcher-config.json", "tag"}, {"manifest.json", "name"},
	} {
		tag, err := launcherTag(root, meta.name, meta.field)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if p.otherChannel(tag) {
			return errors.New("游戏目录与当前区服不匹配")
		}
	}
	return nil
}

// The official manifest starts with its name followed by a large file list.
// Stop as soon as the top-level identifier has been read. A damaged JSON
// document without an identifiable channel must still be repairable.
func launcherTag(root *os.Root, name, field string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	r := bufio.NewReader(io.LimitReader(f, 16<<20))
	if prefix, _ := r.Peek(3); string(prefix) == "\ufeff" {
		_, _ = r.Discard(3)
	}
	d := json.NewDecoder(r)
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return "", nil
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			break
		}
		if key, ok := k.(string); ok && strings.EqualFold(key, field) {
			var tag string
			if d.Decode(&tag) == nil {
				return tag, nil
			}
			break
		}
		var skip json.RawMessage
		if err := d.Decode(&skip); err != nil {
			break
		}
	}
	return "", nil
}
func repairRoot(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("请选择游戏目录")
	}
	abs, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	abs, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return "", e
	}
	info, e := os.Stat(abs)
	if e != nil {
		return "", e
	}
	if !info.IsDir() {
		return "", errors.New("无效的游戏目录")
	}
	return abs, nil
}
func (m *Manager) state() (State, error) {
	var s State
	b, e := os.ReadFile(m.path("state.json"))
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return s, e
	}
	if e = json.Unmarshal(b, &s); e != nil {
		return s, e
	}
	if !validSegment(s.ReleaseID) || !digits.MatchString(s.ResVer) || s.GameDir == "" {
		return s, errors.New("invalid installed state")
	}
	for p, f := range s.Files {
		if p != f.Path || m.effectiveProfile().ValidateRelativeTargetPath(p) != nil || !validSegment(f.BackupTxID) || !digits.MatchString(f.BackupResVer) || !digest.MatchString(f.OriginalSHA256) || !digest.MatchString(f.PatchedSHA256) || m.effectiveProfile().ModuleFor(f.Layer) != f.Module {
			return s, fmt.Errorf("invalid state: %s", p)
		}
	}
	return s, nil
}
func (m *Manager) backup(f InstalledFile) string {
	return filepath.Join(m.BackupRoot(), f.BackupResVer, f.BackupTxID, "files", filepath.FromSlash(f.Path))
}

type backupManifest struct {
	GameDir string            `json:"game_dir"`
	GameTag string            `json:"game_tag,omitempty"`
	Files   map[string]string `json:"files"`
}

func (m *Manager) verifiedBackup(dir string, f InstalledFile) (string, error) {
	var failures []error
	for _, root := range m.backupSearchRoots() {
		backup, err := m.verifiedBackupIn(filepath.Join(root, f.BackupResVer, f.BackupTxID), dir, f.Path, f.OriginalSHA256)
		if err == nil {
			return backup, nil
		}
		failures = append(failures, err)
	}
	return "", errors.Join(failures...)
}

func (m *Manager) verifiedBackupIn(backupDir, gameDir, path, sha string) (string, error) {
	var j backupManifest
	b, e := os.ReadFile(filepath.Join(backupDir, "backup_manifest.json"))
	if e == nil {
		e = json.Unmarshal(b, &j)
	}
	if e != nil {
		return "", e
	}
	if !sameDir(gameDir, j.GameDir) || j.Files[path] != sha || j.GameTag != "" && !strings.EqualFold(j.GameTag, m.effectiveProfile().channelTag()) {
		return "", evidence.WithFile(errors.New("备份清单校验失败"), evidence.SHA(path, sha, j.Files[path]))
	}
	p := filepath.Join(backupDir, "files", filepath.FromSlash(path))
	if e = verifyHash(p, sha); e != nil {
		return "", evidence.WithFile(fmt.Errorf("备份校验失败: %w", e), evidence.File{Path: path})
	}
	return p, nil
}
func sameDir(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b) || filepath.Separator == '\\' && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
func target(dir, p string) (string, error) {
	return JPProfile().target(dir, p)
}
func (profile Profile) target(dir, p string) (string, error) {
	if e := profile.ValidateRelativeTargetPath(p); e != nil {
		return "", e
	}
	return unlinkedPath(dir, p)
}
func unlinkedPath(dir, p string) (string, error) {
	dest := dir
	for _, part := range strings.Split(p, "/") {
		dest = filepath.Join(dest, part)
		linked, e := isReparsePoint(dest)
		if e != nil {
			return "", e
		}
		if linked {
			return "", fmt.Errorf("路径包含链接 %s", dest)
		}
	}
	real, e := filepath.EvalSymlinks(dest)
	if e != nil {
		return "", e
	}
	if !sameDir(real, dest) {
		return "", fmt.Errorf("目标包含链接 %s", p)
	}
	return dest, nil
}
func (m *Manager) Inspect(dir string) (InstallStatus, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	dir, e := m.effectiveProfile().gameRoot(dir)
	if e != nil {
		return InstallStatus{}, e
	}
	if e = m.recoverPending(dir); e != nil {
		return InstallStatus{}, e
	}
	return m.inspect(dir)
}
func (m *Manager) inspect(dir string) (s InstallStatus, err error) {

	// A clean installation can start, and verified backups can be restored,
	// even while the official launcher is rebuilding local metadata.
	s.Local, _ = localInfo(dir, m.effectiveProfile().bili)
	state, e := m.state()
	if e != nil {
		return s, e
	}
	s.Files = map[string]string{}
	s.Modules = map[string]bool{}
	s.BackupComplete = true
	known := map[string]File{}
	if state.GameDir != "" && sameDir(dir, state.GameDir) {
		s.State = state
	}
	glob, e := os.ReadDir(m.path("cache", "releases"))
	if e != nil && !os.IsNotExist(e) {
		return s, e
	}
	// Inspect other known releases as well to recognize localizations installed outside this manager.
	alternatives := map[string]map[string]File{}
	for _, d := range glob {
		if !d.IsDir() {
			continue
		}
		b, e := os.Open(m.path("cache", "releases", d.Name(), "manifest.json"))
		var manifest Manifest
		if e == nil {
			manifest, e = decodeManifestFor(b, m.effectiveProfile())
			b.Close()
		}
		if e != nil {
			s.Warnings = append(s.Warnings, fmt.Sprintf("跳过缓存清单 %s：%v", d.Name(), e))
			continue
		}
		if s.Local.ResVer == "" || manifest.ResVer == s.Local.ResVer || d.Name() == s.State.ReleaseID {
			s.HasKnownManifests = true
			for _, f := range manifest.Files {
				known[f.Path] = f
				if alternatives[f.Path] == nil {
					alternatives[f.Path] = map[string]File{}
				}
				alternatives[f.Path][f.PatchedSHA256] = f
			}
		}
	}
	for p, f := range s.State.Files {
		known[p] = f.File
	}
	for p, f := range known {
		dest, e := m.effectiveProfile().target(dir, p)
		var h string
		if e == nil {
			h, e = fileHash(dest)
		}
		if e != nil && !os.IsNotExist(e) {
			return s, evidence.WithFile(e, evidence.File{Path: p})
		}
		st := "modified_unknown"
		record, managed := s.State.Files[p]
		_, patched := alternatives[p][h]
		switch {
		case h == "":
			st = "missing"
		case h == f.PatchedSHA256 || patched:
			st = "patched"
			s.HasPatchedFiles = true
		case h == f.OriginalSHA256:
			st = "original"
		}
		backupVerified := false
		if managed {
			if h != record.PatchedSHA256 && s.verificationErr == nil {
				s.verificationErr = evidence.WithFile(fmt.Errorf("安装后验证失败 %s", st), evidence.SHA(p, record.PatchedSHA256, h))
			}
			if _, e = m.verifiedBackup(dir, record); e != nil {
				if s.verificationErr == nil {
					s.verificationErr = evidence.WithFile(fmt.Errorf("备份检查失败 %w", e), evidence.File{Path: p})
				}
				s.BackupComplete = false
			} else {
				backupVerified = record.PatchedSHA256 == h
			}
		}
		if st == "patched" {
			s.patchedCount++
			if !backupVerified {
				s.missingBackupCount++
				s.BackupComplete = false
			}
		}
		s.Files[p] = st
	}
	for _, mod := range m.Modules() {
		has, complete := false, true
		for p, f := range known {
			if m.effectiveProfile().ModuleFor(f.Layer) == mod.ID {
				has = true
				complete = complete && s.Files[p] == "patched"
			}
		}
		s.Modules[mod.ID] = has && complete
	}
	return s, nil
}

type ApplyRequest struct {
	GameDir string
	Source  Source
	Modules []string
}
type ApplyResult struct {
	State   State
	Changed int
}
type RestoreResult struct{ Changed int }
type ProtectedLaunchRequest struct {
	GameDir             string
	AutoRestoreOnUpdate *bool
	AllowOnUnknown      bool
	CheckCloudLatest    bool
}
type ProtectedLaunchDecision struct {
	AllowLaunch, Restored bool
	ExternalPatch         bool
	RestoreTransactionID  string
	Message, Warning      string
	Probe                 ProbeResult
	HasCompleteBackup     bool
	PatchedCount          int
	MissingBackupCount    int
	CloudLatestResVer     string
	CloudMatchedRemote    bool
}
type RepairPrepResult struct {
	CatalogUnavailable    bool
	PendingOfficialRepair int
	RestoredBeforeRepair  bool
	PreviousModules       []string
}

// InspectCatalog fetches only release metadata when no matching catalog is available.
func (m *Manager) InspectCatalog(ctx context.Context, dir string) (InstallStatus, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	root, e := m.effectiveProfile().repairRoot(dir)
	if e != nil {
		return InstallStatus{}, e
	}
	return m.inspectCatalog(ctx, root)
}
func (m *Manager) inspectCatalog(ctx context.Context, dir string) (InstallStatus, error) {
	s, e := m.inspect(dir)
	if e != nil || s.HasKnownManifests || !m.HasRemoteURL() {
		return s, e
	}
	client := m.RemoteClient.withProfile(m.effectiveProfile())
	r, e := client.Load(ctx)
	if e == nil {
		e = client.Cache(ctx, m.DataDir, r, nil)
	}
	if e != nil {
		s.catalogUnavailable = true
		s.Warnings = append(s.Warnings, "无法获取"+m.effectiveProfile().patchName()+"清单："+e.Error())
		return s, nil
	}
	return m.inspect(dir)
}
func (m *Manager) PrepareProtectedLaunch(ctx context.Context, req ProtectedLaunchRequest) (*ProtectedLaunchDecision, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	profile := m.effectiveProfile()
	dir, e := profile.gameRoot(req.GameDir)
	if e != nil {
		return nil, e
	}
	if e = m.recoverPending(dir); e != nil {
		return nil, e
	}
	s, e := m.inspectCatalog(ctx, dir)
	if e != nil {
		return nil, e
	}
	d := &ProtectedLaunchDecision{
		HasCompleteBackup:  s.HasPatchedFiles && s.missingBackupCount == 0,
		PatchedCount:       s.patchedCount,
		MissingBackupCount: s.missingBackupCount,
	}
	// Cached manifests, previous installs and the availability of a patch
	// service do not establish that any live file is patched. Stock games
	// still go through the launcher's normal installation checks.
	if !s.HasPatchedFiles {
		if profile.ID == "jploc" && !s.HasKnownManifests && s.State.GameDir == "" && s.Local.ResVer != "" {
			checked, mismatch := checkJPCore(dir)
			if mismatch || !checked && s.catalogUnavailable {
				d.ExternalPatch = true
				d.Message = "无法从清单确认日服文本和脚本为原版。请核对资源或选择原版备份还原。"
				return d, ctx.Err()
			}
		}
		d.AllowLaunch = true
		return d, ctx.Err()
	}
	d.Probe = m.ProbeClient.probe(ctx, req.GameDir, req.CheckCloudLatest)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch d.Probe.Status {
	case ProbeMatch:
		d.AllowLaunch = true
		if s.HasPatchedFiles && !s.BackupComplete {
			d.Warning = profile.patchName() + "原文件备份缺失或不完整"
		}
	case ProbeUpdate:
		d.Message = "检测到" + regionName(profile.GameTag) + "热更，请启动游戏更新资源。"
		auto := req.AutoRestoreOnUpdate == nil || *req.AutoRestoreOnUpdate
		if !auto && req.CheckCloudLatest && m.HasRemoteURL() {
			if latest, err := m.RemoteClient.Latest(ctx); err == nil {
				d.CloudLatestResVer = latest.ResVer
				d.CloudMatchedRemote = latest.ResVer != "" && latest.ResVer == d.Probe.Remote.ResVer
			}
		}
		if !d.HasCompleteBackup {
			d.Message = fmt.Sprintf("检测到%s热更，有 %d 个%s文件缺少可用备份。请先导入原版备份。", regionName(profile.GameTag), d.MissingBackupCount, profile.patchName())
			break
		}
		if auto {
			// A launch is all-or-nothing. A repair may leave work to the CDN,
			// but a launch must never leave a partially restored patch.
			current, err := m.inspect(dir)
			if err != nil {
				return nil, err
			}
			if current.Local != s.Local || current.State.TransactionID != s.State.TransactionID ||
				current.State.ReleaseID != s.State.ReleaseID || !maps.Equal(current.State.Files, s.State.Files) ||
				!maps.Equal(current.Files, s.Files) ||
				current.patchedCount != s.patchedCount || current.missingBackupCount != 0 ||
				current.State.ResVer != current.Local.ResVer || current.State.GameVersion != current.Local.GameVersion {
				return nil, errors.New("资源版本或补丁已变化，已停止自动还原。请核对游戏文件和备份")
			}
			if _, err = m.restore(ctx, dir, current); err != nil {
				return nil, err
			}
			for path, file := range current.State.Files {
				dest, err := profile.target(dir, path)
				if err != nil {
					return nil, err
				}
				if err = verifyHash(dest, file.OriginalSHA256); err != nil {
					return nil, evidence.WithFile(fmt.Errorf("还原后原版文件校验失败：%w", err), evidence.File{Path: path})
				}
			}
			d.Restored = true
		}
	case ProbeMaintenance:
		d.AllowLaunch = req.AllowOnUnknown
		d.Message = d.Probe.Detail
	default:
		d.AllowLaunch = req.AllowOnUnknown
		d.Message = d.Probe.Detail
	}
	return d, e
}
func (m *Manager) PrepareForRepair(ctx context.Context, dir string) (*RepairPrepResult, error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	root, e := m.effectiveProfile().repairRoot(dir)
	if e != nil {
		return nil, e
	}
	if e = checkStoppedFor(root, m.effectiveProfile().Executable); e != nil {
		return nil, e
	}
	if e = m.recoverPending(root); e != nil {
		return nil, e
	}
	s, e := m.inspectCatalog(ctx, root)
	if e != nil {
		return nil, e
	}
	return m.prepareKnownBackups(ctx, root, s)
}
func (m *Manager) prepareKnownBackups(ctx context.Context, root string, s InstallStatus) (*RepairPrepResult, error) {
	var e error
	r := &RepairPrepResult{CatalogUnavailable: !s.HasKnownManifests, PreviousModules: s.State.EnabledModules}
	var changes []change
	for p, kind := range s.Files {
		if kind != "patched" {
			continue
		}
		r.PendingOfficialRepair++
		f, tracked := s.State.Files[p]
		if !tracked {
			continue
		}
		backup, err := m.verifiedBackup(root, f)
		if err != nil {
			continue
		}
		dest := filepath.Join(root, p)
		h, err := fileHash(dest)
		if err != nil {
			return nil, err
		}
		if h == f.PatchedSHA256 {
			r.PendingOfficialRepair--
			changes = append(changes, change{path: dest, source: backup, before: h, after: f.OriginalSHA256})
		}
	}
	if len(changes) > 0 {
		e = m.transaction(ctx, root, changes, State{}, false, func() error { return nil })
		r.RestoredBeforeRepair = e == nil
	}
	return r, e
}
func (m *Manager) ClearActiveStateForDir(dir string) error {
	engineMu.Lock()
	defer engineMu.Unlock()
	dir, e := filepath.Abs(dir)
	if e != nil {
		return e
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	s, e := m.state()
	if e != nil {
		return e
	}
	if e = m.finishPending(dir, true); e != nil {
		return e
	}
	if sameDir(dir, s.GameDir) {
		return m.clear()
	}
	return nil
}

// FinishRepair keeps backup associations for any localized hot-update files
// that are outside the official launcher's repair manifest.
func (m *Manager) FinishRepair(dir string) error {
	engineMu.Lock()
	defer engineMu.Unlock()
	return m.finishRepair(dir)
}
func (m *Manager) finishRepair(dir string) error {
	root, err := m.effectiveProfile().repairRoot(dir)
	if err != nil {
		return err
	}
	state, err := m.state()
	if err != nil || !sameDir(root, state.GameDir) {
		return err
	}
	for p, f := range state.Files {
		dest, err := m.effectiveProfile().target(root, p)
		var h string
		if err == nil {
			h, err = fileHash(dest)
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if h != f.PatchedSHA256 {
			delete(state.Files, p)
		}
	}
	if len(state.Files) == 0 {
		return m.clear()
	}
	state.EnabledModules = nil
	for _, mod := range m.Modules() {
		for _, f := range state.Files {
			if f.Module == mod.ID {
				state.EnabledModules = append(state.EnabledModules, mod.ID)
				break
			}
		}
	}
	return writeJSONFor(m.path("state.json"), state, m.effectiveProfile().StagePrefix)
}

func (m *Manager) effectiveProfile() Profile { return profileOrJP(m.profile) }
func (m *Manager) Profile() Profile          { return m.effectiveProfile() }
func (m *Manager) Modules() []Module         { return m.effectiveProfile().Modules }
func (m *Manager) HasRemoteURL() bool        { return m.RemoteClient.releaseBaseURL() != "" }
