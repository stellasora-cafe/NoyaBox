// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

// TestPerfVisual renders the production view with the Tester's fixed clock and
// CPU rasterizer. It complements the native D3D captures, never times a frame.
func TestPerfVisual(t *testing.T) {
	out := os.Getenv("NOYABOX_VISUAL_DIR")
	if out == "" {
		t.Skip("set NOYABOX_VISUAL_DIR and NOYABOX_VISUAL_ASSETS for offline comparison")
	}
	assets := os.Getenv("NOYABOX_VISUAL_ASSETS")
	if !filepath.IsAbs(out) || !filepath.IsAbs(assets) {
		t.Fatal("use absolute paths for both directories")
	}
	visualCheck(t, os.MkdirAll(out, 0700))
	files, err := os.ReadDir(out)
	visualCheck(t, err)
	if len(files) > 0 {
		t.Fatal("output directory must be empty")
	}
	t.Setenv("STELLASORA_SERVER", "")
	for _, dpi := range []int{100, 125, 150, 200} {
		t.Run(fmt.Sprint(dpi), func(t *testing.T) {
			p := visualPanel(t, assets)
			width, height := launcherWidth, launcherHeight
			v := ui.NewTester(p.view, float32(width), float32(height))
			defer v.Close()
			v.SetScale(float32(dpi) / 100)
			v.Advance(time.Second)
			save := func(name string) {
				t.Helper()
				img := v.Image()
				if img.Rect.Dx() != width*dpi/100 || img.Rect.Dy() != height*dpi/100 {
					t.Fatalf("wrong device dimensions at %d%%: %v", dpi, img.Rect)
				}
				path := filepath.Join(out, fmt.Sprintf("%d-%s.png", dpi, name))
				f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				visualCheck(t, err)
				enc := png.Encoder{CompressionLevel: png.BestSpeed}
				visualCheck(t, errors.Join(enc.Encode(f, img), f.Close()))
			}
			resize := func(w, h int) {
				width, height = w, h
				v.Resize(float32(w), float32(h))
				v.Advance(time.Second)
			}
			save("home-cn")
			visualCheck(t, v.Click("下一张活动图"))
			v.Advance(bannerSlideTime / 3)
			if p.carousel.index != 1 || !v.Animating() {
				t.Fatal("carousel failed to start")
			}
			save("banner-moving")
			v.Advance(bannerSlideTime)
			save("banner-next")
			for _, r := range launcherRegions[1:] {
				clickDashboard(t, v, "切换游戏")
				visualCheck(t, v.Click(r.profile().label))
				v.MoveTo(ui.Point{X: 425, Y: 155})
				v.Advance(wallpaperMotion / 3)
				if r == regionBili {
					save("cn-bili-moving")
				}
				if r == regionJP {
					save("region-moving")
				}
				v.Advance(wallpaperMotion)
				if p.region != r || p.background == nil || !v.HasText("星塔旅人 · "+r.profile().label) {
					t.Fatalf("region %s not ready", r)
				}
				save("home-" + string(r))
				if r == regionBili {
					for _, target := range []launcherRegion{regionCN, regionBili} {
						clickDashboard(t, v, "切换游戏")
						visualCheck(t, v.Click(target.profile().label))
						v.MoveTo(ui.Point{X: 425, Y: 155})
						v.Advance(wallpaperMotion / 3)
						save("shared-moving-" + string(target))
						v.Advance(wallpaperMotion)
					}
				}
			}
			clickDashboard(t, v, "切换游戏")
			clickDashboard(t, v, "国服")
			v.MoveTo(ui.Point{X: 425, Y: 155})
			v.Advance(time.Second)
			resize(launcherMinWidth, launcherMinHeight)
			save("compact")
			clickDashboard(t, v, "游戏资讯")
			save("compact-news")
			clickDashboard(t, v, "收起资讯")
			resize(launcherWidth, launcherHeight)
			button := controlCenter(t, v, "设置")
			v.MoveTo(button)
			v.Advance(180 * time.Millisecond)
			save("hover")
			v.Press(button, 0)
			v.Advance(100 * time.Millisecond)
			save("pressed")
			v.Release(button)
			v.Advance(workspaceMotion / 3)
			if !p.settingsOpen || !v.Animating() {
				t.Fatal("settings transition failed to start")
			}
			save("settings-moving")
			v.Advance(time.Second)
			save("settings")
			clickDashboard(t, v, repairGame)
			if !p.confirmingWrite {
				t.Fatal("expected the repair confirmation")
			}
			save("dialog")
			clickDashboard(t, v, "取消")
			clickDashboard(t, v, "关闭设置")
			clickDashboard(t, v, "切换深色模式")
			v.MoveTo(ui.Point{X: 425, Y: 155})
			v.Advance(time.Second)
			save("dark")
			v.MoveTo(controlCenter(t, v, "切换浅色模式"))
			v.Advance(time.Second)
			save("tooltip")
			v.MoveTo(ui.Point{X: 425, Y: 155})

			resize(1440, 1080)
			clickDashboard(t, v, "游戏工具")
			v.Advance(time.Second)
			if !v.HasText("卡池保底") {
				t.Fatal("archive overview missing")
			}
			save("archive")
			clickDashboard(t, v, "招募记录")
			v.Advance(time.Second)
			if !v.HasText("34 抽") || !v.HasText("五星图鉴") {
				t.Fatal("draw analysis missing")
			}
			save("analysis")
			resize(launcherWidth, launcherHeight)
			v.Scroll(ui.Point{X: 860, Y: 540}, 0, -600)
			v.Advance(time.Second)
			save("analysis-scrolled")
			checkBindings(t, v)
		})
	}
}

func visualCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func visualPanel(t *testing.T, assets string) *panel {
	t.Helper()
	p := &panel{parent: t.Context(), dataDirectory: t.TempDir(), theme: visualTheme, animateUI: true,
		regionCache: map[launcherRegion]*regionCacheEntry{}}
	for _, r := range launcherRegions {
		profile := r.profile()
		if r == regionBili {
			profile = cnProfile
		}
		data, err := os.ReadFile(profile.backgroundPath(assets))
		visualCheck(t, err)
		entry := &regionCacheEntry{local: regionLocalState{
			directory: filepath.Join("fixture", r.profile().tag), version: "2.3.0",
			installed: true, loaded: true, folderExists: true,
		}}
		entry.wallpaper.bitmap, err = decodeArtwork(data)
		visualCheck(t, err)
		for i := range 8 {
			path := filepath.Join(assets, fmt.Sprintf("stella-banner-%s-%d", profile.id, i))
			data, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				break
			}
			visualCheck(t, err)
			if len(data) <= 64 || sha256.Sum256(data[64:]) != [32]byte(data[32:64]) {
				t.Fatalf("invalid cached banner %s", path)
			}
			bitmap, err := decodeArtwork(data[64:])
			visualCheck(t, err)
			entry.banners = append(entry.banners, eventBanner{Image: bitmap})
		}
		t.Logf("%s: %d banners", r, len(entry.banners))
		if len(entry.banners) == 0 {
			t.Fatalf("no cached banners for %s", r)
		}
		entry.news = []announcementGroup{{Name: "公告", Rows: []announcement{
			{Title: "版本更新公告", dateLabel: "2026/12/25", URL: "about:blank#1"},
			{Title: "限时活动说明", dateLabel: "2026/12/24", URL: "about:blank#2"},
		}}}
		p.regionCache[r] = entry
	}
	p.switchRegion(regionCN)
	t.Cleanup(func() { p.cancelRegion() })
	if len(p.banners) < 2 {
		t.Fatal("two cached CN banners required")
	}

	// Build a real offline archive before the view mounts. No live process
	// discovery, network refresh or asynchronous portrait completion in shots.
	s := newTracker(p, p.dataDirectory)
	p.tracker = s
	ctx := t.Context()
	visualCheck(t, tracker.RestoreCamp(ctx, s.output, "cn", "123456789", sampleHistory(), nil, 0))
	client, err := tracker.Start(ctx, tracker.Options{OutputDir: s.output, Offline: true}, nil)
	visualCheck(t, err)
	defer client.Close(context.Background())
	app, err := client.AppState(ctx)
	visualCheck(t, err)
	app.Accounts[0].Label = "合成档案"
	s.applyApp(app)
	s.home, err = client.HomeSummary(ctx)
	visualCheck(t, err)
	s.records, err = client.RecordsQuery(ctx, s.query)
	visualCheck(t, err)
	if s.records.Analysis == nil || s.records.Analysis.Five != 9 {
		t.Fatal("invalid archive data")
	}
	// Exercise each revision's real portrait decoder. Load synchronously
	// before mounting so a late UI notification cannot affect the frame.
	for _, item := range s.records.Analysis.Items {
		s.portraits.load(portraitKey{strings.ToLower(item.Kind), item.ID})
		if img, missing := s.portraits.get(item.Kind, item.ID); missing || img == nil {
			t.Fatalf("missing portrait %s/%d", item.Kind, item.ID)
		}
	}
	s.session = &trackerSession{Context: ctx}
	s.ready, s.status = true, "本机档案"
	return p
}

// Mirror cmd/noyabox.toolboxTheme without importing the executable package.
func visualTheme(dark bool) *ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
		t.Background, t.Text, t.TextMuted = s.Hex("#191919"), s.Hex("#F5F5F5"), s.Hex("#CACACA")
		t.Surface, t.SurfaceHover, t.SurfacePressed = s.Hex("#303030"), s.Hex("#404040"), s.Hex("#505050")
		t.AccentHover, t.AccentPressed = s.Hex("#E2E2E2"), s.Hex("#CCCCCC")
	} else {
		t.Background, t.Text, t.TextMuted = s.Hex("#F8F8F8"), s.Hex("#1C1C1C"), s.Hex("#545454")
		t.Surface, t.SurfaceHover, t.SurfacePressed = s.Hex("#FFFFFF"), s.Hex("#EEEEEE"), s.Hex("#DEDEDE")
		t.AccentHover, t.AccentPressed = s.Hex("#343434"), s.Hex("#494949")
	}
	t.Accent, t.AccentText = t.Text, t.Background
	t.InactiveAccent, t.Focus, t.Selection = t.Accent, t.Accent.Alpha(.55), t.Accent.Alpha(.20)
	t.Border, t.Radius, t.FontSize = t.Text.Alpha(.12), 8, 14
	t.Font = "MiSans, Microsoft YaHei, sans-serif"
	return t
}
