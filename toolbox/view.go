// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const directGame = "直接启动游戏"
const steamGame = "从 Steam 启动"
const steamRegister = "注册/更新 Steam 快捷方式"
const launchGameAction = "启动游戏"
const confirmPatchAction = "保留补丁并启动"
const verifyGame = "校验游戏"

func (p *panel) checkUpdates(interactive bool) {
	if p.checking || p.toolboxChecking {
		return
	}
	p.checkRegionVersion(interactive, p.publishRegionResult)
	if interactive {
		p.toolboxChecking = true
		p.settingsOpen = true
		if v := p.signals; v != nil {
			v.settingsTab.Set(0)
		}
		p.toolboxUpdate = "工具箱：正在检查…"
		p.releaseURL = ""

		p.publish()
		go func() {
			client := *httpClient
			client.Transport = p.cloud
			status, url := checkToolboxUpdate(p.parent, currentToolboxVersion(), &client, toolboxUpdateMirrorURL, toolboxGitHubReleaseURL)
			p.render(p.parent, func() {
				p.toolboxUpdate, p.releaseURL = status, url
				p.toolboxChecking = false
				p.record("检查工具箱更新", status)
			})
		}()
	}
}

func (p *panel) openFolder() {
	if filepath.IsAbs(p.directory) {
		if err := mygo.Shell.OpenPath(p.directory); err != nil {
			p.status = "无法打开游戏目录"
			p.outcome = actionNotice{p.status, err.Error()}
			p.publish()
		}
	}
}

func (p *panel) confirmWrite(action string) {
	p.promptGameWrite(action, p.run)
}

func (v *viewSignals) uninstallDisabled() bool {
	g := v.games.Get()
	c := g.current
	installed := c.pending == "" && c.version != ""
	paused := c.pending == installGame && c.version == ""
	return v.region.Get() == regionBili || v.locked.Get() || g.waiting || c.running || !(installed || paused)
}

const biliLauncher = "打开B服启动器"

func (p *panel) openBiliLauncher() {
	if p.region != regionBili || !p.canSwitchRegion() || p.launchRequested || p.directory == "" {
		return
	}
	ctx, dir := p.regionCtx, p.directory
	go func() {
		launcher := filepath.Join(filepath.Dir(dir), "StellaSora.exe")
		info, err := os.Lstat(launcher)
		uninstaller, uninstallErr := os.Lstat(filepath.Join(filepath.Dir(dir), "StellaSoraUninst.exe"))
		if err == nil && info.Mode().IsRegular() && uninstallErr == nil && uninstaller.Mode().IsRegular() &&
			biliProfile.inspectLocal(dir).version != "" {
			err = verifyBiliProgram(launcher)
		} else {
			err = fmt.Errorf("未在游戏目录上一级找到哔哩哔哩启动器，请手动打开启动器进行更新或修复。")
		}
		p.render(ctx, func() {
			if p.directory != dir || !p.canSwitchRegion() || p.launchRequested {
				return
			}
			if err == nil {
				err = mygo.Shell.OpenPath(launcher)
			}
			if err != nil {
				p.alertTitle, p.alertMessage = "无法打开B服启动器", err.Error()
			}
		})
	}()
}

func (p *panel) promptGameWrite(action string, run func(string)) {
	defer p.publish()
	if !p.canSwitchRegion() {
		return
	}
	switch action {
	case repairGame, updateGame, uninstallGame, locRestore, steamRegister:
		region, directory, pending := p.region, p.directory, p.pending
		meta := patchMetaFor(region)
		title, confirm := action+"（"+p.regionLabel()+"）", action
		detail := fmt.Sprintf("将逐项核对游戏文件并重新下载缺失或被修改的资源（如已安装%s，会先安全还原本地备份文件）。", meta.pageTitle)
		if action == updateGame {
			detail = fmt.Sprintf("将下载并应用最新客户端更新。若已安装%s，会先安全还原有备份的文件，更新后再重新启用即可。", meta.pageTitle)
		}
		if !region.supportsPatch() {
			detail = "将核对游戏安装清单并从官方服务器下载缺失或变更的文件。"
		}
		if action == uninstallGame {
			title, confirm = "确认卸载"+p.regionLabel()+"游戏吗？", "确认卸载"
			detail = fmt.Sprintf("将删除下方目录中属于游戏清单的文件（含已%s资源），并清理当前 Windows 用户的游戏配置，清单外的个人文件会保留。卸载后需重新下载游戏。", meta.noun)
			if !region.supportsPatch() {
				detail = "将删除下方目录中属于游戏清单的文件，保留清单外的个人文件。"
				if p.profile().registry == "" {
					detail += "国际服和韩服共用的 Windows 设置会保留。"
				} else {
					detail += "同时清理当前 Windows 用户的游戏设置。"
				}
			}
			if pending == installGame {
				title = "清除" + p.regionLabel() + "未完成的下载吗？"
				detail = "将清除已下载的游戏文件，保留登录信息、游戏设置和其他文件。下次安装需要从头下载。"
			}
		}
		if action == steamRegister {
			detail = "将自动为 Steam 添加或更新快捷方式与封面图。写入配置期间工具箱会短暂重启 Steam 客户端。"
		}
		if action == locRestore {
			title = "还原" + meta.originalName
			confirm = "确认还原"
			detail = fmt.Sprintf("将使用本地原版备份无损还原当前%s客户端，还原后游戏将恢复为官方%s。", meta.regionName, meta.originalName)
		}
		p.confirmingWrite = true
		p.writeTitle, p.writeDetail, p.writeLabel = title, detail+"\n"+directory, confirm
		p.answerWrite = func(yes bool) {
			p.confirmingWrite = false
			p.answerWrite = nil
			if yes && p.region == region && p.directory == directory && p.pending == pending && p.cancel == nil && (p.window == nil || !p.window.IsDestroyed()) {
				run(action)
			}
		}
	default:
		run(action)
	}
}

func (p *panel) nextAction() (label, action string) {
	switch {
	case p.modified:
		return confirmPatchAction, confirmPatchAction
	case p.pending != "":
		return "继续" + p.pending, p.pending
	case p.version != "" && newerVersion(p.latest, p.version):
		return updateGame, updateGame
	case p.version != "":
		return launchGameAction, launchGameAction
	case p.installed:
		return repairGame, repairGame
	case p.directory == "":
		return "选择安装目录", ""
	default:
		return installGame, installGame
	}
}

func (p *panel) view() {
	ctx := ui.Current()
	ctx.SetMenuPresentation(ui.PopoverMenus)
	p.bindView()
	v := p.signals
	ui.Dynamic(func() { v.dark.Get(); p.launcherView() })
	ui.Dynamic(func() {
		if v.decision.Get() != nil {
			p.protectedDecisionModal()
		}
	})
	ui.Show(v.confirm, func() { p.messageModal(p.writeTitle, p.writeDetail, p.writeLabel, p.answerWrite) })
	ui.Dynamic(func() {
		if a := v.alert.Get(); a[0] != "" {
			p.messageModal(a[0], a[1], "", func(bool) { p.alertTitle = "" })
		}
	})
}

func (p *panel) protectedDecisionModal() {
	ctx := ui.Current()
	decision := p.launchDecision
	meta := patchMetaFor(p.region)

	t := p.skin()

	title := decision.title
	if title == "" {
		title = meta.regionName + "启动保护"
	}
	p.animatedModal(func() { p.launchDecision = nil }, t, func() {

		ui.Column().Style(style.Width(func() float32 { return min(500, ctx.Size().Get().Width-92) }), style.Gap(14)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text(title).Style(style.FontWeight(style.Bold), style.FontSize(19))
				ui.Spacer()
				iconButton(iconClose, "关闭提示").OnClick(func() { defer p.publish(); p.launchDecision = nil })
			})

			ui.ScrollView().Style(style.MaxHeight(func() float32 { return ctx.Size().Get().Height - 240 }), style.Width(style.Fill)).Children(func() {
				ui.Text(decision.detail).Style(style.Width(style.Fill))
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()

				switch {
				case decision.restored || decision.kind == decisionRestoredReady:
					actionButton("稍后再启").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					primaryButton(launchUpdateAction).OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.run(launchUpdateAction)
					})
				case decision.canRestore || decision.kind == decisionHotfixAskRestore:
					actionButton("暂不启动").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					primaryButton(locRestoreForUpdate).OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.run(locRestoreForUpdate)
					})
				default:
					actionButton("取消").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					actionButton("前往" + meta.pageTitle).OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.openLoc()
					})
					primaryButton("仍要启动游戏").OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.run(launchUpdateAction)
					})
				}
			})
		})
	})

}
func (p *panel) closeTools() {
	defer p.publish()
	p.tools, p.locPage = false, false
	p.stopLocRefresh()
	if s := p.tracker; s != nil {
		s.modal, s.confirm, s.logOpen = "", false, false
	}
}

func (p *panel) messageModal(title, body, label string, answer func(bool)) {
	ctx := ui.Current()
	var dismiss func()
	if label == "" {
		dismiss = func() { answer(false) }
	}
	t := p.skin()

	p.animatedModal(dismiss, t, func() {

		ui.Column().Style(style.Width(func() float32 { return min(460, ctx.Size().Get().Width-92) }), style.Gap(14)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text(title).Style(style.FontWeight(style.Bold), style.FontSize(19))
				ui.Spacer()
				iconButton(iconClose, "关闭提示").OnClick(func() { defer p.publish(); answer(false) })
			})

			ui.ScrollView().Style(style.MaxHeight(func() float32 { return ctx.Size().Get().Height - 240 }), style.Width(style.Fill)).Children(func() { ui.Text(body).Style(style.Width(style.Fill)) })
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()
				if label != "" {
					actionButton("取消").Key("cancel-write").OnClick(func() { defer p.publish(); answer(false) })
					primaryButton(label).Key("confirm-write").OnClick(func() { defer p.publish(); answer(true) })
				} else {
					primaryButton("知道了").OnClick(func() { defer p.publish(); answer(false) })
				}
			})
		})
	})

}

func speedLabel(limit int) string {
	if limit == 0 {
		return "不限速"
	}
	return fmt.Sprintf("%d MiB/s", limit)
}

func checkLabel(mode string) string {
	switch mode {
	case remoteCheck:
		return "官方清单"
	case executableCheck:
		return "只校验启动程序"
	default:
		return "本地清单"
	}
}
