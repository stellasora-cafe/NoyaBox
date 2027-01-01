// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const bannerWidth = 354
const bannerHeight = 170
const bannerSlideTime = 260 * time.Millisecond

type bannerCarousel struct {
	index, previous, direction int
	toggle                     float32
	start, due                 time.Time
	interval                   time.Duration
	offset                     float32
	drag                       ui.Point
	hovered                    bool
}

func (b *bannerCarousel) move(count, direction int, now time.Time, offset float32) bool {
	if count < 2 || now.Sub(b.start) < bannerSlideTime {
		return false
	}
	b.previous, b.direction = b.index, direction
	b.index = (b.index + direction + count) % count
	b.start, b.due = now, now.Add(b.interval)
	b.toggle = 1 - b.toggle
	b.offset = offset
	return true
}

func (p *panel) moveBanner(direction int) {
	if p.carousel.move(len(p.banners), direction, ui.Current().Now(), 0) {

		p.signals.slide.Set(p.carousel)
	}
}

func (p *panel) rotateBanners(ctx context.Context) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			p.window.Update(func() {
				if ctx.Err() != nil || p.window.IsDestroyed() || p.signals == nil {
					return
				}
				b := &p.carousel
				if len(p.banners) < 2 || b.hovered || b.drag != (ui.Point{}) || p.appearance.HideNews || p.tools || p.diagnostics || p.settingsOpen || p.regionsOpen || p.window.IsMinimized() || !p.window.IsVisible() {
					b.due = now.Add(b.interval)
					return
				}
				if !now.Before(b.due) && b.move(len(p.banners), 1, now, 0) {

					p.signals.slide.Set(p.carousel)
				}
			})
		}
	}
}

func (p *panel) bannerView(t *ui.Theme) {
	b := &p.carousel
	stage := ui.ButtonBase().Key("event").Label("查看官方活动").Style(s.Width(s.Fill), s.Height(bannerHeight), s.Radius(paneRadius-10))

	if p.signals == nil {
		p.bindView()
	}
	v := p.signals
	banners := p.banners
	region := p.region
	clock := ui.Current()
	var start ui.Point
	var pressed, dragged bool
	stage.OnHover(func(over bool) { b.hovered = over || pressed })
	stage.OnPointer(func(ev ui.PointerEvent) {
		if p.region != region {
			return
		}
		now := clock.Now()
		switch ev.Kind {
		case ui.PointerPress:
			pressed, dragged, b.hovered = true, false, true
			start = ui.Point{X: ev.X, Y: ev.Y}
		case ui.PointerMove:
			if pressed && now.Sub(b.start) >= bannerSlideTime {
				b.drag = ui.Point{X: max(-bannerWidth, min(bannerWidth, ev.X-start.X)), Y: ev.Y - start.Y}
				dragged = dragged || abs(b.drag.X) > 5 || abs(b.drag.Y) > 5
			}
		case ui.PointerRelease, ui.PointerCancel:
			if pressed && ev.Kind == ui.PointerRelease && abs(b.drag.X) > 40 && abs(b.drag.X) > abs(b.drag.Y) {
				dir := 1
				if b.drag.X > 0 {
					dir = -1
				}
				b.move(len(banners), dir, now, abs(b.drag.X))
			}
			pressed = false
			b.hovered = ev.Kind == ui.PointerRelease && ev.X >= 0 && ev.X < bannerWidth && ev.Y >= 0 && ev.Y < bannerHeight
			b.drag = ui.Point{}
		}
		v.slide.Set(*b)
	})
	frame := *b
	stage.OnClick(func() {
		if dragged || p.region != region || frame.index < 0 || frame.index >= len(banners) {
			return
		}
		if link := banners[frame.index].URL; link != "" {
			_ = mygo.Shell.OpenExternal(link)
		}
	})
	stage.OnShortcut(0, ui.KeyLeft, func() { p.moveBanner(-1) })
	stage.OnShortcut(0, ui.KeyRight, func() { p.moveBanner(1) })

	slide := ui.AnimateTo(func() float32 { return v.slide.Get().toggle }, ui.Animation{Duration: bannerSlideTime, Ease: ui.EaseOut})
	progress := float32(1)
	ui.Effect(func() {
		current := v.slide.Get()
		pos := slide.Get()
		if region == v.region.Get() {
			frame = current
			progress = 1 - abs(pos-frame.toggle)
			stage.Repaint()
		}
	})
	stage.Draw(func(canvas *ui.Painter, bounds ui.Rect) {
		path := continuousRect(cornerPaths.Get().(*ui.Path), bounds, paneRadius-10)
		defer cornerPaths.Put(path)
		canvas.ClipPath(path, func() {
			canvas.Fill(bounds, t.Background, 0)
			draw := func(index int, offset float32) {
				if index < 0 || index >= len(banners) {
					return
				}
				r := bounds
				r.X += offset
				canvas.Image(banners[index].Image, r, ui.Contain)
			}
			switch {
			case progress < 1:
				distance := frame.offset + progress*(bounds.W-frame.offset)
				draw(frame.previous, -float32(frame.direction)*distance)
				draw(frame.index, float32(frame.direction)*(bounds.W-distance))
			case len(banners) > 1 && frame.drag.X != 0 && abs(frame.drag.X) > abs(frame.drag.Y):
				dir := 1
				if frame.drag.X > 0 {
					dir = -1
				}
				draw(frame.index, frame.drag.X)
				draw((frame.index+dir+len(banners))%len(banners), frame.drag.X+float32(dir)*bounds.W)
			default:
				draw(frame.index, 0)
			}
		})
	})
}

func abs(n float32) float32 { return float32(math.Abs(float64(n))) }
