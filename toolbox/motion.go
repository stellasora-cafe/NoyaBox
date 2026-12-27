// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// MyGo drives these transitions itself: it asks for frames only while a value
// or a transition is moving and stops once everything has arrived, so a still
// window does no animation work.

const (
	titleEnterMotion = 140 * time.Millisecond
	titleLeaveMotion = 170 * time.Millisecond
	workspaceMotion  = 255 * time.Millisecond
	viewMotion       = 210 * time.Millisecond // Launcher, game tools and diagnostics.
	pageMotion       = 170 * time.Millisecond // Tracker pages, record modes and the chosen traveler.
	modalMotion      = 190 * time.Millisecond
	indicatorMotion  = 240 * time.Millisecond
	meterMotion      = 520 * time.Millisecond
)

// easeOutCubic is the curve of every transition: quick to start, gentle to land.
var easeOutCubic = ui.CubicBezier(0.33, 1, 0.68, 1)

// Views without a window (tests rendering frames on a still clock) show every
// change at once, so what they find never depends on time.
func (p *panel) animated() bool {
	return p != nil && (p.animateUI || p.window != nil)
}

func (p *panel) slideIn(d time.Duration, dx, dy float32) s.Attr {
	if !p.animated() {
		return s.Of()
	}
	return s.Of(p.entrance(0, d, dx, dy), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: d, Ease: easeOutCubic}, ExitDuration: d / 2}), s.Exit(s.Opacity(0)))
}

// Keep the section keyed while it leaves. Reopening mid-collapse then
// reverses the same transition instead of adding a second copy to the layout.
func (p *panel) foldSection(key string, visible func() bool, body func(), layout ...s.Attr) {
	section := s.Of(s.Width(s.Fill), s.NoShrink(true), s.Of(layout...))
	if !p.animated() {
		ui.Show(visible, func() { ui.Column().Style(section).Children(body) })
		return
	}
	folded := s.Of(s.Collapse(true), s.Opacity(0))
	ui.For(func() []string {
		if visible() {
			return []string{key}
		}
		return nil
	}, func(id string) string { return id }, func(string) {
		ui.Column().Style(section,
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: pageMotion, Ease: easeOutCubic}}),
			s.Enter(folded), s.Exit(folded)).Children(body)
	})
}

func controlMotion() s.Attr {
	return ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: easeOutCubic}})
}

// Enter styles are skipped when an entire subtree mounts together. Drive
// the visible entrance from the component's own clock, including first paint.
// LivePose and LiveOpacity don't invalidate layout or reset focus.
func (p *panel) entrance(delay, duration time.Duration, x, y float32) s.Attr {
	if !p.animated() {
		return s.Of()
	}
	move := func(from float32) *ui.Animated {
		if from == 0 {
			return nil
		}
		return ui.Keyframes([]ui.Keyframe{{Value: from}, {At: duration, Value: 0, Ease: easeOutCubic}}, ui.KeyframeOptions{Delay: delay})
	}
	fade := ui.Keyframes([]ui.Keyframe{{Value: 0}, {At: duration * 3 / 4, Value: 1, Ease: easeOutCubic}}, ui.KeyframeOptions{Delay: delay, NonMotion: true})
	return s.Of(ui.LivePose(ui.AnimatedPose{X: move(x), Y: move(y)}), ui.LiveOpacity(fade))
}

func (p *panel) reveal(delay time.Duration, x, y float32) s.Attr {
	if !p.animated() {
		return s.Of()
	}
	return s.Of(p.entrance(delay, 355*time.Millisecond, x, y), ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: 175 * time.Millisecond, Ease: easeOutCubic},
	}), s.Exit(s.Opacity(0), s.Translate(-x/2, -y/2)))
}

func (p *panel) titleMotion() s.Attr {
	if !p.animated() {
		return s.Of()
	}
	return s.Of(p.entrance(50*time.Millisecond, 300*time.Millisecond, 0, 19),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 155 * time.Millisecond, Ease: easeOutCubic}}),
		s.Exit(s.Opacity(0), s.Translate(0, -18)))
}

func (p *panel) dockMotion() s.Attr {
	if !p.animated() {
		return s.Of()
	}
	return s.Of(p.entrance(35*time.Millisecond, 440*time.Millisecond, 0, 192),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 250 * time.Millisecond, Ease: ui.CubicBezier(.42, 0, .83, .6)}}),
		s.Exit(s.Translate(0, 208), s.Opacity(.15)))
}

func (p *panel) animatedModal(dismiss func(), t *ui.Theme, fn func()) {
	p.glassDialog(dismiss, t, 22, fn)
}

func (p *panel) glassDialog(dismiss func(), t *ui.Theme, padding float32, fn func()) {
	c := ui.Current()
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(show, prev bool) {
		if !show {
			if dismiss == nil {
				open.Set(true)
				return
			}
			dismiss()
			p.publish()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, .29)), p.slideIn(modalMotion, 0, 0))
		panel.Material(popupGlass(t, .64)).Style(s.Padding(padding), s.Gap(12), s.Radius(paneRadius),
			s.MaxWidth(func() float32 { return c.Size().Get().Width - 24 }), s.MaxHeight(func() float32 { return c.Size().Get().Height - 24 }),
			s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(0, 0, 0, .28)}), p.popupMotion(0))
		ui.Themed(t).Style(s.Background(s.Transparent), p.popupFade()).Children(fn)
	})
}
