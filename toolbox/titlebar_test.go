// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestNewsButtonOnlyHighlightsOnHover(t *testing.T) {
	p := dashboardPanel(t)
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	bell := controlCenter(t, v, "游戏资讯")
	// Sample the button padding beside the glyph. Keep the pointer on the
	// title bar so its own blur stays the same throughout the comparison.
	background := func(at ui.Point) color.RGBA {
		v.MoveTo(at)
		v.Advance(250 * time.Millisecond)
		return v.Image().RGBAAt(int(bell.X)-13, int(bell.Y))
	}
	away := ui.Point{X: 440, Y: bell.Y}
	idle := background(away)
	if background(bell) == idle || background(away) != idle {
		t.Fatal("news highlight did not follow the pointer")
	}
	clickDashboard(t, v, "游戏资讯")
	if !p.appearance.HideNews || background(away) != idle {
		t.Fatal("news visibility changed the resting button background")
	}
	checkBindings(t, v)
}

func TestTitleBarBlurFollowsPointer(t *testing.T) {
	// The fine stripes should dissolve into the glass, while the broad dark
	// and light areas still show through. A flat opaque tint would lose both.
	art := image.NewRGBA(image.Rect(0, 0, 960, 540))
	for y := range 540 {
		for x := range 960 {
			c := color.RGBA{A: 255}
			if x >= 576 || x >= 384 && x/32%2 != 0 {
				c = color.RGBA{255, 255, 255, 255}
			}
			art.SetRGBA(x, y, c)
		}
	}
	for _, dark := range []bool{false, true} {
		p := dashboardPanel(t)
		p.appearance.Dark, p.animateUI = dark, true
		p.background = ui.NewBitmap(art)
		v := ui.NewTester(p.view, 960, 540)
		inside, outside := ui.Point{X: 480, Y: 24}, ui.Point{X: 480, Y: 90}
		contrast := func() int {
			img := v.Image()
			return int(img.RGBAAt(496, 24).R) - int(img.RGBAAt(464, 24).R)
		}
		v.MoveTo(outside)
		v.Advance(wallpaperMotion + titleLeaveMotion)
		idle := contrast()
		v.MoveTo(inside)
		v.Frame()
		enter := contrast()
		v.Advance(140 * time.Millisecond)
		over := contrast()
		img := v.Image()
		broad := int(img.RGBAAt(676, 24).R) - int(img.RGBAAt(310, 24).R)
		if idle < 30 || idle > 65 || enter >= idle || enter <= over || over < -12 || over > 12 || broad < 40 {
			t.Fatalf("dark=%v: contrast idle=%d entering=%d over=%d broad=%d", dark, idle, enter, over, broad)
		}
		v.MoveTo(controlCenter(t, v, "设置"))
		v.Advance(190 * time.Millisecond)
		if contrast() != over {
			t.Fatal("moving onto a title bar button lost the blur")
		}
		v.MoveTo(outside)
		v.Advance(50 * time.Millisecond)
		if exit := contrast(); exit <= over || exit >= idle {
			t.Fatalf("missing fade on exit: %d -> %d -> %d", over, exit, idle)
		}
		v.MoveTo(inside)
		v.Advance(150 * time.Millisecond)
		if contrast() != over {
			t.Fatal("re-entering mid-transition did not reverse the blur")
		}
		v.MoveTo(outside)
		v.Advance(180 * time.Millisecond)
		if after := contrast(); after != idle {
			t.Fatalf("title bar did not return to idle: %d, want %d", after, idle)
		}
		toggle := controlCenter(t, v, map[bool]string{false: "切换深色模式", true: "切换浅色模式"}[dark])
		v.MoveTo(toggle)
		v.Advance(160 * time.Millisecond)
		v.ClickAt(toggle)
		if delta := contrast(); delta > 12 || delta < -12 {
			t.Fatalf("changing theme under the pointer flashed the wallpaper: %d", delta)
		}
		// Check both directions while the pointer stays in the title bar.
		v.Advance(wallpaperMotion + titleEnterMotion)
		v.ClickAt(controlCenter(t, v, "设置"))
		for _, direction := range []string{"enter", "leave"} {
			if direction == "leave" {
				v.Key(0, ui.KeyEscape)
			}
			for frame := range 12 {
				v.Frame()
				if delta := contrast(); delta < -18 || delta > 18 {
					t.Fatalf("%s frame %d: wallpaper sharpened during the transition (%d)", direction, frame, delta)
				}
			}
			v.Advance(200 * time.Millisecond)
		}
		checkBindings(t, v)
	}
}

func TestTitleDragKeepsGlassWithoutTakingPress(t *testing.T) {
	var amount *ui.Animated
	var moving, inside bool
	reads := 0
	v := ui.NewTester(func() {
		amount = ui.NewAnimated(0, ui.Animation{Duration: titleLeaveMotion, Ease: easeOutCubic})
		hover, press := titleBarInput(amount, func() (bool, bool) {
			reads++
			return moving, inside
		})
		ui.Row().Style(s.Width(320), s.Height(toolbarHeight)).OnHover(hover).Children(func() {
			ui.Box().Style(s.Width(220), s.Height(s.Fill)).DragWindow().ObserveInput(press)
			ui.Button("设置")
		})
	}, 320, 150)
	handle, outside := ui.Point{X: 120, Y: 25}, ui.Point{X: 120, Y: 90}
	if !v.DragRegionAt(handle) || v.DragRegionAt(controlCenter(t, v, "设置")) {
		t.Fatal("incorrect native drag region")
	}
	for i, dropInside := range []bool{true, false} {
		moving, inside = true, false
		v.PressButton(handle, 0, 1)
		v.MoveTo(outside) // Windows takes the pointer away from the client area.
		v.Advance(600 * time.Millisecond)
		if v.WindowDrags() != i+1 || amount.Peek() != 1 {
			t.Fatalf("native move: drags=%d blur=%v", v.WindowDrags(), amount.Peek())
		}
		// Native move loops consume the release, including an Esc cancellation.
		moving, inside = false, dropInside
		v.Advance(250 * time.Millisecond)
		want := float32(0)
		if dropInside {
			want = 1
		}
		if amount.Peek() != want {
			t.Fatalf("drop inside=%v blur=%v", dropInside, amount.Peek())
		}
	}
	rest := reads
	v.PressButton(handle, 0, 2)
	v.ReleaseButton(handle, 0)
	v.Advance(350 * time.Millisecond)
	if v.TitleBarDoubleClicks() != 1 || reads != rest {
		t.Fatal("drag monitoring outlived the move or took the double click")
	}
	checkBindings(t, v)
}

func TestSecondaryGlassExtendsThroughTitleBar(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := dashboardPanel(t)
		p.appearance.Dark, p.animateUI = dark, true
		art := image.NewRGBA(image.Rect(0, 0, 1, 1))
		art.SetRGBA(0, 0, color.RGBA{R: 215, B: 80, A: 255})
		p.background = ui.NewBitmap(art)
		v := ui.NewTester(p.view, 1100, 650)
		v.Advance(500 * time.Millisecond)
		v.MoveTo(ui.Point{X: 560, Y: 26})
		v.Advance(200 * time.Millisecond)
		home := v.Image().RGBAAt(560, 26)
		clickDashboard(t, v, "设置")
		for _, y := range []float32{26, 140} {
			v.MoveTo(ui.Point{X: 560, Y: y})
			v.Advance(250 * time.Millisecond)
			img := v.Image()
			page := img.RGBAAt(560, toolbarHeight+6)
			for _, row := range []int{26, toolbarHeight - 1, toolbarHeight} {
				if pixel := img.RGBAAt(560, row); pixel != page || pixel == home {
					t.Fatalf("dark=%v y=%d: title=%v page=%v home=%v", dark, row, pixel, page, home)
				}
			}
		}
		v.Key(0, ui.KeyEscape)
		v.MoveTo(ui.Point{X: 560, Y: 26})
		v.Advance(400 * time.Millisecond)
		if v.Image().RGBAAt(560, 26) != home {
			t.Fatal("home title glass was not restored")
		}
		checkBindings(t, v)
	}
}
