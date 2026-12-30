// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

const dockWidth = 456
const toolbarHeight = 50

func (p *panel) launcherView() {
	t, v, c := p.skin(), p.signals, ui.Current()
	inset := func() float32 { return max(16, min(38, c.Size().Get().Width*.022)) }
	compact := ui.NewMemo(func() bool {
		size := c.Size().Get()
		return size.Width < 1110 || size.Height < 610
	})
	expanded := ui.NewSignal(false)
	ui.Watch(compact.Get, func(small, prev bool) { expanded.Set(false) })
	ui.Themed(t).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(t.Background)).Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0)).Draw(func(canvas *ui.Painter, r ui.Rect) { drawSky(canvas, r, t) })
		ui.Dynamic(func() { v.wallpaper.Get(); p.wallpaperView() })
		p.launcherGlass(t)
		p.titleBar(t, compact.Get, expanded)
		ui.Show(func() bool { return !v.secondary() }, func() {
			ui.Row().Style(s.Position(s.Absolute), s.Left(inset), s.Bottom(inset), s.Gap(12), s.Align(s.End), p.dockMotion()).Children(func() {
				ui.Column().Style(s.Width(dockWidth), s.Gap(10)).Children(func() {
					p.dockControls(t)
					p.launchCard(t, p.startPrimary)
				})
			})
			ui.Show(func() bool { return !compact.Get() && !v.appearance.Get().HideNews }, func() {
				ui.Column().Style(s.Position(s.Absolute), s.Right(inset), s.Bottom(inset), s.Width(bannerWidth+20), p.reveal(0, 48, 0)).Children(func() {
					ui.Dynamic(func() { v.news.Get(); p.newsView(t, false) })
				})
			})
			ui.Show(func() bool { return compact.Get() && expanded.Get() }, func() {
				p.glassDialog(func() { expanded.Set(false) }, t, 10, func() {
					ui.Column().Style(s.Width(bannerWidth+20), s.Gap(4)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 6, 0, 12)).Children(func() {
							ui.Text(func() string { return v.region.Get().profile().label + "资讯" }).Style(s.FontWeight(s.Bold), s.FontSize(16))
							ui.Spacer()
							iconButton(iconClose, "收起资讯").Key("dismiss-news").OnClick(func() { expanded.Set(false) })
						})
						ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(func() float32 { return c.Size().Get().Height - 106 })).Children(func() {
							ui.Dynamic(func() { v.news.Get(); p.newsView(t, true) })
						})
					})
				})
			})
		})
		p.secondaryPages(t)
		p.actionNoticeView(t)
	})
}

// The secondary pages share one uninterrupted pane from the top of the
// window to the bottom. Only the home screen has a distinct title surface.
func (p *panel) launcherGlass(t *ui.Theme) {
	v := p.signals
	page := func() float32 {
		if v.secondary() {
			return 1
		}
		return 0
	}
	if p.animated() {
		page = ui.AnimateTo(page, ui.Animation{Duration: workspaceMotion * 3 / 4, Ease: easeOutCubic, NonMotion: true}).Get
	}
	top := s.Of(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0))
	ui.Box().Style(top, s.Bottom(0)).MaterialFunc(func() ui.Material {
		return workspaceGlass(t, page())
	})
	ui.Box().Style(top, s.Height(toolbarHeight), s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(func() s.Color { return t.Text.Alpha(.08 * (1 - page())) })).MaterialFunc(func() ui.Material {
		return titleBarGlass(t, v.titleHover.Get(), page())
	})
}

func (p *panel) titleBar(t *ui.Theme, compact func() bool, expanded *ui.Signal[bool]) {
	v := p.signals
	hover, press := titleBarInput(v.titleHover, p.titleDragState)
	ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Height(toolbarHeight), s.Padding(0, 10, 0, 16), s.Align(s.Center)).OnHover(hover).Children(func() {
		ui.Row().Style(s.Grow(1), s.Height(s.Fill), s.Align(s.Center), s.Gap(10)).DragWindow().ObserveInput(press).Children(func() {
			ui.Box().Style(s.Width(34), s.Height(34)).Draw(drawBadge)
			ui.Text(noyabox.NameZH).Style(s.FontWeight(s.Bold), s.FontSize(16))
			ui.Text(noyabox.NameEN).Style(s.FontWeight(s.Medium), s.FontSize(13), s.TextColor(t.TextMuted))
			if noyabox.DevBuild {
				ui.Text("DEV BUILD").Style(s.FontSize(10), s.FontWeight(s.Bold), s.TextColor(t.TextMuted), s.Radius(4), s.Padding(3, 6), s.Background(t.Text.Alpha(.08)))
			}
		})
		ui.Show(func() bool { return v.updateReady.Get().tag != "" && v.updateNotes.Get() == "" }, func() {
			primaryButton("重启更新").Key("restart-update").Tooltip(func() string { return "更新至 " + v.updateReady.Get().tag }).
				Style(s.Margin(0, 10), p.slideIn(titleEnterMotion, 0, -6)).OnClick(p.reviewOrInstallUpdate)
		})
		iconButton(iconGlobe, "区服官网").Key("official").Tooltip(func() string { return "打开" + v.region.Get().profile().label + "官网" }).OnClick(func() { _ = mygo.Shell.OpenExternal(p.profile().site) })
		showNews := func() bool {
			if v.secondary() {
				return false
			}
			if compact() {
				return expanded.Get()
			}
			return !v.appearance.Get().HideNews
		}
		iconButton(iconBell, "游戏资讯").Disabled(v.secondary).Key("news").AccessSelected(showNews).Tooltip(func() string {
			if showNews() {
				return "收起游戏资讯"
			}
			return "显示游戏资讯"
		}).
			OnClick(func() {
				if compact() {
					expanded.Set(!expanded.Peek())
					return
				}
				p.appearance.HideNews = !p.appearance.HideNews
				p.saveAppearance()
			})
		icon, label := iconMoon, "切换深色模式"
		if t.Dark {
			icon, label = iconSun, "切换浅色模式"
		}
		iconButton(icon, label).Key("theme").OnClick(func() { p.appearance.Dark = !p.appearance.Dark; p.saveAppearance() })
		ui.Box().Style(s.Width(1), s.Height(18), s.Margin(0, 9), s.Background(t.Text.Alpha(.18)))
		iconButton(iconGear, "设置").Key("settings").OnClick(func() {
			if !p.diagnostics && !p.settingsOpen {
				v.settingsTab.Set(0)
			}
			p.diagnostics = false
			p.settingsOpen = !p.settingsOpen
			p.publish()
		})
		iconButton(iconMinimize, "最小化").Key("minimize").OnClick(func() { p.window.Minimize() })
		ui.Show(v.maximized, func() {
			iconButton(iconRestore, "还原窗口").Key("maximize").OnClick(func() { p.window.Unmaximize() })
		}, func() {
			iconButton(iconMaximize, "最大化").Key("maximize").OnClick(func() { p.window.Maximize() })
		})
		iconButton(iconClose, "关闭窗口").Key("close").Style(s.Hover(s.Background(s.Hex("#f24962").Alpha(.46)))).OnClick(func() { p.window.Close() })
	})
}

func (p *panel) dockControls(t *ui.Theme) {
	v := p.signals
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Padding(0, 10), s.Radius(18), s.Align(s.Center), s.Justify(s.SpaceBetween),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 12, Color: s.RGBA(0, 0, 0, .13)})).
		Material(dockGlass(t)).Children(func() {
		locked := func() bool { return v.locked.Get() || v.games.Get().waiting }
		local := func() bool { return v.games.Get().current.local() || v.launch.Get().busy }
		dockButton := func(icon *ui.SVG, label func() string) ui.Element {
			return ui.ButtonBase().Style(s.Height(38), s.Gap(7), s.Padding(0, 8), s.Radius(19), s.Hover(s.Background(t.Text.Alpha(.08))), s.Pressed(s.Background(t.Text.Alpha(.14)))).Label(label).Children(func() {
				symbol(icon, 19, t.Text)
				ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Bold), s.SingleLine(true))
			})
		}
		ui.Show(func() bool { return local() || v.games.Get().current.installTarget() }, func() {
			dockButton(iconDownload, func() string { return "下载游戏" }).Key("downloads").Disabled(locked).OnClick(p.openDownloads)
			ui.Box().Style(s.Width(1), s.Height(20), s.Background(t.Text.Alpha(.18)))
		})
		ui.Show(local, func() {
			ui.Show(func() bool { return v.region.Get().supportsPatch() }, func() {
				dockButton(iconPatch, func() string { return patchMetaFor(v.region.Get()).pageTitle }).Key("region-patch").OnClick(p.openLoc)
			})
		}, func() {
			dockButton(iconFolder, func() string { return "导入已有游戏" }).Key("import").Disabled(locked).OnClick(p.importGame)
			ui.Box().Style(s.Width(1), s.Height(20), s.Background(t.Text.Alpha(.18)))
		})
		dockButton(iconTools, func() string { return "游戏工具" }).Key("tools").OnClick(func() {
			p.locPage, p.tools = false, true
			if p.tracker != nil && p.tracker.session == nil {
				p.tracker.start()
			}
			p.publish()
		})
		ui.Show(local, func() {
			p.moreMenu(func() bool { return locked() || v.launch.Get().busy })
		}, func() {
			iconButton(iconRecords, "本地诊断").Key("diagnostics").OnClick(func() { p.diagnostics = true; p.publish() })
		})
	})
}

func versionLine(g clientInfo) string {
	switch {
	case g.steam:
		return steamEdition
	case g.version != "" && newerVersion(g.latest, g.version):
		return g.version + "  →  " + g.latest
	case g.version != "":
		return "版本 " + g.version
	case g.directory == "":
		return "选择已有游戏或新安装的位置"
	case g.latest != "":
		return "可安装版本 " + g.latest
	default:
		return "已选择安装目录"
	}
}

func (p *panel) startPrimary() {
	if !p.canRunAction() || p.games().current.running || p.launchRequested {
		return
	}
	defer p.publish()
	_, action := p.nextAction()
	switch {
	case action == "":
		p.choose()
	case p.pending != "" && action != uninstallGame:
		p.run(action)
	default:
		p.confirmWrite(action)
	}
}

func progressMeter(v *viewSignals) {
	bar := ui.Box().Style(s.Width(s.Fill), s.Height(6)).Role(ui.RoleProgress).Label(v.phase).Range(0, 1, v.fraction)
	ui.Effect(func() { v.fraction.Get(); bar.Repaint() })
	bar.Draw(func(canvas *ui.Painter, r ui.Rect) {
		canvas.Fill(r, canvas.Theme().Text.Alpha(.11), 3)
		r.W *= float32(max(0, min(1, v.fraction.Peek())))
		if r.W > 0 {
			canvas.Fill(r, canvas.Theme().Accent, 3)
		}
	})
}

func (p *panel) newsView(t *ui.Theme, popup bool) {
	region, banners, groups, zone := p.region, p.banners, p.news, p.profile().zone
	v := p.signals
	if len(groups)+len(banners) == 0 {
		if popup {
			ui.Text("暂无游戏资讯").Style(s.Padding(18), s.TextColor(t.TextMuted))
		}
		return
	}
	box := ui.Column().Key("news-"+string(region)).Style(s.Width(bannerWidth+20), s.Padding(10), s.Radius(paneRadius), s.Gap(8), p.slideIn(viewMotion, 0, 8))
	if !popup {
		box.Material(smoothGlass(frost(t, .86))).Style(floatShadow())
	}
	box.Children(func() {
		if len(banners) > 0 {
			ui.Box().Style(s.Width(s.Fill), s.Height(bannerHeight)).Children(func() {
				p.bannerView(t)
				if len(banners) > 1 {
					ui.Row().Style(s.Position(s.Absolute), s.Right(6), s.Bottom(6), s.Align(s.Center), s.Radius(16), s.Background(s.RGBA(18, 18, 18, .76))).Children(func() {
						for _, dir := range []int{-1, 1} {
							icon, label, key := iconBack, "上一张活动图", "prev-banner"
							if dir == 1 {
								ui.Text(func() string { return fmt.Sprintf("%d / %d", v.slide.Get().index+1, len(banners)) }).Style(s.FontFeatures("tnum"), s.FontSize(11), s.TextColor(s.Hex("#ffffff")))
								icon, label, key = iconNext, "下一张活动图", "next-banner"
							}
							ui.ButtonBase().Label(label).Key(key).Style(s.Width(30), s.Height(28), s.Radius(14), s.Hover(s.Background(s.RGBA(255, 255, 255, .22)))).
								OnClick(func() { p.moveBanner(dir) }).Children(func() { symbol(icon, 16, s.Hex("#ffffff")) })
						}
					})
				}
			})
		}
		if len(groups) == 0 {
			return
		}
		labels := make([]string, len(groups))
		for i, group := range groups {
			labels[i] = group.Name
		}
		width := min(90, float32(bannerWidth-10)/float32(len(groups)))
		glassSegments(v.newsTab, width, 26, labels).Key("news-tabs").Label("资讯分类").
			OnChange(func() { p.newsAt = v.newsTab.Peek() })
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			ui.For(func() []announcement {
				i := v.newsTab.Get()
				if i < 0 || i >= len(groups) {
					return nil
				}
				rows := groups[i].Rows
				return rows[:min(3, len(rows))]
			}, func(a announcement) string { return a.URL }, func(a announcement) {
				date := a.publishDate(zone)
				item := ui.ButtonBase().Label(a.Title).Tooltip(a.Title).Description(date).
					Style(s.Width(s.Fill), s.Height(30), s.Radius(rowRadius), s.Padding(0, 9), s.Gap(8), p.slideIn(pageMotion, 6, 0))
				smoothHover(item, t.Text.Alpha(.07), t.Text.Alpha(.12)).
					OnClick(func() { _ = mygo.Shell.OpenExternal(a.URL) }).Children(func() {
					ui.Text(a.Title).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"), s.FontSize(13), s.TextAlign(s.Start))
					ui.Text(date).Style(s.NoShrink(true), s.SingleLine(true), s.FontSize(12), s.TextColor(t.TextMuted), s.FontFeatures("tnum"))
				})
			})
		})
	})
}
