// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestGlassSelectPlacementAndKeyboard(t *testing.T) {
	for _, count := range []int{4, 96} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			p := dashboardPanel(t)
			p.animateUI = true
			options := make([]string, count)
			for i := range options {
				options[i] = fmt.Sprintf("账号 %02d", i+1)
			}
			selected := ui.NewSignal(options[0])
			changes := 0
			view := ui.NewTester(func() {
				ui.Column().Style(s.Position(s.Absolute), s.Left(80), s.Bottom(8)).Children(func() {
					p.selectBox(selected, options).Label("当前账号").Style(s.Width(188)).OnChange(func() { changes++ })
				})
			}, 380, 400)
			trigger, _ := view.Find("当前账号")
			if err := view.Click("当前账号"); err != nil {
				t.Fatal(err)
			}
			view.Advance(45 * time.Millisecond)
			start, seen := view.Find(options[1])
			view.Advance(330 * time.Millisecond)
			row, ok := view.Find(options[1])
			if !seen || !ok || start.Y <= row.Y || row.Y < 0 || row.Y+row.H > trigger.Y || row.W < 155 {
				t.Fatalf("select did not grow upwards: trigger=%+v start=%+v row=%+v", trigger, start, row)
			}
			view.Key(0, ui.KeyEnd)
			view.Advance(330 * time.Millisecond)
			last, ok := view.Find(options[count-1])
			if !ok || last.Y < 0 || last.Y+last.H > trigger.Y {
				t.Fatalf("last row out of view: %+v", last)
			}
			view.Key(0, ui.KeyEnter)
			view.Advance(360 * time.Millisecond)
			if changes != 1 || selected.Peek() != options[count-1] {
				t.Fatalf("selection: %q (%d events)", selected.Peek(), changes)
			}
			clickDashboard(t, view, "当前账号")
			view.Key(0, ui.KeyHome)
			view.Key(0, ui.KeyEscape)
			view.Advance(330 * time.Millisecond)
			if changes != 1 || selected.Peek() != options[count-1] || view.HasText(options[1]) {
				t.Fatal("Escape should dismiss without choosing")
			}
			checkBindings(t, view)
		})
	}
}

func TestPatchMenuSurvivesBackgroundProbe(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	p.tools, p.locPage, p.locLoading, p.animateUI = true, true, true, true
	v := ui.NewTester(p.view, 1150, 690)
	v.Advance(600 * time.Millisecond)
	clickDashboard(t, v, "更多维护")
	p.locLoading = false
	p.locBestCFErr = "offline"
	p.publish()
	v.Advance(450 * time.Millisecond)
	if !v.HasText("打开备份目录") {
		t.Fatal("background refresh closed maintenance menu")
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(400 * time.Millisecond)
	if !p.locPage || v.HasText("打开备份目录") {
		t.Fatal("Escape did not return to patch page")
	}
	clickDashboard(t, v, "更多维护")
	if item, ok := v.AccessNamed("刷新状态"); !ok || item.Disabled {
		t.Fatal("maintenance menu did not receive latest status")
	}
	checkBindings(t, v)
}
