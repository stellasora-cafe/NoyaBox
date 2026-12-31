// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestRepeatedLocationPicker(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	defer v.Close()
	prev := openGameFolder
	t.Cleanup(func() { openGameFolder = prev })
	var chosen []string
	calls := 0
	openGameFolder = func(o mygo.OpenDialogOptions) ([]string, error) {
		calls++
		if !o.Directory || o.DefaultPath != dirs[regionJP] {
			t.Fatalf("unexpected location picker: %+v", o)
		}
		return chosen, nil
	}
	clickDashboard(t, v, "下载游戏")
	clickDashboard(t, v, "本机游戏")
	for i := 1; i <= 20; i++ {
		clickDashboard(t, v, "更改日服安装位置")
		if calls != i || p.alertTitle != "" || savedInstallDirectory(p.dataDirectory, jpProfile) != dirs[regionJP] {
			t.Fatalf("after cancellation %d: calls=%d alert=%q", i, calls, p.alertTitle)
		}
	}
	chosen = []string{t.TempDir()}
	clickDashboard(t, v, "更改日服安装位置")
	want := filepath.Join(chosen[0], jpProfile.tag)
	if calls != 21 || p.directory != want || savedInstallDirectory(p.dataDirectory, jpProfile) != want {
		t.Fatalf("picker did not apply one change: calls=%d directory=%q", calls, p.directory)
	}
	if _, err := os.Stat(want); !os.IsNotExist(err) || len(p.transfers) != 0 {
		t.Fatal("changing the target started an installation")
	}
	checkBindings(t, v)
}

func TestLateDiscoveryKeepsChosenDownloadLocation(t *testing.T) {
	p := dashboardPanel(t)
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "下载游戏")
	before := p.games()
	// The saved folder is empty. While discovery looks elsewhere, the player
	// explicitly chooses that same folder as the destination for a new copy.
	other, _ := writeTestGameInstall(t, cnProfile, "2", map[string][]byte{cnProfile.executable: nil})
	search := installSearch{volumes: []string{filepath.Dir(other)}}
	result := search.scan(t.Context(), p.dataDirectory, before)
	chosen := p.directory
	if err := p.selectLocation(regionCN, chosen); err != nil {
		t.Fatal(err)
	}
	p.applyInstallScan(before, result, false, true)
	p.publish()
	v.Advance(450 * time.Millisecond)
	if p.directory != chosen || savedInstallDirectory(p.dataDirectory, cnProfile) != chosen || !v.HasText(chosen) || v.HasText(other) {
		t.Fatalf("discovery replaced the chosen download folder: %v", v.Texts())
	}
	if install, ok := v.AccessNamed(installGame); !ok || install.Disabled {
		t.Fatal("new copy cannot be installed")
	}
	// A new scan explicitly requested after the choice can find the old game.
	before = p.games()
	p.applyInstallScan(before, search.scan(t.Context(), p.dataDirectory, before), false, true)
	p.publish()
	v.Advance(450 * time.Millisecond)
	if !v.HasText(other) || v.HasText(installGame) || savedInstallDirectory(p.dataDirectory, cnProfile) != other {
		t.Fatal("manual search did not restore the detected game")
	}
	checkBindings(t, v)
}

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
	if p.signals.downloadRegion.Peek() != regionJP || !v.HasText(dir) || !v.HasText(installGame) || p.region != regionJP || p.cancel != nil {
		t.Fatalf("new location did not become the installation target: %v", v.Texts())
	}
	assertPath(dir)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("browsing created an installation: %v", err)
	}
	if err := p.selectLocation(regionJP, dirs[regionCN]); err == nil {
		t.Fatal("accepted a different region's installation")
	}
	clickDashboard(t, v, "官服")
	clickDashboard(t, v, "日服客户端")
	if !v.HasText(dir) || !v.HasText(installGame) {
		t.Fatal("browsing other packages lost the target")
	}
	assertPath(dir)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeRegionFixture(t, root, jpProfile)
	root.Close()
	// A client appeared after selecting the folder. Neither button may overwrite it.
	clickDashboard(t, v, installGame)
	if p.alertTitle == "" || p.cancel != nil {
		t.Fatal("download page did not reject a stale destination")
	}
	clickDashboard(t, v, "知道了")
	clickDashboard(t, v, "返回启动器")
	clickDashboard(t, v, installGame)
	if p.alertTitle == "" || p.cancel != nil {
		t.Fatal("home did not reject a stale destination")
	}
	clickDashboard(t, v, "知道了")
	assertPath(dir)
	selectFolder(dirs[regionJP])
	assertPath(dirs[regionJP])
	if jpProfile.inspectLocal(dir).version == "" || jpProfile.inspectLocal(dirs[regionJP]).version == "" {
		t.Fatal("changing locations damaged an installation")
	}
	checkBindings(t, v)
}

func TestChangedLocationSurvivesReturnAndRestart(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	clickDashboard(t, v, "下载游戏")
	clickDashboard(t, v, "本机游戏")
	parent := t.TempDir()
	target := filepath.Join(parent, cnProfile.tag)
	if err := p.selectLocation(regionCN, parent); err != nil {
		t.Fatal(err)
	}
	v.Advance(450 * time.Millisecond)
	assertTarget := func() {
		t.Helper()
		button, ok := v.AccessNamed(installGame)
		if !ok || button.Disabled || !v.HasText(target) || v.HasText("国服 · 官服 · 新副本") || v.HasText("取消") || v.HasText(launchGameAction) {
			t.Fatalf("wrong action or destination after changing location: %v", v.Texts())
		}
		if p.games().current.local() || p.directory != target || savedInstallDirectory(p.dataDirectory, cnProfile) != target {
			t.Fatal("empty location was not saved as the only target")
		}
	}
	assertTarget()
	clickDashboard(t, v, "返回启动器")
	assertTarget()
	clickDashboard(t, v, "下载游戏")
	assertTarget()
	clickDashboard(t, v, "本机游戏")
	if v.HasText(dirs[regionCN]) || v.HasText(target) || !v.HasText(dirs[regionJP]) {
		t.Fatal("installed list still contains the old or empty location")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("browsing created the target: %v", err)
	}
	checkBindings(t, v)
	p = &panel{parent: t.Context(), dataDirectory: p.dataDirectory, theme: p.theme}
	p.switchRegion(initialRegion(p.dataDirectory, ""))
	defer p.cancelRegion()
	before := p.games()
	p.applyInstallScan(before, installSearch{}.scan(t.Context(), p.dataDirectory, before), true, false)
	v = ui.NewTester(p.view, launcherWidth, launcherHeight)
	assertTarget()
	p.switchRegion(regionJP)
	p.switchRegion(regionCN)
	p.publish()
	v.Advance(450 * time.Millisecond)
	assertTarget()
	if cnProfile.inspectLocal(dirs[regionCN]).version == "" {
		t.Fatal("the old game was changed")
	}
	checkBindings(t, v)
}

func TestSectionReturnKeepsPackageSelection(t *testing.T) {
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
		if p.region != regionCN || p.signals.downloadRegion.Peek() != regionJP {
			t.Fatal("download selection lost across sections or applied without confirmation")
		}
		navigate("返回启动器")
		clickDashboard(t, v, "游戏工具")
		clickDashboard(t, v, "设置")
		navigate("返回游戏工具")
		navigate("返回启动器")
		clickDashboard(t, v, "下载游戏")
		if p.signals.downloadRegion.Peek() != regionCN {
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
