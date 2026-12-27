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

// trackerPalette holds the surfaces and semantic colors of the game tools, in
// the light or dark appearance of the theme it was made from.
type trackerPalette struct {
	card, line, sunken                style.Color
	shadow                            style.Color
	accent, accentSoft                style.Color
	up, off, well, gold, amber, coral style.Color
}

func paletteOf(t *ui.Theme) trackerPalette {
	p := trackerPalette{
		accent: t.Accent, accentSoft: t.Accent.Alpha(.10),
		up: style.Hex("#12b39b"), off: style.Hex("#f08243"), well: style.Hex("#8b6cf0"),
		gold: style.Hex("#e3a127"), amber: style.Hex("#f2a63a"), coral: style.Hex("#ee6457"),
	}
	p.card, p.sunken = t.Surface.Alpha(.54), t.Text.Alpha(.055)
	p.line, p.shadow = t.Text.Alpha(.085), t.Text.Alpha(.025)
	if t.Dark {
		p.up, p.well, p.gold = style.Hex("#81d6bc"), style.Hex("#b9ade0"), style.Hex("#ffcf86")
		p.amber, p.coral = style.Hex("#ffc06b"), style.Hex("#ff918a")
	} else {
		p.up, p.off, p.well = style.Hex("#146d56"), style.Hex("#934411"), style.Hex("#715790")
		p.gold, p.amber, p.coral = style.Hex("#926014"), style.Hex("#855411"), style.Hex("#ae3949")
	}
	return p
}

// Dense, scrolling cards share the dialog's frosted backdrop. A translucent
// surface keeps each card legible without another full blur pass per row.
func card() ui.Element {
	pal := paletteOf(ui.Untrack(ui.Current().Theme))
	return ui.Column().Style(style.Padding(16, 18), style.Gap(10), style.Radius(cardRadius), style.BorderWidth(1), style.BorderColor(style.Transparent), style.Shadow(style.BoxShadow{Y: 1, Blur: 3, Color: pal.shadow})).Material(smoothSurface{fill: pal.card, line: pal.line})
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
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(body)
}

// pill is a short label tinted with color.
func pill(text string, color style.Color) ui.Element {

	return ui.Row().Style(style.NoShrink(true), style.Padding(2, 9, 2, 9), style.Radius(999), style.Background(color.Alpha(.15))).Children(func() {
		ui.Text(text).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(color), style.SingleLine(true))
	})
}

// resultColor distinguishes the two featured rates, off-banner pulls and rewards.
func resultColor(result string) style.Color {
	c := ui.Current()
	pal := paletteOf(ui.Untrack(c.Theme))
	switch result {
	case "UP":
		return pal.up
	case "副UP":
		return pal.gold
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
	badge := pill(result, resultColor(result))
	if result == "副UP" {
		badge.Tooltip("概率提升，保底次数继续累计")
	}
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

func (p *panel) toolsView() {
	s, v := p.tracker, p.signals
	if s != nil && s.campLabel != "" {
		p.campArchiveView(s)
		return
	}
	var items []sectionItem
	if p.region.supportsPatch() {
		items = append(items, sectionItem{key: "patch-nav", title: patchMetaFor(p.region).pageTitle, icon: iconPatch, body: p.locView})
	}
	offset := len(items)
	icons := [...]*ui.SVG{iconGrid, iconRecords, iconRoster, iconHeart, iconCalendar, iconFolder, iconAccount}
	for i, title := range trackerTabs {
		items = append(items, sectionItem{key: "nav-" + title, title: title, icon: icons[i], body: p.trackerView,
			disabled: func() bool { return !v.nav.Get().ready }})
		if i == 0 || i == 1 {
			items[len(items)-1].actions = p.trackerGuideAction
		}
	}
	p.showSection(section{
		title: "游戏工具",
		items: items,
		current: func() int {
			nav := v.nav.Get()
			if nav.patch {
				return 0
			}
			return nav.tab + offset
		},
		selectItem: func(i int) {
			if i < offset {
				p.openLoc()
				return
			}
			if s == nil || !s.ready {
				return
			}
			p.stopLocRefresh()
			p.locPage = false
			if s.tab != i-offset {
				s.tab = i - offset
				s.reload()
			}
			p.publish()
		},
		footer: func(narrow func() bool) {
			if s == nil {
				return
			}
			ui.Show(narrow, func() {
				iconButton(iconMore, "任务日志").Style(style.Width(style.Fill)).Key("task-log").OnClick(func() { s.logOpen = true; p.publish() })
			}, func() {
				ui.Dynamic(func() { v.engine.Get(); v.task.Get(); s.statusButton() })
			})
		},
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

	button := ui.ButtonBase().Key("task-log").Label("任务日志").Description(label).Style(style.Width(style.Fill), style.Padding(10, 12, 10, 12), style.Radius(rowRadius), style.Align(style.Center), style.Gap(10)).Material(smoothFill(pal.sunken)).OnClick(func() { defer s.p.publish(); s.logOpen = true })

	button.Style(style.Hover(style.Background(style.Palette.SurfaceHover)))
	button.Children(func() {

		ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(dot), style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 6, Spread: 0, Color: dot.Alpha(.55)}))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text("查看任务日志").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
	})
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
						primaryButton("重新连接").OnClick(s.start)
					}
				})
			})
		})
		return
	}
	if s.campLabel == "" {
		ui.Dynamic(func() { v.engine.Get(); s.commandBar() })
	}
	ui.Dynamic(func() {
		v.task.Get()
		pal := paletteOf(ui.Untrack(c.Theme))
		if s.task.State == tracker.TaskFailed && s.task.Error != "" {
			s.notice(s.task.Error, pal.coral)
		} else if n := len(s.task.Logs); s.task.State == tracker.TaskRunning && n > 0 {
			s.notice(s.task.Logs[n-1].Message, pal.amber)
		}

	})
	ui.ScrollView().Key(trackerTabs[s.tab]).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(2, 4, 16, 2)).Children(func() {
			if s.tab == 0 || s.tab == 1 {
				p.foldSection("history-guide", func() bool {
					key := p.trackerGuideTarget()
					return key != "" && !v.hiddenGuides.Get()[key]
				}, func() {
					trackerCardBody(func() {
						historyGuide(s.campLabel != "", "close-history-guide", func() { v.hideGuide(p.trackerGuideTarget(), true) })
					})
				}, style.Margin(0, 0, 14, 0)) // Fold the gap with the leading card.
			}
			ui.Column().Style(style.Width(style.Fill), style.Gap(14)).Children(s.trackerPage)
		})
	})
}

func (s *trackerController) trackerPage() {
	v := s.p.signals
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
}

// commandBar groups the archive's account and server on the left and the game
// process with its capture on the right.
func (s *trackerController) commandBar() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ui.Row().Style(style.Width(style.Fill), style.BorderColor(style.Transparent), style.BorderWidth(1), style.Align(style.Center), style.Gap(8), style.Padding(10, 12), style.Radius(cardRadius)).Material(smoothSurface{fill: t.Surface.Alpha(.44), line: t.Text.Alpha(.08)}).Children(func() {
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
		s.p.selectBox(activeValue, accounts).Label("当前账号").Style(style.Width(200), style.NoShrink(false), style.MinWidth(118), style.Shrink(1)).Disabled(s.busy).OnChange(func() {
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
		s.p.selectBox(selectedValue, labels).Style(style.Width(216), style.NoShrink(false), style.Shrink(1), style.MinWidth(142)).Label("游戏进程").OnChange(func() {
			defer s.p.publish()
			selected = selectedValue.Peek()
			for i, label := range labels {
				if selected == label {
					s.pid = s.processes[i].PID
					return
				}
			}
		})
		actionButton("刷新进程").Disabled(s.busy).OnClick(s.refreshProcesses)
		captureDisabled := s.busy || s.pid == 0
		primaryButton("抓取记录").Tooltip("先在游戏里打开「招募」→「保底详情」→「招募记录」，逐个切换卡池。").Style(style.MinWidth(100)).Disabled(captureDisabled).OnClick(s.capture)
	})
}

// notice is a slim colored line for a running task or a failure.
func (s *trackerController) notice(message string, color style.Color) {

	ui.Row().Key("notice").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10), style.Padding(8, 14, 8, 14), style.Radius(rowRadius)).Material(smoothFill(color.Alpha(.12))).Style(s.p.slideIn(pageMotion, 0, -6)).Children(func() {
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
					iconButton(iconClose, "关闭日志").OnClick(func() { defer s.p.publish(); s.logOpen = false })
				})

				ui.ScrollView().Style(style.Height(320), style.Width(style.Fill), style.Radius(cardRadius), style.Padding(12, 14, 12, 14)).Material(smoothFill(paletteOf(t).card)).Children(func() {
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
	s.p.selectBox(selectedValue, labels).Key("tracker-server").Label("服务器").Style(style.Width(140)).Disabled(s.busy).OnChange(func() {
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
