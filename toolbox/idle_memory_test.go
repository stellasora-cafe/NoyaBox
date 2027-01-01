// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestIdleMemoryThreshold(t *testing.T) {
	const mib = 1 << 20
	for _, tc := range []struct {
		free, objects, live uint64
		want                bool
	}{
		{0, 256, 256, false}, // A large but stable live set.
		{7, 64, 72, false},   // Sweeping reduced the object count.
		{24, 95, 72, false},
		{24, 96, 72, true},
		{48, 32, 40, true},
		{5, 119, 68, true}, // A switch burst with reused path masks.
	} {
		if got := shouldReturnHeap(tc.free*mib, tc.objects*mib, tc.live*mib); got != tc.want {
			t.Errorf("free=%d objects=%d live=%d MiB: got %t, want %t", tc.free, tc.objects, tc.live, got, tc.want)
		}
	}
}

func TestIdleMemoryInputAndCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := dashboardPanel(t)
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		defer v.Close()
		m := &p.signals.memory
		checks, releases := 0, 0
		m.pressure = func() bool { checks++; return true }
		m.release = func() { releases++ }
		advance := func(d time.Duration, want int) {
			t.Helper()
			v.Advance(d)
			synctest.Wait()
			if releases != want {
				t.Fatalf("at %s: %d releases, want %d", v.Now().Sub(m.last), releases, want)
			}
		}
		advance(9*time.Second, 0)
		if checks != 1 {
			t.Fatal("missing idle probe", checks)
		}
		pt := controlCenter(t, v, "设置")
		v.MoveTo(pt)
		advance(9*time.Second, 0)
		v.Scroll(pt, 0, 20)
		advance(9*time.Second, 0)
		v.Press(pt, 0)
		advance(time.Minute, 0)
		v.CancelPress()
		advance(14*time.Second, 0)
		advance(2*time.Second, 1)
		v.Resize(1110, 650)
		advance(30*time.Second, 1)
		advance(31*time.Second, 2)
		advance(2*time.Minute, 2)
		checkBindings(t, v)
	})
}

func TestIdleMemoryPressureAndJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := dashboardPanel(t)
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		m := &p.signals.memory
		high := false
		m.pressure = func() bool { return high }
		releases := 0
		m.release = func() { releases++ }
		v.Advance(20 * time.Second)
		if m.cancel != nil || !m.next.IsZero() {
			t.Fatal("low pressure must disarm")
		}
		high = true
		v.MoveTo(ui.Point{X: 550, Y: 200})
		v.Advance(9 * time.Second)
		high = false
		v.Advance(7 * time.Second)
		if !m.next.IsZero() {
			t.Fatal("pressure dropped before deadline")
		}
		high = true
		p.transfers = map[launcherRegion]*gameTransfer{regionJP: {region: regionJP, action: installGame}}
		p.publish()
		v.Advance(time.Minute)
		if !m.blocked || !m.next.IsZero() {
			t.Fatal("background download must block collection")
		}
		delete(p.transfers, regionJP)
		p.publish()
		v.Advance(14 * time.Second)
		p.carousel.start = m.last.Add(heapIdleDelay - 50*time.Millisecond)
		v.Advance(time.Second)
		if !m.next.IsZero() {
			t.Fatal("released during slide")
		}
		v.Advance(time.Second)
		synctest.Wait()
		if releases != 1 {
			t.Fatal("expected one collection after slide", releases)
		}
		v.Resize(1120, 640)
		v.Close()
		if m.cancel != nil || m.ctx != nil || p.signals != nil {
			t.Fatal("memory watcher still attached")
		}
	})
}

func TestIdleMemoryHiddenAndRestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := dashboardPanel(t)
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		defer v.Close()
		m := &p.signals.memory
		m.pressure = func() bool { return true }
		releases := 0
		m.release = func() { releases++ }
		v.SetWindowHidden(true)
		v.Advance(30 * time.Second)
		if !m.hidden || !m.next.IsZero() {
			t.Fatal("must wait for hidden renderer cleanup")
		}
		v.SetWindowHidden(false)
		v.Advance(5 * time.Second)
		if !m.next.IsZero() {
			t.Fatal("restore did not reset idle deadline")
		}
		v.SetWindowHidden(true)
		v.Advance(32 * time.Second)
		synctest.Wait()
		if releases != 1 {
			t.Fatal("expected one release while hidden", releases)
		}
	})
}

func TestIdleMemoryDoesNotBlockInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := dashboardPanel(t)
		setupInstalledPair(t, p)
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		defer v.Close()
		m := &p.signals.memory
		m.pressure = func() bool { return true }
		releases := 0
		finish := make(chan struct{})
		defer close(finish)
		m.release = func() {
			releases++
			<-finish
		}
		v.Advance(heapIdleDelay + time.Second)
		synctest.Wait()
		if releases != 1 {
			t.Fatal("worker did not start")
		}
		// Even a stalled worker must not prevent a real view change or
		// allow a second worker after the cooldown.
		pickLocalGame(t, v, regionJP.profile().label)
		if p.region != regionJP {
			t.Fatal("could not switch with a collection in progress")
		}
		v.Advance(heapCooldown + time.Second)
		synctest.Wait()
		if releases != 1 {
			t.Fatal("overlapping collections", releases)
		}
		checkBindings(t, v)
	})
}
