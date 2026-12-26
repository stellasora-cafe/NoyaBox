// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBannerKeepsImageEdgesAndSlides(t *testing.T) {
	makeBanner := func(fill color.Color) eventBanner {
		src := image.NewRGBA(image.Rect(0, 0, bannerWidth, bannerHeight/2))
		draw.Draw(src, src.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
		draw.Draw(src, image.Rect(0, 0, 8, src.Bounds().Dy()), image.NewUniform(color.RGBA{B: 255, A: 255}), image.Point{}, draw.Src)
		return eventBanner{Image: ui.NewBitmap(src)}
	}
	p := &panel{banners: []eventBanner{
		makeBanner(color.RGBA{R: 255, A: 255}),
		makeBanner(color.RGBA{G: 255, A: 255}),
	}}
	var clock *ui.Context
	tester := ui.NewTester(func() {
		clock = ui.Current()
		ui.Column().Style(s.Width(bannerWidth)).Children(func() { p.bannerView(ui.DarkTheme()) })
	}, bannerWidth, bannerHeight)
	y := bannerHeight / 2
	if edge := tester.Image().RGBAAt(3, y); edge.B < 240 {
		t.Fatalf("banner edge was clipped by scaling: %v", edge)
	}
	if color := tester.Image().RGBAAt(bannerWidth/2, 20); color.R > 120 {
		t.Fatalf("wide banner was stretched to cover the stage: %v", color)
	}
	p.carousel.interval = 5 * time.Second
	if !p.carousel.move(len(p.banners), -1, clock.Now(), 0) || p.carousel.index != 1 {
		t.Fatal("previous slide did not wrap from first to last")
	}
	p.publish()
	tester.Frame()
	tester.Advance(bannerSlideTime/2 - 16*time.Millisecond)
	frame := tester.Image()
	if left, right := frame.RGBAAt(20, y), frame.RGBAAt(bannerWidth-20, y); left.G < 220 || right.R < 220 {
		t.Fatalf("mid-slide should show both banners: left=%v right=%v", left, right)
	}
	tester.Advance(bannerSlideTime)
	if center := tester.Image().RGBAAt(bannerWidth/2, y); center.G < 240 {
		t.Fatalf("slide did not finish: %v", center)
	}
	p.carousel.start = clock.Now().Add(-time.Second)
	tester.Press(ui.Point{X: 210, Y: float32(y)}, 0)
	tester.MoveTo(ui.Point{X: 114, Y: float32(y)})
	tester.Release(ui.Point{X: 114, Y: float32(y)})
	if p.carousel.index != 0 || p.carousel.direction != 1 {
		t.Fatal("dragging left should advance and wrap to the first banner")
	}
}
