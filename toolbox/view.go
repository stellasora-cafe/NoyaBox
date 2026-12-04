// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	portable "github.com/stellasora-cafe/ss-cafe-tool"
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
		p.window.Invalidate()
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
			p.window.Invalidate()
		}
	}
}

func (p *panel) confirmWrite(action string) {
	p.promptGameWrite(action, p.run)
}

func (p *panel) promptGameWrite(action string, run func(string)) {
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

func (p *panel) view(ctx *ui.Context) {
	ctx.SetMenuPresentation(ui.PopoverMenus)
	p.launcherView(ctx)
	t := p.theme(true)
	w, h := ctx.Size()
	feature := func(key string, open *bool, draw func(*ui.Context)) {
		p.animatedModal(ctx.Key(key), open, t, func() {
			ui.Column(ctx).Size(w-96, h-88).Clip().Children(func() { draw(ctx) })
		})
	}
	wasOpen := p.tools
	feature("tools-overlay", &p.tools, p.toolsView)
	if wasOpen && !p.tools {
		p.closeTools()
	}
	feature("diagnostics-overlay", &p.diagnostics, p.diagnosticsView)
	p.settingsDialog(ctx)
	if p.launchDecision != nil {
		p.protectedDecisionModal(ctx.Key("protected-decision"))
	}
	if p.confirmingWrite {
		p.messageModal(ctx.Key("confirm-write"), p.writeTitle, p.writeDetail, p.writeLabel, p.answerWrite)
	}
	if p.alertTitle != "" {
		p.messageModal(ctx.Key("host-alert"), p.alertTitle, p.alertMessage, "", func(bool) { p.alertTitle = "" })
	}
	if portable.DevBuild {
		ui.Overlay(ctx, func() {
			ui.Text(ctx, "DEV BUILD").Absolute().Left(12).Top(6).Padding(3, 8, 3, 8).
				Radius(4).Background(ui.Hex("#202838")).TextColor(ui.Hex("#ffe09a")).
				FontSize(13).Bold().HitTest(func(_, _ float32, _ ui.Rect) bool { return false })
		})
	}
}

func (p *panel) protectedDecisionModal(ctx *ui.Context) {
	decision := p.launchDecision
	meta := patchMetaFor(p.region)
	open := true
	t := p.theme(true)
	w, h := ctx.Size()
	title := decision.title
	if title == "" {
		title = meta.regionName + "启动保护"
	}
	p.animatedModal(ctx, &open, t, func() {
		ui.Themed(ctx, t).Width(min(500, w-92)).Gap(14).Children(func() {
			ui.Row(ctx).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(ctx, title).Bold().FontSize(19)
				ui.Spacer(ctx)
				ui.Button(ctx, "×").Label("关闭提示").OnClick(func() { p.launchDecision = nil })
			})
			ui.Scroll(ctx).MaxHeight(h - 240).FillWidth().Children(func() {
				ui.Text(ctx, decision.detail).FillWidth()
			})
			ui.Row(ctx).FillWidth().Gap(8).Children(func() {
				ui.Spacer(ctx)
				switch {
				case decision.restored || decision.kind == decisionRestoredReady:
					ui.Button(ctx, "稍后再启").OnClick(func() { p.launchDecision = nil })
					ui.PrimaryButton(ctx, launchUpdateAction).OnClick(func() {
						p.launchDecision = nil
						p.run(launchUpdateAction)
					})
				case decision.canRestore || decision.kind == decisionHotfixAskRestore:
					ui.Button(ctx, "暂不启动").OnClick(func() { p.launchDecision = nil })
					ui.PrimaryButton(ctx, locRestoreForUpdate).OnClick(func() {
						p.launchDecision = nil
						p.run(locRestoreForUpdate)
					})
				default:
					ui.Button(ctx, "取消").OnClick(func() { p.launchDecision = nil })
					ui.Button(ctx, "前往"+meta.pageTitle).OnClick(func() {
						p.launchDecision = nil
						p.openLoc()
					})
					ui.PrimaryButton(ctx, "仍要启动游戏").OnClick(func() {
						p.launchDecision = nil
						p.run(launchUpdateAction)
					})
				}
			})
		})
	})
	if !open {
		p.launchDecision = nil
	}
}
func (p *panel) closeTools() {
	p.tools, p.locPage = false, false
	p.stopLocRefresh()
	if s := p.tracker; s != nil {
		s.modal, s.confirm, s.logOpen = "", false, false
	}
}

func (p *panel) messageModal(ctx *ui.Context, title, body, label string, answer func(bool)) {
	open := true
	t := p.theme(true)
	w, h := ctx.Size()
	p.animatedModal(ctx, &open, t, func() {
		ui.Themed(ctx, t).Width(min(460, w-92)).Gap(14).Children(func() {
			ui.Row(ctx).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(ctx, title).Bold().FontSize(19)
				ui.Spacer(ctx)
				ui.Button(ctx, "×").Label("关闭提示").OnClick(func() { answer(false) })
			})
			ui.Scroll(ctx).MaxHeight(h - 240).FillWidth().Children(func() { ui.Text(ctx, body).FillWidth() })
			ui.Row(ctx).FillWidth().Gap(8).Children(func() {
				ui.Spacer(ctx)
				if label != "" {
					ui.Button(ctx, "取消").OnClick(func() { answer(false) })
					ui.PrimaryButton(ctx, label).OnClick(func() { answer(true) })
				} else {
					ui.PrimaryButton(ctx, "知道了").OnClick(func() { answer(false) })
				}
			})
		})
	})
	if !open && label == "" {
		answer(false)
	}
}

func (p *panel) launcherView(ctx *ui.Context) {
	t := p.theme(true)
	t.Background, t.Surface, t.Text = ui.Hex("#111a2d"), ui.Hex("#22304a"), ui.Hex("#f4f7ff")
	t.TextMuted = ui.Hex("#bdcde4")
	ui.Themed(ctx, t).Fill().Background(t.Background).Children(func() {
		// Both layers are positioned so the controls paint above the wallpaper.
		p.wallpaperView(ctx)
		ui.Column(ctx).Absolute().Left(0).Top(0).Right(0).Bottom(0).Padding(12, 30, 20, 30).Gap(12).Children(func() {
			ui.Row(ctx).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Box(ctx).Grow(1).Height(36).DragWindow()
				ui.Button(ctx.Key("region-patch"), patchMetaFor(p.region).pageTitle).Height(34).OnClick(p.openLoc)
				ui.Button(ctx.Key("tools"), "游戏工具").Height(34).OnClick(func() {
					p.locPage = false
					p.tools = true
					if p.tracker != nil && p.tracker.session == nil {
						p.tracker.start()
					}
				})
				ui.Box(ctx).Width(8)
				p.captionButtons(ctx, t)
			})
			ui.Spacer(ctx)
			p.newsView(ctx, t)
			ui.Spacer(ctx)
			ui.Column(ctx).FillWidth().Gap(8).Children(func() {
				p.regionSwitcher(ctx, t)
				p.launchBar(ctx, t)
			})
		})
	})
}

func (p *panel) captionButtons(ctx *ui.Context, t *ui.Theme) {
	ui.Row(ctx).Height(36).Radius(18).Clip().Background(t.Surface.Alpha(.88)).Children(func() {
		ui.Button(ctx.Key("settings"), "⚙").Size(38, 36).Label("设置").Tooltip("设置").OnClick(func() {
			p.settingsOpen = true
		})
		captionButton(ctx, t, "minimize", "最小化", false, func() { p.window.Minimize() })
		captionButton(ctx, t, "close", "关闭窗口", true, func() { p.window.Close() })
	})
}

func captionButton(ctx *ui.Context, t *ui.Theme, key, label string, closeButton bool, action func()) {
	button := ui.ButtonBase(ctx.Key(key)).Size(38, 36).Label(label).Tooltip(label).OnClick(action)
	ink := t.Text
	if button.Hovered() {
		if closeButton {
			button.Background(ui.Hex("#c42b37"))
			ink = ui.Hex("#ffffff")
		} else {
			button.Background(t.SurfaceHover)
		}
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

func (p *panel) newsView(ctx *ui.Context, t *ui.Theme) {
	// Each region's banners and news fade in under their own keys, so the
	// previous region's cards leave as the new ones arrive.
	region := string(p.region)
	ui.Column(ctx).Width(bannerWidth).Gap(9).Children(func() {
		if len(p.banners) != 0 {
			ui.Column(ctx.Key("banners-" + region)).FillWidth().Gap(9).Transition(p.slideIn(viewMotion, 0, 8)).Children(func() {
				p.bannerView(ctx, t)
				if len(p.banners) > 1 {
					ui.Row(ctx).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Button(ctx.Key("prev-banner"), "‹").Label("上一张活动图").Height(24).OnClick(func() { p.moveBanner(-1) })
						ui.Text(ctx, fmt.Sprintf("%d / %d", p.carousel.index+1, len(p.banners))).FontSize(12)
						ui.Button(ctx.Key("next-banner"), "›").Label("下一张活动图").Height(24).OnClick(func() { p.moveBanner(1) })
					})
				}
			})
		}
		if len(p.news) != 0 {
			ui.Column(ctx.Key("news-"+region)).FillWidth().Gap(2).Padding(8, 10, 8, 10).Radius(12).Background(t.Background.Alpha(.89)).
				Transition(p.slideIn(viewMotion, 0, 8)).Children(func() {
				// Tabs wrap onto a second line rather than push past the
				// card, as Japanese category names run longer.
				ui.Row(ctx).FillWidth().Wrap().Gap(6).Children(func() {
					for index, group := range p.news {
						selected := index == p.newsAt
						tab := ui.ButtonBase(ctx.Key(group.Name)).Label(group.Name).AccessSelected(selected).
							Height(27).MinWidth(0).Shrink(1).Padding(0, 12, 0, 12).Radius(14).AlignItems(ui.Center).
							OnClick(func() {
								p.newsAt = index
								p.window.Invalidate()
							})
						ink := t.Text
						switch {
						case selected:
							tab.Background(t.Accent.Alpha(.16))
							ink = t.Accent
						case tab.Hovered():
							tab.Background(t.Surface.Alpha(.7))
						}
						tab.Children(func() {
							ui.Text(ctx, group.Name).MinWidth(0).SingleLine().Ellipsis("…").FontSize(13).TextColor(ink)
						})
					}
				})
				rows := p.news[p.newsAt].Rows
				ui.Column(ctx.Key(p.newsAt)).FillWidth().Gap(2).Transition(p.slideIn(pageMotion, 10, 0)).Children(func() {
					p.newsRows(ctx, t, rows)
				})
			})
		}
	})
}

func (p *panel) newsRows(ctx *ui.Context, t *ui.Theme, rows []announcement) {
	for _, row := range rows[:min(3, len(rows))] {
		date := row.publishDate(p.profile().zone)
		link := ui.ButtonBase(ctx.Key(row.URL)).Label(row.Title).Description(date).FillWidth().Height(31).Radius(8).
			Justify(ui.Start).AlignItems(ui.Center).Gap(8).Padding(0, 9, 0, 9).
			OnClick(func() { _ = mygo.Shell.OpenExternal(row.URL) })
		if link.Hovered() {
			link.Background(t.Surface.Alpha(.7))
		}
		link.Children(func() {
			ui.Text(ctx, row.Title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(13).TextAlign(ui.Start)
			ui.Text(ctx, date).Width(72).Shrink(0).SingleLine().FontSize(12).TextAlign(ui.End).TextColor(t.TextMuted).FontFeatures("tnum")
		})
	}
}

func (p *panel) launchBar(ctx *ui.Context, t *ui.Theme) {
	ui.Column(ctx).FillWidth().Background(t.Background.Alpha(.91)).Radius(16).Padding(16, 18, 14, 18).Gap(10).Children(func() {
		if p.cancel != nil {
			ui.Progress(ctx, p.fraction).Label(launchBarLine(p.phase)).FillWidth()
		}
		ui.Row(ctx).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Column(ctx).Grow(1).Basis(0).MinWidth(0).Clip().Gap(4).Children(func() {
				ui.Text(ctx, "星塔旅人 · "+p.regionLabel()).FillWidth().SingleLine().Ellipsis("…").FontSize(18).Bold()
				version := "尚未选择游戏目录"
				switch {
				case p.version != "" && p.latest != "":
					version = fmt.Sprintf("本地 %s  ·  最新 %s", p.version, p.latest)
				case p.version != "":
					version = "本地 " + p.version
				case p.directory != "":
					version = p.directory
				}
				ui.Text(ctx, launchBarLine(version)).FillWidth().SingleLine().Ellipsis("…").FontSize(12).TextColor(t.TextMuted)
				if p.status != "" {
					ui.Text(ctx, launchBarLine(p.status+p.speed)).FillWidth().SingleLine().Ellipsis("…").FontSize(13)
				}
			})
			if p.cancel != nil {
				if p.action == uninstallGame {
					return
				}
				label := "取消操作"
				if p.action == installGame || p.action == repairGame || p.action == updateGame {
					label = "暂停"
				}
				ui.Button(ctx.Key("cancel"), label).Shrink(0).Height(42).OnClick(p.cancel)
				return
			}
			label, action := p.nextAction()
			ui.PrimaryButton(ctx.Key("launch"), label).MinWidth(140).Shrink(0).Height(44).OnClick(func() {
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
			ui.MenuButton(ctx, "更多操作", p.actions).Shrink(0).Height(44)
		})
	})
}

func (p *panel) actions(menu *ui.Menu) {
	if menu.Item("检查更新").Disabled(p.checking || p.toolboxChecking).Chosen() {
		p.checkUpdates(true)
	}
	if menu.Item("选择安装目录").Chosen() {
		p.choose()
	}
	if menu.Item("打开游戏目录").Disabled(!p.folderExists).Chosen() {
		p.openFolder()
	}
	if menu.Item("创建" + p.regionLabel() + "桌面快捷方式").Disabled(p.version == "" || p.pending != "").Chosen() {
		p.run(shortcutGame)
	}
	if menu.Item("星塔旅人" + p.regionLabel() + "官网").Chosen() {
		_ = mygo.Shell.OpenExternal(p.profile().site)
	}
	menu.Separator()
	for _, action := range []string{directGame, steamGame, steamRegister} {
		if menu.Item(action).Disabled(p.version == "" || p.pending != "").Chosen() {
			p.confirmWrite(action)
		}
	}
	if menu.Item(verifyGame).Disabled(p.version == "" || p.pending != "").Chosen() {
		p.run(verifyGame)
	}
	if menu.Item(repairGame).Disabled(!p.installed || p.pending != "").Chosen() {
		p.confirmWrite(repairGame)
	}
	if menu.Item(uninstallGame).Disabled(p.version == "" || p.pending != "").Chosen() {
		p.confirmWrite(uninstallGame)
	}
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
func (p *panel) toolsView(ctx *ui.Context) {
	t := trackerTheme(p.theme(true))
	ui.Themed(ctx, &t).Fill().Row().Background(t.Background).Children(func() {
		p.trackerRail(ctx)
		ui.Column(ctx).Grow(1).MinWidth(0).FillHeight().Padding(14, 22, 16, 22).Gap(14).Children(func() {
			ui.Row(ctx).FillWidth().Height(40).AlignItems(ui.Center).Gap(12).Children(func() {
				if p.locPage {
					ui.Text(ctx, patchMetaFor(p.region).pageTitle).FontSize(22).Bold()
				} else {
					p.trackerTitle(ctx)
				}
				ui.Box(ctx).Grow(1).Height(40).DragWindow()
				ui.Button(ctx, "×").Label("关闭游戏工具").OnClick(p.closeTools)
			})
			if p.locPage {
				p.locView(ctx)
			} else {
				p.trackerView(ctx)
			}
		})
	})
}

func (p *panel) settingsDialog(ctx *ui.Context) {
	t := p.theme(true)
	line := paletteOf(t).line
	busy := p.cancel != nil
	region := p.regionLabel()
	section := func(title string, body func()) {
		ui.Column(ctx).FillWidth().Padding(14, 18, 14, 18).Radius(14).Border(1, line).Gap(10).Children(func() {
			ui.Text(ctx, title).Bold()
			body()
		})
	}
	choice := func(title string, menu func() ui.Element) {
		ui.Row(ctx).FillWidth().AlignItems(ui.Center).Padding(10, 18, 10, 18).Radius(14).Border(1, line).Gap(12).Children(func() {
			ui.Text(ctx, title).Bold()
			ui.Spacer(ctx)
			menu().Width(170)
		})
	}
	p.animatedModal(ctx, &p.settingsOpen, t, func() {
		w, h := ctx.Size()
		ui.Themed(ctx, t).Width(min(640, w-92)).Gap(12).Children(func() {
			ui.Row(ctx).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(ctx, "启动器设置").Bold().FontSize(22)
				ui.Spacer(ctx)
				ui.Button(ctx.Key("diagnostics"), "本地诊断").OnClick(func() {
					p.settingsOpen = false
					p.diagnostics = true
				})
				ui.Button(ctx.Key("dismiss"), "×").Label("关闭设置").OnClick(func() {
					p.settingsOpen = false
				})
			})
			ui.Scroll(ctx.Key("settings-body")).FillWidth().MaxHeight(h - 154).Children(func() {
				ui.Column(ctx).FillWidth().Gap(12).Children(func() {
					// The directory and maintenance sections act on the region chosen
					// on the launcher; the choices below them apply to both regions.
					section(region+" · 游戏目录", func() {
						directory := "尚未选择" + region + "游戏目录"
						if p.directory != "" {
							directory = p.directory
						}
						ui.Text(ctx, directory).FillWidth().FontSize(13).TextColor(t.TextMuted)
						ui.Row(ctx).Gap(8).Children(func() {
							ui.Button(ctx.Key("directory"), "选择目录").Disabled(busy).OnClick(p.choose)
							ui.Button(ctx.Key("open"), "打开目录").Disabled(!p.folderExists).OnClick(p.openFolder)
							ui.Button(ctx.Key("shortcut"), shortcutGame).Disabled(busy || p.version == "" || p.pending != "").OnClick(func() { p.run(shortcutGame) })
						})
					})
					section(region+" · 更新与维护", func() {
						ui.Row(ctx).Gap(8).Children(func() {
							ui.Button(ctx.Key("update"), "检查更新").Disabled(busy || p.checking || p.toolboxChecking).OnClick(func() { p.checkUpdates(true) })
							ui.Button(ctx.Key("verify"), verifyGame).Disabled(busy || p.version == "" || p.pending != "").OnClick(func() { p.run(verifyGame) })
							ui.Button(ctx.Key("repair"), repairGame).Disabled(busy || !p.installed || p.pending != "").OnClick(func() { p.confirmWrite(repairGame) })
							ui.Button(ctx.Key("uninstall"), uninstallGame).Disabled(busy || p.version == "" || p.pending != "").OnClick(func() { p.confirmWrite(uninstallGame) })
						})
						if p.gameUpdate != "" {
							ui.Text(ctx, p.gameUpdate).FontSize(13)
						}
						if p.toolboxUpdate != "" {
							ui.Text(ctx, p.toolboxUpdate).FontSize(13)
						}
						if p.releaseURL != "" {
							ui.Button(ctx.Key("release"), "打开工具箱发布页").OnClick(func() {
								if err := mygo.Shell.OpenExternal(p.releaseURL); err != nil {
									p.status = "无法打开工具箱发布页。"
									p.window.Invalidate()
								}
							})
						}
					})
					ui.Text(ctx, "通用设置 · 国服与日服共用").FontSize(12).TextColor(t.TextMuted).Padding(4, 4, 0, 4)
					choice("下载限速", func() ui.Element {
						return ui.MenuButton(ctx, speedLabel(p.rateLimit), func(menu *ui.Menu) {
							for _, limit := range []int{0, 1, 5, 10, 25, 50} {
								if menu.Item(speedLabel(limit)).Checked(p.rateLimit == limit).Chosen() {
									p.rateLimit = limit
									if err := os.WriteFile(p.rateFile, []byte(strconv.Itoa(limit)), 0600); err != nil {
										p.status = "无法保存限速设置，当前设置仍可使用。"
									}
									p.window.Invalidate()
								}
							}
						}).Label("下载限速，当前" + speedLabel(p.rateLimit)).Disabled(busy)
					})
					choice("启动方式", func() ui.Element {
						return ui.MenuButton(ctx, launchModeLabel(p.launchMode), func(menu *ui.Menu) {
							for _, mode := range []string{"direct", "steam"} {
								if menu.Item(launchModeLabel(mode)).Checked(mode == p.launchMode).Chosen() {
									p.launchMode = mode
									if err := saveLaunchMode(p.dataDirectory, mode); err != nil {
										p.status = "无法保存启动方式，当前设置仍可使用。"
									}
									p.window.Invalidate()
								}
							}
						}).Label("启动方式，当前" + launchModeLabel(p.launchMode)).Disabled(busy)
					})
					choice("启动前校验", func() ui.Element {
						return ui.MenuButton(ctx, checkLabel(p.launchCheck), func(menu *ui.Menu) {
							for _, mode := range []string{"", remoteCheck, executableCheck} {
								if menu.Item(checkLabel(mode)).Checked(p.launchCheck == mode).Chosen() {
									p.launchCheck = mode
									if err := os.WriteFile(p.checkFile, []byte(mode), 0600); err != nil {
										p.status = "无法保存启动校验设置，当前设置仍可使用。"
									}
									p.window.Invalidate()
								}
							}
						}).Label("启动前校验，当前" + checkLabel(p.launchCheck)).Disabled(busy)
					})
					if p.status != "" {
						ui.Text(ctx, p.status).FillWidth().FontSize(13).TextColor(t.TextMuted)
					}
					if busy && p.action == uninstallGame {
						ui.Progress(ctx, p.fraction).Label("正在卸载" + region + "游戏").FillWidth()
					}
				})
			})
		})
	})
}
