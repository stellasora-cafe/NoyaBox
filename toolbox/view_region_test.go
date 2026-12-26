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

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func accentPixel(c color.RGBA) bool {
	return c.R < 90 && c.G > 140 && c.B > 140
}

func TestRegionSwitcherSlidesUnderChosenRegion(t *testing.T) {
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
	track, hasTrack := view.Find("区服")
	cn, hasCN := view.Find("国服")
	jp, hasJP := view.Find("日服")
	tools, hasTools := view.Find("游戏工具")
	title, hasTitle := view.Find("星塔旅人 · 日服")
	lastNews, hasNews := view.Find("公告 3")
	if !hasTrack || !hasCN || !hasJP || !hasTools || !hasTitle || !hasNews {
		t.Fatalf("expected launcher elements missing: track=%v cn=%v jp=%v tools=%v title=%v news=%v",
			hasTrack, hasCN, hasJP, hasTools, hasTitle, hasNews)
	}
	wantTrackWidth := float32(len(launcherRegions)*regionSegmentWidth + 2*regionTrackInset)
	if track.W != wantTrackWidth || track.H != regionTrackHeight {
		t.Fatalf("switcher track should stay a compact pill (%gx%g): track=%+v", wantTrackWidth, float32(regionTrackHeight), track)
	}
	if cn.Y != jp.Y || cn.X+cn.W != jp.X {
		t.Fatalf("switcher segments should sit side by side: cn=%+v jp=%+v", cn, jp)
	}
	if track.Y <= tools.Y+tools.H {
		t.Fatalf("switcher should sit below the top bar, leaving the top-left unobstructed: track=%+v tools=%+v", track, tools)
	}
	if track.Y <= lastNews.Y+lastNews.H {
		t.Fatalf("switcher should sit below newsView without overlap: track=%+v lastNews=%+v", track, lastNews)
	}
	if track.Y+track.H >= title.Y || title.Y-(track.Y+track.H) > 40 {
		t.Fatalf("switcher should sit directly above the launch bar title: track=%+v title=%+v", track, title)
	}
	if track.X < 0 || track.X > title.X || title.X-track.X > 24 {
		t.Fatalf("switcher should align with the left side of the launch bar above the title: track=%+v title=%+v", track, title)
	}
	if title.Y+title.H > launcherHeight {
		t.Fatalf("launch bar title clips outside window: title=%+v", title)
	}
	image := view.Image()
	if !accentPixel(image.RGBAAt(int(jp.X+jp.W/2)-14, int(jp.Y+jp.H/2))) {
		t.Fatalf("thumb should lie under 日服: %v", image.RGBAAt(int(jp.X+jp.W/2)-14, int(jp.Y+jp.H/2)))
	}
	if accentPixel(image.RGBAAt(int(cn.X+cn.W/2)-14, int(cn.Y+cn.H/2))) {
		t.Fatal("thumb should have left 国服")
	}
	if info, _ := view.AccessNamed("国服"); info.Disabled {
		t.Fatal("switcher locked while idle")
	}

	// Verify layout still has zero overlap and stays within 1280x720 when a
	// progress bar and status line are also visible.
	p.cancel, p.action, p.phase, p.fraction, p.status = func() {}, updateGame, "正在下载游戏资源", 0.5, "正在下载… 12.3 MB/s"
	busyView := ui.NewTester(p.view, launcherWidth, launcherHeight)
	bTrack, ok1 := busyView.Find("区服")
	bTitle, ok2 := busyView.Find("星塔旅人 · 日服")
	bNews, ok3 := busyView.Find("公告 3")
	bStatus, ok4 := busyView.Find(p.status)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("busy launcher elements missing: track=%v title=%v news=%v status=%v", ok1, ok2, ok3, ok4)
	}
	if bTrack.Y <= bNews.Y+bNews.H || bTrack.Y+bTrack.H >= bTitle.Y || bStatus.Y+bStatus.H > launcherHeight {
		t.Fatalf("busy layout overlaps or clips at %dx%d: news=%+v track=%+v title=%+v status=%+v",
			launcherWidth, launcherHeight, bNews, bTrack, bTitle, bStatus)
	}
}

func TestRegionSwitcherLocksDuringOperations(t *testing.T) {
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionCN, version: "2.0.0"}
	p.cancel, p.action, p.status = func() {}, updateGame, updateGame+"…"
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"国服", "日服"} {
		if info, ok := view.AccessNamed(label); !ok || !info.Disabled {
			t.Fatalf("%s should be disabled while busy: %+v", label, info)
		}
	}
	cn, _ := view.Find("国服")
	if accentPixel(view.Image().RGBAAt(int(cn.X+cn.W/2)-14, int(cn.Y+cn.H/2))) {
		t.Fatal("locked thumb should drop the accent")
	}
	_ = view.Click("日服")
	if p.region != regionCN {
		t.Fatal("switched region during an operation")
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
	directories := map[launcherRegion]string{regionCN: t.TempDir(), regionJP: t.TempDir()}
	for region, directory := range directories {
		if err := os.WriteFile(filepath.Join(p.dataDirectory, region.profile().pathFile), []byte(directory), 0600); err != nil {
			t.Fatal(err)
		}
	}
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	if _, ok := view.Find("查看官方活动"); !ok {
		t.Fatal("expected a visible CN banner before switching")
	}
	var first context.Context
	for _, region := range []launcherRegion{regionJP, regionCN} {
		if err := view.Click(region.profile().label); err != nil {
			t.Fatal(err)
		}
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
	view := ui.NewTester(func() {

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Background)).Children(func() {
			p.regionSwitcher(theme)

			ui.Dynamic(func() {
				p.signals.news.Get()
				if len(p.banners) > 0 {

					ui.Column().Key(p.region).Style(s.Width(s.Fill)).Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: viewMotion}}), s.Exit(s.Opacity(0))).Children(func() { p.bannerView(theme) })
				}
			})
		})
	}, bannerWidth, regionTrackHeight+bannerHeight)
	banner, ok := view.Find("查看官方活动")
	if !ok {
		t.Fatal("expected a visible CN banner")
	}
	x, y := int(banner.X+banner.W/2), int(banner.Y+banner.H/2)
	initial := view.Image().RGBAAt(x, y).R
	if initial < 240 {
		t.Fatalf("expected the active second banner before switching, red=%d", initial)
	}
	if err := view.Click("日服"); err != nil {
		t.Fatal(err)
	}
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
	view := ui.NewTester(func() {

		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(theme.Background)).Children(func() {
			p.regionSwitcher(theme)
			ui.Dynamic(func() {
				p.signals.news.Get()
				ui.Column().Key(p.region).Style(s.Width(s.Fill)).Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: viewMotion}}), s.Exit(s.Opacity(0))).Children(func() { p.bannerView(theme) })
			})
		})
	}, bannerWidth, regionTrackHeight+bannerHeight)
	for _, region := range []launcherRegion{regionJP, regionCN, regionJP, regionCN, regionJP} {
		if err := view.Click(region.profile().label); err != nil {
			t.Fatal(err)
		}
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
	for _, label := range []string{"日服 · 游戏目录", "尚未选择日服游戏目录", "日服 · 更新与维护", "通用设置 · 国服与日服共用"} {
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
