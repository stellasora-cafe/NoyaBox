// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSwitchAndManageWhileInstalling(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	p.diagnosticsPath = filepath.Join(p.dataDirectory, "history.json")
	// A fresh install must be reachable even before the installer writes a
	// resume marker. Only the other client is already installed.
	target := filepath.Join(t.TempDir(), cnProfile.tag)
	p.useDirectory(target)
	canceled := false
	cn := p.beginTransfer(installGame, func() { canceled = true })
	cn.fraction, cn.speed = .2, " · 10.0 MiB/s"
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	enabled := func(label string, want bool) {
		t.Helper()
		if item, ok := v.AccessNamed(label); !ok || item.Disabled == want {
			t.Fatalf("expected %q enabled=%v: %v", label, want, v.Texts())
		}
	}
	enabled("切换游戏", true)
	enabled("下载游戏", true)
	enabled("更多操作", false)
	clickDashboard(t, v, "切换游戏")
	enabled("启动日服", true)
	if _, ok := v.Find("启动国服"); ok || !v.HasText("正在下载   20%") {
		t.Fatal("picker offered launch instead of download progress", v.Texts())
	}
	clickDashboard(t, v, "日服")
	enabled(launchGameAction, true)
	enabled("更多操作", true)
	if p.region != regionJP || p.directory != dirs[regionJP] || !p.canRunAction() || canceled || v.HasText("暂停") {
		t.Fatal("switching clients interrupted the download or leaked its controls")
	}
	clickDashboard(t, v, "设置")
	enabled("选择目录", true)
	enabled(verifyGame, true)
	enabled(uninstallGame, true)
	clickDashboard(t, v, "关闭设置")
	clickDashboard(t, v, "下载游戏")
	clickDashboard(t, v, "本机游戏")
	enabled("更改国服安装位置", false)
	enabled("更改日服安装位置", true)
	if err := p.selectLocation(regionCN, t.TempDir()); err == nil || p.region != regionJP || savedInstallDirectory(p.dataDirectory, cnProfile) != target {
		t.Fatal("changed the directory of a running install")
	}
	if p.transferConflict(regionJP, target) == nil {
		t.Fatal("another client could write the same directory")
	}
	cn.fraction = .6
	p.publish()
	v.Frame()
	if !v.HasText("正在下载   60%") {
		t.Fatal("background progress missing in installed list")
	}
	clickDashboard(t, v, "切换到国服")
	if p.canRunAction() || !v.HasText("正在下载   60% · 10.0 MiB/s") || p.directory != target {
		t.Fatal("lost transfer on return", v.Texts())
	}
	p.requestGameLaunch()
	p.confirmWrite(uninstallGame)
	if p.launchRequested || p.confirmingWrite || p.cancel != nil {
		t.Fatal("launch or uninstall entered a busy client")
	}
	clickDashboard(t, v, "切换游戏")
	clickDashboard(t, v, "日服")
	// A background completion must not dismiss another game's confirmation.
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, uninstallGame)
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(target)
	if err != nil {
		t.Fatal(err)
	}
	writeRegionFixture(t, root, cnProfile)
	root.Close()
	if p.finishTransfer(cn, "完成", nil) {
		t.Fatal("handled a background result as a foreground action")
	}
	p.publish()
	v.Advance(400 * time.Millisecond)
	if !p.confirmingWrite || p.region != regionJP || p.directory != dirs[regionJP] || canceled || !p.games().client(regionCN).ready() {
		t.Fatal("completion crossed regions or left the downloaded game stale")
	}
	if len(p.history) != 1 || p.history[0].Action != "国服 · 安装游戏" {
		t.Fatal("incorrect background diagnostics", p.history)
	}
	clickDashboard(t, v, "取消")
	checkBindings(t, v)
}

func TestParallelTransfersPauseAndClose(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	p.diagnosticsPath = filepath.Join(p.dataDirectory, "history.json")
	cnCtx, cancelCN := context.WithCancel(t.Context())
	defer cancelCN()
	cn := p.beginTransfer(updateGame, cancelCN)
	cn.fraction = .4
	p.switchRegion(regionJP)
	jpCtx, cancelJP := context.WithCancel(t.Context())
	defer cancelJP()
	jp := p.beginTransfer(repairGame, cancelJP)
	jp.fraction = .8
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "下载游戏")
	clickDashboard(t, v, "官服")
	if !v.HasText("正在更新   40%") || !v.HasText("正在修复   80%") || v.HasText("更改位置") {
		t.Fatal("wrong concurrent jobs", v.Texts())
	}
	clickDashboard(t, v, "暂停")
	if cnCtx.Err() == nil || jpCtx.Err() != nil || p.region != regionJP {
		t.Fatal("catalogue paused the wrong task")
	}
	if err := os.WriteFile(filepath.Join(dirs[regionCN], pendingName), []byte(updateGame), 0600); err != nil {
		t.Fatal(err)
	}
	if p.finishTransfer(cn, "", context.Canceled) {
		t.Fatal("pause changed foreground state")
	}
	p.publish()
	v.Advance(400 * time.Millisecond)
	if !v.HasText("更新已暂停") || p.transfers[regionJP] != jp {
		t.Fatal("background pause did not refresh its own entry")
	}
	clickDashboard(t, v, "切换到国服")
	if !v.HasText("继续更新") || !p.canRunAction() {
		t.Fatal("paused package unavailable")
	}
	nextCtx, nextCancel := context.WithCancel(t.Context())
	defer nextCancel()
	next := p.beginTransfer(updateGame, nextCancel)
	if p.finishTransfer(cn, "", nil) || p.transfers[regionCN] != next {
		t.Fatal("late result deleted the replacement transfer")
	}
	if !p.stopGameActions() || nextCtx.Err() == nil || jpCtx.Err() == nil {
		t.Fatal("closing did not stop all transfers")
	}
	checkBindings(t, v)
}

func TestTransferFailureDuringAnotherAction(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	p.diagnosticsPath = filepath.Join(p.dataDirectory, "history.json")
	cn := p.beginTransfer(updateGame, func() {})
	p.switchRegion(regionJP)
	p.action, p.cancel, p.status = launchGameAction, func() {}, "正在启动"
	if p.finishTransfer(cn, "", errors.New("连接中断")) || p.cancel == nil || p.status != "正在启动" || p.outcome.title != "" {
		t.Fatal("failed update interrupted another game's launch")
	}
	p.cancel = nil
	p.switchRegion(regionCN)
	if p.outcome.detail != "连接中断" || p.transfers[regionCN] != nil {
		t.Fatal("background error not available when returning to its game")
	}
}

func TestReturnToOnlyDownloadFromEmptyTarget(t *testing.T) {
	p := dashboardPanel(t)
	cn := p.beginTransfer(installGame, func() {})
	p.switchRegion(regionJP)
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "切换游戏")
	if _, exists := v.Find("日服"); exists {
		t.Fatal("empty target appeared as an installed client")
	}
	clickDashboard(t, v, "国服")
	if p.region != regionCN || p.directory != cn.directory || p.canRunAction() {
		t.Fatal("could not return to the only active download")
	}
	checkBindings(t, v)
}

func TestTransfersShareLimitButCountBytesSeparately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var limit downloadLimiter
		limit.setLimit(1)
		first, second := &downloadRate{limiter: &limit}, &downloadRate{limiter: &limit}
		start := time.Now()
		done := make(chan error, 2)
		for i, rate := range []*downloadRate{first, second} {
			go func() {
				writer := downloadWriter{ctx: t.Context(), target: io.Discard, rate: rate}
				_, err := writer.Write(make([]byte, (i+1)*mebibyte/4))
				done <- err
			}()
		}
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		if elapsed := time.Since(start); elapsed != 750*time.Millisecond {
			t.Fatal("combined transfer exceeded shared limit", elapsed)
		}
		if first.bytes.Load() != mebibyte/4 || second.bytes.Load() != mebibyte/2 {
			t.Fatal("speed counters crossed regions")
		}
	})
}
