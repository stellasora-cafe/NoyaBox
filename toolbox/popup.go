// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func popupGlass(t *ui.Theme, tint float32) ui.Material {
	return smoothGlass(glass.Glass{Tint: t.Background.Alpha(tint), Clarity: .35})
}

// popupContent is the common glass surface for anchored menus, pickers and
// lists. The framework owns placement, focus, keyboard input and dismissal.
func (p *panel) popupContent(box ui.Element, t *ui.Theme, side ui.Side) ui.Element {
	box.Style(s.Radius(paneRadius), s.Padding(7), floatShadow(), p.popupMotion(side)).
		Material(popupGlass(t, .40))
	return ui.Column().Style(s.MinHeight(0), p.popupFade())
}

// The glass leads on the way in. Fade the content before the panel
// contracts so the text never collapses into the button.
func (p *panel) popupFade() s.Attr {
	if !p.animated() {
		return s.Of()
	}
	return s.Of(p.entrance(56*time.Millisecond, 175*time.Millisecond, 0, 0),
		ui.Animate(&ui.Transition{Opacity: true, ExitDuration: 85 * time.Millisecond}), s.Exit(s.Opacity(0)))
}

func (p *panel) popupMotion(side ui.Side) s.Attr {
	if !p.animated() {
		return s.Of()
	}
	// Keep the automatic transform origin at the actual anchor, including
	// when a field near the window edge has to open on the opposite side.
	dy := float32(-7)
	if side == ui.SideTop {
		dy = 11
	}
	folded := s.Of(s.Scale(.58), s.ScaleY(.21), s.Translate(0, dy), s.Opacity(0))
	if side == 0 {
		// Centered dialogs have no anchor. Keep their proportions intact.
		folded = s.Of(s.Scale(.88), s.Translate(0, 14), s.Opacity(0))
	}
	return s.Of(s.Enter(folded), s.Exit(folded), ui.Animate(&ui.Transition{
		Flip:         true,
		Animation:    ui.Animation{Duration: 285 * time.Millisecond, Ease: ui.CubicBezier(.19, .89, .32, 1.07)},
		ExitDuration: 185 * time.Millisecond, ExitEase: ui.CubicBezier(.45, 0, .54, 1),
	}))
}

func popupRow(row ui.Element, ink s.Color) ui.Element {
	return row.FocusRingOffset(-2).Style(s.NoShrink(true), s.Height(34), s.Padding(0, 11), s.Align(s.Center), s.Gap(10), s.Radius(rowRadius)).
		MaterialFunc(func() ui.Material {
			m := smoothSurface{down: ink.Alpha(.16)}
			if row.Focused() {
				m.fill = ink.Alpha(.10)
			}
			return m
		})
}

type actionMenu struct {
	parts *ui.MenuParts
	t     *ui.Theme
	p     *panel
	row   s.Attr
}

func (p *panel) actionPopup(trigger ui.Element, open *ui.Signal[bool], place ui.Placement, width float32, build func(*actionMenu)) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	parts := trigger.MenuBase(open)
	place.SwallowOutside = true
	parts.Popup(func(box ui.Element) {
		box.Style(s.Width(width))
		p.popupContent(box, t, place.Side).Style(s.Overflow(s.Scroll)).Children(func() {
			build(&actionMenu{parts: parts, t: t, p: p, row: s.Of()})
		})
	}, place)
	return trigger
}

func (p *panel) menuButton(label string, open *ui.Signal[bool], align s.Alignment, build func(*actionMenu)) ui.Element {
	button := actionButton(label).Style(s.When(open.Get, s.Background(s.Palette.Text.Alpha(.16))))
	button.Children(func() { symbol(iconDown, 14, s.Palette.TextMuted) })
	return p.actionPopup(button, open, ui.Placement{Side: ui.SideBottom, Align: align, Offset: 8}, 276, build)
}

func (m *actionMenu) item(icon *ui.SVG, label string, disabled bool, run func()) ui.Element {
	ink := m.t.Text
	if icon == iconTrash {
		// Keep destructive actions legible over bright wallpaper.
		ink = s.Hex("#AD1828")
		if m.t.Dark {
			ink = s.Hex("#FFB7B1")
		}
	}
	return popupRow(m.parts.Item(), ink).Label(label).Disabled(disabled).Style(m.row).
		OnClick(func() { defer m.p.publish(); run() }).Children(func() {
		symbol(icon, 17, ink)
		ui.Text(label).Style(s.FontSize(14), s.TextColor(ink), s.SingleLine(true), s.Ellipsis("…"))
	})
}

func (m *actionMenu) separator() {
	m.parts.Separator().Style(s.NoShrink(true), s.Height(1), s.Margin(3, 10), s.Background(m.t.Text.Alpha(.14)))
}

// SelectBase keeps keyboard search, selection and OnChange on the trigger.
// Longer account and process lists only mount the options in the viewport.
func (p *panel) selectBox(selected *ui.Signal[string], options []string) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	sel := ui.SelectBase(selected)
	trigger := inputSurface(sel.Trigger.Value(selected), t, sel.Open).Style(s.MinWidth(140), s.Align(s.Center), s.Gap(6),
		s.Justify(s.SpaceBetween), s.Overflow(s.Clip)).Children(func() {
		ui.Text(selected).Style(s.SingleLine(true), s.Ellipsis("…"), s.FontSize(13))
		symbol(iconDown, 14, t.TextMuted)
	})
	sel.Popup(func(box ui.Element) {
		box.Style(s.MaxWidth(450), s.MaxHeight(320))
		rows := p.popupContent(box, t, ui.SideBottom)
		fill := func(label string, item ui.Element) {
			popupRow(item, t.Text).Label(label).Children(func() {
				ui.Box().Style(s.Width(15), s.NoShrink(true)).Children(func() {
					ui.Show(func() bool { return selected.Get() == label }, func() { symbol(iconCheck, 15, t.Accent) })
				})
				ui.Text(label).Style(s.FontSize(13), s.TextColor(t.Text), s.SingleLine(true), s.Ellipsis("…"))
			})
		}
		if len(options) > 12 {
			rows.Children(func() { sel.Items(options, fill) })
			return
		}
		rows.Style(s.Overflow(s.Scroll)).Children(func() {
			for _, option := range options {
				fill(option, sel.Item(option))
			}
		})
	}, ui.Placement{Side: ui.SideBottom, Offset: 7, SwallowOutside: true})
	return trigger
}
