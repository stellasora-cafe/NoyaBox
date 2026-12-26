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
	viewMotion      = 210 * time.Millisecond // Launcher, game tools and diagnostics.
	pageMotion      = 170 * time.Millisecond // Tracker pages, record modes and the chosen traveler.
	modalMotion     = 190 * time.Millisecond
	indicatorMotion = 240 * time.Millisecond
	meterMotion     = 520 * time.Millisecond
)

// easeOutCubic is the curve of every transition: quick to start, gentle to land.
var easeOutCubic = ui.CubicBezier(0.33, 1, 0.68, 1)

// Views without a window (tests rendering frames on a still clock) show every
// change at once, so what they find never depends on time.
func (p *panel) animated() bool {
	return p != nil && p.window != nil
}

func (p *panel) slideIn(d time.Duration, dx, dy float32) s.Attr {
	if !p.animated() {
		return s.Of()
	}
	return s.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: d, Ease: easeOutCubic}, ExitDuration: d / 2}), s.Enter(s.Opacity(0), s.Translate(dx, dy)), s.Exit(s.Opacity(0)))
}

func (p *panel) animatedModal(dismiss func(), t *ui.Theme, fn func()) {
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
		backdrop.Style(s.Background(s.RGBA(8, 12, 26, .46)), p.slideIn(modalMotion, 0, 0))
		panel.Style(s.Padding(22, 24, 20, 24), s.Gap(12), s.Radius(18), s.Background(t.Background),
			s.MaxWidth(func() float32 { return c.Size().Get().Width - 40 }), s.MaxHeight(func() float32 { return c.Size().Get().Height - 40 }),
			s.Shadow(s.BoxShadow{Y: 18, Blur: 48, Color: s.RGBA(8, 12, 30, .30)}), p.slideIn(modalMotion, 0, 14))
		if p.animated() {
			panel.Style(s.Enter(s.Opacity(0), s.Scale(.955), s.Translate(0, 14)))
		}
		fn()
	})
}
