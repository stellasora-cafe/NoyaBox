// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

func controlCenter(t *testing.T, v *ui.Tester, name string) ui.Point {
	t.Helper()
	r, ok := v.Find(name)
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("missing control %q", name)
	}
	return ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

func TestGlassSegmentsDragAndCancel(t *testing.T) {
	value := ui.NewSignal(0)
	changes := 0
	v := ui.NewTester(func() {
		segments(value, "上次使用", "国服", "日服").Label("默认区服").OnChange(func() { changes++ })
	}, 340, 80)
	first := controlCenter(t, v, "上次使用")
	mid := controlCenter(t, v, "国服")
	last := controlCenter(t, v, "日服")
	v.PressButton(first, 0, 1)
	v.MoveTo(mid)
	v.MoveTo(last)
	v.Advance(300 * time.Millisecond)
	if changes != 0 || value.Peek() != 0 {
		t.Fatal("committed while dragging")
	}
	v.CancelPress()
	v.Advance(300 * time.Millisecond)
	if changes != 0 || value.Peek() != 0 {
		t.Fatal("committed on pointer cancellation")
	}
	v.PressButton(first, 1, 1)
	v.MoveTo(last)
	v.ReleaseButton(last, 1)
	if changes != 0 {
		t.Fatal("secondary button moved the slider")
	}
	v.PressButton(first, 0, 1)
	v.MoveTo(last)
	v.MoveTo(mid)
	v.ReleaseButton(mid, 0)
	if changes != 1 || value.Peek() != 1 {
		t.Fatalf("drag: %d changes, selected %d", changes, value.Peek())
	}
	if r, ok := v.AccessNamed("国服"); !ok || !r.Segment || !r.Checked || !r.Focused {
		t.Fatalf("focus did not follow selection: %+v", r)
	}
	v.Key(0, ui.KeyRight)
	if changes != 2 || value.Peek() != 2 {
		t.Fatal("keyboard did not continue from drag target")
	}
	v.Drag(last, ui.Point{X: first.X - 25, Y: mid.Y + 36})
	if changes != 3 || value.Peek() != 0 {
		t.Fatal("release beyond left edge did not clamp")
	}
	v.Drag(first, first)
	clickDashboard(t, v, "日服")
	if changes != 4 || value.Peek() != 2 {
		t.Fatal("switching back to clicks lost or duplicated a change")
	}
	checkBindings(t, v)
}

func TestSegmentChangesReachTheirOwners(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	p.news = []announcementGroup{
		{Name: "公告", Rows: []announcement{{Title: "第一条", URL: "https://example.org/1"}}},
		{Name: "活动", Rows: []announcement{{Title: "第二条", URL: "https://example.org/2"}}},
	}
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	v.Drag(controlCenter(t, v, "公告"), controlCenter(t, v, "活动"))
	if p.newsAt != 1 || !v.HasText("第二条") {
		t.Fatal("news did not follow drag")
	}
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "启动器首页")
	home := controlCenter(t, v, "上次使用")
	jp := controlCenter(t, v, "日服")
	v.PressButton(home, 0, 1)
	v.MoveTo(controlCenter(t, v, "国服"))
	v.MoveTo(jp)
	if p.appearance.Home != "" || readAppearance(p.dataDirectory).Home != "" {
		t.Fatal("saved intermediate preference")
	}
	v.ReleaseButton(jp, 0)
	if p.region != regionCN || readAppearance(p.dataDirectory).Home != regionJP {
		t.Fatal("preference should only apply on next start")
	}
	clickDashboard(t, v, "切换深色模式")
	if r, ok := v.AccessNamed("日服"); !ok || !r.Checked {
		t.Fatal("theme change lost the home tab or value")
	}
	checkBindings(t, v)

	p.settingsOpen, p.tools = false, true
	p.tracker = newTracker(p, p.dataDirectory)
	p.tracker.ready, p.tracker.tab = true, 1
	v = ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	from, to := controlCenter(t, v, "卡池分组"), controlCenter(t, v, "详细记录")
	v.PressButton(from, 0, 1)
	v.MoveTo(to)
	if p.tracker.readID != 0 {
		t.Fatal("reloaded records before release")
	}
	v.ReleaseButton(to, 0)
	if p.tracker.readID != 1 || p.tracker.query.Mode != tracker.RecordsAll {
		t.Fatal("record mode was not changed exactly once")
	}
	checkBindings(t, v)
}
