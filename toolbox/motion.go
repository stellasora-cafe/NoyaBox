// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"time"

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

// slideIn fades an element in from dx, dy as it appears. Only the entrance and
// exit move: a page growing as its data arrives keeps its layout still.
func (p *panel) slideIn(d time.Duration, dx, dy float32) ui.ElementTransition {
	if !p.animated() {
		return ui.ElementTransition{Duration: -1}
	}
	return ui.ElementTransition{
		Duration: d, Ease: easeOutCubic, Colors: true,
		Enter:        &ui.Motion{Opacity: 0, X: dx, Y: dy},
		Exit:         &ui.Motion{Opacity: 0},
		ExitDuration: d / 2,
	}
}

// modalTransitions fade the backdrop and lift the panel into place.
func (p *panel) modalTransitions() (backdrop, panel ui.ElementTransition) {
	if !p.animated() {
		return ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	}
	backdrop = ui.ElementTransition{Duration: modalMotion, Ease: easeOutCubic, Colors: true, Enter: &ui.Motion{Opacity: 0}}
	panel = ui.ElementTransition{Duration: modalMotion, Ease: easeOutCubic, Colors: true, Enter: &ui.Motion{Opacity: 0, Scale: .955, Y: 14}}
	return backdrop, panel
}

// glide moves a value such as an indicator's position smoothly to target.
func (p *panel) glide(e ui.Element, key any, target float32, d time.Duration) float32 {
	if !p.animated() {
		return e.Jump(key, target)
	}
	return e.AnimateTo(key, target, ui.Animation{Duration: d, Ease: easeOutCubic})
}

// fill animates a meter from empty the first time it shows, then from where it
// was to each new value.
func (p *panel) fill(e ui.Element, value float32) float32 {
	if !p.animated() {
		return e.Jump("fill", value)
	}
	shown := ui.Local(e, "fill-shown", func() bool { return false })
	if !*shown {
		*shown = true
		e.Jump("fill", 0)
	}
	return e.AnimateTo("fill", value, ui.Animation{Duration: meterMotion, Ease: easeOutCubic, NonMotion: true})
}

// animatedModal is ui.Modal's look with an entrance: a dimmed backdrop fading in
// under a panel that rises and settles.
func (p *panel) animatedModal(c *ui.Context, open *bool, t *ui.Theme, fn func()) ui.Element {
	if !*open {
		return ui.Element{}
	}
	backdropMotion, panelMotion := p.modalTransitions()
	width, height := c.Size()
	return ui.DialogBase(c, open, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(8, 12, 26, .46)).Transition(backdropMotion)
		panel.Padding(22, 24, 20, 24).Gap(12).Radius(18).Background(t.Background).
			MaxWidth(width-40).MaxHeight(height-40).
			Shadow(0, 18, 48, 0, ui.RGBA(8, 12, 30, .30)).
			Transition(panelMotion)
		fn()
	})
}
