// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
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
	if p.checking {
		return
	}
	p.checkRegionVersion(interactive, p.publishRegionResult)
	if interactive {
		p.settingsOpen = true
		if v := p.signals; v != nil {
			v.settingsTab.Set(0)
		}
		p.checkSelfUpdate(true)
		p.publish()
	}
}

func (p *panel) openFolder() {
	if filepath.IsAbs(p.directory) {
		if err := mygo.Shell.OpenPath(p.directory); err != nil {
			p.status = "无法打开游戏目录"
			p.outcome = actionNotice{title: p.status, detail: "请在设置中重新选择游戏目录。"}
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
	return v.locked.Get() || g.waiting || c.transfer != "" || c.running || !(installed || paused)
}

func (p *panel) promptGameWrite(action string, run func(string)) {
	defer p.publish()
	if !p.canRunAction() {
		return
	}
	switch action {
	case repairGame, updateGame, uninstallGame, locRestore, locTWInstall, steamRegister:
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
			if region == regionBili {
				detail = "将删除 B服游戏清单内的文件，保留 Windows 设置和清单外的文件。"
			}
			if pending == installGame {
				title = "清除" + p.regionLabel() + "未完成的下载吗？"
				detail = "将清除已下载的游戏文件，保留登录信息、游戏设置和其他文件。下次安装需要从头下载。"
			}
		}
		if action == steamRegister {
			detail = "将自动为 Steam 添加或更新快捷方式与封面图。写入配置期间工具箱会短暂重启 Steam 客户端。"
		}
		if action == locTWInstall {
			title, confirm = "安装台服简体化", "确认安装"
			detail = "将下载并校验差异包，备份原件后替换台服文本与字体样式。更新、修复或卸载游戏前，请先还原。"
		}
		if action == locRestore {
			title = "还原" + meta.originalName
			confirm = "确认还原"
			detail = fmt.Sprintf("将使用本地原版备份无损还原当前%s客户端，还原后游戏将恢复为官方%s。", meta.regionName, meta.originalName)
			if region == regionTW {
				detail = "将核对原版备份并还原文本与字体样式。游戏已更新的文件会保留，遇到版本冲突会停止。"
			}
		}
		p.confirmingWrite = true
		p.writeTitle, p.writeDetail, p.writeLabel = title, detail+"\n"+directory, confirm
		p.answerWrite = func(yes bool) {
			p.confirmingWrite = false
			p.answerWrite = nil
			if yes && p.region == region && p.directory == directory && p.pending == pending && p.canRunAction() && (p.window == nil || !p.window.IsDestroyed()) {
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
	case p.steam || p.version != "":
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
	p.watchMemory(ctx)
	v := p.signals
	ui.Dynamic(func() { v.dark.Get(); p.launcherView() })
	p.updateNotesView()
	p.campDialog()
	ui.Show(v.installingUpdate, func() {
		p.animatedModal(nil, p.skin(), func() { ui.Text("正在更新尘沙工具箱…").Style(style.FontSize(16)) })
	})
	ui.Dynamic(func() {
		if v.decision.Get() != nil {
			p.protectedDecisionModal()
		}
	})
	p.reportDialog()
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
					primaryButton(launchUpdateAction).Key("hotfix-launch").OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.run(launchUpdateAction)
					})
				case decision.canRestore || decision.kind == decisionHotfixAskRestore:
					actionButton("暂不启动").Key("hotfix-cancel").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					primaryButton(locRestoreForUpdate).Key("hotfix-restore").OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.runWithSource(locRestoreForUpdate, decision.restoreID)
					})
				default:
					actionButton("取消").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					actionButton("前往" + meta.pageTitle).Key("hotfix-patch").OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.openLoc()
					})
					if decision.canImportBackup || decision.kind == decisionHotfixMissingBackup || decision.kind == decisionCheckTW {
						primaryButton("选择备份并还原").Key("hotfix-external").OnClick(func() {
							defer p.publish()
							p.launchDecision = nil
							p.pickLoc(true, locExternal)
						})
						return
					}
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
		if s.campLabel != "" {
			if s.session != nil {
				s.session.cancel()
			}
			p.tracker = newTracker(p, p.dataDirectory)
			p.settingsOpen = true
			if p.signals != nil {
				p.signals.settingsTab.Set(campTab)
			}
		}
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
