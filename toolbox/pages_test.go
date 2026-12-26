// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestInstalledGameNewLocation(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "下载游戏")
	clickDashboard(t, v, "本机游戏")
	controlCenter(t, v, "更改日服安装位置")
	parent := t.TempDir()
	dir := filepath.Join(parent, jpProfile.tag)
	selectFolder := func(path string) {
		t.Helper()
		if err := p.selectLocation(regionJP, path); err != nil {
			t.Fatal(err)
		}
		p.publish()
		v.Advance(450 * time.Millisecond)
	}
	assertPath := func(want string) {
		t.Helper()
		saved, err := os.ReadFile(filepath.Join(p.dataDirectory, jpProfile.pathFile))
		if err != nil || string(saved) != want || p.games().client(regionJP).directory != want {
			t.Fatalf("expected %q, saved %q, state %+v, err %v", want, saved, p.games().client(regionJP), err)
		}
	}
	selectFolder(parent)
	d := downloadDraft{regionJP, dir}
	if p.signals.download.Peek() != d || !v.HasText(dir) || !v.HasText(installGame) || p.region != regionCN {
		t.Fatalf("new location did not open as a draft: %+v", p.signals.download.Peek())
	}
	assertPath(dirs[regionJP])
	clickDashboard(t, v, "取消")
	if v.HasText(dir) || p.signals.download.Peek().directory != dirs[regionJP] || p.cancel != nil {
		t.Fatal("cancel did not discard the new location")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("browsing created an installation: %v", err)
	}
	if err := p.selectLocation(regionJP, dirs[regionCN]); err == nil {
		t.Fatal("accepted a different region's installation")
	}
	selectFolder(parent)
	p.switchRegion(regionJP)
	p.finishCopy(dir)
	assertPath(dirs[regionJP])
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeRegionFixture(t, root, jpProfile)
	root.Close()
	// A client appeared while the draft was open. It must not be overwritten.
	p.installDraft(d)
	if p.alertTitle == "" || p.cancel != nil {
		t.Fatal("did not reject stale install draft")
	}
	assertPath(dirs[regionJP])
	p.alertTitle, p.alertMessage = "", ""
	p.finishCopy(dir)
	assertPath(dir)
	selectFolder(dirs[regionJP])
	assertPath(dirs[regionJP])
	if jpProfile.inspectLocal(dir).version == "" || jpProfile.inspectLocal(dirs[regionJP]).version == "" {
		t.Fatal("changing locations damaged an installation")
	}
	checkBindings(t, v)
}

func TestSectionReturnKeepsDownloadDraft(t *testing.T) {
	for _, size := range [][2]float32{{launcherMinWidth, launcherMinHeight}, {launcherWidth, launcherHeight}} {
		p := dashboardPanel(t)
		v := ui.NewTester(p.view, size[0], size[1])
		clickDashboard(t, v, "下载游戏")
		back := controlCenter(t, v, "返回启动器")
		navigate := func(label string) {
			t.Helper()
			if at := controlCenter(t, v, label); at != back {
				t.Fatalf("%q moved from %+v to %+v", label, back, at)
			}
			clickDashboard(t, v, label)
		}
		clickDashboard(t, v, "日服客户端")
		draft := downloadDraft{regionJP, t.TempDir()}
		p.signals.download.Set(draft)
		v.Frame()
		clickDashboard(t, v, "本机游戏")
		if !v.HasText("尚未安装游戏") {
			t.Fatal("empty folders appeared as installations")
		}
		clickDashboard(t, v, "设置")
		clickDashboard(t, v, "启动器首页")
		clickDashboard(t, v, "本地诊断")
		navigate("返回设置")
		if !v.HasText("首页显示") {
			t.Fatal("diagnostics lost the previous settings tab")
		}
		navigate("返回下载游戏")
		clickDashboard(t, v, "选择区服")
		if !v.HasText(draft.directory) || p.region != regionCN || p.signals.download.Peek() != draft {
			t.Fatal("download selection lost across sections or applied without confirmation")
		}
		navigate("返回启动器")
		clickDashboard(t, v, "游戏工具")
		clickDashboard(t, v, "设置")
		navigate("返回游戏工具")
		navigate("返回启动器")
		clickDashboard(t, v, "下载游戏")
		if v.HasText(draft.directory) || p.signals.download.Peek().region != regionCN {
			t.Fatal("closed download page retained a stale installation path")
		}
		checkBindings(t, v)
	}
}

func TestInstalledListSwitchesWithoutLaunching(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	clickDashboard(t, v, "下载游戏")
	clickDashboard(t, v, "本机游戏")
	if !v.HasText(dirs[regionCN]) || !v.HasText(dirs[regionJP]) || v.HasText("暂未接入") {
		t.Fatal("installed list should only show local packages")
	}
	p.launchRequested = true
	p.publish()
	v.Frame()
	if r, ok := v.AccessNamed("切换到日服"); !ok || !r.Disabled {
		t.Fatal("switch allowed during launch")
	}
	p.launchRequested = false
	p.publish()
	v.Frame()
	clickDashboard(t, v, "切换到日服")
	if p.regionsOpen || p.launchRequested || p.cancel != nil || p.region != regionJP || !v.HasText("星塔旅人 · 日服") {
		t.Fatal("switching clients must return to the launcher without running them")
	}
	checkBindings(t, v)
}
