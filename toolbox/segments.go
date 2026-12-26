// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func segments(selected *ui.Signal[int], labels ...string) ui.Element {
	return glassSegments(selected, 82, 30, labels)
}

// The thumb is one moving lens behind the labels. Keep the radio group for
// clicks, keyboard navigation and accessibility. Scrubbing only previews a
// choice, so passing a stop never saves a preference or reloads a query.
func glassSegments(selected *ui.Signal[int], width, height float32, labels []string) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	parts := ui.SegmentedBase(selected)
	items := make([]ui.Element, len(labels))
	last := float32(len(labels)-1) * width
	x := ui.NewAnimated(float32(selected.Peek())*width, ui.Animation{Duration: 235 * time.Millisecond, Ease: easeOutCubic})
	scale := ui.NewAnimated(1, ui.Snappy)
	var start float32
	var held, dragging bool
	ui.Watch(selected.Get, func(i, _ int) {
		x.Set(float32(i) * width)
	})
	preview := ui.NewMemo(func() int { return int(x.Get()/width + .5) })
	handle := func(i int, ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			start, held, dragging = ev.X, true, false
			scale.Set(1.065)
		case ui.PointerMove:
			if !held {
				return
			}
			distance := abs(ev.X - start)
			dragging = dragging || distance >= 3
			if dragging {
				// Ease an off-centre grab under the pointer without a jump.
				offset := (start - width/2) * max(0, 1-distance/(width/2))
				x.Jump(max(0, min(last, float32(i)*width+ev.X-width/2-offset)))
			}
		case ui.PointerCancel, ui.PointerRelease:
			if !held {
				return
			}
			held = false
			scale.Set(1)
			if dragging && ev.Kind == ui.PointerRelease {
				// The pressed segment retains capture even beyond the track.
				target := max(0, min(len(items)-1, int(float32(i)+ev.X/width)))
				items[target].Focus()
				if target != selected.Peek() {
					selected.Set(target)
					parts.Group.SetChanged()
				}
			}
			x.Set(float32(selected.Peek()) * width)
		}
	}
	tint := t.Surface.Alpha(.88)
	if t.Dark {
		tint = t.Accent.Alpha(.20)
	}
	return parts.Group.Style(s.Padding(3), s.Radius((height+6)/2), s.Background(t.Text.Alpha(.085))).Children(func() {
		ui.Box().Key("segment-thumb").Style(s.Position(s.Absolute), s.Left(3), s.Top(3), s.Width(width), s.Height(height), s.Radius(height/2),
			ui.LivePose(ui.AnimatedPose{X: x, Scale: scale}),
			s.Shadow(s.BoxShadow{Y: 2, Blur: 6, Color: s.RGBA(0, 0, 0, .16)})).
			Material(glass.Glass{Tint: tint})
		for i, label := range labels {
			active := func() bool { return preview.Get() == i }
			item := parts.Segment().Key(label).Label(label).FocusRingOffset(-1)
			if float32(utf8.RuneCountInString(label))*13 > width-6 {
				item.Tooltip(label)
			}
			items[i] = item.
				Style(s.Width(width), s.Height(height), s.Radius(height/2), s.Align(s.Center), s.Justify(s.Center),
					s.Hover(s.Background(t.Text.Alpha(.05))), controlMotion()).
				OnPointer(func(ev ui.PointerEvent) { handle(i, ev) }).Children(func() {
				ui.Text(label).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(width-6), s.Ellipsis("…"),
					s.When(active, s.FontWeight(s.Bold)))
			})
		}
	})
}
