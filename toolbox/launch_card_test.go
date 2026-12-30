// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/jploc"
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
	err := &os.PathError{Op: "open", Path: "LEAK_CANARY", Err: os.ErrPermission}
	p.reports = &d.Manager{}
	p.beginReport(launchGameAction).finish(p, err, nil)
	local := p.current.Event.Local
	p.status = err.Error()
	p.actionOutcome(launchGameAction, err)
	p.publish()
	v.Advance(400 * time.Millisecond)
	if strings.Contains(strings.Join(v.Texts(), ""), "LEAK_CANARY") || !v.HasText("游戏未能启动") {
		t.Fatal("diagnostic shown on home or error lost")
	}
	clickDashboard(t, v, "查看详情")
	if !v.HasText("文件访问被拒绝，请检查文件夹权限后重试。") || strings.Contains(strings.Join(v.Texts(), ""), "LEAK_CANARY") {
		t.Fatal("missing guidance or raw error exposed", v.Texts())
	}
	clickDashboard(t, v, "知道了")
	clickDashboard(t, v, "设置")
	if strings.Contains(strings.Join(v.Texts(), ""), "LEAK_CANARY") {
		t.Fatal("raw error escaped through settings status")
	}
	clickDashboard(t, v, "本地诊断")
	p.exportDiagnostics()
	v.Advance(420 * time.Millisecond)
	if local == "" || p.selected.Event.Local != local || p.selected.Event.IssueID != "" || !v.HasText("预览诊断包") {
		t.Fatal("diagnostic reference or preview lost")
	}
	checkBindings(t, v)
}

func TestActionFailureDetail(t *testing.T) {
	for _, tc := range []struct {
		action string
		err    error
		want   string
	}{
		{launchGameAction, errors.New("LEAK_CANARY"), "修复游戏"},
		{updateGame, &url.Error{Op: "Get", URL: "https://test.invalid/LEAK_CANARY", Err: syscall.Errno(32)}, "网络"},
		{repairGame, replaceFailure(&os.PathError{Op: "rename", Path: "LEAK_CANARY", Err: syscall.Errno(32)}, false), "占用"},
		{installGame, fmt.Errorf("LEAK_CANARY: %w", syscall.Errno(112)), "空间不足"},
		{updateGame, diagnosed{kindReadback, errors.New("LEAK_CANARY")}, "校验失败"},
		{launchGameAction, fmt.Errorf("LEAK_CANARY: %w", twProfile.checkModifiedAssets(nil, make([]gameFile, 3), false)), "3 个游戏文件"},
	} {
		got := actionFailureDetail(tc.action, tc.err)
		if !strings.Contains(got, tc.want) || strings.Contains(got, "LEAK_CANARY") {
			t.Errorf("%s: %q", tc.action, got)
		}
	}
}

func TestVerificationFailureKeepsCounts(t *testing.T) {
	_, err := reportVerification(regionJP, nil, []gameFile{{Path: "LEAK_CANARY"}}, jploc.InstallStatus{})
	p := &panel{}
	p.actionOutcome(verifyGame, err)
	if p.outcome.title != "游戏文件校验异常" || p.outcome.detail != "官方原件 0 个，已汉化 0 个，缺失或异常 1 个。外部汉化文件未校验。请修复游戏。" {
		t.Fatal(p.outcome)
	}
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
