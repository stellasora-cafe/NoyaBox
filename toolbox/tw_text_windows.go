// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/jploc"
)

const locTWInstall = "安装台服简体化"
const locTWVerify = "校验台服简体化"

// Taiwan has its own upstream and local transaction. Keep it separate
// from the JP/CN adaptive feeds, settings and configurable modules.
func (r launcherRegion) hasPatchPage() bool { return r == regionTW || r.supportsPatch() }

func (r launcherRegion) allowsPatchAction(action string) bool {
	if r == regionTW {
		return action == locTWInstall || action == locImport || action == locRestore || action == locRestoreForUpdate || action == locTWVerify || action == locExternal
	}
	return r.supportsPatch() && action != locTWVerify && action != locTWInstall && isLocAction(action)
}

func runTWTextAction(ctx context.Context, dataDir, dir, action, source string, rate *downloadRate, progress func(string, int, int)) (string, error) {
	var command, phase string
	switch action {
	case locTWInstall:
		limit := func(ctx context.Context, n int) error {
			if rate == nil {
				return nil
			}
			rate.bytes.Add(int64(n))
			return rate.wait(ctx, n)
		}
		result, err := jploc.InstallTWText(ctx, dataDir, dir, limit, progress)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("台服简体化已安装，已核对 %d 个目标文件及原版备份。", result.Targets), nil
	case locImport:
		command, phase = "apply", "正在核对原件并安装台服简体化"
	case locTWVerify:
		command, phase = "verify", "正在校验台服简体化与本地备份"
	case locRestore, locRestoreForUpdate, locExternal:
		command, phase = "restore", "正在核对备份并还原台服原版"
	default:
		return "", errors.New("台服仅支持导入简体化差异包、校验或还原")
	}
	if progress != nil {
		progress(phase, 0, 1)
	}
	var result jploc.TWTextResult
	var err error
	if action == locExternal {
		result, err = jploc.RestoreTWFromFolder(ctx, dataDir, dir, source)
	} else if action == locRestoreForUpdate {
		result, err = jploc.RestoreTWForUpdate(ctx, dataDir, dir, source)
	} else {
		result, err = jploc.RunTWText(ctx, dataDir, dir, command, source)
	}
	if err != nil {
		return "", err
	}
	if progress != nil {
		progress(phase, 1, 1)
	}
	if action == locRestoreForUpdate {
		return "台服原版已还原。请启动游戏完成资源更新，再退出游戏安装新版简体化。", nil
	}
	if action == locRestore || action == locExternal {
		return fmt.Sprintf("已确认台服原版。本次还原 %d 个文件。", result.Changed), nil
	}
	return fmt.Sprintf("台服简体化校验通过，已核对 %d 个目标文件及原版备份。本次改写 %d 个文件。", result.Targets, result.Changed), nil
}

func protectTWLaunch(ctx context.Context, dataDir, dir string) (string, error) {
	d, err := prepareTWLaunch(ctx, dataDir, dir)
	return locLaunchDecision(ctx, regionTW, d, err)
}

func prepareTWLaunch(ctx context.Context, dataDir, dir string) (*jploc.ProtectedLaunchDecision, error) {
	d, err := jploc.PrepareTWLaunch(ctx, dataDir, dir)
	if err == nil && d.Probe.Status == jploc.ProbeUpdate && d.HasCompleteBackup && d.PatchedCount > 0 {
		_, err = jploc.RestoreTWForUpdate(ctx, dataDir, dir, d.RestoreTransactionID)
		d.Restored = err == nil
	}
	return d, err
}

func twLaunchInspector(ctx context.Context, dataDir string) func(string) (jploc.InstallStatus, error) {
	return func(dir string) (jploc.InstallStatus, error) {
		status, err := jploc.TWLaunchTextFiles(ctx, dataDir, dir)
		if err != nil {
			_, err = locLaunchDecision(ctx, regionTW, nil, err)
		}
		return status, err
	}
}

func reportTWVerification(ctx context.Context, dataDir, dir string, files, damaged []gameFile) (string, error) {
	s, err := jploc.TWInstallTextFiles(ctx, dataDir, dir)
	if err != nil {
		return "", err
	}
	if s.HasPatchedFiles {
		damaged = excludeLocalized(damaged, s)
		if len(damaged) == 0 {
			return "台服简体化及备份已通过校验，其余安装文件已通过 CRC64 校验。", nil
		}
	}
	return reportVerification(regionTW, files, damaged, jploc.InstallStatus{})
}

func (p *panel) refreshTWText() {
	p.locEpoch++
	p.stopLocRefresh()
	epoch, regionCtx, dir, dataDir := p.locEpoch, p.regionCtx, p.directory, p.dataDirectory
	if dir == "" || p.pending != "" || p.window == nil {
		p.locStatus = locSnapshot{region: regionTW, dir: dir}
		return
	}
	parent := regionCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	p.cancelLocRefresh = cancel
	p.locLoading = true
	go func() {
		status, err := jploc.RunTWText(ctx, dataDir, dir, "check", "")
		p.render(ctx, func() {
			if epoch != p.locEpoch || p.region != regionTW || p.regionCtx != regionCtx || p.directory != dir {
				return
			}
			p.stopLocRefresh()
			p.locStatus = locSnapshot{region: regionTW, dir: dir, tw: status, localErr: err}
		})
	}()
}

func (p *panel) twTextView() {
	ui.ScrollView().Key("loc-scroll-tw").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(2, 4, 14, 2)).Children(func() {
			ui.Dynamic(func() { p.twStatusCard(p.signals.patch.Get()) })
			card().Style(style.Width(style.Fill), style.Gap(8), style.Padding(13, 16)).Children(func() {
				sectionTitle("转换范围")
				ui.Text("使用国服官方简中原文，涵盖界面、剧情、选项、气泡和字幕。保留台服配音和美术。").Style(style.Width(style.Fill), style.FontSize(13))
				ui.Text("使用国服同款正文字体。请将游戏语言设为繁体中文。图片文字、登录和定价保持台服原样。").Style(style.Width(style.Fill), style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			})
		})
	})
}

func (p *panel) twStatusCard(v patchState) {
	pal := paletteOf(ui.Untrack(ui.Current().Theme))
	s := v.snapshot
	if s.region != regionTW || s.dir != v.directory {
		s = locSnapshot{}
	}
	known := s.dir != "" && s.tw.Targets > 0
	locked := v.locked || v.loading || v.directory == "" || v.pending != ""
	installed := known && s.localErr == nil && s.tw.Installed()
	label, tint, detail := "待检查", style.Palette.TextMuted, "请刷新状态，核对本地版本和文件。"
	switch {
	case v.directory == "":
		detail = "请先在启动页选择台服游戏目录。"
	case v.pending != "":
		detail = "请先完成游戏维护。"
	case v.loading:
		label, tint, detail = "检查中", pal.accent, "正在核对台服版本、文本和字体。"
	case s.region == regionTW && s.dir == v.directory && s.localErr != nil:
		label, tint, detail = "需检查", pal.amber, s.localErr.Error()
	case s.tw.External:
		label, tint, detail = "外部简体化", pal.amber, s.tw.BackupWarning
	case known:
		label, tint = "台服原版", pal.accent
		if installed {
			label, tint = "已简体化", pal.up
		}
		detail = fmt.Sprintf("游戏 %s　资源 %s　已简体化 %d / %d 个文件", s.tw.Game, s.tw.Resource, s.tw.Patched, s.tw.Targets)
	}
	card().Style(style.Width(style.Fill), style.Padding(13, 16), style.Gap(8)).Children(func() {
		trackerRow(func() {
			sectionTitle("当前台服客户端")
			pill(label, tint)
			ui.Spacer()
			actionButton("刷新状态").Key("tw-refresh").Disabled(locked).OnClick(func() { p.refreshLoc(); p.publish() })
		})
		ui.Text(detail).Key("tw-status").Style(style.Width(style.Fill), style.FontSize(13)).Selectable()
		if v.directory != "" {
			ui.Text(v.directory).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
		hint := "请先退出游戏。安装时优先使用工具箱同目录的 .twp 文件，也可以手动导入离线包。"
		external := !s.tw.Managed && (s.tw.External || s.localErr != nil)
		if external {
			hint = "点击「还原台服原版」，选择原工具所在目录或其中的 twtext 文件夹。校验记录和备份后才会还原。"
		} else if s.tw.NeedsGameUpdate() && !s.tw.Managed {
			hint = "请先用台服原版完成游戏内资源更新，再退出游戏安装新版简体化。"
		} else if installed {
			hint = "从工具箱启动时若检测到台服热更，会先自动还原原版。请保留备份，修复或卸载前先还原。"
		} else if s.localErr != nil && s.tw.Managed {
			hint = "如果游戏已自行热更，可选择还原。工具会保留已更新的文件，遇到冲突会停止。"
		}
		ui.Text(hint).Style(style.Width(style.Fill), style.FontSize(13))
		trackerRow(func() {
			disableInstall := locked || !known || s.localErr != nil || s.tw.Managed || external || s.tw.NeedsGameUpdate()
			primaryButton("下载并安装").Key("tw-apply").Disabled(disableInstall).OnClick(func() { p.confirmWrite(locTWInstall) })
			actionButton("导入离线包").Key("tw-import").Disabled(disableInstall).OnClick(func() { p.pickLoc(false, locImport) })
			actionButton("校验简体化").Key("tw-verify").Disabled(locked || !installed || external).OnClick(func() { p.run(locTWVerify) })
			actionButton("还原台服原版").Key("tw-restore").Disabled(locked || (!s.tw.Managed && !external)).OnClick(func() {
				if external {
					p.pickLoc(true, locExternal)
					return
				}
				p.confirmWrite(locRestore)
			})
			if s.tw.Managed && s.localErr != nil {
				actionButton("选择备份并还原").Key("tw-external").Disabled(locked).OnClick(func() {
					p.pickLoc(true, locExternal)
				})
			}
		})
		if s.tw.Managed && s.tw.BackupRoot != "" {
			ui.Text("原版备份　"+s.tw.BackupRoot).Style(style.Width(style.Fill), style.FontSize(12), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
		if p.locDiagnosticRegion == regionTW && p.locDiagnosticDir == v.directory && v.diagnostic != "" {
			ui.Text(v.diagnostic).Style(style.Width(style.Fill), style.FontSize(12)).Selectable()
		}
	})
}
