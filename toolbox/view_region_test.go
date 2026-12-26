// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestInstalledGameRowSharedHover(t *testing.T) {
	p := dashboardPanel(t)
	setupInstalledPair(t, p)
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	clickDashboard(t, v, "切换游戏")
	left := controlCenter(t, v, "日服")
	right := controlCenter(t, v, "启动日服")
	// Sample blank pixels in each target clear of the label and play glyph.
	sample := func() [2]color.RGBA {
		frame := v.Image()
		x, y := int(right.X), int(right.Y)
		return [2]color.RGBA{frame.RGBAAt(x-36, y), frame.RGBAAt(x-16, y)}
	}
	// Blurred glass can differ by a rounding step between repaints.
	same := func(a, b color.RGBA) bool {
		return abs(float32(a.R)-float32(b.R)) <= 2 && abs(float32(a.G)-float32(b.G)) <= 2 && abs(float32(a.B)-float32(b.B)) <= 2
	}
	before := sample()
	v.MoveTo(left)
	v.Advance(180 * time.Millisecond)
	row := sample()
	v.MoveTo(right)
	v.Advance(180 * time.Millisecond)
	quick := sample()
	if same(before[0], row[0]) || same(before[1], row[1]) || !same(row[0], quick[0]) || !same(row[1], quick[1]) {
		t.Fatalf("row and quick-launch must share one hover surface: idle %v, row %v, quick %v", before, row, quick)
	}
	v.MoveTo(ui.Point{X: 500, Y: 20})
	v.Advance(180 * time.Millisecond)
	if after := sample(); !same(after[0], before[0]) || !same(after[1], before[1]) {
		t.Fatalf("hover persisted: %v -> %v", before, after)
	}
	checkBindings(t, v)
}

func TestSingleGameKeepsDockClear(t *testing.T) {
	rows := []announcement{
		{Title: "公告 1", URL: "https://stellasora.jp/news/1"},
		{Title: "公告 2", URL: "https://stellasora.jp/news/2"},
		{Title: "公告 3", URL: "https://stellasora.jp/news/3"},
	}
	p := &panel{
		theme:   func(bool) *ui.Theme { return ui.DarkTheme() },
		region:  regionJP,
		version: "2.0.0",
		latest:  "2.0.0",
		banners: []eventBanner{redBanner(), redBanner()},
		news: []announcementGroup{
			{Name: "お知らせ", Rows: rows},
			{Name: "イベント情報", Rows: rows},
			{Name: "メンテナンス", Rows: rows},
			{Name: "アップデート情報", Rows: rows},
		},
	}
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, busy := range []bool{false, true} {
		if busy {
			p.cancel, p.action, p.phase, p.fraction, p.status = func() {}, updateGame, "正在下载游戏资源", .5, "正在下载… 12.3 MB/s"
			p.publish()
			view.Frame()
		}
		for _, label := range []string{"切换游戏", "国服", "日服", "启动国服", "导入已有游戏"} {
			if _, ok := view.Find(label); ok {
				t.Errorf("single game contains %s", label)
			}
		}
		title, hasTitle := view.Find("星塔旅人 · 日服")
		tools, hasTools := view.Find("游戏工具")
		download, hasDownloads := view.Find("下载游戏")
		lastNews, hasNews := view.Find("公告 3")
		if !hasDownloads || !hasTitle || !hasTools || !hasNews || download.X+dockWidth >= lastNews.X || tools.Y+tools.H >= title.Y || title.Y+title.H > launcherHeight {
			t.Fatalf("busy=%v: invalid layout: tools=%v title=%v download=%v news=%v", busy, tools, title, download, lastNews)
		}
		if busy {
			status, ok := view.Find("正在更新   50%")
			if !ok || status.Y+status.H > launcherHeight {
				t.Fatal("progress clipped")
			}
		}
	}
	checkBindings(t, view)
}

// Use two independent packages without launching an executable.
func setupInstalledPair(t *testing.T, p *panel) map[launcherRegion]string {
	t.Helper()
	if p.regionCache == nil {
		p.regionCache = map[launcherRegion]*regionCacheEntry{}
	}
	dirs := map[launcherRegion]string{regionCN: t.TempDir(), regionJP: t.TempDir()}
	for r, dir := range dirs {
		profile := r.profile()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		writeRegionFixture(t, root, profile)
		root.Close()
		if err := os.WriteFile(filepath.Join(p.dataDirectory, profile.pathFile), []byte(dir), 0600); err != nil {
			t.Fatal(err)
		}
		e := p.regionCache[r]
		if e == nil {
			e = &regionCacheEntry{}
			p.regionCache[r] = e
		}
		e.local = profile.inspectLocal(dir)
		if r == p.region {
			p.directory = dir
			p.refresh()
		}
	}
	return dirs
}

func pickLocalGame(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	if err := v.Click("切换游戏"); err != nil {
		t.Fatal(err)
	}
	if err := v.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestRegionSwitcherClicksWithoutWindow(t *testing.T) {
	p := &panel{
		theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionCN,
		dataDirectory: t.TempDir(), banners: []eventBanner{redBanner()},
	}
	t.Cleanup(func() {
		if p.cancelRegion != nil {
			p.cancelRegion()
		}
	})
	directories := setupInstalledPair(t, p)
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	if _, ok := view.Find("查看官方活动"); !ok {
		t.Fatal("expected a visible CN banner before switching")
	}
	var first context.Context
	for _, region := range []launcherRegion{regionJP, regionCN} {
		pickLocalGame(t, view, region.profile().label)
		if p.region != region || p.directory != directories[region] || p.checking || p.startupChecking {
			t.Fatalf("unexpected headless selection: %s, %q, checking=%v, startup=%v", p.region, p.directory, p.checking, p.startupChecking)
		}
		if p.regionCtx == nil || p.regionCtx.Err() != nil {
			t.Fatalf("expected a live context for %s", region)
		}
		if first == nil {
			first = p.regionCtx
		} else if first.Err() != context.Canceled {
			t.Fatal("previous region context was not canceled")
		}
	}
}

func TestRegionSwitcherKeepsDrawingOutgoingBanner(t *testing.T) {
	p := &panel{region: regionCN, dataDirectory: t.TempDir(), banners: []eventBanner{{}, redBanner()}}
	p.carousel.index = 1
	t.Cleanup(func() {
		if p.cancelRegion != nil {
			p.cancelRegion()
		}
	})
	theme := ui.DarkTheme()
	setupInstalledPair(t, p)
	view := ui.NewTester(func() {
		p.bindView()

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Background)).Children(func() {
			p.gameTitle(theme)

			ui.Dynamic(func() {
				p.signals.news.Get()
				if len(p.banners) > 0 {

					ui.Column().Key(p.region).Style(s.Width(s.Fill)).Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: viewMotion}}), s.Exit(s.Opacity(0))).Children(func() { p.bannerView(theme) })
				}
			})
		})
	}, bannerWidth, 240+bannerHeight)
	banner, ok := view.Find("查看官方活动")
	if !ok {
		t.Fatal("expected a visible CN banner")
	}
	x, y := int(banner.X+banner.W/2), int(banner.Y+banner.H/2)
	initial := view.Image().RGBAAt(x, y).R
	if initial < 240 {
		t.Fatalf("expected the active second banner before switching, red=%d", initial)
	}
	pickLocalGame(t, view, "日服")
	if p.region != regionJP || len(p.banners) != 0 {
		t.Fatal("switching did not clear the old region's live banners")
	}
	view.Frame()
	view.Advance(viewMotion / 4)
	if exiting := view.Image().RGBAAt(x, y).R; exiting < 30 {
		t.Fatalf("expected the active banner during its exit, red=%d", exiting)
	}
	view.Advance(viewMotion)
	if finished := view.Image().RGBAAt(x, y).R; finished >= 30 {
		t.Fatalf("expected the outgoing banner to be gone, red=%d", finished)
	}
}

func TestRegionSwitcherDrawsBothCachedCarouselsDuringRapidSwitches(t *testing.T) {
	p := &panel{region: regionCN, dataDirectory: t.TempDir(), banners: []eventBanner{{}, {}, redBanner()}}
	p.carousel.index = 2
	t.Cleanup(func() {
		if p.cancelRegion != nil {
			p.cancelRegion()
		}
	})
	blue := image.NewRGBA(image.Rect(0, 0, 1, 1))
	blue.SetRGBA(0, 0, color.RGBA{B: 255, A: 255})
	p.regionCache = map[launcherRegion]*regionCacheEntry{
		regionJP: {banners: []eventBanner{{Image: ui.NewBitmap(blue)}}},
	}
	theme := ui.DarkTheme()
	setupInstalledPair(t, p)
	view := ui.NewTester(func() {
		p.bindView()

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Background)).Children(func() {
			p.gameTitle(theme)
			ui.Dynamic(func() {
				p.signals.news.Get()
				ui.Column().Key(p.region).Style(s.Width(s.Fill)).Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: viewMotion}}), s.Exit(s.Opacity(0))).Children(func() { p.bannerView(theme) })
			})
		})
	}, bannerWidth, 240+bannerHeight)
	for _, region := range []launcherRegion{regionJP, regionCN, regionJP, regionCN, regionJP} {
		pickLocalGame(t, view, region.profile().label)
		want := 0
		if region == regionCN {
			want = 2
		}
		if p.region != region || p.carousel.index != want || p.banners[want].Image == nil {
			t.Fatalf("region %s did not restore banner %d", region, want)
		}
		view.Frame()
		view.Advance(viewMotion / 4)
		_ = view.Image()
	}
	view.Advance(viewMotion)
	banner, ok := view.Find("查看官方活动")
	if !ok {
		t.Fatal("JP banner missing after transitions")
	}
	if pixel := view.Image().RGBAAt(int(banner.X+banner.W/2), int(banner.Y+banner.H/2)); pixel.B < 240 || pixel.R > 20 {
		t.Fatalf("expected JP's blue banner after transitions, got %v", pixel)
	}
}

func redBanner() eventBanner {
	src := image.NewRGBA(image.Rect(0, 0, 1, 1))
	src.SetRGBA(0, 0, color.RGBA{R: 255, A: 255})
	return eventBanner{Image: ui.NewBitmap(src)}
}

func TestGameWriteConfirmationChecksOriginalTarget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*panel)
		allow  bool
	}{
		{name: "same target", allow: true},
		{name: "region changed", change: func(p *panel) { p.region = regionJP }},
		{name: "directory changed", change: func(p *panel) { p.directory = "other directory" }},
		{name: "operation started", change: func(p *panel) { p.cancel = func() {} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &panel{region: regionCN, directory: t.TempDir()}
			allowed := false
			p.promptGameWrite(uninstallGame, func(string) { allowed = true })
			if p.writeTitle != "确认卸载国服游戏吗？" || p.canSwitchRegion() {
				t.Fatal(p.writeTitle)
			}
			p.switchRegion(regionJP)
			p.requestGameLaunch()
			if p.region != regionCN || p.cancel != nil {
				t.Fatal("second instance changed pending target")
			}
			if tc.change != nil {
				tc.change(p)
			}
			p.answerWrite(true)
			if allowed != tc.allow || p.confirmingWrite {
				t.Fatalf("operation allowed=%v, modal still open=%v", allowed, p.confirmingWrite)
			}
		})
	}
}

func TestRegionCopyInSettingsAndNews(t *testing.T) {
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionJP, settingsOpen: true}
	page := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"日服 · 游戏目录", "尚未选择日服游戏目录", "日服 · 更新与维护", "通用设置 · 所有区服共用"} {
		if r, ok := page.Find(label); !ok || r.Y < 0 || r.Y+r.H > launcherHeight {
			t.Errorf("settings copy %q missing or outside window: %+v", label, r)
		}
	}

	p.settingsOpen = false
	rows := []announcement{{Title: "【重要】メンテナンス延長のお知らせと補填内容について（詳細は公式サイトをご確認ください）", URL: "https://stellasora.jp/news/1"}}
	p.news = []announcementGroup{
		{Name: "お知らせ", Rows: rows}, {Name: "イベント情報", Rows: rows},
		{Name: "メンテナンス", Rows: rows}, {Name: "アップデート情報", Rows: rows},
	}
	page = ui.NewTester(p.view, launcherWidth, launcherHeight)
	first, _ := page.Find("お知らせ")
	for _, group := range p.news {
		tab, ok := page.Find(group.Name)
		if !ok || tab.X+tab.W > first.X-10+bannerWidth {
			t.Errorf("news tab %q overflows the card: %+v (card starts near %v)", group.Name, tab, first.X)
		}
	}
}

func TestNewsTabUpdatesRows(t *testing.T) {
	p := &panel{region: regionCN, theme: func(bool) *ui.Theme { return ui.DarkTheme() }, news: []announcementGroup{
		{Name: "公告", Rows: []announcement{{Title: "第一条", URL: "https://example.org/1"}}},
		{Name: "活动", Rows: []announcement{{Title: "第二条", URL: "https://example.org/2"}}},
	}}
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"活动", "公告", "活动"} {
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
		if _, ok := v.Find("第二条"); ok != (label == "活动") {
			t.Fatal("stale news rows", label)
		}
	}
	checkBindings(t, v)
}
