// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"math"
	"time"

	"github.com/egoist/mygo"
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
	if p.carousel.move(len(p.banners), direction, time.Now(), 0) && p.window != nil {
		p.window.Invalidate()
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
			mygo.RunOnMain(func() {
				if ctx.Err() != nil || p.window.IsDestroyed() {
					return
				}
				b := &p.carousel
				if len(p.banners) < 2 || b.hovered || b.drag != (ui.Point{}) || p.tools || p.diagnostics || p.window.IsMinimized() || !p.window.IsVisible() {
					b.due = now.Add(b.interval)
					return
				}
				if !now.Before(b.due) && b.move(len(p.banners), 1, now, 0) {
					p.window.Invalidate()
				}
			})
		}
	}
}

func (p *panel) bannerView(ctx *ui.Context, t *ui.Theme) {
	b := &p.carousel
	stage := ui.ButtonBase(ctx.Key("event")).Label("查看官方活动").FillWidth().Height(bannerHeight).Radius(12)
	b.hovered = stage.Hovered() || stage.Pressed()
	now := time.Now()
	if dx, dy, dragging := stage.Dragged(); dragging && now.Sub(b.start) >= bannerSlideTime {
		b.drag.X = max(-bannerWidth, min(bannerWidth, b.drag.X+dx))
		b.drag.Y += dy
	}
	_, _, released := stage.DragEnded()
	if released {
		if abs(b.drag.X) > 40 && abs(b.drag.X) > abs(b.drag.Y) {
			dir := 1
			if b.drag.X > 0 {
				dir = -1
			}
			b.move(len(p.banners), dir, now, abs(b.drag.X))
		}
		b.drag = ui.Point{}
	} else if !stage.Pressed() {
		b.drag = ui.Point{}
	}
	// Published banners are only appended or replaced. MyGo can keep drawing
	// this frame after a region switch has reset the panel's carousel.
	banners, frame := p.banners, *b
	stage.OnClick(func() {
		if released || frame.index < 0 || frame.index >= len(banners) {
			return
		}
		if link := banners[frame.index].URL; link != "" {
			_ = mygo.Shell.OpenExternal(link)
		}
	})
	stage.OnShortcut(0, ui.KeyLeft, func() { p.moveBanner(-1) })
	stage.OnShortcut(0, ui.KeyRight, func() { p.moveBanner(1) })
	progress := 1 - abs(stage.AnimateWith("banner-slide", frame.toggle, bannerSlideTime, ui.EaseOut)-frame.toggle)
	stage.Draw(func(canvas *ui.Painter, bounds ui.Rect) {
		canvas.Clip(bounds, 12, func() {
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
