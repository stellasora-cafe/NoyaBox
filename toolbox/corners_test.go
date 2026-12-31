// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestNestedCornerPaint(t *testing.T) {
	white, red := s.Hex("#ffffff"), s.Hex("#cc1100")
	paint := func(reuse bool) []byte {
		v := ui.NewTester(func() {
			ui.Box().Style(s.Width(160), s.Height(88)).Draw(func(p *ui.Painter, r ui.Rect) {
				inside := ui.Rect{X: 12, Y: 20, W: 150, H: 67}
				if reuse {
					smoothSurface{material: insetCorner{inside, red}, line: white}.PaintMaterial(p, r, [4]float32{24})
					return
				}
				p.ClipPath(continuousRect(new(ui.Path), r, 24), func() {
					p.FillPath(continuousRect(new(ui.Path), inside, 11), red)
				})
				p.StrokePath(continuousRect(new(ui.Path), ui.Rect{X: .5, Y: .5, W: 159, H: 87}, 23.5), 1, white)
			})
		}, 160, 88)
		return bytes.Clone(v.Image().Pix)
	}
	if !bytes.Equal(paint(true), paint(false)) {
		t.Fatal("nested fill changed the surrounding clip or stroke")
	}
}

type insetCorner struct {
	r ui.Rect
	c s.Color
}

func (i insetCorner) PaintMaterial(p *ui.Painter, _ ui.Rect, _ [4]float32) {
	smoothFill(i.c).PaintMaterial(p, i.r, [4]float32{11})
}

func BenchmarkCornerContour(b *testing.B) {
	r := ui.Rect{X: .5, Y: 3, W: 159, H: 87}
	b.Run("new", func(b *testing.B) {
		for b.Loop() {
			continuousRect(new(ui.Path), r, cardRadius)
		}
	})
	b.Run("reuse", func(b *testing.B) {
		for b.Loop() {
			path := continuousRect(cornerPaths.Get().(*ui.Path), r, cardRadius)
			cornerPaths.Put(path)
		}
	})
}

func TestContinuousCornersAndDockGlass(t *testing.T) {
	// Broad colour changes should show through. The sharp dividing edge
	// should blur, and the outer corners should show untouched wallpaper.
	for _, theme := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		v := ui.NewTester(func() {
			ui.Box().Style(s.Width(320), s.Height(56), s.Background(s.Hex("#000000"))).Children(func() {
				ui.Box().Style(s.Position(s.Absolute), s.Left(160), s.Width(160), s.Height(56), s.Background(s.Hex("#ffffff")))
				ui.Box().Style(s.Width(320), s.Height(56), s.Radius(18)).Material(dockGlass(theme))
			})
		}, 320, 56)
		img := v.Image()
		for _, y := range []int{0, 55} {
			if img.RGBAAt(1, y).R > 4 || img.RGBAAt(318, y).R < 251 {
				t.Fatal("glass leaked outside the continuous corner")
			}
		}
		left, right := int(img.RGBAAt(64, 28).R), int(img.RGBAAt(256, 28).R)
		mid := int(img.RGBAAt(160, 28).R)
		if right-left < 65 || mid-left < 15 || right-mid < 15 {
			t.Fatalf("expected translucent, blurred dock: %d %d %d", left, mid, right)
		}
		checkBindings(t, v)
	}
}

func TestContinuousCoverMatchesCard(t *testing.T) {
	white, black := s.Hex("#ffffff"), s.Hex("#000000")
	v := ui.NewTester(func() {
		ui.Row().Style(s.Background(black), s.Width(320), s.Height(88)).Children(func() {
			box := func() ui.Element { return ui.Box().Style(s.Width(160), s.Height(88), s.Radius(paneRadius)) }
			box().Material(smoothFill(white))
			smoothCover(box(), paneRadius, nil, black, ui.LinearGradient{From: white, To: white}, s.Transparent, 0)
		})
	}, 320, 88)
	img := v.Image()
	for y := 0; y < 36; y++ {
		for x := 0; x < 36; x++ {
			a := img.RGBAAt(x, y).R
			for _, c := range []uint8{img.RGBAAt(159-x, y).R, img.RGBAAt(x, 87-y).R, img.RGBAAt(160+x, y).R} {
				if a < 16 && c > 239 || a > 239 && c < 16 {
					t.Fatalf("inconsistent corner at %d,%d: %d %d", x, y, a, c)
				}
			}
		}
	}
	if img.RGBAAt(3, 3).R > 5 || img.RGBAAt(9, 9).R < 250 || img.RGBAAt(36, 0).R < 250 {
		t.Fatal("unexpected corner extent")
	}
}
