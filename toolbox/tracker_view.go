// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

var trackerTabs = []string{"概览", "招募记录", "旅人角色", "好感度", "活动日历", "数据管理", "账号与设置"}

const railWidth = 204
const navItemHeight = 40
const navItemGap = 4

// trackerPalette holds the surfaces and semantic colors of the game tools, in
// the light or dark appearance of the theme it was made from.
type trackerPalette struct {
	canvas, rail, card, line, sunken  style.Color
	shadow                            style.Color
	accent, accentSoft                style.Color
	up, off, well, gold, amber, coral style.Color
}

func paletteOf(t *ui.Theme) trackerPalette {
	p := trackerPalette{
		accent: t.Accent, accentSoft: t.Accent.Alpha(.13),
		up: style.Hex("#12b39b"), off: style.Hex("#f08243"), well: style.Hex("#8b6cf0"),
		gold: style.Hex("#e3a127"), amber: style.Hex("#f2a63a"), coral: style.Hex("#ee6457"),
	}
	if t.Dark {
		p.canvas, p.rail, p.card = style.Hex("#1c1f2a"), style.Hex("#222633"), style.Hex("#282d3b")
		p.line, p.sunken, p.shadow = style.Hex("#353b4e"), style.Hex("#31364a"), style.RGBA(0, 0, 0, .28)
	} else {
		p.canvas, p.rail, p.card = style.Hex("#f2f4f9"), style.Hex("#ffffff"), style.Hex("#ffffff")
		p.line, p.sunken, p.shadow = style.Hex("#e3e7f0"), style.Hex("#eef1f7"), style.RGBA(40, 52, 92, .07)
	}
	return p
}

func trackerTheme(base *ui.Theme) ui.Theme {
	t := *base
	t.Accent, t.AccentHover, t.AccentPressed = style.Hex("#009aa6"), style.Hex("#00abb8"), style.Hex("#008690")
	t.AccentText = style.Hex("#ffffff")
	t.InactiveAccent, t.Focus = t.Accent, t.Accent.Alpha(.6)
	t.Border, t.Radius = style.Transparent, 10
	pal := paletteOf(&t)
	t.Background = pal.canvas
	t.Surface = pal.sunken
	if t.Dark {
		t.SurfaceHover, t.SurfacePressed = style.Hex("#3a4056"), style.Hex("#2c3142")
	} else {
		t.TextMuted = style.Hex("#6d7696")
		t.SurfaceHover, t.SurfacePressed = style.Hex("#e4e9f3"), style.Hex("#d9e0ee")
	}
	return t
}

// card is an elevated surface on the page canvas.
func card() ui.Element {
	c := ui.Current()
	pal := paletteOf(ui.Untrack(c.Theme))

	return ui.Column().Style(style.Padding(16, 18, 16, 18), style.Gap(10), style.Radius(14), style.Background(pal.card), style.BorderWidth(1), style.BorderColor(pal.line), style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: pal.shadow}))
}

func trackerCard(title string, body func()) {
	card().Style(style.Width(style.Fill)).Children(func() {
		sectionTitle(title)
		body()
	})
}

func trackerCardBody(body func()) {
	card().Style(style.Width(style.Fill)).Children(body)
}

func sectionTitle(title string) ui.Element {
	return ui.Text(title).Style(style.FontWeight(style.Bold), style.FontSize(15))
}

func trackerRow(body func()) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(body)
}

// pill is a short label tinted with color.
func pill(text string, color style.Color) ui.Element {

	return ui.Row().Style(style.NoShrink(true), style.Padding(2, 9, 2, 9), style.Radius(999), style.Background(color.Alpha(.15))).Children(func() {
		ui.Text(text).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true))
	})
}

// resultColor gives a pull's outcome its color: UP, lost 50/50 (歪) or the
// guaranteed reward (井).
func resultColor(result string) style.Color {
	c := ui.Current()
	pal := paletteOf(ui.Untrack(c.Theme))
	switch result {
	case "UP":
		return pal.up
	case "歪":
		return pal.off
	case "井":
		return pal.well
	}
	return style.Palette.TextMuted
}

func resultPill(result string) {
	if result == "" || result == "—" {
		return
	}
	pill(result, resultColor(result))
}

// pityColor shifts from cyan to amber near soft pity and to coral by the limit.
func pityColor(ratio float64) style.Color {
	c := ui.Current()
	pal := paletteOf(ui.Untrack(c.Theme))
	switch {
	case ratio >= .85:
		return pal.coral
	case ratio >= .5:
		return pal.amber
	}
	return pal.accent
}

// meter is a slim bar that fills smoothly to value.
func (s *trackerController) meter(value float64, color style.Color, height float32) ui.Element {
	c := ui.Current()
	track := paletteOf(ui.Untrack(c.Theme)).sunken
	bar := ui.Box().Style(style.Width(style.Fill), style.Height(height)).Role(ui.RoleMeter).Range(0, 1, value)
	shown := float32(max(0, min(1, value)))
	if s.p.animated() {
		fill := ui.NewAnimated(0, ui.Animation{Duration: meterMotion, Ease: easeOutCubic, NonMotion: true})
		target := shown
		ui.OnCleanup(c.After(0, func() { fill.Set(target) }))
		ui.Effect(func() { shown = fill.Get(); bar.Repaint() })
	}
	return bar.Draw(func(painter *ui.Painter, r ui.Rect) {
		painter.Fill(r, track, r.H/2)
		if shown <= 0 {
			return
		}
		fill := r
		fill.W = max(r.H, r.W*shown)
		painter.FillGradient(fill, ui.LinearGradient{Angle: 90, From: color.Alpha(.78), To: color}, r.H/2)
	})
}

func accountLabel(a tracker.Account) string {
	label := a.Label
	if label == "" {
		label = a.Name
	}
	if label == "" || label == a.Key {
		return a.Key
	}
	return fmt.Sprintf("%s (%s)", label, a.Key)
}

// trackerRail is the game tools' navigation: the way back, the pages, and the
// engine's status, which opens the task log.
func (p *panel) trackerRail() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	s := p.tracker

	ui.Column().Style(style.Width(railWidth), style.Height(style.Fill), style.NoShrink(true), style.Padding(16, 14, 16, 14), style.Gap(18), style.Background(pal.rail), style.BorderColor(pal.line), style.BorderWidth(0, 1, 0, 0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
			back := ui.ButtonBase().Key("back").Label("返回启动器").Style(style.Height(30), style.Padding(0, 10, 0, 8), style.Radius(8), style.Align(style.Center), style.Gap(6)).OnClick(p.closeTools)

			back.Style(style.Hover(style.Background(style.Palette.SurfaceHover)))
			back.Children(func() {
				ui.Text("‹").Style(style.FontSize(17), style.TextColor(style.Palette.TextMuted))
				ui.Text("返回启动器").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			})
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10), style.Padding(0, 6, 0, 6)).DragWindow().Children(func() {

				ui.Box().Style(style.Width(4), style.Height(22), style.Radius(2), ui.GradientFill(ui.LinearGradient{Angle: 180, From: pal.accent, To: pal.well}))
				ui.Text("游戏工具").Style(style.FontSize(21), style.FontWeight(style.Bold))
			})
		})
		meta := patchMetaFor(p.region)
		patchItem := ui.ButtonBase().Key("patch-nav").Label(meta.pageTitle).Style(style.Width(style.Fill), style.Height(navItemHeight), style.Radius(10), style.Padding(0, 16, 0, 16), style.Justify(style.Start), style.Align(style.Center)).AccessSelected(p.locPage).OnClick(p.openLoc)

		switch {
		case p.locPage:

			patchItem.Style(style.Background(pal.accentSoft))
		default:
			patchItem.Style(style.Hover(style.Background(style.Palette.SurfaceHover.Alpha(.7))))
		}
		patchItem.Children(func() {

			if p.locPage {

				ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(11), style.Width(3), style.Height(navItemHeight-22), style.Radius(2), style.Background(pal.accent))
			}
			text := ui.Text(meta.pageTitle).Style(style.FontSize(14), style.SingleLine(true))
			if p.locPage {

				text.Style(style.FontWeight(style.Bold), style.TextColor(pal.accent))
			}
		})
		if s == nil {
			return
		}
		nav := ui.Column().Style(style.Width(style.Fill), style.Gap(navItemGap))
		y := p.signals.indicator
		nav.Children(func() {

			if !p.locPage {

				ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(y.Get), style.Height(navItemHeight), style.Radius(10), style.Background(pal.accentSoft)).Children(func() {

					ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(11), style.Width(3), style.Height(navItemHeight-22), style.Radius(2), style.Background(pal.accent))
				})
			}

			for i, label := range trackerTabs {
				active := !p.locPage && i == s.tab
				item := ui.ButtonBase().Key("nav-"+label).Label(label).Style(style.Width(style.Fill), style.Height(navItemHeight), style.Radius(10), style.Padding(0, 16, 0, 16), style.Justify(style.Start), style.Align(style.Center)).AccessSelected(active).Disabled(!s.ready).OnClick(func() {
					defer p.publish()
					p.stopLocRefresh()
					p.locPage = false
					if s.tab != i {
						s.tab = i
						s.reload()
					}
				})

				if !active {
					item.Style(style.Hover(style.Background(style.Palette.SurfaceHover.Alpha(.7))))
				}
				item.Children(func() {
					text := ui.Text(label).Style(style.FontSize(14), style.SingleLine(true))
					if active {

						text.Style(style.FontWeight(style.Bold), style.TextColor(pal.accent))
					}
				})
			}
		})
		ui.Spacer()
		ui.Dynamic(func() { p.signals.engine.Get(); p.signals.task.Get(); s.statusButton() })
	})
}

// statusButton shows the engine's state at the foot of the rail.
func (s *trackerController) statusButton() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	label, dot := s.status, pal.up
	switch {
	case s.task.State == tracker.TaskFailed:
		label, dot = "任务出错", pal.coral
	case s.task.State == tracker.TaskRunning:
		label, dot = s.task.Label+"…", pal.amber
	case s.busy:
		dot = pal.amber
	case !s.ready:
		dot = pal.coral
	}

	button := ui.ButtonBase().Key("task-log").Label("任务日志").Description(label).Style(style.Width(style.Fill), style.Padding(10, 12, 10, 12), style.Radius(10), style.Background(pal.sunken), style.Align(style.Center), style.Gap(10)).OnClick(func() { defer s.p.publish(); s.logOpen = true })

	button.Style(style.Hover(style.Background(style.Palette.SurfaceHover)))
	button.Children(func() {

		ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(dot), style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 6, Spread: 0, Color: dot.Alpha(.55)}))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text("查看任务日志").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
	})
}

// trackerTitle names the open page in the header beside the window controls.
func (p *panel) trackerTitle() {
	title := "招募档案"
	if s := p.tracker; s != nil && s.ready {
		title = trackerTabs[s.tab]
	}

	ui.Text(title).Key("title-"+title).Style(style.FontSize(22), style.FontWeight(style.Bold), style.SingleLine(true)).Style(p.slideIn(pageMotion, 0, 6))
}

func (p *panel) trackerView() {
	c := ui.Current()
	s := p.tracker
	if s == nil {
		return
	}

	v := p.signals
	ui.Show(v.log, s.logDialog)
	ui.Dynamic(func() { v.dialog.Get(); s.accountDialogs() })
	if !s.ready {
		ui.Dynamic(func() {
			v.engine.Get()
			ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				card().Style(style.Width(420), style.Align(style.Center), style.Padding(28), style.Gap(14)).Children(func() {
					ui.Text("招募档案").Style(style.FontSize(17), style.FontWeight(style.Bold))
					ui.Text(s.status).Style(style.TextColor(style.Palette.TextMuted), style.TextAlign(style.Center))
					if s.busy {
						ui.Spinner()
					} else {
						ui.PrimaryButton("重新连接").OnClick(s.start)
					}
				})
			})
		})
		return
	}
	ui.Dynamic(func() { v.engine.Get(); s.commandBar() })
	ui.Dynamic(func() {
		v.task.Get()
		pal := paletteOf(ui.Untrack(c.Theme))
		if s.task.State == tracker.TaskFailed && s.task.Error != "" {
			s.notice(s.task.Error, pal.coral)
		} else if n := len(s.task.Logs); s.task.State == tracker.TaskRunning && n > 0 {
			s.notice(s.task.Logs[n-1].Message, pal.amber)
		}

	})
	ui.ScrollView().Key(trackerTabs[s.tab]).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Style(p.slideIn(pageMotion, 14, 0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(14), style.Padding(2, 4, 16, 2)).Children(func() {
			ui.Dynamic(func() {
				v.engine.Get()
				switch s.tab {
				case 0:
					v.home.Get()
					s.overview()
				case 1:
					s.recordsView()
				case 2:
					s.rosterView()
				case 3:
					s.affinityView()
				case 4:
					v.calendar.Get()
					s.calendarView()
				case 5:
					s.dataView()
				case 6:
					s.accountsView()
				}
			})
		})
	})

}

// commandBar groups the archive's account and server on the left and the game
// process with its capture on the right.
func (s *trackerController) commandBar() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10), style.Padding(10, 12, 10, 12), style.Radius(14), style.Background(pal.card), style.BorderWidth(1), style.BorderColor(pal.line), style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: pal.shadow})).Children(func() {
		var accounts []string
		var active string
		for _, a := range s.app.Accounts {
			label := accountLabel(a)
			accounts = append(accounts, label)
			if a.Key == s.app.ActiveAccount {
				active = label
			}
		}

		activeValue := ui.NewSignal(active)
		ui.Select(activeValue, accounts).Label("当前账号").Style(style.Width(200)).Disabled(s.busy).OnChange(func() {
			defer s.p.publish()
			active = activeValue.Peek()
			for _, a := range s.app.Accounts {
				if accountLabel(a) == active {
					s.switchAccount(a.Key)
					return
				}
			}
		})
		s.serverSelect()
		ui.Spacer()
		labels := make([]string, len(s.processes))
		selected := "选择游戏进程"
		for i, item := range s.processes {
			labels[i] = fmt.Sprintf("%s · %d", item.Name, item.PID)
			if item.PID == s.pid {
				selected = labels[i]
			}
		}

		selectedValue := ui.NewSignal(selected)
		ui.Select(selectedValue, labels).Style(style.Width(216)).Label("游戏进程").OnChange(func() {
			defer s.p.publish()
			selected = selectedValue.Peek()
			for i, label := range labels {
				if selected == label {
					s.pid = s.processes[i].PID
					return
				}
			}
		})
		ui.Button("刷新进程").Disabled(s.busy).OnClick(s.refreshProcesses)
		captureDisabled := s.busy || s.pid == 0
		capture := ui.PrimaryButton("抓取记录").Style(style.MinWidth(112)).Disabled(captureDisabled).OnClick(s.capture)
		if captureDisabled {

			capture.Style(style.Background(style.Palette.Accent.Alpha(.42))).DimDisabled(false)
		}
	})
}

// notice is a slim colored line for a running task or a failure.
func (s *trackerController) notice(message string, color style.Color) {

	ui.Row().Key("notice").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10), style.Padding(8, 14, 8, 14), style.Radius(10), style.Background(color.Alpha(.12))).Style(s.p.slideIn(pageMotion, 0, -6)).Children(func() {
		ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(color))
		ui.Text(message).Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.SingleLine(true), style.Ellipsis("…"))
	})
}

func (s *trackerController) logDialog() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	s.p.animatedModal(func() { s.logOpen = false }, t, func() {
		ui.Dynamic(func() {
			s.p.signals.task.Get()
			s.p.signals.engine.Get()
			ui.Column().Style(style.Width(620), style.Gap(12)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Text("任务日志").Style(style.FontSize(19), style.FontWeight(style.Bold))
					ui.Spacer()
					if s.task.Label != "" {
						pill(s.task.Label, style.Palette.Accent)
					}
					ui.Button("×").Label("关闭日志").OnClick(func() { defer s.p.publish(); s.logOpen = false })
				})

				ui.ScrollView().Style(style.Height(320), style.Width(style.Fill), style.Radius(12), style.Background(paletteOf(t).card), style.Padding(12, 14, 12, 14)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						ui.Text(s.status).Style(style.FontWeight(style.Bold))

						for _, l := range s.task.Logs {
							ui.Row().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
								ui.Text(l.Time).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.NoShrink(true))
								ui.Text(strings.TrimSpace(l.Message)).Style(style.FontSize(13), style.Grow(1), style.MinWidth(0))
							})
						}
					})
				})
			})
		})
	})
}

func (s *trackerController) serverSelect() {
	var selected string
	var labels []string
	for _, v := range s.app.Servers {
		labels = append(labels, v.Label)
		if v.Key == s.app.Server {
			selected = v.Label
		}
	}

	selectedValue := ui.NewSignal(selected)
	ui.Select(selectedValue, labels).Label("服务器").Style(style.Width(140)).Disabled(s.busy).OnChange(func() {
		defer s.p.publish()
		selected = selectedValue.Peek()
		for _, v := range s.app.Servers {
			if v.Label == selected {
				client := s.client
				runTracker(s, "保存服务器", func(ctx context.Context) (tracker.ResourcesSyncResult, error) {
					return client.ServerSave(ctx, v.Key, nil)
				}, nil)
				return
			}
		}
	})
}
