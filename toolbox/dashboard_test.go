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

func dashboardPanel(t *testing.T) *panel {
	t.Helper()
	p := &panel{parent: t.Context(), dataDirectory: t.TempDir(), theme: func(dark bool) *ui.Theme {
		if dark {
			return ui.DarkTheme()
		}
		return ui.LightTheme()
	}}
	for _, r := range launcherRegions {
		dir := filepath.Join(t.TempDir(), r.profile().tag)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.dataDirectory, r.profile().pathFile), []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p.switchRegion(regionCN)
	t.Cleanup(func() {
		if p.cancelRegion != nil {
			p.cancelRegion()
		}
	})
	return p
}

func clickDashboard(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
	view.Advance(420 * time.Millisecond)
}

func TestDownloadCatalogueDoesNotChangeGame(t *testing.T) {
	p := dashboardPanel(t)
	view := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	if _, ok := view.Find("切换游戏"); ok || view.HasText("星塔旅人 · 国服") || !view.HasText("尚未安装游戏") {
		t.Fatal("empty saved folders appeared as games")
	}
	if err := p.importDirectory(p.directory); err == nil {
		t.Fatal("accepted an empty directory")
	}
	clickDashboard(t, view, "下载游戏")
	for _, label := range []string{"官服", "B服", "台服客户端", "日服客户端", "国际服", "韩服"} {
		item, ok := view.AccessNamed(label)
		if !ok || item.Disabled != (label != "官服" && label != "日服客户端") {
			t.Errorf("%s: invalid availability, %v %+v", label, ok, item)
		}
	}
	cn, _ := view.Find("官服")
	bili, _ := view.Find("B服")
	tw, _ := view.Find("台服客户端")
	jp, _ := view.Find("日服客户端")
	kr, _ := view.Find("韩服")
	if bili.X != cn.X || bili.Y <= cn.Y || tw.X <= cn.X || jp.X <= tw.X || kr.Y <= bili.Y {
		t.Fatalf("catalogue grouping: %v %v %v %v %v", cn, bili, tw, jp, kr)
	}
	if r, ok := view.Find("安装游戏"); !ok || r.Y+r.H > launcherMinHeight {
		t.Fatal("download button clipped", r)
	}
	clickDashboard(t, view, "日服客户端")
	if p.region != regionCN || !p.regionsOpen || !view.HasText("选择安装目录") {
		t.Fatal("preview changed active game or failed to update installation path")
	}
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if p.regionsOpen || initialRegion(p.dataDirectory, "") != regionCN {
		t.Fatal("lost region after leaving downloads")
	}
	checkBindings(t, view)
}

func TestOnlyImportedGamesAppearOnHome(t *testing.T) {
	p := dashboardPanel(t)
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeRegionFixture(t, root, jpProfile)
	root.Close()
	if err := p.importDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if p.region != regionJP || p.directory != dir || p.games().multiple() || resolveInstallDirectory(p.dataDirectory, jpProfile) != dir {
		t.Fatal("import missed JP installation")
	}
	p.switchRegion(regionCN)
	p.preferLocalGame()
	if p.region != regionJP {
		t.Fatal("empty last-used client took precedence over the only installation")
	}
	p.banners = []eventBanner{redBanner()}
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	if _, ok := v.Find("切换游戏"); ok || !v.HasText("星塔旅人 · 日服") {
		t.Fatal("uninstalled choices appeared on home")
	}
	clickDashboard(t, v, "游戏资讯")
	if _, ok := v.Find("收起资讯"); !ok {
		t.Fatal("news is inaccessible on a compact window")
	}
	v.Key(0, ui.KeyEscape)
	v.Resize(launcherWidth, launcherHeight)
	v.Frame()
	if _, ok := v.Find("查看官方活动"); !ok {
		t.Fatal("news missing on expanded window")
	}
	checkBindings(t, v)
}

func TestInstalledGamePickerGuards(t *testing.T) {
	p := dashboardPanel(t)
	dirs := setupInstalledPair(t, p)
	p.running[0] = p.directory
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	if item, ok := v.AccessNamed("运行中"); !ok || !item.Disabled {
		t.Fatal("running game launch should be disabled")
	}
	p.cancel, p.action = func() {}, updateGame
	p.publish()
	v.Frame()
	if item, ok := v.AccessNamed("切换游戏"); !ok || !item.Disabled {
		t.Fatal("switch during operation")
	}
	p.cancel, p.action = nil, ""
	p.publish()
	v.Frame()
	clickDashboard(t, v, "切换游戏")
	if _, ok := v.Find("启动国服"); ok {
		t.Fatal("offered a duplicate launch")
	}
	// A task appeared on disk since discovery. The quick action must refresh
	// and stop without starting the game or resuming a write.
	if err := os.WriteFile(filepath.Join(dirs[regionJP], pendingName), []byte(repairGame), 0600); err != nil {
		t.Fatal(err)
	}
	clickDashboard(t, v, "启动日服")
	if p.region != regionJP || p.cancel != nil || p.pending != repairGame || !p.games().client(regionCN).running {
		t.Fatal("pending repair or running game ignored")
	}
	clickDashboard(t, v, "切换游戏")
	if _, ok := v.Find("启动日服"); ok {
		t.Fatal("offered launch despite pending repair")
	}
	v.Key(0, ui.KeyEscape)
	v.Frame()
	checkBindings(t, v)
}

func TestHomePreferences(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"设置", "启动器首页", "日服", "在本机游戏列表中显示快捷启动按钮", "关闭设置", "切换深色模式", "切换游戏"} {
		clickDashboard(t, v, label)
	}
	prefs := readAppearance(p.dataDirectory)
	if !prefs.Dark || !prefs.HideQuick || prefs.startRegion(p.dataDirectory, "") != regionJP || prefs.startRegion(p.dataDirectory, "cn") != regionCN {
		t.Fatalf("invalid preferences: %+v", prefs)
	}
	if _, ok := v.Find("启动日服"); ok {
		t.Fatal("quick launch not hidden")
	}
	clickDashboard(t, v, "日服")
	if p.region != regionJP {
		t.Fatal("hidden quick launch prevented normal switching")
	}
	checkBindings(t, v)
}
