// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/ss-cafe-tool/tracker"
)

var trackerTabs = []string{"概览", "招募记录", "旅人角色", "好感度", "活动日历", "数据管理", "账号与设置"}

const railWidth = 204
const navItemHeight = 40
const navItemGap = 4

// trackerPalette holds the surfaces and semantic colors of the game tools, in
// the light or dark appearance of the theme it was made from.
type trackerPalette struct {
	canvas, rail, card, line, sunken  ui.Color
	shadow                            ui.Color
	accent, accentSoft                ui.Color
	up, off, well, gold, amber, coral ui.Color
}

func paletteOf(t *ui.Theme) trackerPalette {
	p := trackerPalette{
		accent: t.Accent, accentSoft: t.Accent.Alpha(.13),
		up: ui.Hex("#12b39b"), off: ui.Hex("#f08243"), well: ui.Hex("#8b6cf0"),
		gold: ui.Hex("#e3a127"), amber: ui.Hex("#f2a63a"), coral: ui.Hex("#ee6457"),
	}
	if t.Dark {
		p.canvas, p.rail, p.card = ui.Hex("#1c1f2a"), ui.Hex("#222633"), ui.Hex("#282d3b")
		p.line, p.sunken, p.shadow = ui.Hex("#353b4e"), ui.Hex("#31364a"), ui.RGBA(0, 0, 0, .28)
	} else {
		p.canvas, p.rail, p.card = ui.Hex("#f2f4f9"), ui.Hex("#ffffff"), ui.Hex("#ffffff")
		p.line, p.sunken, p.shadow = ui.Hex("#e3e7f0"), ui.Hex("#eef1f7"), ui.RGBA(40, 52, 92, .07)
	}
	return p
}

func trackerTheme(base *ui.Theme) ui.Theme {
	t := *base
	t.Accent, t.AccentHover, t.AccentPressed = ui.Hex("#009aa6"), ui.Hex("#00abb8"), ui.Hex("#008690")
	t.AccentText = ui.Hex("#ffffff")
	t.InactiveAccent, t.Focus = t.Accent, t.Accent.Alpha(.6)
	t.Border, t.Radius = ui.Transparent, 10
	pal := paletteOf(&t)
	t.Background = pal.canvas
	t.Surface = pal.sunken
	if t.Dark {
		t.SurfaceHover, t.SurfacePressed = ui.Hex("#3a4056"), ui.Hex("#2c3142")
	} else {
		t.TextMuted = ui.Hex("#6d7696")
		t.SurfaceHover, t.SurfacePressed = ui.Hex("#e4e9f3"), ui.Hex("#d9e0ee")
	}
	return t
}

// card is an elevated surface on the page canvas.
func card(c *ui.Context) ui.Element {
	pal := paletteOf(c.Theme())
	return ui.Column(c).Padding(16, 18, 16, 18).Gap(10).Radius(14).Background(pal.card).
		Border(1, pal.line).Shadow(0, 2, 8, 0, pal.shadow)
}

func trackerCard(c *ui.Context, title string, body func()) {
	card(c).FillWidth().Children(func() {
		sectionTitle(c, title)
		body()
	})
}

func trackerCardBody(c *ui.Context, body func()) {
	card(c).FillWidth().Children(body)
}

func sectionTitle(c *ui.Context, title string) ui.Element {
	return ui.Text(c, title).Bold().FontSize(15)
}

func trackerRow(c *ui.Context, body func()) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(body)
}

// pill is a short label tinted with color.
func pill(c *ui.Context, text string, color ui.Color) ui.Element {
	return ui.Row(c).Shrink(0).Padding(2, 9, 2, 9).Radius(999).Background(color.Alpha(.15)).Children(func() {
		ui.Text(c, text).FontSize(12).Bold().TextColor(color).SingleLine()
	})
}

// resultColor gives a pull's outcome its color: UP, lost 50/50 (歪) or the
// guaranteed reward (井).
func resultColor(c *ui.Context, result string) ui.Color {
	pal := paletteOf(c.Theme())
	switch result {
	case "UP":
		return pal.up
	case "歪":
		return pal.off
	case "井":
		return pal.well
	}
	return c.Theme().TextMuted
}

func resultPill(c *ui.Context, result string) {
	if result == "" || result == "—" {
		return
	}
	pill(c, result, resultColor(c, result))
}

// pityColor shifts from cyan to amber near soft pity and to coral by the limit.
func pityColor(c *ui.Context, ratio float64) ui.Color {
	pal := paletteOf(c.Theme())
	switch {
	case ratio >= .85:
		return pal.coral
	case ratio >= .5:
		return pal.amber
	}
	return pal.accent
}

// meter is a slim bar that fills smoothly to value.
func (s *trackerController) meter(c *ui.Context, value float64, color ui.Color, height float32) ui.Element {
	track := paletteOf(c.Theme()).sunken
	bar := ui.Box(c).FillWidth().Height(height).Role(ui.RoleMeter).Range(0, 1, value)
	shown := s.p.fill(bar, float32(max(0, min(1, value))))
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
func (p *panel) trackerRail(c *ui.Context) {
	t := c.Theme()
	pal := paletteOf(t)
	s := p.tracker
	ui.Column(c).Width(railWidth).FillHeight().Shrink(0).Padding(16, 14, 16, 14).Gap(18).
		Background(pal.rail).BorderWidth(0, 1, 0, 0).BorderColor(pal.line).Children(func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			back := ui.ButtonBase(c.Key("back")).Label("返回启动器").Height(30).Padding(0, 10, 0, 8).Radius(8).
				AlignItems(ui.Center).Gap(6).OnClick(func() {
				p.closeTools()
				p.window.Invalidate()
			})
			if back.Hovered() {
				back.Background(t.SurfaceHover)
			}
			back.Children(func() {
				ui.Text(c, "‹").FontSize(17).TextColor(t.TextMuted)
				ui.Text(c, "返回启动器").FontSize(13).TextColor(t.TextMuted)
			})
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(0, 6, 0, 6).DragWindow().Children(func() {
				ui.Box(c).Size(4, 22).Radius(2).LinearGradient(ui.LinearGradient{Angle: 180, From: pal.accent, To: pal.well})
				ui.Text(c, "游戏工具").FontSize(21).Bold()
			})
		})
		meta := patchMetaFor(p.region)
		patchItem := ui.ButtonBase(c.Key("patch-nav")).Label(meta.pageTitle).FillWidth().Height(navItemHeight).Radius(10).
			Padding(0, 16, 0, 16).Justify(ui.Start).AlignItems(ui.Center).AccessSelected(p.locPage).OnClick(p.openLoc)
		switch {
		case p.locPage:
			patchItem.Background(pal.accentSoft)
		case patchItem.Hovered():
			patchItem.Background(t.SurfaceHover.Alpha(.7))
		}
		patchItem.Children(func() {
			if p.locPage {
				ui.Box(c).Absolute().Left(0).Top(11).Size(3, navItemHeight-22).Radius(2).Background(pal.accent)
			}
			text := ui.Text(c, meta.pageTitle).FontSize(14).SingleLine()
			if p.locPage {
				text.Bold().TextColor(pal.accent)
			}
		})
		if s == nil {
			return
		}
		nav := ui.Column(c).FillWidth().Gap(navItemGap)
		y := p.glide(nav, "indicator", float32(s.tab)*(navItemHeight+navItemGap), indicatorMotion)
		nav.Children(func() {
			if !p.locPage {
				ui.Box(c).Absolute().Left(0).Right(0).Top(y).Height(navItemHeight).Radius(10).Background(pal.accentSoft).Children(func() {
					ui.Box(c).Absolute().Left(0).Top(11).Size(3, navItemHeight-22).Radius(2).Background(pal.accent)
				})
			}
			for i, label := range trackerTabs {
				active := !p.locPage && i == s.tab
				item := ui.ButtonBase(c.Key("nav-"+label)).Label(label).FillWidth().Height(navItemHeight).Radius(10).
					Padding(0, 16, 0, 16).Justify(ui.Start).AlignItems(ui.Center).AccessSelected(active).Disabled(!s.ready).OnClick(func() {
					p.stopLocRefresh()
					p.locPage = false
					if s.tab != i {
						s.tab = i
						s.reload()
					}
				})
				if item.Hovered() && !active {
					item.Background(t.SurfaceHover.Alpha(.7))
				}
				item.Children(func() {
					text := ui.Text(c, label).FontSize(14).SingleLine()
					if active {
						text.Bold().TextColor(pal.accent)
					}
				})
			}
		})
		ui.Spacer(c)
		s.statusButton(c)
	})
}

// statusButton shows the engine's state at the foot of the rail.
func (s *trackerController) statusButton(c *ui.Context) {
	t := c.Theme()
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
	button := ui.ButtonBase(c.Key("task-log")).Label("任务日志").Description(label).FillWidth().Padding(10, 12, 10, 12).
		Radius(10).Background(pal.sunken).AlignItems(ui.Center).Gap(10).OnClick(func() { s.logOpen = true })
	if button.Hovered() {
		button.Background(t.SurfaceHover)
	}
	button.Children(func() {
		ui.Box(c).Size(8, 8).Radius(4).Background(dot).Shadow(0, 0, 6, 0, dot.Alpha(.55))
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, label).FontSize(12).Bold().SingleLine().Ellipsis("…")
			ui.Text(c, "查看任务日志").FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
	})
}

// trackerTitle names the open page in the header beside the window controls.
func (p *panel) trackerTitle(c *ui.Context) {
	title := "招募档案"
	if s := p.tracker; s != nil && s.ready {
		title = trackerTabs[s.tab]
	}
	ui.Text(c.Key("title-"+title), title).FontSize(22).Bold().SingleLine().Transition(p.slideIn(pageMotion, 0, 6))
}

func (p *panel) trackerView(c *ui.Context) {
	s := p.tracker
	if s == nil {
		return
	}
	if !s.ready {
		ui.Column(c).FillWidth().Grow(1).Center().Children(func() {
			card(c).Width(420).AlignItems(ui.Center).Padding(28).Gap(14).Children(func() {
				ui.Text(c, "招募档案").FontSize(17).Bold()
				ui.Text(c, s.status).TextColor(c.Theme().TextMuted).TextAlign(ui.Center)
				if s.busy {
					ui.Spinner(c)
				} else {
					ui.PrimaryButton(c, "重新连接").OnClick(s.start)
				}
			})
		})
		s.logDialog(c)
		return
	}
	s.commandBar(c)
	pal := paletteOf(c.Theme())
	if s.task.State == tracker.TaskFailed && s.task.Error != "" {
		s.notice(c, s.task.Error, pal.coral)
	} else if n := len(s.task.Logs); s.task.State == tracker.TaskRunning && n > 0 {
		s.notice(c, s.task.Logs[n-1].Message, pal.amber)
	}
	ui.Scroll(c.Key(trackerTabs[s.tab])).FillWidth().Grow(1).MinHeight(0).Transition(p.slideIn(pageMotion, 14, 0)).Children(func() {
		ui.Column(c).FillWidth().Gap(14).Padding(2, 4, 16, 2).Children(func() {
			switch s.tab {
			case 0:
				s.overview(c)
			case 1:
				s.recordsView(c)
			case 2:
				s.rosterView(c)
			case 3:
				s.affinityView(c)
			case 4:
				s.calendarView(c)
			case 5:
				s.dataView(c)
			case 6:
				s.accountsView(c)
			}
		})
	})
	s.logDialog(c)
	s.accountDialogs(c)
}

// commandBar groups the archive's account and server on the left and the game
// process with its capture on the right.
func (s *trackerController) commandBar(c *ui.Context) {
	t := c.Theme()
	pal := paletteOf(t)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Padding(10, 12, 10, 12).Radius(14).Background(pal.card).
		Border(1, pal.line).Shadow(0, 2, 8, 0, pal.shadow).Children(func() {
		var accounts []string
		var active string
		for _, a := range s.app.Accounts {
			label := accountLabel(a)
			accounts = append(accounts, label)
			if a.Key == s.app.ActiveAccount {
				active = label
			}
		}
		ui.Select(c, &active, accounts).Label("当前账号").Width(200).Disabled(s.busy).OnChange(func() {
			for _, a := range s.app.Accounts {
				if accountLabel(a) == active {
					s.switchAccount(a.Key)
					return
				}
			}
		})
		s.serverSelect(c)
		ui.Spacer(c)
		labels := make([]string, len(s.processes))
		selected := "选择游戏进程"
		for i, item := range s.processes {
			labels[i] = fmt.Sprintf("%s · %d", item.Name, item.PID)
			if item.PID == s.pid {
				selected = labels[i]
			}
		}
		ui.Select(c, &selected, labels).Width(216).Label("游戏进程").OnChange(func() {
			for i, label := range labels {
				if selected == label {
					s.pid = s.processes[i].PID
					return
				}
			}
		})
		ui.Button(c, "刷新进程").Disabled(s.busy).OnClick(s.refreshProcesses)
		captureDisabled := s.busy || s.pid == 0
		capture := ui.PrimaryButton(c, "抓取记录").MinWidth(112).Disabled(captureDisabled).OnClick(s.capture)
		if captureDisabled {
			capture.Background(t.Accent.Alpha(.42)).DimDisabled(false)
		}
	})
}

// notice is a slim colored line for a running task or a failure.
func (s *trackerController) notice(c *ui.Context, message string, color ui.Color) {
	ui.Row(c.Key("notice")).FillWidth().AlignItems(ui.Center).Gap(10).Padding(8, 14, 8, 14).Radius(10).
		Background(color.Alpha(.12)).Transition(s.p.slideIn(pageMotion, 0, -6)).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(color)
		ui.Text(c, message).Grow(1).MinWidth(0).FontSize(13).SingleLine().Ellipsis("…")
	})
}

func (s *trackerController) logDialog(c *ui.Context) {
	t := c.Theme()
	s.p.animatedModal(c, &s.logOpen, t, func() {
		ui.Column(c).Width(620).Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, "任务日志").FontSize(19).Bold()
				ui.Spacer(c)
				if s.task.Label != "" {
					pill(c, s.task.Label, t.Accent)
				}
				ui.Button(c, "×").Label("关闭日志").OnClick(func() { s.logOpen = false })
			})
			ui.Scroll(c).Height(320).FillWidth().Radius(12).Background(paletteOf(t).card).Padding(12, 14, 12, 14).Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, s.status).Bold()
					for _, l := range s.task.Logs {
						ui.Row(c).FillWidth().Gap(12).Children(func() {
							ui.Text(c, l.Time).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum").Shrink(0)
							ui.Text(c, strings.TrimSpace(l.Message)).FontSize(13).Grow(1).MinWidth(0)
						})
					}
				})
			})
		})
	})
}

func (s *trackerController) serverSelect(c *ui.Context) {
	var selected string
	var labels []string
	for _, v := range s.app.Servers {
		labels = append(labels, v.Label)
		if v.Key == s.app.Server {
			selected = v.Label
		}
	}
	ui.Select(c, &selected, labels).Label("服务器").Width(140).Disabled(s.busy).OnChange(func() {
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
