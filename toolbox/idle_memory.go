// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"runtime/debug"
	"runtime/metrics"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	heapCheckDelay  = 8 * time.Second
	heapIdleDelay   = 15 * time.Second
	heapHiddenDelay = 31 * time.Second // Allow MyGo's 30s hidden-device teardown first.
	heapCooldown    = time.Minute
	heapThreshold   = 48 << 20
)

// Only the UI thread reads the window and panel. The worker checks the
// ticket once before starting a collection, which cannot be interrupted.
type idleMemory struct {
	ctx                      *ui.Context
	last, next               time.Time
	cancel                   func()
	blocked, hidden, pressed bool
	ticket                   atomic.Uint64
	carousel                 *bannerCarousel
	pressure                 func() bool
	release                  func()
}

var returningHeap atomic.Bool

// At the end of a burst, much of the garbage may not have been swept yet.
// Growth above the last live set is a hint, not a count of dead objects.
// The free class already excludes pages returned to the OS.
func heapPressure() bool {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
	}
	metrics.Read(samples)
	return shouldReturnHeap(samples[0].Value.Uint64(), samples[1].Value.Uint64(), samples[2].Value.Uint64())
}

func shouldReturnHeap(free, objects, live uint64) bool {
	growth := objects - min(objects, live)
	return free+growth >= heapThreshold
}

func (p *panel) memoryBusy() bool {
	return p.updateBlocked() || p.scanning || p.checking || p.toolboxChecking ||
		p.installingUpdate || p.restarting || p.locLoading || p.alertTitle != ""
}

func (p *panel) watchMemory(c *ui.Context) {
	v := p.signals
	m := &v.memory
	m.ctx, m.pressure, m.release = c, heapPressure, debug.FreeOSMemory
	m.blocked = p.memoryBusy()
	m.carousel = &p.carousel
	c.Root().ObserveInput(m.observe).
		OnPointerMove(func(_, _ float32) {
			// Unpressed motion also covers a release outside the window.
			m.pressed = false
			m.activity()
		}).
		OnScroll(func(ui.ScrollEvent) bool { m.activity(); return false })
	hidden := c.WindowHidden()
	m.hidden = hidden.Peek()
	ui.Watch(hidden.Get, func(now, _ bool) {
		m.stopTimer()
		m.hidden, m.pressed = now, false
		m.activity()
	})
	ui.Watch(c.WindowActive().Get, func(_, _ bool) {
		m.pressed = false
		m.activity()
	})
	ui.Watch(c.Size().Get, func(_, _ ui.Size) { m.activity() })
	// Includes region changes from a popover and late artwork updates.
	ui.Watch(v.wallpaper.Get, func(_, _ wallpaperFrame) { m.activity() })
	ui.OnCleanup(func() {
		m.ticket.Add(1)
		m.stopTimer()
		m.ctx = nil
	})
	m.activity()
}

func (m *idleMemory) observe(ev ui.InputEvent) {
	switch ev.Kind {
	case ui.InputPointerDown:
		m.pressed = true
	case ui.InputPointerUp:
		m.pressed = false
	}
	m.activity()
}

func (m *idleMemory) activity() {
	m.ticket.Add(1)
	m.last = m.ctx.Now()
	// Reuse the existing wake during motion instead of allocating one per event.
	if m.cancel == nil && !m.blocked {
		m.arm(m.probeDelay())
	}
}

func (m *idleMemory) probeDelay() time.Duration {
	if m.hidden {
		return heapHiddenDelay
	}
	return heapCheckDelay
}

func (m *idleMemory) arm(delay time.Duration) {
	m.cancel = m.ctx.After(delay, m.check)
}

func (m *idleMemory) stopTimer() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

func (m *idleMemory) check() {
	m.cancel = nil
	if m.blocked || m.pressed {
		return
	}
	now := m.ctx.Now()
	quiet := now.Sub(m.last)
	if delay := max(m.probeDelay()-quiet, m.next.Sub(now)); delay > 0 {
		m.arm(delay)
		return
	}
	if !m.pressure() {
		return
	}
	if quiet < heapIdleDelay {
		m.arm(heapIdleDelay - quiet)
		return
	}
	// A carousel can rotate every few seconds. Wait out the slide without
	// restarting the entire idle delay on each automatic rotation.
	if !m.hidden && m.carousel.sliding(now) {
		m.arm(500 * time.Millisecond)
		return
	}
	if !m.hidden && (m.ctx.FocusInOverlay() || m.ctx.PopoverMenuOpen()) {
		m.activity()
		return
	}
	m.next = now.Add(heapCooldown)
	ticket, release := m.ticket.Load(), m.release
	go func() {
		if !returningHeap.CompareAndSwap(false, true) {
			return
		}
		defer returningHeap.Store(false)
		if m.ticket.Load() == ticket {
			release()
		}
	}()
}

func (b *bannerCarousel) sliding(now time.Time) bool {
	return b.drag != (ui.Point{}) || now.Sub(b.start) < bannerSlideTime ||
		b.due.After(now) && b.due.Sub(now) < 100*time.Millisecond
}
