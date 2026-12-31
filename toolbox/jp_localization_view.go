// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/jploc"
)

type locModuleSize struct {
	Count int   `json:"file_count"`
	Bytes int64 `json:"total_bytes"`
}

type locSnapshot struct {
	adaptive, adaptiveBeside, adaptiveOnline bool
	base                                     jploc.AdaptiveInfo
	baseChanged                              bool
	baseErr                                  error
	hotfix                                   int
	hotfixErr                                error
	region                                   launcherRegion
	dir                                      string
	local                                    jploc.InstallStatus
	tw                                       jploc.TWTextResult
	latest                                   jploc.Latest
	cached                                   jploc.CachedReleaseSummary
	hasCached                                bool
	probe                                    jploc.ProbeResult
	sizes                                    map[string]locModuleSize
	localErr, remoteErr                      error
}

func (p *panel) patchSettingsSlot(region launcherRegion) *locSettings {
	switch region {
	case regionCN:
		return &p.cnLocSettings
	case regionBili:
		return &p.biliLocSettings
	case regionJP:
		return &p.locSettings
	}
	return nil
}

func (p *panel) patchSettingsFor(region launcherRegion) locSettings {
	s := p.patchSettingsSlot(region)
	if s == nil {
		return locSettings{}
	}
	if s.JPLocBaseURL == "" && s.JPLocEnabledModules == nil {
		*s = loadPatchSettings(p.dataDirectory, region)
	}
	return *s
}

func (p *panel) openLoc() {
	if !p.region.hasPatchPage() {
		return
	}
	p.locPage, p.tools = true, true
	if p.tracker != nil && p.tracker.session == nil {
		p.tracker.start()
	}
	p.refreshLoc()

	p.publish()
}

func (p *panel) stopLocRefresh() {
	if p.cancelLocRefresh != nil {
		p.cancelLocRefresh()
		p.cancelLocRefresh = nil
	}
	p.locLoading = false
}

func (p *panel) refreshLoc() {
	if p.region == regionTW {
		p.refreshTWText()
		return
	}
	if !p.region.supportsPatch() {
		return
	}
	p.locEpoch++
	p.stopLocRefresh()
	epoch, region, regionCtx, dir := p.locEpoch, p.region, p.regionCtx, p.directory
	if regionCtx == nil {
		regionCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(regionCtx)
	p.cancelLocRefresh = cancel
	settings := p.patchSettingsFor(region)
	m := newPatchManager(p.dataDirectory, region, settings)
	client := m.RemoteClient
	_, _, grant, _ := p.reports.Status()
	started := time.Now()
	ctx, trace := evidence.Track(ctx, evidence.NewPatch(string(region), settings.JPLocEnabledModules))
	p.locLoading = true
	go func() {
		snapshot := locSnapshot{region: region, dir: dir}
		snapshot.cached, snapshot.hasCached = m.CachedCatalog()
		var tasks sync.WaitGroup
		if m.HasRemoteURL() {
			tasks.Go(func() {
				snapshot.latest, snapshot.remoteErr = client.Latest(ctx)
				if snapshot.remoteErr == nil && len(snapshot.latest.Modules) > 0 {
					snapshot.remoteErr = json.Unmarshal(snapshot.latest.Modules, &snapshot.sizes)
				}
			})
		}
		if dir != "" {
			tasks.Go(func() { snapshot.local, snapshot.localErr = m.InspectCatalog(ctx, dir) })
			tasks.Go(func() { snapshot.probe = m.ProbeClient.ProbePatch(ctx, dir) })
		}
		tasks.Wait()
		if dir != "" && snapshot.localErr == nil && ctx.Err() == nil {
			snapshot.resolveAdaptive(ctx, m)
		}
		targetGame := snapshot.base.Game
		if targetGame == "" {
			targetGame = snapshot.local.Local.GameVersion
		}
		// Legacy latest.json does not describe the signed pair. Only show
		// per-module totals for the selected build and matching resource set.
		signed := snapshot.base.Game != ""
		if signed || targetGame != "" && snapshot.latest.GameVersion != targetGame {
			snapshot.sizes = nil
		}
		matchingCache := targetGame == "" || snapshot.cached.GameVersion == targetGame
		if signed {
			matchingCache = matchingCache && !snapshot.baseChanged && snapshot.cached.ReleaseID == snapshot.local.State.ReleaseID && snapshot.cached.ResVer == snapshot.local.Local.ResVer
		}
		if len(snapshot.sizes) == 0 && matchingCache && snapshot.hasCached && len(snapshot.cached.ModuleSizes) > 0 {
			snapshot.sizes = make(map[string]locModuleSize, len(snapshot.cached.ModuleSizes))
			for id, ms := range snapshot.cached.ModuleSizes {
				snapshot.sizes[id] = locModuleSize{Count: ms.Count, Bytes: ms.Bytes}
			}
		}
		p.window.Update(func() {
			if ctx.Err() != nil || p.window == nil || p.window.IsDestroyed() || epoch != p.locEpoch {
				return
			}
			p.stopLocRefresh()
			if regionCtx == p.regionCtx && dir == p.directory {
				p.locStatus = snapshot
				p.recordAvailability(snapshot, trace.Snapshot(), grant, started)
			}

			p.publish()
		})
	}()
}

func (s *locSnapshot) resolveAdaptive(ctx context.Context, m *jploc.Manager) {
	selected, err := m.SelectAdaptive(ctx, s.local.Local, s.probe)
	s.baseErr = err
	if err != nil || selected == nil {
		return
	}
	s.base = selected.AdaptiveInfo()
	s.baseChanged = s.local.HasPatchedFiles && !selected.AdaptiveInstalled(s.local)
	s.adaptive = selected.AdaptiveCached()
	s.adaptiveBeside = !s.adaptive && selected.AdaptiveBesideTool() != ""
	var tasks sync.WaitGroup
	if s.region == regionJP {
		tasks.Go(func() { s.hotfix, s.hotfixErr = selected.HotfixRevision(ctx) })
	}
	if !s.adaptive && !s.adaptiveBeside {
		tasks.Go(func() { s.adaptiveOnline = selected.AdaptiveOnline(ctx) })
	}
	tasks.Wait()
}

func patchStatusBadge(region launcherRegion, s jploc.InstallStatus, latestResVer string, pal trackerPalette, muted style.Color) (string, style.Color) {
	meta := patchMetaFor(region)
	for _, state := range s.Files {
		if state == "modified_unknown" || state == "missing" {
			return "文件存在异常", pal.coral
		}
	}
	if !s.HasPatchedFiles {
		if !s.HasKnownManifests && s.State.GameDir == "" && region == regionJP {
			if latestResVer != "" && s.Local.ResVer != "" && latestResVer != s.Local.ResVer {
				return "待适配当前版本", muted
			}
			return "等待核对清单", muted
		}
		return meta.originalName, muted
	}
	for _, mod := range meta.profile.Modules {
		if !s.Modules[mod.ID] {
			return "部分已" + meta.noun, pal.amber
		}
	}
	return "已全量" + meta.noun, pal.up
}

func (p *panel) savePatchSettings(region launcherRegion, settings locSettings) {
	meta := patchMetaFor(region)
	if err := settings.saveForRegion(p.dataDirectory, region); err != nil {
		p.status = fmt.Sprintf("保存%s设置失败：%s", meta.noun, err.Error())
	} else if slot := p.patchSettingsSlot(region); slot != nil {
		*slot = settings
	}

	p.publish()
}

func (p *panel) openBackupFolder() {
	backupDir := launcherPatchBackupDir(p.dataDirectory, p.region)
	_ = os.MkdirAll(backupDir, 0755)
	if err := mygo.Shell.OpenPath(backupDir); err != nil {
		p.status = "无法打开备份目录。"

		p.publish()
	}
}

func (p *panel) pickLoc(folder bool, action string) {
	meta := patchMetaFor(p.region)
	selection := p.regionCtx
	opts := mygo.OpenDialogOptions{Parent: p.window, Title: "选择" + meta.pageTitle + "离线包", Directory: folder}
	if action == locExternal {
		opts.Title = "选择外部备份目录"
	}
	if p.region == regionTW && !folder {
		opts.Filters = []mygo.FileFilter{{Name: "台服简体化差异包", Extensions: []string{"twp"}}}
	} else if p.region == regionTW && action == locExternal {
		opts.Title = "选择含 twtext 的原工具目录，校验并还原台服原版"
	} else if !folder {
		opts.Filters = []mygo.FileFilter{{Name: meta.pageTitle + "离线包 (ZIP)", Extensions: []string{"zip"}}}
	}
	paths, err := mygo.Dialog.Open(opts)
	if p.window.IsDestroyed() || selection != p.regionCtx || !p.canRunAction() {
		return
	}
	if err != nil {
		p.status = err.Error()

		p.publish()
		return
	}
	if len(paths) > 0 {
		p.runWithSource(action, paths[0])
	}
}

func displayVersion(v string) string {
	if v == "" {
		return "未识别"
	}
	return v
}

func moduleTitle(region launcherRegion, mod jploc.Module) string {
	if region.isCN() {
		switch mod.ID {
		case "disc":
			return "静态秘纹插画"
		case "standing":
			return "角色与 NPC 立绘"
		case "avg":
			return "AVG 剧情立绘"
		case "gacha":
			return "卡池封面插画"
		case "icons":
			return "头像图标与混合界面"
		case "live2d":
			return "Live2D 动态模型"
		}
	}
	return mod.Label
}

func moduleSubtitle(region launcherRegion, id string) string {
	if region.isCN() {
		switch id {
		case "disc":
			return "还原国服被修改的秘纹卡面插画与完整资源"
		case "standing":
			return "还原角色立绘与 NPC 立绘的原版服饰及立绘细节"
		case "avg":
			return "还原剧情对话中角色立绘与图集原貌"
		case "gacha":
			return "移除卡池封面上的遮挡贴纸并还原原版构图"
		case "icons":
			return "还原头像与皮肤图标；混排横幅与教程图仅改人物、完整保留中文字形"
		case "live2d":
			return "完整移植角色、NPC 与秘纹 Live2D 模型，保留国服容器与独有动作"
		default:
			return ""
		}
	}
	switch id {
	case "core_text":
		return "主界面菜单、主线与活动剧情、对话选项、日配语音气泡与过场视频字幕"
	case "fonts_builtin":
		return "MiSans 正文字体与启动/账号提示文案（完整保留战斗伤害数字原版字体）"
	case "ui_art":
		return "含字活动横幅、卡池页签、UI 美术贴图与过场加载漫画"
	default:
		return ""
	}
}

func selectionMatchesInstalled(region launcherRegion, selected []string, s jploc.InstallStatus) bool {
	if !s.HasPatchedFiles {
		return len(selected) == 0
	}
	for _, mod := range patchMetaFor(region).profile.Modules {
		if slices.Contains(selected, mod.ID) != s.Modules[mod.ID] {
			return false
		}
	}
	return true
}

func (p *panel) locView() {
	if p.region == regionTW {
		p.twTextView()
		return
	}
	region := p.region
	ui.ScrollView().Key("loc-scroll-"+string(region)).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		importOpen, maintenanceOpen := ui.NewSignal(false), ui.NewSignal(false)
		// Background probes replace this card. Keep the active trigger mounted
		// until dismissal, but never retain commands across a game or task change.
		var visible *ui.Signal[patchState]
		ui.WatchFunc(func() patchState {
			next := p.signals.patch.Get()
			if (importOpen.Get() || maintenanceOpen.Get()) && visible != nil {
				prev := visible.Peek()
				if prev.region == next.region && prev.directory == next.directory && prev.locked == next.locked && prev.pending == next.pending {
					return prev
				}
			}
			return next
		}, func(next, _ patchState) {
			importOpen.Set(false)
			maintenanceOpen.Set(false)
			bindSnapshot(&visible, next)
		}, func(a, b patchState) bool { return reflect.DeepEqual(a, b) })
		ui.Dynamic(func() { visible.Get(); p.locContent(importOpen, maintenanceOpen) })
	})
}
func (p *panel) locContent(importOpen, maintenanceOpen *ui.Signal[bool]) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	busy := !p.canRunAction()
	region := p.region
	meta := patchMetaFor(region)
	settings := p.patchSettingsFor(region)

	s := p.locStatus
	known := s.region == region && s.dir != "" && s.dir == p.directory
	if !known {
		// Switching games can leave the previous region's release visible
		// until the asynchronous probe completes.
		s = locSnapshot{}
	}
	checking := !known && p.locLoading && p.directory != ""
	backupRoot := launcherPatchBackupDir(p.dataDirectory, region)
	hasPatched := known && s.localErr == nil && (s.local.HasPatchedFiles || len(s.local.State.Files) > 0)
	hasUpdate := known && s.probe.Status == jploc.ProbeUpdate
	hasMaintenance := known && s.probe.Status == jploc.ProbeMaintenance
	adaptiveScope := known && s.base.Game != ""
	adaptiveAvailable := adaptiveScope && (s.adaptive || s.adaptiveBeside || s.adaptiveOnline)
	cloudReadyForUpdate := hasUpdate && (adaptiveAvailable && s.base.Baseline == s.probe.Remote.ResVer && s.base.Game == s.probe.Remote.GameVersion && s.base.Client == s.probe.Remote.ClientVersion ||
		!adaptiveScope && s.baseErr == nil && s.latest.ResVer != "" && s.latest.ResVer == s.probe.Remote.ResVer)
	adaptiveReady := adaptiveAvailable && s.base.Matches(s.local.Local)
	maintenancePreload := hasMaintenance && (s.local.Local.ResVer == s.base.Baseline ||
		s.probe.Remote.ResVer == "" || s.local.Local.ResVer != s.probe.Remote.ResVer)
	preloadOnly := adaptiveAvailable && (!adaptiveReady || hasUpdate || maintenancePreload)
	waitForBase := known && !adaptiveScope && s.baseErr == nil && s.local.Local.GameVersion != "" && s.remoteErr == nil && !staticPatchMatches(s.local.Local, s.latest, s.probe)
	cloudUnavailable := waitForBase || s.baseErr != nil || (adaptiveScope && !adaptiveAvailable) || (!adaptiveScope && s.remoteErr != nil && s.latest.ReleaseID == "")
	baseLabel := s.base.Game
	if s.base.Revision > 1 {
		baseLabel += fmt.Sprintf(" 第 %d 版", s.base.Revision)
	}
	selectionDirty := known && s.localErr == nil && hasPatched && !selectionMatchesInstalled(region, settings.JPLocEnabledModules, s.local)

	compactCard := func(body func()) {

		card().Style(style.Width(style.Fill), style.Padding(13, 16), style.Gap(8)).Children(body)
	}

	ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(2, 4, 14, 2)).Children(func() {
		// Card 1: Unified Status Overview + Smart Primary Actions (immediately actionable in one viewport)
		compactCard(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				sectionTitle("当前" + meta.regionName + "客户端")
				ui.Spacer()
				if known && s.localErr == nil {
					label, color := patchStatusBadge(region, s.local, s.latest.ResVer, pal, style.Palette.TextMuted)
					if adaptiveReady && !hasPatched && !s.local.HasKnownManifests {
						label = meta.originalName
					}
					pill(label, color)
				} else if p.locLoading {
					pill("正在检测", pal.accent)
				}
				if known {
					switch s.probe.Status {
					case jploc.ProbeMatch:
						pill("版本一致", pal.up)
					case jploc.ProbeUpdate:
						if cloudReadyForUpdate {
							pill("新版"+meta.noun+"已就绪", pal.accent)
						} else {
							pill(meta.regionName+"有新热更", pal.amber)
						}
					case jploc.ProbeMaintenance:
						pill("服务器维护中", pal.amber)
					case jploc.ProbeUnknown:
						pill("暂未核对线上", style.Palette.TextMuted)
					}
				}
			})

			// Version & Cloud Summary Line
			var versionLine string
			if known && s.localErr == nil {
				versionLine = fmt.Sprintf("本地 %s（资源 %s）", displayVersion(s.local.Local.GameVersion), displayVersion(s.local.Local.ResVer))
			} else if p.directory == "" {
				versionLine = "请先选择" + meta.regionName + "游戏安装目录"
			} else if checking {
				versionLine = "正在核对游戏版本和可用补丁…"
			} else {
				versionLine = "点击「更多维护 → 刷新状态」核对本地版本"
			}
			switch {
			case s.baseErr != nil:
				versionLine += "  ·  基础包检查失败"
			case adaptiveScope && s.adaptive:
				versionLine += "  ·  " + baseLabel + " 自适应包已预载"
			case adaptiveScope && s.adaptiveBeside:
				versionLine += "  ·  已识别同目录 " + baseLabel + " 自适应包"
			case adaptiveScope && s.adaptiveOnline:
				versionLine += "  ·  " + baseLabel + " 自适应包可用"
			case adaptiveScope:
				versionLine += "  ·  " + baseLabel + " 基础包暂不可用"
			case waitForBase:
				versionLine += "  ·  新补丁发布后，请在「更多维护」中刷新状态"
			case s.latest.ReleaseID != "":
				versionLine += fmt.Sprintf("  ·  云端最新 %s（资源 %s）", displayVersion(s.latest.GameVersion), displayVersion(s.latest.ResVer))
			case s.hasCached:
				versionLine += fmt.Sprintf("  ·  本地已缓存 %s（资源 %s）", displayVersion(s.cached.GameVersion), displayVersion(s.cached.ResVer))
			case cloudUnavailable:
				versionLine += "  ·  云端暂未连接，可直接导入本地离线包"
			}
			if adaptiveReady && region == regionJP {
				if s.hotfixErr != nil {
					versionLine += "  ·  热更检查失败"
				} else if s.hotfix > 0 {
					versionLine += fmt.Sprintf("  ·  汉化 R%d", s.hotfix)
				}
			}
			ui.Text(versionLine).Style(style.Width(style.Fill), style.FontSize(13))

			// Directory & Backup Line
			directory := p.directory
			if directory == "" {
				directory = "尚未设置" + meta.regionName + "游戏目录"
			}
			backupHint := "首次安装时会自动备份原文件至 " + meta.backupFolderName
			if known && s.localErr == nil && hasPatched {
				if s.local.BackupComplete {
					backupHint = "原版备份完整，随时可一键无损还原"
				} else {
					backupHint = "部分外部" + meta.noun + "文件缺少备份，可在「更多维护」导入旧备份或通过修复恢复"
				}
			}
			ui.Text(directory+"  ·  "+backupHint).Style(style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.TextColor(style.Palette.TextMuted))

			// Contextual Guidance Callout (only rendered when user action is helpful)

			if hasMaintenance && s.probe.Detail != "" {

				ui.Column().Style(style.Width(style.Fill), style.Padding(9, 12, 9, 12), style.Radius(rowRadius)).Material(smoothFill(pal.amber.Alpha(.14))).Children(func() {

					ui.Text(s.probe.Detail).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.amber))
				})
			}

			if known && s.localErr != nil {

				ui.Column().Style(style.Width(style.Fill), style.Padding(9, 12, 9, 12), style.Radius(rowRadius)).Material(smoothFill(pal.coral.Alpha(.12))).Children(func() {

					ui.Text("本地状态读取失败："+s.localErr.Error()).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.coral))
				})
			} else if known && s.baseErr != nil {
				ui.Text(s.baseErr.Error()).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.coral))
			} else if hasUpdate && hasPatched {
				hint := fmt.Sprintf("检测到%s已推送新热更新（资源 %s），建议先点击下方按钮一键还原原版，启动游戏更新完毕退出后再重新启用%s。", meta.regionName, displayVersion(s.probe.Remote.ResVer), meta.noun)
				if cloudReadyForUpdate {
					hint = fmt.Sprintf("检测到%s已推送新热更新（资源 %s），且最新版%s已同步上线。先还原原版并完成游戏热更后，即可一键更新。", meta.regionName, displayVersion(s.probe.Remote.ResVer), meta.noun)
				}

				ui.Column().Style(style.Width(style.Fill), style.Padding(9, 12, 9, 12), style.Radius(rowRadius)).Material(smoothFill(pal.amber.Alpha(.14))).Children(func() {

					ui.Text(hint).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.amber))
				})
			} else if s.baseChanged && adaptiveAvailable && hasPatched {
				ui.Text("基础包已变更。请先还原原版，再安装新补丁。").Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.amber))
			} else if selectionDirty {

				ui.Column().Style(style.Width(style.Fill), style.Padding(9, 12, 9, 12), style.Radius(rowRadius)).Material(smoothFill(pal.accentSoft)).Children(func() {

					ui.Text("模块勾选已调整，点击下方「同步所选模块」后才会生效；取消勾选的模块会自动还原为官方原版。").Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.accent))
				})
			} else if known && s.probe.Status == jploc.ProbeUnknown && s.probe.Detail != "" {
				ui.Text("线上版本核对未完成："+s.probe.Detail).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			}

			if known && s.localErr == nil {
				for _, warning := range s.local.Warnings {
					if cloudUnavailable && strings.HasPrefix(warning, "无法获取") {
						continue
					}

					ui.Text(warning).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(pal.amber))
				}
			}

			// Smart Primary Action Row
			disabled := busy || p.directory == "" || p.pending != ""
			noModules := len(settings.JPLocEnabledModules) == 0

			primaryLabel := "一键安装" + meta.noun
			primaryAction := locInstall
			primaryDisabled := disabled || noModules || cloudUnavailable
			primaryTooltip := ""

			switch {
			case checking:
				primaryLabel, primaryDisabled = "正在检查补丁…", true
			case hasUpdate && hasPatched && s.local.BackupComplete:
				primaryLabel = locRestoreForUpdate
				primaryAction = locRestoreForUpdate
				primaryDisabled = disabled
			case s.baseChanged && adaptiveAvailable && hasPatched && s.local.BackupComplete:
				primaryLabel, primaryAction, primaryDisabled = "还原并准备更换基础包", locRestore, disabled
			case preloadOnly && hasPatched && s.local.BackupComplete:
				primaryLabel, primaryAction, primaryDisabled = locRestoreForUpdate, locRestoreForUpdate, disabled
			case preloadOnly && !hasPatched:
				primaryLabel, primaryAction, primaryDisabled = locPreload, locPreload, disabled || s.adaptive
				if s.adaptive {
					primaryLabel = "等待游戏更新"
					primaryTooltip = "游戏内完成更新并退出后，请在更多维护中刷新状态"
				}
			case adaptiveReady:
				primaryAction, primaryLabel = locAdaptive, locAdaptive
				if hasPatched && s.hotfix > s.local.State.HotfixRevision() {
					primaryLabel = fmt.Sprintf("更新汉化至 R%d", s.hotfix)
				} else if selectionDirty {
					primaryLabel = "同步所选模块"
				} else if hasPatched {
					primaryLabel = "校验自适应补丁"
				}
			case selectionDirty:
				primaryLabel = "同步所选模块"
				primaryAction = locInstall
			case hasPatched:
				primaryLabel = "更新 / 校验" + meta.noun
				primaryAction = locInstall
			}
			if primaryAction == locInstall && waitForBase {
				primaryLabel = "等待适配"
			} else if primaryAction == locInstall && cloudUnavailable {
				primaryTooltip = "当前暂未连接云端发布源，请点击右侧「导入离线包」使用本地 ZIP 或目录安装"
			}

			trackerRow(func() {
				btn := primaryButton(primaryLabel).Disabled(primaryDisabled).OnClick(func() {
					defer p.publish()
					if primaryAction == locRestore {
						p.confirmWrite(locRestore)
					} else {
						p.run(primaryAction)
					}
				})
				if primaryTooltip != "" {
					btn.Tooltip(primaryTooltip)
				}
				p.menuButton(locImport, importOpen, style.Start, func(menu *actionMenu) {
					menu.item(iconDownload, "从 ZIP 导入（含自适应包）", false, func() { p.pickLoc(false, locImport) })
					menu.item(iconFolder, "从已解压目录导入", false, func() { p.pickLoc(true, locImport) })
				}).Key("import-package").Disabled(disabled || noModules)
				restoreDisabled := disabled || (known && s.localErr == nil && !hasPatched)
				actionButton("还原" + meta.originalName).Disabled(restoreDisabled).OnClick(func() { defer p.publish(); p.confirmWrite(locRestore) })
				ui.Spacer()
				p.menuButton("更多维护", maintenanceOpen, style.End, func(menu *actionMenu) {
					refreshLabel := "刷新状态"
					if p.locLoading {
						refreshLabel = "检测中…"
					}
					menu.item(iconRefresh, refreshLabel, p.locLoading || busy, p.refreshLoc)
					menu.item(iconDownload, strings.TrimSpace(locPreload+" "+baseLabel), disabled || s.adaptive || !adaptiveAvailable, func() { p.run(locPreload) })
					menu.item(iconPatch, locReapply, disabled || checking || preloadOnly || noModules || cloudUnavailable, func() { p.run(locReapply) })
					menu.item(iconRestore, locExternal, disabled, func() { p.pickLoc(true, locExternal) })
					menu.separator()
					menu.item(iconFolder, "更改"+meta.regionName+"游戏目录", busy, p.choose)
					menu.item(iconBrowse, "打开备份目录", false, p.openBackupFolder)
					if meta.noticeURL != "" {
						menu.separator()
						menu.item(iconGlobe, "打开"+meta.noticeLabel, false, func() { _ = mygo.Shell.OpenExternal(meta.noticeURL) })
					}
				}).Key("maintenance").Tooltip("备份目录：" + backupRoot)
			})

			if busy {
				progressMeter(p.signals)
				ui.Show(func() bool { return p.signals.status.Get() != "" }, func() { ui.Text(p.signals.status).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted)) })
			}
		})

		// Card 2: Module Selection with Live Installed Status Pills
		compactCard(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				sectionTitle(meta.noun + "内容模块")
				ui.Spacer()
				actionButton("全选").Key("select-all-" + string(region)).Disabled(busy).OnClick(func() {
					defer p.publish()
					next := settings
					next.JPLocEnabledModules = nil
					for _, mod := range meta.profile.Modules {
						next.JPLocEnabledModules = append(next.JPLocEnabledModules, mod.ID)
					}
					p.savePatchSettings(region, next)
				})
				actionButton("清空").Key("clear-all-" + string(region)).Disabled(busy).OnClick(func() {
					defer p.publish()
					next := settings
					next.JPLocEnabledModules = []string{}
					p.savePatchSettings(region, next)
				})
			})

			renderModuleCard := func(mod jploc.Module, compact bool) {
				checked := slices.Contains(settings.JPLocEnabledModules, mod.ID)
				installed := known && s.localErr == nil && s.local.Modules[mod.ID]
				label := moduleTitle(region, mod)
				sizeText := ""
				if size, ok := s.sizes[mod.ID]; ok && !waitForBase {
					sizeText = fmt.Sprintf("%d 个文件 · %s", size.Count, formatBytes(size.Bytes))
				}

				box := ui.Column().Style(style.Padding(7, 11, 7, 11), style.Radius(rowRadius), style.Gap(2)).Material(smoothFill(pal.sunken))
				if compact {

					box = box.Style(style.Grow(1), style.Basis(0), style.MinWidth(0))
				} else {

					box = box.Style(style.Width(style.Fill))
				}
				box.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {

						checkedValue := ui.NewSignal(checked)
						checkBox(checkedValue, label).Key(string(region) + "-" + mod.ID).Disabled(busy).OnChange(func() {
							checked = checkedValue.Peek()
							next := settings
							ids := slices.Clone(next.JPLocEnabledModules)
							if checked {
								if !slices.Contains(ids, mod.ID) {
									ids = append(ids, mod.ID)
								}
							} else {
								ids = slices.DeleteFunc(ids, func(id string) bool { return id == mod.ID })
							}
							next.JPLocEnabledModules = ids
							p.savePatchSettings(region, next)
						})
						if !compact && sizeText != "" {
							ui.Text(sizeText).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						}
						ui.Spacer()
						if known && s.localErr == nil {
							switch {
							case installed && checked:
								pill("已生效", pal.up)
							case installed && !checked:
								pill("待移除", pal.amber)
							case !installed && checked && hasPatched:
								pill("待安装", pal.accent)
							default:
								pill("未安装", style.Palette.TextMuted)
							}
						}
					})
					sub := moduleSubtitle(region, mod.ID)
					if compact && sizeText != "" {
						if sub != "" {
							sub = sizeText + " · " + sub
						} else {
							sub = sizeText
						}
					}
					if sub != "" {
						ui.Text(sub).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Padding(0, 0, 0, 26))
					}
				})
			}

			mods := meta.profile.Modules

			if len(mods) > 3 {
				for i := 0; i < len(mods); i += 2 {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						renderModuleCard(mods[i], true)
						if i+1 < len(mods) {
							renderModuleCard(mods[i+1], true)
						} else {
							ui.Box().Style(style.Grow(1), style.Basis(0))
						}
					})
				}
			} else {
				for _, mod := range mods {
					renderModuleCard(mod, false)
				}
			}
		})

		// Card 3: Launch Protection
		compactCard(func() {
			sectionTitle("启动守护")
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				protected := settings.JPLocProtectedLaunch

				protectedValue := ui.NewSignal(protected)
				toggle(protectedValue, "启动"+meta.regionName+"前自动检测热更新（推荐）").Key("protected-" + string(region)).Disabled(busy).OnChange(func() {
					protected = protectedValue.Peek()
					next := settings
					next.JPLocProtectedLaunch = protected
					p.savePatchSettings(region, next)
				})
				ui.Text("检测到热更新时，先自动还原并校验原版，再启动游戏。备份缺失或文件有冲突时会暂停启动。").Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			})
		})

		// Card 4: Recent Diagnostic Output (only rendered when present for current region & game dir)

		if p.locDiagnosticRegion == region && p.locDiagnosticDir == p.directory && p.locDiagnostic != "" {
			trackerCard("最近一次操作记录", func() {

				ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12, 10, 12), style.Radius(rowRadius)).Material(smoothFill(pal.sunken)).Children(func() {
					ui.ScrollView().Key("loc-details-"+string(region)).Style(style.Height(112), style.Width(style.Fill)).Children(func() {
						ui.Text(p.locDiagnostic).Style(style.Width(style.Fill), style.FontSize(12)).Selectable()
					})
				})
			})
		}
	})
}
