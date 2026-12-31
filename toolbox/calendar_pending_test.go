// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

func TestCalendarCoverReentry(t *testing.T) {
	const key = "app://calendar/cover.webp?v=1"
	previous := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1)))
	current := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	for _, tc := range []struct {
		name string
		old  ui.ImageSource
	}{
		{"late failure", nil},
		{"late success", previous},
	} {
		t.Run(tc.name, func(t *testing.T) {
			covers := ui.NewSignal(0)
			s := trackerController{p: &panel{signals: &viewSignals{covers: covers}}, images: make(map[string]ui.ImageSource)}
			// Drive the UI callbacks directly to control completion order.
			first := s.beginCover(key)
			s.loadImages([]tracker.CalendarItem{{Cover: key}})
			if first == nil || s.beginCover(key) != nil || s.pendingCovers[key] != first {
				t.Fatal("a shared cover started another read")
			}
			s.loadImages(nil)
			second := s.beginCover(key)
			if second == nil || second == first {
				t.Fatal("reintroduced cover did not get a fresh request")
			}
			s.finishCover(first, tc.old)
			if img, ok := s.images[key]; !ok || img != nil || s.pendingCovers[key] != second || covers.Peek() != 0 {
				t.Fatal("stale completion changed a newer request")
			}
			s.finishCover(second, current)
			s.finishCover(first, tc.old)
			if s.images[key] != current || len(s.pendingCovers) != 0 || s.beginCover(key) != nil || covers.Peek() != 1 {
				t.Fatal("only the current success should publish a cover")
			}
		})
	}
}

func TestCalendarCoverRetryAndRemoval(t *testing.T) {
	const key = "app://calendar/cover.webp?v=1"
	covers := ui.NewSignal(0)
	s := trackerController{p: &panel{signals: &viewSignals{covers: covers}}, images: make(map[string]ui.ImageSource)}
	s.finishCover(s.beginCover(key), nil)
	if len(s.images) != 0 || len(s.pendingCovers) != 0 || covers.Peek() != 0 {
		t.Fatal("failed read left a pending slot or requested a repaint")
	}
	retry := s.beginCover(key)
	if retry == nil {
		t.Fatal("failed cover cannot be retried")
	}
	s.loadImages(nil)
	s.finishCover(retry, ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 1, 1))))
	if len(s.images) != 0 || len(s.pendingCovers) != 0 || covers.Peek() != 0 {
		t.Fatal("a removed cover was published")
	}
}
