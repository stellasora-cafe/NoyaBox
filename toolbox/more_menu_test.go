// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPausedDownloadUninstallControls(t *testing.T) {
	p := dashboardPanel(t)
	p.switchRegion(regionJP)
	if err := os.WriteFile(filepath.Join(p.directory, pendingName), []byte(installGame), 0600); err != nil {
		t.Fatal(err)
	}
	var job *gameTransfer
	job = p.beginTransfer(installGame, func() {
		p.finishTransfer(job, "", nil)
		p.refresh()
		p.publish()
	})
	job.fraction = .5
	p.animateUI = true
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	v.Advance(500 * time.Millisecond)
	if item, ok := v.AccessNamed("更多操作"); !ok || !item.Disabled {
		t.Fatal("more menu must be locked until transfer stops")
	}
	clickDashboard(t, v, "暂停")
	if !v.HasText("继续下载") || p.version != "" || p.pending != installGame {
		t.Fatal("did not return to a paused download")
	}
	clickDashboard(t, v, "更多操作")
	for _, label := range []string{verifyGame, repairGame, directGame, steamGame, uninstallGame} {
		if item, ok := v.AccessNamed(label); !ok || item.Disabled != (label != uninstallGame) {
			t.Fatalf("unexpected state for %q: %+v", label, item)
		}
	}
	clickDashboard(t, v, uninstallGame)
	if !p.confirmingWrite || !strings.Contains(p.writeDetail, p.directory) || !strings.Contains(p.writeDetail, "保留登录") || !v.HasText("清除日服未完成的下载吗？") {
		t.Fatal("missing targeted download confirmation", p.writeTitle, p.writeDetail)
	}
	clickDashboard(t, v, "取消")
	if !v.HasText("继续下载") || p.pending != installGame {
		t.Fatal("canceling cleanup lost the download")
	}
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, uninstallGame)
	if !v.HasText("确认卸载") {
		t.Fatal("uninstall unavailable from settings")
	}
	clickDashboard(t, v, "取消")
	for _, pending := range []string{updateGame, repairGame, ""} {
		p.pending = pending
		p.publish()
		v.Advance(350 * time.Millisecond)
		if item, ok := v.AccessNamed(uninstallGame); !ok || !item.Disabled {
			t.Fatalf("uninstall must remain disabled for %q", pending)
		}
	}
	checkBindings(t, v)
}

func TestMoreMenuAboveDock(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	p.animateUI = true
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	v.Advance(600 * time.Millisecond)
	trigger, ok := v.Find("更多操作")
	if !ok {
		t.Fatal("missing launcher menu button")
	}
	if err := v.Click("更多操作"); err != nil {
		t.Fatal(err)
	}
	v.Advance(45 * time.Millisecond)
	start, ok := v.Find("检查更新")
	if !ok {
		t.Fatal("menu did not open")
	}
	v.Advance(320 * time.Millisecond)
	first, _ := v.Find("检查更新")
	last, ok := v.Find(uninstallGame)
	if !ok || first.Y < toolbarHeight || last.Y+last.H >= trigger.Y-11 || first.Center().X != trigger.Center().X {
		t.Fatalf("menu outside space above button: first=%+v last=%+v button=%+v", first, last, trigger)
	}
	if start.Y <= first.Y || start.W >= first.W {
		t.Fatalf("menu did not grow upwards: %+v -> %+v", start, first)
	}
	checkBindings(t, v)
	// Only compare the area above the dock. The trigger has its own hover
	// state, which would otherwise hide a missing exit animation.
	pixels := func() []byte {
		img := v.Image()
		return img.Pix[toolbarHeight*img.Stride : (int(trigger.Y)-11)*img.Stride]
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(60 * time.Millisecond)
	middle := bytes.Clone(pixels())
	v.Advance(300 * time.Millisecond)
	if v.HasText("检查更新") || bytes.Equal(middle, pixels()) {
		t.Fatal("missing menu exit transition")
	}
	// A press outside should dismiss the menu without triggering the dock.
	clickDashboard(t, v, "更多操作")
	tools, _ := v.Find("游戏工具")
	v.ClickAt(tools.Center())
	v.Advance(250 * time.Millisecond)
	if p.tools || v.HasText("检查更新") {
		t.Fatal("outside press escaped the popup or failed to dismiss")
	}
	clickDashboard(t, v, "更多操作")
	v.Key(0, ui.KeyEnd)
	v.Key(0, ui.KeyEnter)
	v.Advance(350 * time.Millisecond)
	if !p.confirmingWrite || !v.HasText("确认卸载") || v.HasText("检查更新") {
		t.Fatal("menu keyboard selection did not hand off to confirmation")
	}
	clickDashboard(t, v, "取消")
	checkBindings(t, v)
}

func TestMoreMenuReopensAndFollowsResize(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	p.animateUI, p.checking = true, true
	v := ui.NewTester(p.view, 1280, 760)
	v.Advance(600 * time.Millisecond)
	clickDashboard(t, v, "更多操作")
	if item, ok := v.AccessNamed("检查更新"); !ok || !item.Disabled {
		t.Fatal("already checking, menu action must be unavailable")
	}
	for range 2 {
		if err := v.Click("更多操作"); err != nil {
			t.Fatal(err)
		}
		v.Advance(30 * time.Millisecond)
	}
	v.Advance(350 * time.Millisecond)
	v.Resize(1920, launcherMinHeight)
	v.Advance(350 * time.Millisecond)
	first, ok := v.Find("检查更新")
	last, found := v.Find(uninstallGame)
	trigger, _ := v.Find("更多操作")
	if !ok || !found || first.Y < toolbarHeight || last.Y+last.H >= trigger.Y-11 || trigger.Center().X != last.Center().X {
		t.Fatalf("lost menu after reopening or resizing: %+v %+v %+v", first, last, trigger)
	}
	checkBindings(t, v)
}
