// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func pausedCaption(action string) string {
	switch action {
	case installGame:
		return "下载已暂停"
	case updateGame:
		return "更新已暂停"
	case repairGame:
		return "修复已暂停"
	default:
		return "卸载未完成"
	}
}

func taskCaption(action string, fraction float64, speed string) string {
	var label string
	switch action {
	case installGame:
		label = "正在下载"
	case updateGame:
		label = "正在更新"
	case repairGame:
		label = "正在修复"
	case uninstallGame:
		label = "正在卸载"
	case verifyGame:
		label = "正在校验"
	default:
		return "正在准备"
	}
	if fraction > 0 {
		return fmt.Sprintf("%s   %.0f%%%s", label, min(1, fraction)*100, speed)
	}
	return label
}

func (p *panel) launchCard(t *ui.Theme, launch func()) {
	v := p.signals
	hover := ui.NewSignal(false)
	playable := ui.NewMemo(func() bool {
		state, g := v.launch.Get(), v.games.Get()
		c := g.current
		return !state.busy && !g.waiting && c.ready()
	})
	lit := func() bool { return playable.Get() && hover.Get() }
	press := ui.NewAnimated(1, ui.Snappy)
	ui.Box().Style(s.Width(s.Fill), s.Height(88), s.Radius(paneRadius), floatShadow(), ui.LivePose(ui.AnimatedPose{Scale: press}),
		s.When(lit, s.Translate(0, -2)), ui.Animate(&ui.Transition{Pose: true, Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: easeOutCubic}})).
		Material(smoothGlass(glass.Glass{Tint: t.Background.Alpha(.41)})).OnHover(hover.Set).Children(func() {
		// The launcher and the picker are independent targets. A press on the
		// picker or cancel control must not bubble into a game launch.
		ui.Show(playable.Get, func() {
			ui.ButtonBase().Key("launch").Label(launchGameAction).Tooltip(launchGameAction).
				Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Top(0), s.Radius(paneRadius),
					s.Opacity(0), s.When(lit, s.Opacity(.54)), s.Pressed(s.Opacity(1)),
					ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: easeOutCubic}})).
				Material(smoothFill(t.Accent.Alpha(.15))).
				OnClick(func() {
					if !playable.Peek() {
						return
					}
					press.Play([]ui.Keyframe{{At: 0, Value: 1}, {At: 85 * time.Millisecond, Value: .961, Ease: easeOutCubic}, {At: 330 * time.Millisecond, Value: 1, Ease: easeOutCubic}})
					launch()
				})
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, 14), s.Align(s.Center), s.Gap(13)).Children(func() {
			ui.Box().Style(s.Width(58), s.Height(58), s.NoShrink(true), s.When(lit, s.Scale(1.06)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: easeOutCubic}})).Draw(drawBadge)
			p.gameTitle(t)
			ui.Dynamic(func() {
				g, state := v.games.Get(), v.launch.Get()
				switch {
				case state.busy || g.waiting:
					p.taskControl(t, state, g.waiting)
				case g.current.running:
					ui.ButtonBase().Key("running").Label("运行中").Tooltip("运行中").Disabled(true).DimDisabled(false).
						Style(s.Width(54), s.Height(54), s.Radius(27), s.Background(t.Surface.Alpha(.53)), p.reveal(0, 0, 8)).Children(func() {
						symbol(iconCheck, 25, t.Accent)
					})
				case playable.Get():
					ui.Box().Style(s.Width(58), s.Height(58), s.Align(s.Center), s.Justify(s.Center), p.reveal(0, -12, 0)).Children(func() {
						symbol(iconNext, 30, t.Text).Style(s.When(lit, s.Translate(6, 0)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: easeOutCubic}}))
					})
				default:
					p.installButton(t, state, g.current)
				}
			})
		})
	})
}

func (p *panel) installButton(t *ui.Theme, state launchState, c clientInfo) {
	label, action := p.nextAction()
	key, icon := "launch", iconDownload
	if c.installTarget() {
		key = "install"
	} else if !c.local() {
		label, key = "下载游戏", "downloads"
	}
	if action == confirmPatchAction {
		label, icon = "保留并启动", iconPlay
	}
	if c.pending != "" {
		label = "继续" + map[string]string{installGame: "下载", updateGame: "更新", repairGame: "修复", uninstallGame: "卸载"}[c.pending]
	}
	ui.ButtonBase().Key(key).Label(label).
		Style(s.MinWidth(142), s.Height(56), s.Padding(0, 14), s.Radius(18), s.Gap(7),
			s.Shadow(s.BoxShadow{Y: 3, Blur: 9, Color: s.RGBA(0, 0, 0, .16)}), s.Pressed(s.Scale(.95)), ui.Animate(&ui.Transition{Animation: ui.Snappy})).
		Material(smoothGlass(glass.Glass{Interactive: true, Tint: t.Accent})).
		OnClick(func() {
			if state.region != p.region {
				return
			}
			if c.installTarget() {
				p.installSelected(state.region, c.directory)
				return
			}
			if !c.local() {
				p.openDownloads()
				return
			}
			p.startPrimary()
		}).Children(func() {
		symbol(icon, 20, t.AccentText)
		ui.Text(label).Style(s.FontWeight(s.Bold), s.FontSize(16), s.TextColor(t.AccentText), s.SingleLine(true))
	})
}

func (p *panel) taskControl(t *ui.Theme, state launchState, waiting bool) {
	v := p.signals
	transfer := p.transfers[state.region]
	canCancel := waiting || state.action != uninstallGame
	label, icon := "取消", iconClose
	switch {
	case waiting || startsGame(state.action):
		label = "取消启动"
	case state.action == installGame || state.action == repairGame || state.action == updateGame:
		label, icon = "暂停", iconPause
	case !canCancel:
		label = "请稍候"
	}
	ui.ButtonBase().Key("cancel").Label(label).Tooltip(label).Disabled(!canCancel).DimDisabled(false).
		Style(s.Width(52), s.Height(52), s.Radius(26), s.Margin(0, 4), s.Hover(s.Background(t.Text.Alpha(.08))), s.Pressed(s.Scale(.92)), p.reveal(0, 6, 0)).
		OnClick(func() {
			if !canCancel || p.region != state.region {
				return
			}
			if waiting && p.launchRequested {
				// The version check can finish, but must no longer start a game.
				p.launchRequested, p.protectedRequested = false, false
				p.status = ""
				p.publish()
			} else if transfer != nil && p.transfers[state.region] == transfer {
				transfer.cancel()
			} else if transfer == nil && p.cancel != nil && state.action == p.action && state.busy {
				p.cancel()
			}
		}).
		Children(func() {
			ui.Show(func() bool { return v.fraction.Get() <= 0 || waiting || startsGame(state.action) }, func() {
				turn := ui.Keyframes([]ui.Keyframe{{At: 0, Value: 0}, {At: 980 * time.Millisecond, Value: 2 * math.Pi}}, ui.KeyframeOptions{Repeat: ui.RepeatForever})
				progressRing(t, turn, true)
			}, func() {
				fill := ui.AnimateTo(func() float32 { return float32(v.fraction.Get()) }, ui.Animation{Duration: 190 * time.Millisecond, Ease: easeOutCubic})
				progressRing(t, fill, false)
			})
			if canCancel {
				symbol(icon, 18, t.Text)
			}
		})
}

func progressRing(t *ui.Theme, x *ui.Animated, indeterminate bool) {
	ring := ui.Box().Style(s.Position(s.Absolute), s.Top(2), s.Left(2), s.Width(48), s.Height(48))
	ui.Effect(func() { x.Get(); ring.Repaint() })
	ring.Draw(func(canvas *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		canvas.StrokePath(new(ui.Path).Circle(cx, cy, 20), 2.5, t.Text.Alpha(.14))
		start, sweep := -math.Pi/2, float64(x.Peek())*2*math.Pi
		if indeterminate {
			start += float64(x.Peek())
			sweep = math.Pi * .68
		}
		path := new(ui.Path)
		for i := 0; i <= 72; i++ {
			a := start + sweep*float64(i)/72
			px, py := cx+20*float32(math.Cos(a)), cy+20*float32(math.Sin(a))
			if i == 0 {
				path.MoveTo(px, py)
			} else {
				path.LineTo(px, py)
			}
		}
		canvas.StrokePath(path, 2.8, t.Accent)
	})
}
