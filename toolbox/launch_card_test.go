// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCardSequenceAndTargets(t *testing.T) {
	p := dashboardPanel(t)
	p.animateUI = true
	setupInstalledPair(t, p)
	starts := 0
	launch := func() {
		starts++
		p.action = launchGameAction
		p.status = "正在校验游戏 302 / 18642"
		p.cancel = func() {
			p.cancel = nil
			p.status = "操作已取消。"
			p.actionOutcome(p.action, context.Canceled)
			p.publish()
		}
		p.publish()
	}
	v := ui.NewTester(func() {
		p.bindView()
		ui.Box().Style(s.Width(dockWidth), s.Height(88), s.Margin(18)).Children(func() { p.launchCard(ui.LightTheme(), launch) })
	}, 500, 130)
	v.Advance(500 * time.Millisecond)
	button, ok := v.Find(launchGameAction)
	if !ok || button.W != dockWidth || button.H != 88 {
		t.Fatal("play target", button)
	}
	clickDashboard(t, v, "切换游戏")
	if starts != 0 || !v.HasText("本机游戏") {
		t.Fatal("picker triggered play")
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(400 * time.Millisecond)
	for _, offset := range []float32{35, 126, 318, 419} {
		v.ClickAt(ui.Point{X: button.X + offset, Y: button.Y + button.H/2})
		v.Advance(140 * time.Millisecond)
		if p.cancel == nil || !v.HasText("正在启动") || v.HasText(p.status) {
			t.Fatalf("launch hit at %g, starts=%d", offset, starts)
		}
		v.Advance(300 * time.Millisecond)
		first := bytes.Clone(v.Image().Pix)
		v.Advance(150 * time.Millisecond)
		if bytes.Equal(first, v.Image().Pix) {
			t.Fatal("launch indicator did not move")
		}
		checkBindings(t, v)
		clickDashboard(t, v, "取消启动")
		if p.cancel != nil || !v.HasText("星塔旅人 · 国服") || v.HasText(p.status) || v.HasText("取消操作") {
			t.Fatal("did not return silently")
		}
	}
	if starts != 4 {
		t.Fatalf("unexpected duplicate launches: %d", starts)
	}
	p.status = ""
	p.actionOutcome(launchGameAction, nil)
	p.publish()
	v.Advance(450 * time.Millisecond)
	if !v.HasText("游戏已启动") || !p.games().current.running {
		t.Fatal("missing handoff feedback")
	}
	p.running[0] = p.directory
	p.publish()
	v.Advance(3500 * time.Millisecond)
	if !v.HasText("星塔旅人 · 国服") || !p.games().current.running {
		t.Fatal("handoff did not settle to live status")
	}
	checkBindings(t, v)
}

func TestHomeAnimationAndErrorDetails(t *testing.T) {
	p := dashboardPanel(t)
	p.animateUI = true
	v := ui.NewTester(p.view, 900, 580)
	v.Advance(105 * time.Millisecond)
	mid, _ := v.Find("下载游戏")
	v.Advance(500 * time.Millisecond)
	end, _ := v.Find("下载游戏")
	if mid.Y <= end.Y+5 {
		t.Fatal("dock appeared without movement", mid, end)
	}
	if err := v.Click("下载游戏"); err != nil {
		t.Fatal(err)
	}
	v.Advance(125 * time.Millisecond)
	mid, _ = v.Find("日服客户端")
	v.Advance(500 * time.Millisecond)
	end, _ = v.Find("日服客户端")
	if mid.Y <= end.Y+4 {
		t.Fatal("catalogue appeared without movement", mid, end)
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(600 * time.Millisecond)
	err := errors.New("local manifest: test diagnostic")
	p.status = err.Error()
	p.actionOutcome(launchGameAction, err)
	p.publish()
	v.Advance(400 * time.Millisecond)
	if v.HasText(p.status) || !v.HasText("游戏未能启动") {
		t.Fatal("diagnostic shown on home or error lost")
	}
	clickDashboard(t, v, "查看详情")
	if !v.HasText(p.status) {
		t.Fatal("diagnostic is not available on demand")
	}
	checkBindings(t, v)
}

func TestQueuedLaunchCanBeCanceled(t *testing.T) {
	p := dashboardPanel(t)
	p.version, p.installed = "2.0.0", true
	p.launchRequested, p.protectedRequested, p.startupChecking = true, true, true
	p.status = "正在检查游戏版本…"
	p.action, p.fraction = updateGame, 1
	v := ui.NewTester(p.view, 960, 560)
	if !v.HasText("正在启动") || v.HasText(p.status) {
		t.Fatal("unexpected version check feedback")
	}
	clickDashboard(t, v, "取消启动")
	if p.launchRequested || p.protectedRequested || !p.startupChecking || p.status != "" || !v.HasText("星塔旅人 · 国服") {
		t.Fatal("queued launch not canceled independently")
	}
	p.running[0] = p.directory
	p.publish()
	v.Frame()
	if !v.HasText("游戏已启动") {
		t.Fatal("single game's live status missing")
	}
	p.running[0] = ""
	p.publish()
	v.Frame()
	if !v.HasText("星塔旅人 · 国服") {
		t.Fatal("title did not reset after exit")
	}
	checkBindings(t, v)
}
