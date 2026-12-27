// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"math"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Use matte glass on fixed surfaces. Floating controls and popups refract.
type matte struct {
	blur glass.Blur
	tint s.Color
}

func (m matte) PaintMaterial(p *ui.Painter, r ui.Rect, corners [4]float32) {
	m.blur.PaintMaterial(p, r, corners)
	p.Fill(r, m.tint, corners[0])
}

func frost(t *ui.Theme, opacity float32) matte {
	return matte{glass.Blur{Radius: 18}, t.Background.Alpha(opacity)}
}

// The secondary actions sit on a lighter sheet of frosted glass. Let the
// wallpaper colour through, reserving the refractive rim for the launch card.
func dockGlass(t *ui.Theme) smoothSurface {
	tint, edge := float32(.48), float32(.32)
	if t.Dark {
		tint, edge = .56, .14
	}
	return smoothSurface{
		material: glass.Blur{Radius: 10},
		fill:     t.Background.Alpha(tint),
		line:     s.RGBA(255, 255, 255, edge),
	}
}

const workspaceOpacity = .80

// Cross-fading whole materials briefly exposes sharp wallpaper in the bar.
// Gaussian variances add, so split the blur between the two panes by weight
// and interpolate their combined tint independently.
func workspaceGlass(t *ui.Theme, page float32) ui.Material {
	if page <= 0 {
		return nil
	}
	surface := frost(t, workspaceOpacity*page)
	surface.blur.Radius = 19 * float32(math.Sqrt(float64(page)))
	return surface
}

func titleBarGlass(t *ui.Theme, amount, page float32) ui.Material {
	if page >= 1 {
		return nil
	}
	opacity := float32(.59)
	if t.Dark {
		opacity = .65
	}
	// The workspace underneath already contributes workspaceOpacity*page.
	surface := frost(t, (opacity+.035*amount)*(1-page)/(1-workspaceOpacity*page))
	surface.blur.Radius = (14 + 10*amount) * float32(math.Sqrt(float64(1-page)))
	return surface
}

func floatShadow() s.Attr {
	return s.Shadow(s.BoxShadow{Y: 6, Blur: 22, Color: s.RGBA(0, 0, 0, .20)})
}

func glyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + path + `</svg>`))
}

var (
	starMark     = glyph(`<path fill="currentColor" stroke="none" d="M12 1 15 9 23 12 15 15 12 23 9 15 1 12 9 9Z"/><path d="M4 4l2 2m12 12 2 2M4 20l2-2M18 6l2-2"/>`)
	iconPlay     = glyph(`<path d="M6 4q0-1.6 1.6-.6l12.2 7.5q1.6 1.1 0 2.2L7.6 20.6Q6 21.6 6 20Z" fill="currentColor" stroke="none"/>`)
	iconDownload = glyph(`<path d="M12 3v12m-5-5 5 5 5-5M4 15v4q0 2 2 2h12q2 0 2-2v-4"/>`)
	iconPause    = glyph(`<path d="M8 5v14m8-14v14" stroke-width="4"/>`)
	iconMore     = glyph(`<path d="M5 12h.1M12 12h.1M19 12h.1" stroke-width="3.4"/>`)
	iconGear     = glyph(`<path d="M10 2h4l.8 2.6 1.9 1.1 2.6-.6 2 3.5-1.8 2v2.8l1.8 2-2 3.5-2.6-.6-1.9 1.1L14 22h-4l-.8-2.6-1.9-1.1-2.6.6-2-3.5 1.8-2v-2.8l-1.8-2 2-3.5 2.6.6 1.9-1.1z"/><circle cx="12" cy="12" r="3.4"/>`)
	iconPatch    = glyph(`<path d="m12 3 10 5-10 5L2 8zM3 12l9 4.5 9-4.5M3 16l9 4.5 9-4.5"/>`)
	iconTools    = glyph(`<rect x="3" y="7" width="18" height="14" rx="3"/><path d="M8 7V5a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2M3 12q9 4 18 0M12 13v3"/>`)
	iconBell     = glyph(`<path d="M5.5 10A6.5 6.5 0 0 1 18.5 10c0 4 1 5 2 7H3.5c1-2 2-3 2-7M10 20q2 2.5 4 0M12 2v1"/>`)
	iconMoon     = glyph(`<path d="M20.8 14A9 9 0 0 1 10 3.2 9 9 0 1 0 20.8 14Z"/><path d="M17 3v6m-3-3h6"/>`)
	iconSun      = glyph(`<circle cx="12" cy="12" r="4.2"/><path d="M2 12h2m16 0h2M12 2v2m0 16v2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5"/>`)
	iconGlobe    = glyph(`<circle cx="12" cy="12" r="9.5"/><ellipse cx="12" cy="12" rx="4" ry="9.5"/><path d="M3 12h18"/>`)
	iconCheck    = glyph(`<path d="m4 12 5 5L20 6" stroke-width="2.6"/>`)
	iconDown     = glyph(`<path d="m6 9 6 6 6-6"/>`)
	iconBack     = glyph(`<path d="m14 6-6 6 6 6"/>`)
	iconNext     = glyph(`<path d="m10 6 6 6-6 6"/>`)
	iconClose    = glyph(`<path d="M5 5l14 14M5 19 19 5"/>`)
	iconMinimize = glyph(`<path d="M4 12h16"/>`)
	iconMaximize = glyph(`<rect x="4" y="4" width="16" height="16" rx="2.5"/>`)
	iconRestore  = glyph(`<rect x="3" y="7" width="14" height="14" rx="2"/><path d="M7 4q0-1 2-1h10q2 0 2 2v10q0 2-2 2"/>`)
	iconFolder   = glyph(`<path d="M2 7q0-2 2-2h5l2 2h9q2 0 2 2v9q0 2-2 2H4q-2 0-2-2zM3 10h18"/>`)
	iconGrid     = glyph(`<rect x="3" y="3" width="7" height="7" rx="2"/><rect x="14" y="3" width="7" height="7" rx="2"/><rect x="3" y="14" width="7" height="7" rx="2"/><rect x="14" y="14" width="7" height="7" rx="2"/>`)
	iconRecords  = glyph(`<rect x="5" y="3" width="15" height="18" rx="3"/><path d="M3 8h4m-4 8h4m4-8h5m-5 4h5m-5 4h3"/>`)
	iconRoster   = glyph(`<circle cx="10" cy="8" r="4"/><path d="M3 20q0-5 7-5t7 5M17 5q5 3 0 6m1 4q3 1 3 5"/>`)
	iconHeart    = glyph(`<path d="M12 21 4 13C-2 6 7 0 12 7 17 0 26 6 20 13z"/>`)
	iconCalendar = glyph(`<rect x="3" y="5" width="18" height="16" rx="3"/><path d="M8 3v4m8-4v4M3 10h18M8 15h2m4 0h2"/>`)
	iconAccount  = glyph(`<circle cx="12" cy="12" r="9.5"/><circle cx="12" cy="9" r="3"/><path d="M5.5 19q1-4 6.5-4t6.5 4"/>`)
)

func symbol(icon *ui.SVG, size float32, color s.Color) ui.Element {
	if icon == iconCamp {
		// ui.Icon tints every shape, including the tent and both stars.
		return ui.Image(icon).Element.Style(s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(size/4))
	}
	return ui.Icon(icon).Style(s.Width(size), s.Height(size), s.NoShrink(true), s.TextColor(color))
}

func iconButton(icon *ui.SVG, label string) ui.Element {
	return ui.ButtonBase().Label(label).Tooltip(label).
		Style(s.Width(34), s.Height(34), s.Radius(17), s.Hover(s.Background(s.Palette.Text.Alpha(.09))), s.Pressed(s.Background(s.Palette.Text.Alpha(.16)))).
		Children(func() { symbol(icon, 18, s.Palette.Text) })
}

func actionButton(label string) ui.Element {
	return textButton(label, false)
}

func primaryButton(label string) ui.Element {
	return textButton(label, true)
}

func textButton(label string, primary bool) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	ink, base, hover, down := t.Text, t.Surface.Alpha(.74), t.SurfaceHover, t.SurfacePressed
	if primary {
		ink, base, hover, down = t.AccentText, t.Accent, t.AccentHover, t.AccentPressed
	}
	button := ui.ButtonBase().Label(label).Style(s.Height(34), s.Radius(9), s.Padding(0, 15), s.Gap(6))
	return smoothControl(button, func() (s.Color, s.Color) { return base, t.Text.Alpha(.12) }, hover, down).
		Children(func() {
			ui.Text(label).Style(s.SingleLine(true), s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(ink))
		})
}

func checkBox(value *ui.Signal[bool], label string) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	return ui.CheckboxBase(value).Label(label).Style(s.Gap(8), s.Radius(6), s.MinHeight(24)).Children(func() {
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(4), s.Align(s.Center), s.Justify(s.Center),
			s.Background(t.Surface), s.BorderWidth(1), s.BorderColor(t.TextMuted.Alpha(.5)),
			s.When(value, s.Background(t.Accent), s.BorderColor(t.Accent)), controlMotion()).Children(func() {
			ui.Show(value, func() { symbol(iconCheck, 14, t.AccentText) })
		})
		ui.Text(label).Style(s.SingleLine(true), s.FontSize(13))
	})
}

func toggle(value *ui.Signal[bool], label string) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	left := ui.AnimateTo(func() float32 {
		if value.Get() {
			return 20
		}
		return 3
	}, ui.Animation{Duration: pageMotion, Ease: easeOutCubic})
	return ui.CheckboxBase(value).Label(label).Style(s.Width(s.Fill), s.Height(36), s.Gap(10), s.Radius(6), s.Align(s.Center)).Children(func() {
		ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Medium))
		ui.Spacer()
		ui.Box().Style(s.Width(40), s.Height(23), s.Radius(12), s.Background(t.Text.Alpha(.27)), s.When(value, s.Background(t.Accent)), controlMotion()).Children(func() {
			ui.Box().Style(s.Position(s.Absolute), s.Top(3), s.Left(left.Get), s.Width(17), s.Height(17), s.Radius(9), s.Background(s.Hex("#ffffff")), s.When(value, s.Background(t.AccentText))).Style(s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .18)}))
		})
	})
}

func inputSurface(el ui.Element, t *ui.Theme, open func() bool) ui.Element {
	el.Style(s.Height(34), s.Radius(9), s.Padding(0, 12), s.FontSize(13))
	return smoothControl(el, func() (s.Color, s.Color) {
		line := t.Text.Alpha(.14)
		if el.Focused() || open != nil && open() {
			line = t.Accent
		}
		return t.Surface.Alpha(.66), line
	}, t.SurfaceHover, s.Transparent)
}

func textInput(value *ui.Signal[string]) ui.Element {
	return inputSurface(ui.TextInput(value).Element, ui.Untrack(ui.Current().Theme), nil)
}
