// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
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
			p.status = "打开安装目录失败。"

			p.publish()
		}
	}
}

func (p *panel) confirmWrite(action string) {
	p.promptGameWrite(action, p.run)
}

func (p *panel) promptGameWrite(action string, run func(string)) {
	defer p.publish()
	if !p.canSwitchRegion() {
		return
	}
	switch action {
	case repairGame, updateGame, uninstallGame, locRestore, steamRegister:
		region, directory := p.region, p.directory
		meta := patchMetaFor(region)
		title, confirm := action+"（"+p.regionLabel()+"）", action
		detail := fmt.Sprintf("将逐项核对游戏文件并重新下载缺失或被修改的资源（如已安装%s，会先安全还原本地备份文件）。", meta.pageTitle)
		if action == updateGame {
			detail = fmt.Sprintf("将下载并应用最新客户端更新。若已安装%s，会先安全还原有备份的文件，更新后再重新启用即可。", meta.pageTitle)
		}
		if action == uninstallGame {
			title, confirm = "确认卸载"+p.regionLabel()+"游戏吗？", "确认卸载"
			detail = fmt.Sprintf("将删除下方目录中属于游戏清单的文件（含已%s资源），并清理当前 Windows 用户的游戏配置，清单外的个人文件会保留。卸载后需重新下载游戏。", meta.noun)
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
			if yes && p.region == region && p.directory == directory && p.cancel == nil && (p.window == nil || !p.window.IsDestroyed()) {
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
	p.launcherView()
	t := p.theme(true)
	feature := func(open *ui.Signal[bool], dismiss, draw func()) {
		ui.Show(open, func() {
			p.animatedModal(dismiss, t, func() {
				ui.Column().Style(style.Width(func() float32 { return ctx.Size().Get().Width - 96 }), style.Height(func() float32 { return ctx.Size().Get().Height - 88 }), style.Overflow(style.Clip)).Children(draw)
			})
		})
	}
	feature(v.tools, p.closeTools, p.toolsView)
	feature(v.diagnostics, func() { p.diagnostics = false }, p.diagnosticsView)
	ui.Show(v.settings, p.settingsDialog)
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
	if noyabox.DevBuild {
		// Overlay order follows creation order. Keep the development marker
		// above the current dialog, including a nested confirmation.
		ui.Dynamic(func() {
			v.tools.Get()
			v.settings.Get()
			v.diagnostics.Get()
			v.confirm.Get()
			v.decision.Get()
			v.alert.Get()
			if p.tracker != nil {
				v.dialog.Get()
				v.log.Get()
			}
			ui.Overlay(func() {
				ui.Text("DEV BUILD").Style(style.Position(style.Absolute), style.Left(12), style.Top(6), style.Padding(3, 8, 3, 8), style.Radius(4), style.Background(style.Hex("#202838")), style.TextColor(style.Hex("#ffe09a")), style.FontSize(13), style.FontWeight(style.Bold)).HitTest(func(_, _ float32, _ ui.Rect) bool { return false })
			})
		})
	}
}

func (p *panel) protectedDecisionModal() {
	ctx := ui.Current()
	decision := p.launchDecision
	meta := patchMetaFor(p.region)

	t := p.theme(true)

	title := decision.title
	if title == "" {
		title = meta.regionName + "启动保护"
	}
	p.animatedModal(func() { p.launchDecision = nil }, t, func() {

		ui.Themed(t).Style(style.Width(func() float32 { return min(500, ctx.Size().Get().Width-92) }), style.Gap(14)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text(title).Style(style.FontWeight(style.Bold), style.FontSize(19))
				ui.Spacer()
				ui.Button("×").Label("关闭提示").OnClick(func() { defer p.publish(); p.launchDecision = nil })
			})

			ui.ScrollView().Style(style.MaxHeight(func() float32 { return ctx.Size().Get().Height - 240 }), style.Width(style.Fill)).Children(func() {
				ui.Text(decision.detail).Style(style.Width(style.Fill))
			})
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()

				switch {
				case decision.restored || decision.kind == decisionRestoredReady:
					ui.Button("稍后再启").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					ui.PrimaryButton(launchUpdateAction).OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.run(launchUpdateAction)
					})
				case decision.canRestore || decision.kind == decisionHotfixAskRestore:
					ui.Button("暂不启动").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					ui.PrimaryButton(locRestoreForUpdate).OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.run(locRestoreForUpdate)
					})
				default:
					ui.Button("取消").OnClick(func() { defer p.publish(); p.launchDecision = nil })
					ui.Button("前往" + meta.pageTitle).OnClick(func() {
						defer p.publish()
						p.launchDecision = nil
						p.openLoc()
					})
					ui.PrimaryButton("仍要启动游戏").OnClick(func() {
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
	t := p.theme(true)

	p.animatedModal(dismiss, t, func() {

		ui.Themed(t).Style(style.Width(func() float32 { return min(460, ctx.Size().Get().Width-92) }), style.Gap(14)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
				ui.Text(title).Style(style.FontWeight(style.Bold), style.FontSize(19))
				ui.Spacer()
				ui.Button("×").Label("关闭提示").OnClick(func() { defer p.publish(); answer(false) })
			})

			ui.ScrollView().Style(style.MaxHeight(func() float32 { return ctx.Size().Get().Height - 240 }), style.Width(style.Fill)).Children(func() { ui.Text(body).Style(style.Width(style.Fill)) })
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Spacer()
				if label != "" {
					ui.Button("取消").OnClick(func() { defer p.publish(); answer(false) })
					ui.PrimaryButton(label).OnClick(func() { defer p.publish(); answer(true) })
				} else {
					ui.PrimaryButton("知道了").OnClick(func() { defer p.publish(); answer(false) })
				}
			})
		})
	})

}

func (p *panel) launcherView() {
	t := p.theme(true)
	t.Background, t.Surface, t.Text = style.Hex("#111a2d"), style.Hex("#22304a"), style.Hex("#f4f7ff")
	t.TextMuted = style.Hex("#bdcde4")

	ui.Themed(t).Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(t.Background)).Children(func() {
		// Both layers are positioned so the controls paint above the wallpaper.
		ui.Dynamic(func() { p.signals.wallpaper.Get(); p.wallpaperView() })
		ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Padding(12, 30, 20, 30), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Box().Style(style.Grow(1), style.Height(36)).DragWindow()
				ui.Button(func() string { return patchMetaFor(p.signals.region.Get()).pageTitle }).Key("region-patch").Style(style.Height(34)).OnClick(p.openLoc)
				ui.Button("游戏工具").Key("tools").Style(style.Height(34)).OnClick(func() {
					defer p.publish()
					p.locPage = false
					p.tools = true
					if p.tracker != nil && p.tracker.session == nil {
						p.tracker.start()
					}
				})
				ui.Box().Style(style.Width(8))
				p.captionButtons(t)
			})
			ui.Spacer()
			ui.Dynamic(func() { p.signals.news.Get(); p.newsView(t) })
			ui.Spacer()
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				p.regionSwitcher(t)
				ui.Dynamic(func() { p.signals.launch.Get(); p.launchBar(t) })
			})
		})
	})
}

func (p *panel) captionButtons(t *ui.Theme) {

	ui.Row().Style(style.Height(36), style.Radius(18), style.Overflow(style.Clip), style.Background(t.Surface.Alpha(.88))).Children(func() {
		ui.Button("⚙").Key("settings").Style(style.Width(38), style.Height(36)).Label("设置").Tooltip("设置").OnClick(func() {
			defer p.publish()
			p.settingsOpen = true
		})
		captionButton(t, "minimize", "最小化", false, func() { p.window.Minimize() })
		captionButton(t, "close", "关闭窗口", true, func() { p.window.Close() })
	})
}

func captionButton(t *ui.Theme, key, label string, closeButton bool, action func()) {
	button := ui.ButtonBase().Key(key).Style(style.Width(38), style.Height(36)).Label(label).Tooltip(label).OnClick(action)
	ink := t.Text

	if closeButton {
		button.Style(style.Hover(style.Background(style.Hex("#c42b37")))).OnHover(func(over bool) {
			ink = t.Text
			if over {
				ink = style.Hex("#ffffff")
			}
			button.Repaint()
		})
	} else {
		button.Style(style.Hover(style.Background(t.SurfaceHover)))
	}
	button.Draw(func(painter *ui.Painter, r ui.Rect) {
		x, y := r.X+r.W/2, r.Y+r.H/2
		if closeButton {
			painter.StrokePolyline([][2]float32{{x - 4, y - 4}, {x + 4, y + 4}}, 1.4, ink)
			painter.StrokePolyline([][2]float32{{x - 4, y + 4}, {x + 4, y - 4}}, 1.4, ink)
		} else {
			painter.Line(x-4.5, y, x+4.5, y, 1.4, ink)
		}
	})
}

func (p *panel) newsView(t *ui.Theme) {
	// Each region's banners and news fade in under their own keys, so the
	// previous region's cards leave as the new ones arrive.
	region := string(p.region)
	ui.Column().Style(style.Width(bannerWidth), style.Gap(9)).Children(func() {

		if len(p.banners) != 0 {

			ui.Column().Key("banners-"+region).Style(style.Width(style.Fill), style.Gap(9)).Style(p.slideIn(viewMotion, 0, 8)).Children(func() {
				p.bannerView(t)
				if len(p.banners) > 1 {
					ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Button("‹").Key("prev-banner").Label("上一张活动图").Style(style.Height(24)).OnClick(func() { p.moveBanner(-1) })
						ui.Text(func() string { return fmt.Sprintf("%d / %d", p.signals.slide.Get().index+1, len(p.banners)) }).Style(style.FontSize(12))
						ui.Button("›").Key("next-banner").Label("下一张活动图").Style(style.Height(24)).OnClick(func() { p.moveBanner(1) })
					})
				}
			})
		}

		if len(p.news) != 0 {

			ui.Column().Key("news-"+region).Style(style.Width(style.Fill), style.Gap(2), style.Padding(8, 10, 8, 10), style.Radius(12), style.Background(t.Background.Alpha(.89))).
				Style(p.slideIn(viewMotion, 0, 8)).Children(func() {
				// Tabs wrap onto a second line rather than push past the
				// card, as Japanese category names run longer.
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
					for index, group := range p.news {
						selected := ui.NewMemo(func() bool { return p.signals.newsTab.Get() == index })
						tab := ui.ButtonBase().Key(group.Name).Label(group.Name).AccessSelected(selected).
							Style(style.Height(27), style.MinWidth(0), style.Shrink(1), style.Padding(0, 12, 0, 12), style.Radius(14), style.Align(style.Center),
								style.Hover(style.Background(t.Surface.Alpha(.7))), style.When(selected, style.Background(t.Accent.Alpha(.16)))).
							OnClick(func() { p.newsAt = index; p.signals.newsTab.Set(index) })
						tab.Children(func() {
							ui.Text(group.Name).Style(style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(13), style.TextColor(t.Text), style.When(selected, style.TextColor(t.Accent)))
						})
					}
				})
				groups := p.news
				zone := p.profile().zone
				ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
					ui.For(func() []announcement {
						index := p.signals.newsTab.Get()
						if index < 0 || index >= len(groups) {
							return nil
						}
						rows := groups[index].Rows
						return rows[:min(3, len(rows))]
					}, func(row announcement) string { return row.URL }, func(row announcement) {
						date := row.publishDate(zone)
						link := ui.ButtonBase().Label(row.Title).Description(date).Style(style.Width(style.Fill), style.Height(31), style.Radius(8), style.Justify(style.Start), style.Align(style.Center), style.Gap(8), style.Padding(0, 9, 0, 9), p.slideIn(pageMotion, 10, 0)).
							OnClick(func() { _ = mygo.Shell.OpenExternal(row.URL) })
						link.Style(style.Hover(style.Background(t.Surface.Alpha(.7))))
						link.Children(func() {
							ui.Text(row.Title).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(13), style.TextAlign(style.Start))
							ui.Text(date).Style(style.Width(72), style.NoShrink(true), style.SingleLine(true), style.FontSize(12), style.TextAlign(style.End), style.TextColor(t.TextMuted), style.FontFeatures("tnum"))
						})
					})
				})
			})
		}
	})
}

func (p *panel) launchBar(t *ui.Theme) {

	ui.Column().Style(style.Width(style.Fill), style.Background(t.Background.Alpha(.91)), style.Radius(16), style.Padding(16, 18, 14, 18), style.Gap(10)).Children(func() {

		if p.cancel != nil {
			ui.ProgressBar(p.signals.fraction).Label(p.signals.phase).Style(style.Width(style.Fill))
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Overflow(style.Clip), style.Gap(4)).Children(func() {
				ui.Text("星塔旅人 · "+p.regionLabel()).Style(style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(18), style.FontWeight(style.Bold))
				version := "尚未选择游戏目录"
				switch {
				case p.version != "" && p.latest != "":
					version = fmt.Sprintf("本地 %s  ·  最新 %s", p.version, p.latest)
				case p.version != "":
					version = "本地 " + p.version
				case p.directory != "":
					version = p.directory
				}

				ui.Text(launchBarLine(version)).Style(style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(12), style.TextColor(t.TextMuted))

				ui.Show(func() bool { return p.signals.status.Get() != "" }, func() {
					ui.Text(p.signals.status).Style(style.Width(style.Fill), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(13))
				})
			})

			if p.cancel != nil {
				if p.action == uninstallGame {
					return
				}
				label := "取消操作"
				if p.action == installGame || p.action == repairGame || p.action == updateGame {
					label = "暂停"
				}
				ui.Button(label).Key("cancel").Style(style.NoShrink(true), style.Height(42)).OnClick(p.cancel)
				return
			}
			label, action := p.nextAction()
			ui.PrimaryButton(label).Key("launch").Style(style.MinWidth(140), style.NoShrink(true), style.Height(44)).OnClick(func() {
				defer p.publish()
				switch {
				case action == "":
					p.choose()
				case action == uninstallGame:
					p.confirmWrite(action)
				case p.pending != "":
					p.run(action)
				default:
					p.confirmWrite(action)
				}
			})
			ui.MenuButton("更多操作", p.actions).Style(style.NoShrink(true), style.Height(44))
		})
	})
}

func (p *panel) actions(menu *ui.Menu) {
	menu.Item("检查更新").Disabled(p.checking || p.toolboxChecking).OnClick(func() {
		defer p.publish()
		p.checkUpdates(true)
	})
	menu.Item("选择安装目录").OnClick(func() {
		defer p.publish()
		p.choose()
	})
	menu.Item("打开游戏目录").Disabled(!p.folderExists).OnClick(func() {
		defer p.publish()
		p.openFolder()
	})
	menu.Item("创建" + p.regionLabel() + "桌面快捷方式").Disabled(p.version == "" || p.pending != "").OnClick(func() {
		defer p.publish()
		p.run(shortcutGame)
	})
	menu.Item("星塔旅人" + p.regionLabel() + "官网").OnClick(func() {
		defer p.publish()
		_ = mygo.Shell.OpenExternal(p.profile().site)
	})
	menu.Separator()
	for _, action := range []string{directGame, steamGame, steamRegister} {
		menu.Item(action).Disabled(p.version == "" || p.pending != "").OnClick(func() {
			defer p.publish()
			p.confirmWrite(action)
		})
	}
	menu.Item(verifyGame).Disabled(p.version == "" || p.pending != "").OnClick(func() {
		defer p.publish()
		p.run(verifyGame)
	})
	menu.Item(repairGame).Disabled(!p.installed || p.pending != "").OnClick(func() {
		defer p.publish()
		p.confirmWrite(repairGame)
	})
	menu.Item(uninstallGame).Disabled(p.version == "" || p.pending != "").OnClick(func() {
		defer p.publish()
		p.confirmWrite(uninstallGame)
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

// toolsView lays the game tools out as a navigation rail beside the open page,
// whose header keeps clear of the window controls.
func (p *panel) toolsView() {
	t := trackerTheme(p.theme(true))

	ui.Themed(&t).Style(style.Width(style.Fill), style.Height(style.Fill), style.Direction(style.Horizontal), style.Background(t.Background)).Children(func() {
		ui.Dynamic(func() { p.signals.nav.Get(); p.trackerRail() })
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Padding(14, 22, 16, 22), style.Gap(14)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Height(40), style.Align(style.Center), style.Gap(12)).Children(func() {

				ui.Dynamic(func() {
					p.signals.nav.Get()
					if p.locPage {
						ui.Text(patchMetaFor(p.region).pageTitle).Style(style.FontSize(22), style.FontWeight(style.Bold))
					} else {
						p.trackerTitle()
					}
				})
				ui.Box().Style(style.Grow(1), style.Height(40)).DragWindow()
				ui.Button("×").Label("关闭游戏工具").OnClick(p.closeTools)
			})
			ui.Show(p.signals.locPage, p.locView, func() { ui.Dynamic(func() { p.signals.nav.Get(); p.trackerView() }) })
		})
	})
}

func (p *panel) settingsDialog() {
	ctx := ui.Current()
	t := p.theme(true)
	line := paletteOf(t).line

	region := p.regionLabel()
	section := func(title string, body func()) {

		ui.Column().Style(style.Width(style.Fill), style.Padding(14, 18, 14, 18), style.Radius(14), style.BorderWidth(1), style.BorderColor(line), style.Gap(10)).Children(func() {
			ui.Text(title).Style(style.FontWeight(style.Bold))
			body()
		})
	}
	choice := func(title string, menu func() ui.Element) {

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(10, 18, 10, 18), style.Radius(14), style.BorderWidth(1), style.BorderColor(line), style.Gap(12)).Children(func() {
			ui.Text(title).Style(style.FontWeight(style.Bold))
			ui.Spacer()
			menu().Style(style.Width(170))
		})
	}
	p.animatedModal(func() { p.settingsOpen = false }, t, func() {

		ui.Themed(t).Style(style.Width(func() float32 { return min(640, ctx.Size().Get().Width-92) }), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(noyabox.NameZH+"设置").Style(style.FontWeight(style.Bold), style.FontSize(22))
				ui.Text(noyabox.NameEN+" · "+noyabox.NameJA).Style(style.FontSize(13), style.TextColor(t.TextMuted))
				ui.Spacer()
				ui.Button("本地诊断").Key("diagnostics").OnClick(func() {
					defer p.publish()
					p.settingsOpen = false
					p.diagnostics = true
				})
				ui.Button("×").Key("dismiss").Label("关闭设置").OnClick(func() {
					defer p.publish()
					p.settingsOpen = false
				})
			})

			ui.ScrollView().Key("settings-body").Style(style.Width(style.Fill), style.MaxHeight(func() float32 { return ctx.Size().Get().Height - 154 })).Children(func() {
				ui.Dynamic(func() {
					p.signals.options.Get()
					busy := p.cancel != nil
					ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
						// The directory and maintenance sections act on the region chosen
						// on the launcher; the choices below them apply to both regions.
						section(region+" · 游戏目录", func() {
							directory := "尚未选择" + region + "游戏目录"
							if p.directory != "" {
								directory = p.directory
							}

							ui.Text(directory).Style(style.Width(style.Fill), style.FontSize(13), style.TextColor(t.TextMuted))
							ui.Row().Style(style.Gap(8)).Children(func() {
								ui.Button("选择目录").Key("directory").Disabled(busy).OnClick(p.choose)
								ui.Button("打开目录").Key("open").Disabled(!p.folderExists).OnClick(p.openFolder)
								ui.Button(shortcutGame).Key("shortcut").Disabled(busy || p.version == "" || p.pending != "").OnClick(func() { defer p.publish(); p.run(shortcutGame) })
							})
						})
						section(region+" · 更新与维护", func() {
							ui.Row().Style(style.Gap(8)).Children(func() {
								ui.Button("检查更新").Key("update").Disabled(busy || p.checking || p.toolboxChecking).OnClick(func() { defer p.publish(); p.checkUpdates(true) })
								ui.Button(verifyGame).Key("verify").Disabled(busy || p.version == "" || p.pending != "").OnClick(func() { defer p.publish(); p.run(verifyGame) })
								ui.Button(repairGame).Key("repair").Disabled(busy || !p.installed || p.pending != "").OnClick(func() { defer p.publish(); p.confirmWrite(repairGame) })
								ui.Button(uninstallGame).Key("uninstall").Disabled(busy || p.version == "" || p.pending != "").OnClick(func() { defer p.publish(); p.confirmWrite(uninstallGame) })
							})

							if p.gameUpdate != "" {
								ui.Text(p.gameUpdate).Style(style.FontSize(13))
							}

							if p.toolboxUpdate != "" {
								ui.Text(p.toolboxUpdate).Style(style.FontSize(13))
							}

							if p.releaseURL != "" {
								ui.Button("打开工具箱发布页").Key("release").OnClick(func() {
									defer p.publish()
									if err := mygo.Shell.OpenExternal(p.releaseURL); err != nil {
										p.status = "无法打开工具箱发布页。"
									}
								})
							}
						})

						ui.Text("通用设置 · 国服与日服共用").Style(style.FontSize(12), style.TextColor(t.TextMuted), style.Padding(4, 4, 0, 4))
						choice("下载限速", func() ui.Element {
							return ui.MenuButton(speedLabel(p.rateLimit), func(menu *ui.Menu) {
								for _, limit := range []int{0, 1, 5, 10, 25, 50} {

									menu.Item(speedLabel(limit)).Checked(p.rateLimit == limit).OnClick(func() {
										defer p.publish()
										p.rateLimit = limit
										if err := os.WriteFile(p.rateFile, []byte(strconv.Itoa(limit)), 0600); err != nil {
											p.status = "无法保存限速设置，当前设置仍可使用。"
										}
									})
								}
							}).Label("下载限速，当前" + speedLabel(p.rateLimit)).Disabled(busy)
						})
						choice("启动方式", func() ui.Element {
							return ui.MenuButton(launchModeLabel(p.launchMode), func(menu *ui.Menu) {
								for _, mode := range []string{"direct", "steam"} {

									menu.Item(launchModeLabel(mode)).Checked(mode == p.launchMode).OnClick(func() {
										defer p.publish()
										p.launchMode = mode
										if err := saveLaunchMode(p.dataDirectory, mode); err != nil {
											p.status = "无法保存启动方式，当前设置仍可使用。"
										}
									})
								}
							}).Label("启动方式，当前" + launchModeLabel(p.launchMode)).Disabled(busy)
						})
						choice("启动前校验", func() ui.Element {
							return ui.MenuButton(checkLabel(p.launchCheck), func(menu *ui.Menu) {
								for _, mode := range []string{"", remoteCheck, executableCheck} {

									menu.Item(checkLabel(mode)).Checked(p.launchCheck == mode).OnClick(func() {
										defer p.publish()
										p.launchCheck = mode
										if err := os.WriteFile(p.checkFile, []byte(mode), 0600); err != nil {
											p.status = "无法保存启动校验设置，当前设置仍可使用。"
										}
									})
								}
							}).Label("启动前校验，当前" + checkLabel(p.launchCheck)).Disabled(busy)
						})

						ui.Show(func() bool { return p.signals.status.Get() != "" }, func() {
							ui.Text(p.signals.status).Style(style.Width(style.Fill), style.FontSize(13), style.TextColor(t.TextMuted))
						})

						if busy && p.action == uninstallGame {
							ui.ProgressBar(p.signals.fraction).Label("正在卸载" + region + "游戏").Style(style.Width(style.Fill))
						}
					})
				})
			})
		})
	})
}
