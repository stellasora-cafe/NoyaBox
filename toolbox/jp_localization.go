// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stellasora-cafe/noyabox/jploc"
)

const (
	locInstall          = "安装 / 更新补丁"
	locAdaptive         = "安装自适应补丁"
	locPreload          = "预载自适应包"
	locImport           = "导入离线包"
	locReapply          = "热更后安全重打"
	locExternal         = "导入外部备份还原"
	locRestore          = "还原官方原版"
	locRestoreForUpdate = "还原原版并准备更新"
	locConfigName       = "stella-jp-localization.json"
	cnLocConfigName     = "stella-cn-uncensor.json"
)

type patchMeta struct {
	region           launcherRegion
	profile          jploc.Profile
	pageTitle        string
	noun             string
	regionName       string
	originalName     string
	restoreVerb      string
	configName       string
	backupFolderName string
	noticeURL        string
	noticeLabel      string
}

func patchMetaFor(region launcherRegion) patchMeta {
	if region == regionTW {
		return patchMeta{region: regionTW, pageTitle: "台服简体化", noun: "简体化", regionName: "台服", originalName: "台服原版"}
	}
	if region.isCN() {
		meta := patchMeta{
			region:           region,
			profile:          jploc.CNUncensorProfile(),
			pageTitle:        "国服反和谐",
			noun:             "反和谐",
			regionName:       "国服",
			originalName:     "国服原版",
			restoreVerb:      "恢复反和谐",
			configName:       cnLocConfigName,
			backupFolderName: "cn-uncensor-backups",
		}
		if region == regionBili {
			meta.profile = jploc.BiliUncensorProfile()
			meta.configName = "stella-bili-uncensor.json"
			meta.backupFolderName = "bili-uncensor-backups"
			meta.regionName = "B服"
			meta.originalName = "B服原版"
		}
		return meta
	}
	if region != regionJP {
		return patchMeta{region: region}
	}
	return patchMeta{
		region:           regionJP,
		profile:          jploc.JPProfile(),
		pageTitle:        "日服汉化",
		noun:             "汉化",
		regionName:       "日服",
		originalName:     "日服原版",
		restoreVerb:      "恢复中文",
		configName:       locConfigName,
		backupFolderName: "jploc-backups",
		noticeURL:        "https://notice-nova-jp.stellasora.cafe",
		noticeLabel:      "中文公告镜像",
	}
}

type locSettings struct {
	JPLocEnabledModules  []string
	JPLocProtectedLaunch bool
	JPLocBaseURL         string
}

func defaultPatchSettings(region launcherRegion) locSettings {
	if !region.supportsPatch() {
		return locSettings{}
	}
	meta := patchMetaFor(region)
	defaults := locSettings{
		JPLocProtectedLaunch: true,
		JPLocBaseURL:         meta.profile.DefaultBaseURL,
	}
	for _, m := range meta.profile.Modules {
		defaults.JPLocEnabledModules = append(defaults.JPLocEnabledModules, m.ID)
	}
	return defaults
}

func loadLocSettings(dir string) locSettings {
	return loadPatchSettings(dir, regionJP)
}

func loadPatchSettings(dir string, region launcherRegion) locSettings {
	meta := patchMetaFor(region)
	defaults := defaultPatchSettings(region)
	if dir == "" || !region.supportsPatch() {
		return defaults
	}
	b, err := os.ReadFile(filepath.Join(dir, meta.configName))
	settings := defaults
	if err != nil || json.Unmarshal(b, &settings) != nil {
		return defaults
	}
	if region == regionJP {
		if settings.JPLocBaseURL == "" || strings.EqualFold(strings.TrimRight(settings.JPLocBaseURL, "/"), "https://loc.stellasora.cafe") {
			settings.JPLocBaseURL = jploc.DefaultBaseURL
		}
	} else if settings.JPLocBaseURL == "" {
		settings.JPLocBaseURL = meta.profile.DefaultBaseURL
	}
	return settings
}

func (s locSettings) save(dir string) error {
	return s.saveForRegion(dir, regionJP)
}

func (s locSettings) saveForRegion(dir string, region launcherRegion) error {
	if !region.supportsPatch() {
		return errors.New("此区服不支持补丁")
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return steamAtomicWrite(filepath.Join(dir, patchMetaFor(region).configName), b)
}

// launcherBackupDir places backups beside the launcher executable so the whole
// folder stays portable, while falling back to dataDir during temporary test runs.
func launcherBackupDir(dataDir string) string {
	return launcherPatchBackupDir(dataDir, regionJP)
}

func launcherPatchBackupDir(dataDir string, region launcherRegion) string {
	meta := patchMetaFor(region)
	exe, err := os.Executable()
	if err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		tempDir := filepath.Clean(os.TempDir())
		if rel, relErr := filepath.Rel(tempDir, exeDir); relErr != nil || (rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !strings.HasPrefix(exeDir, tempDir)) {
			// Guard against `go test` binaries spawned inside the OS temp directory.
			if !strings.HasPrefix(strings.ToLower(filepath.Clean(exeDir)), strings.ToLower(tempDir)) {
				return filepath.Join(exeDir, meta.backupFolderName)
			}
		}
	}
	return filepath.Join(dataDir, meta.profile.Namespace, "backups")
}

func newPatchManager(dir string, region launcherRegion, s locSettings) *jploc.Manager {
	meta := patchMetaFor(region)
	m := jploc.NewManagerWithProfile(dir, meta.profile)
	m.BackupDir = launcherPatchBackupDir(dir, region)
	if s.JPLocBaseURL != "" {
		m.RemoteClient.BaseURL = s.JPLocBaseURL
		m.ProbeClient.CloudURL = s.JPLocBaseURL
	}
	return m
}

func formatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case n >= gib:
		return fmt.Sprintf("%.2f GiB", float64(n)/float64(gib))
	case n >= mib:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(mib))
	case n >= kib:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(kib))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

type locGuard interface {
	PrepareProtectedLaunch(context.Context, jploc.ProtectedLaunchRequest) (*jploc.ProtectedLaunchDecision, error)
	PrepareForRepair(context.Context, string) (*jploc.RepairPrepResult, error)
}

type launchDecisionKind int

const (
	decisionProbeUnknown launchDecisionKind = iota
	decisionHotfixAskRestore
	decisionHotfixMissingBackup
	decisionRestoredReady
	decisionProbeMaintenance
	decisionHotfix
	decisionCheckTW
)

type launchDecision struct {
	cause              error
	kind               launchDecisionKind
	title              string
	detail             string
	diagnostic         string
	restored           bool
	canRestore         bool
	cloudMatchedRemote bool
	remoteResVer       string
	restoreID          string
}

func (d *launchDecision) Unwrap() error { return d.cause }

func (d *launchDecision) Error() string {
	if d.diagnostic != "" {
		return d.detail + "\n\n详情：" + d.diagnostic
	}
	return d.detail
}

func protectLocLaunch(ctx context.Context, m locGuard, region launcherRegion, enabled bool, dir string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !enabled || !region.supportsPatch() {
		return "", nil
	}
	noAutoRestore := false
	d, err := m.PrepareProtectedLaunch(ctx, jploc.ProtectedLaunchRequest{
		GameDir:             dir,
		AutoRestoreOnUpdate: &noAutoRestore,
		CheckCloudLatest:    true,
	})
	return locLaunchDecision(ctx, region, d, err)
}

func locLaunchDecision(ctx context.Context, region launcherRegion, d *jploc.ProtectedLaunchDecision, err error) (string, error) {
	meta := patchMetaFor(region)
	// A cancelled server-list request can arrive as ProbeUnknown with the
	// transport error in Message. It isn't a decision for the player.
	if canceled := ctx.Err(); canceled != nil {
		return "", canceled
	}
	if err != nil {
		if region == regionTW {
			return "", &launchDecision{kind: decisionCheckTW, title: "请检查台服简体化", detail: "本地文件或备份状态已变化。请前往「台服简体化」检查，必要时还原原版。", cause: evidence.Capture(err), diagnostic: evidence.Clean(err.Error())}
		}
		return "", fmt.Errorf("启动保护检测未完成：%w", err)
	}
	if d.AllowLaunch {
		return d.Warning, nil
	}
	if d.Restored {
		return "", &launchDecision{
			kind:     decisionRestoredReady,
			title:    "已还原为" + meta.originalName,
			detail:   fmt.Sprintf("已为您无损还原%s文件。现在可以直接启动游戏完成资源热更；更新完毕退出游戏后，再回到「%s」即可一键%s。", meta.originalName, meta.pageTitle, meta.restoreVerb),
			restored: true,
		}
	}
	if d.Probe.Status == jploc.ProbeUpdate {
		remoteVer := d.Probe.Remote.ResVer
		verNote := ""
		if remoteVer != "" {
			verNote = fmt.Sprintf("（资源版本 %s）", remoteVer)
		}
		if d.PatchedCount == 0 {
			return "", &launchDecision{
				kind:         decisionHotfix,
				title:        "检测到" + meta.regionName + "热更新",
				detail:       fmt.Sprintf("%s已发布新的热更新%s。您可以启动游戏，在游戏内完成资源更新。", meta.regionName, verNote),
				remoteResVer: remoteVer,
			}
		}
		if d.HasCompleteBackup && d.MissingBackupCount == 0 {
			var body strings.Builder
			if region == regionTW {
				fmt.Fprintf(&body, "台服有新的资源更新%s。请先还原台服原版，再启动游戏完成更新。", verNote)
			} else if d.CloudMatchedRemote {
				fmt.Fprintf(&body, "%s已发布新的热更新%s，最新版%s也已同步上线。\n\n", meta.regionName, verNote, meta.noun)
				fmt.Fprintf(&body, "是否先一键还原为%s？还原后请启动游戏完成官方热更，更新完毕退出游戏，再回到工具箱即可一键更新到最新%s版本。", meta.originalName, meta.noun)
			} else {
				fmt.Fprintf(&body, "%s已发布新的热更新%s，新版%s正在适配中。\n\n", meta.regionName, verNote, meta.noun)
				fmt.Fprintf(&body, "是否先一键还原为%s以顺利完成热更新？更新完退出游戏后，您可以先体验原版，待新版同步后再一键%s。", meta.originalName, meta.restoreVerb)
			}
			return "", &launchDecision{
				kind:               decisionHotfixAskRestore,
				title:              "检测到" + meta.regionName + "热更新",
				detail:             body.String(),
				canRestore:         true,
				restoreID:          d.RestoreTransactionID,
				cloudMatchedRemote: d.CloudMatchedRemote,
				remoteResVer:       remoteVer,
			}
		}
		missing := d.MissingBackupCount
		if missing == 0 {
			missing = d.PatchedCount
		}
		if region == regionTW {
			return "", &launchDecision{
				kind: decisionHotfixMissingBackup, title: "检测到台服热更新",
				detail: fmt.Sprintf("有 %d 个原版备份缺失或损坏。请找回备份，在「台服简体化」还原原版后再更新。", missing),
			}
		}
		var body strings.Builder
		fmt.Fprintf(&body, "%s已发布新的热更新%s，但当前目录有 %d 个%s文件缺少本工具箱备份，暂时无法一键自动还原。\n\n", meta.regionName, verNote, missing, meta.noun)
		fmt.Fprintf(&body, "您可以前往「%s」导入旧版备份还原或使用修复功能，也可以直接启动游戏在游戏内完成资源更新。", meta.pageTitle)
		return "", &launchDecision{
			kind:         decisionHotfixMissingBackup,
			title:        "检测到" + meta.regionName + "热更新",
			detail:       body.String(),
			remoteResVer: remoteVer,
		}
	}
	if d.Probe.Status == jploc.ProbeMaintenance {
		detail := fmt.Sprintf("%s官方服务器正在维护，维护期间可能推送热更新。为避免热更新与现有%s文件冲突，本次启动已暂停。", meta.regionName, meta.noun)
		if notice := d.Probe.Remote.ServerMessage; notice != "" {
			detail += "\n\n官方维护公告：" + notice
		} else if cloudDetail := d.Probe.Remote.Detail; cloudDetail != "" {
			detail += "\n\n" + cloudDetail
		}
		return "", &launchDecision{
			kind:   decisionProbeMaintenance,
			title:  meta.regionName + "服务器维护中",
			detail: detail,
		}
	}
	if region == regionTW {
		return "", &launchDecision{
			kind: decisionProbeUnknown, title: "暂无法核对台服版本",
			detail: "请检查网络后重试，或在「台服简体化」还原原版后启动。", cause: d.Probe.Cause, diagnostic: evidence.Clean(d.Message),
		}
	}
	return "", &launchDecision{
		kind:   decisionProbeUnknown,
		title:  "暂无法核对" + meta.regionName + "版本",
		detail: "请检查网络后重试，或确认无需更新后继续启动游戏。",
		cause:  d.Probe.Cause, diagnostic: evidence.Clean(d.Message),
	}
}

func prepareLocRepair(ctx context.Context, m locGuard, dir string, progress func(string, int, int)) (*jploc.RepairPrepResult, error) {
	return preparePatchRepair(ctx, m, regionJP, dir, progress)
}

func preparePatchRepair(ctx context.Context, m locGuard, region launcherRegion, dir string, progress func(string, int, int)) (*jploc.RepairPrepResult, error) {
	meta := patchMetaFor(region)
	r, err := m.PrepareForRepair(ctx, dir)
	if err != nil {
		return nil, fmt.Errorf("准备%s维护失败：%w", meta.regionName, err)
	}
	if r.PendingOfficialRepair > 0 {
		progress(fmt.Sprintf("已准备就绪，另有 %d 个%s文件交由修复流程处理", r.PendingOfficialRepair, meta.noun), 1, 1)
	} else if r.RestoredBeforeRepair {
		progress(fmt.Sprintf("已先还原本地备份的%s文件，正在校验游戏", meta.noun), 1, 1)
	}
	return r, nil
}

func excludeLocalized(files []gameFile, status jploc.InstallStatus) []gameFile {
	patched := map[string]bool{}
	for path, state := range status.Files {
		if state == "patched" {
			patched[strings.ToLower(path)] = true
		}
	}
	return slices.DeleteFunc(files, func(f gameFile) bool { return patched[strings.ToLower(f.name())] })
}

func isLocAction(action string) bool {
	return action == locTWInstall || action == locTWVerify || action == locAdaptive || action == locPreload || action == locInstall || action == locImport || action == locReapply || action == locRestore || action == locRestoreForUpdate || action == locExternal
}

func runLocAction(ctx context.Context, m *jploc.Manager, region launcherRegion, s locSettings, dir, action, path string, rate *downloadRate, progress func(string, int, int)) (message string, resultErr error) {
	defer func() { resultErr = evidence.WrapFailure(ctx, resultErr) }()
	if !region.supportsPatch() || action == locTWVerify || action == locTWInstall {
		return "", errors.New("此区服不支持补丁")
	}
	meta := patchMetaFor(region)
	if action == locExternal {
		progress("正在校验外部备份文件", 0, 1)
		evidence.Mark(ctx, "restore", "no_backup")
		r, e := m.RestoreFromExternalBackup(ctx, dir, path)
		if e != nil {
			return "", e
		}
		evidence.Change(ctx, func(p *evidence.Patch) { p.Count(-1, 4, r.Changed); p.Reason = "none" })
		progress("外部备份还原完成", 1, 1)
		return fmt.Sprintf("已从外部备份无损还原 %d 个%s文件。", r.Changed, meta.originalName), nil
	}
	if action == locRestore || action == locRestoreForUpdate {
		progress("正在校验备份并还原"+meta.originalName, 0, 1)
		evidence.Mark(ctx, "restore", "no_backup")
		r, e := m.Restore(ctx, dir)
		if e != nil {
			return "", e
		}
		evidence.Change(ctx, func(p *evidence.Patch) { p.Reason = "none" })
		progress(meta.originalName+"已还原", 1, 1)
		if action == locRestoreForUpdate {
			return fmt.Sprintf("已无损还原 %d 个%s文件。请直接启动游戏完成最新热更新，更新完毕退出游戏后，再回到「%s」一键%s。", r.Changed, meta.originalName, meta.pageTitle, meta.restoreVerb), nil
		}
		return fmt.Sprintf("已还原 %d 个%s文件。", r.Changed, meta.originalName), nil
	}
	if action != locPreload && len(s.JPLocEnabledModules) == 0 {
		evidence.Mark(ctx, "select", "no_modules")
		return "", fmt.Errorf("请先至少勾选一项%s内容", meta.noun)
	}
	var selected *jploc.Manager
	if action == locImport {
		progress("正在识别离线包", 0, 1)
		var err error
		evidence.Change(ctx, func(p *evidence.Patch) { p.Source = "offline"; p.Stage = "import"; p.Reason = "bad_import" })
		selected, _, err = m.ImportAdaptivePackage(ctx, path, progress)
		if err != nil {
			return "", err
		}
	} else {
		progress("正在核对基础包版本", 0, 1)
		evidence.Mark(ctx, "inspect", "read_failed")
		status, err := m.Inspect(dir)
		if err != nil {
			return "", err
		}
		evidence.Phase(ctx, "patch", "probe")
		probe := m.ProbeClient.ProbePatch(ctx, dir)
		evidence.Change(ctx, func(p *evidence.Patch) {
			observeBuilds(p, status.Local, probe)
			p.Stage = "select"
			p.Reason = "lookup"
		})
		if action != locPreload && probe.Status == jploc.ProbeUpdate {
			evidence.Mark(ctx, "version", "waiting_update")
			return "", errors.New("请先完成游戏内更新并退出，再安装补丁")
		}
		selected, err = m.SelectAdaptive(ctx, status.Local, probe)
		if err != nil {
			return "", err
		}
		if selected == nil {
			if action == locAdaptive || action == locPreload {
				evidence.Mark(ctx, "select", "unpublished")
				return "", errors.New("暂无匹配当前游戏和客户端版本的基础包，请刷新状态")
			}
			latest, err := m.RemoteClient.Latest(ctx)
			if err != nil {
				return "", err
			}
			evidence.Change(ctx, func(p *evidence.Patch) {
				p.Source = "static"
				p.Package = evidence.Public(latest.GameVersion, "", latest.ResVer)
			})
			if !staticPatchMatches(status.Local, latest, probe) {
				evidence.Mark(ctx, "version", "unpublished")
				return "", errors.New("当前游戏版本尚未适配，请稍后刷新状态")
			}
		} else {
			evidence.Change(ctx, func(p *evidence.Patch) { observeBase(p, selected.AdaptiveInfo()); p.Source = "online" })
			selected.RemoteClient.RateLimit = rate.wait
			if action != locPreload && status.HasPatchedFiles && !selected.AdaptiveInstalled(status) {
				evidence.Mark(ctx, "residual", "stale_patch")
				if !status.BackupComplete {
					evidence.Mark(ctx, "residual", "no_backup")
				}
				return "", errors.New("请先还原原版，再安装新补丁")
			}
			evidence.Mark(ctx, "download", "unavailable")
			if err := selected.PreloadAdaptive(ctx, progress); err != nil {
				return "", err
			}
		}
	}
	if selected != nil {
		evidence.Change(ctx, func(p *evidence.Patch) {
			observeBase(p, selected.AdaptiveInfo())
			p.Stage = "select"
			p.Reason = "preload"
		})
		game := selected.AdaptiveInfo().Game
		if action == locPreload {
			return "已预载 " + game + " 自适应包。游戏内更新并校验完成后退出游戏，再点击安装。", nil
		}
		result, err := selected.ApplyAdaptive(ctx, dir, s.JPLocEnabledModules, progress)
		if err != nil {
			return "", err
		}
		if result == nil {
			return "已预载 " + game + " 自适应包，未写入游戏。请还原旧补丁，完成游戏内更新和校验后再安装。", nil
		}
		return fmt.Sprintf("已验证%s自适应补丁，资源 %s，本次写入 %d 个文件。", meta.noun, result.State.ResVer, result.Changed), nil
	}
	profile := meta.profile
	var source jploc.Source = jploc.RemoteClient{
		BaseURL:   s.JPLocBaseURL,
		Profile:   &profile,
		RateLimit: rate.wait,
		Progress:  func(e jploc.ProgressEvent) { progress("正在同步"+meta.noun+"资源", e.Current, e.Total) },
	}
	if action == locImport {
		progress("正在读取离线补丁包", 0, 1)
		source = jploc.LocalSource{Path: path, Profile: &profile}
	}
	req := jploc.ApplyRequest{GameDir: dir, Modules: s.JPLocEnabledModules, Source: source}
	apply := m.Apply
	if action == locReapply {
		apply = m.Reapply
	}
	r, e := apply(ctx, req)
	if e != nil {
		return "", e
	}
	if r.Changed == 0 {
		return fmt.Sprintf("当前所选%s模块均已处于最新状态（%s），无需改动文件。", meta.noun, r.State.ReleaseID), nil
	}
	return fmt.Sprintf("已完成%s（%s），本次同步 %d 个文件。", meta.noun, r.State.ReleaseID, r.Changed), nil
}

func staticPatchMatches(local jploc.LocalInfo, latest jploc.Latest, probe jploc.ProbeResult) bool {
	return latest.ReleaseID != "" && local.GameVersion != "" && latest.GameVersion == local.GameVersion &&
		probe.Status != jploc.ProbeUpdate && (probe.Remote.GameVersion == "" || probe.Remote.GameVersion == local.GameVersion)
}

func reportVerification(region launcherRegion, files, damaged []gameFile, s jploc.InstallStatus) (string, error) {
	if !region.supportsPatch() {
		if len(damaged) != 0 {
			return "", actionHint(fmt.Sprintf("有 %d 个游戏文件与官方清单不符，请修复游戏。", len(damaged)))
		}
		return "所有游戏文件已通过 CRC64 校验。", nil
	}
	meta := patchMetaFor(region)
	status := map[string]string{}
	for _, f := range files {
		status[strings.ToLower(f.name())] = "original"
	}
	for _, f := range damaged {
		status[strings.ToLower(f.name())] = "missing"
	}
	for path, kind := range s.Files {
		key := strings.ToLower(path)
		if kind == "patched" || status[key] == "" {
			status[key] = kind
		}
	}
	count := map[string]int{}
	for _, kind := range status {
		count[kind]++
	}
	bad := count["missing"] + count["modified_unknown"]
	if region.isCN() && !s.HasKnownManifests && count["patched"] == 0 {
		if bad > 0 {
			return "", actionHint(fmt.Sprintf("有 %d 个游戏文件与官方清单不符，请修复游戏。", bad))
		}
		if region == regionBili {
			return "所有游戏文件已通过 MD5 校验。", nil
		}
		return "所有游戏文件已通过 CRC64 校验。", nil
	}
	msg := fmt.Sprintf("官方原件 %d 个，已%s %d 个，缺失或异常 %d 个。", count["original"], meta.noun, count["patched"], bad)
	if !s.HasKnownManifests {
		msg += "外部" + meta.noun + "文件未校验。"
	}
	if bad > 0 {
		return "", actionHint(msg + "请修复游戏。")
	}
	return "校验完成：" + msg, nil
}
