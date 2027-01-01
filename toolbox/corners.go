// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	paneRadius = 24 // launcher, menus, news and dialogs
	cardRadius = 14
	rowRadius  = 11
)

// MyGo consumes a path during ClipPath, FillPath or StrokePath. Keep one
// scratch path per in-flight draw (including nested material paints), never
// one per card. Only the fixed-size contours below use this pool.
var cornerPaths = sync.Pool{New: func() any { return new(ui.Path) }}

// continuousRect uses two mirrored cubic curves per corner. The first two
// control points lie on the straight edge, so curvature starts at zero.
// The diagonal join has matching tangents and curvature on both sides.
func continuousRect(path *ui.Path, r ui.Rect, radius float32) *ui.Path {
	radius = max(0, min(radius, min(r.W, r.H)/3))
	a, b, d := 1.5*radius, .95*radius, .31*radius
	c := 2 * d
	x, y, right, bottom := r.X, r.Y, r.X+r.W, r.Y+r.H
	return path.Reset().MoveTo(x+a, y).
		LineTo(right-a, y).
		CubeTo(right-b, y, right-c, y, right-d, y+d).
		CubeTo(right, y+c, right, y+b, right, y+a).
		LineTo(right, bottom-a).
		CubeTo(right, bottom-b, right, bottom-c, right-d, bottom-d).
		CubeTo(right-c, bottom, right-b, bottom, right-a, bottom).
		LineTo(x+a, bottom).
		CubeTo(x+b, bottom, x+c, bottom, x+d, bottom-d).
		CubeTo(x, bottom-c, x, bottom-b, x, bottom-a).
		LineTo(x, y+a).
		CubeTo(x, y+b, x, y+c, x+d, y+d).
		CubeTo(x+c, y, x+b, y, x+a, y).Close()
}

// Cropping the artwork and its placeholder together avoids square pixels
// at the corners while a cover loads. The optional ring sits inside the crop.
func smoothCover(el ui.Element, radius float32, image ui.ImageSource, base s.Color, placeholder ui.LinearGradient, ring s.Color, width float32) {
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		path := continuousRect(cornerPaths.Get().(*ui.Path), r, radius)
		defer cornerPaths.Put(path)
		p.ClipPath(path, func() {
			if image == nil {
				p.FillGradient(r, placeholder, 0)
			} else {
				p.Fill(r, base, 0)
				p.Image(image, r, ui.Cover)
			}
			if ring.A > 0 {
				p.StrokePath(path, 2*width, ring)
			}
		})
	})
}

// Keep the style radius for shadow, hit testing and focus. The visible fill,
// outline and glass all use the same contour on Windows as well as macOS.
type smoothSurface struct {
	material         ui.Material
	fill, line, down s.Color
}

func smoothFill(color s.Color) smoothSurface  { return smoothSurface{fill: color} }
func smoothGlass(m ui.Material) smoothSurface { return smoothSurface{material: m} }

func smoothHover(el ui.Element, hover, down s.Color) ui.Element {
	return smoothControl(el, func() (s.Color, s.Color) { return s.Transparent, s.Transparent }, hover, down)
}

func (m smoothSurface) AttachMaterial(el ui.Element) ui.Material {
	if interactive, ok := m.material.(interface{ AttachMaterial(ui.Element) ui.Material }); ok {
		m.material = interactive.AttachMaterial(el)
	}
	return m
}

func (m smoothSurface) PaintMaterial(p *ui.Painter, r ui.Rect, radii [4]float32) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	if m.down.A != 0 && p.Pressed() && !p.Disabled() {
		m.fill = m.down
	}
	if m.material == nil && m.fill.A == 0 && m.line.A == 0 {
		return
	}
	path := cornerPaths.Get().(*ui.Path)
	defer cornerPaths.Put(path)
	if m.material != nil || m.fill.A != 0 {
		continuousRect(path, r, radii[0])
	}
	if m.material != nil {
		p.ClipPath(path, func() {
			m.material.PaintMaterial(p, r, radii)
		})
	}
	if m.fill.A != 0 {
		p.FillPath(path, m.fill)
	}
	if m.line.A != 0 && r.W > 1 && r.H > 1 {
		inside := ui.Rect{X: r.X + .5, Y: r.Y + .5, W: r.W - 1, H: r.H - 1}
		p.StrokePath(continuousRect(path, inside, radii[0]-.5), 1, m.line)
	}
}

// Bind both the idle and hover fills to one contour. Selection can change
// independently while the pointer is still inside a control.
func smoothControl(el ui.Element, normal func() (s.Color, s.Color), hover, down s.Color) ui.Element {
	over := ui.NewSignal(false)
	fill := ui.AnimateColorTo(func() s.Color {
		if over.Get() {
			return hover
		}
		c, _ := normal()
		return c
	}, ui.Animation{Duration: 120 * time.Millisecond, Ease: easeOutCubic})
	return el.OnHover(over.Set).MaterialFunc(func() ui.Material {
		_, line := normal()
		return smoothSurface{fill: fill.Get(), line: line, down: down}
	})
}
