// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

func sampleHistory() []tracker.CampGroup {
	stamp := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC).Unix()
	var rows []tracker.CampGroup
	for i, pool := range []struct {
		gid  int
		hits []int
	}{{20166, []int{214072, 214048, 214003, 214072, 0}}, {10166, []int{125, 166, 110, 158, 166, 0}}} {
		for j, id := range pool.hits {
			n := []int{16, 24, 7, 34, 12, 9}[j]
			ids := make([]int, n)
			for k := range ids {
				ids[k] = 211001
			}
			if i == 0 {
				ids[4] = 213001
			} else {
				ids[4] = 103
			}
			if id > 0 {
				ids[n-1] = id
			}
			rows = append(rows, tracker.CampGroup{Category: 3 - 2*i, GID: pool.gid, Time: stamp, IDs: ids})
			stamp += 3600
		}
	}
	return rows
}

func TestRecruitViews(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	ctx := t.Context()
	check(tracker.RestoreCamp(ctx, dir, "cn", "123456789", sampleHistory(), nil, 0))
	client, err := tracker.Start(ctx, tracker.Options{OutputDir: dir, Offline: true}, nil)
	check(err)
	defer client.Close(context.Background())
	app, err := client.AppState(ctx)
	check(err)
	home, err := client.HomeSummary(ctx)
	check(err)
	out := os.Getenv("NOYABOX_DRAW_SCREENS")
	save := func(name string, b []byte) {
		if out == "" {
			return
		}
		check(os.MkdirAll(out, 0755))
		check(os.WriteFile(filepath.Join(out, name+".png"), b, 0600))
	}
	for _, tc := range []struct {
		name        string
		w, h, scale float32
		camp, dark  bool
	}{
		{"desktop", 1440, 1080, 1, false, false}, {"camp", 840, 940, 1, true, true}, {"narrow", 390, 1250, 2, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			p := &panel{tools: true, theme: func(bool) *ui.Theme {
				if tc.dark {
					return ui.DarkTheme()
				}
				return ui.LightTheme()
			}}
			s := newTracker(p, filepath.Dir(dir))
			p.tracker = s
			s.output = dir
			s.ready = true
			s.status = "本机档案"
			app.Accounts[0].Label = "合成档案"
			s.applyApp(app)
			s.home = home
			if tc.camp {
				s.campLabel = "国服 · 合成档案"
				s.tab = 1
			}
			data, err := client.RecordsQuery(ctx, s.query)
			check(err)
			s.records = data
			d := data.Analysis
			if d == nil || d.Five != 9 || d.Four != 11 || d.Off != 3 || d.UP != 4 || d.Secondary != 2 || d.Scale != 34 {
				t.Fatalf("incorrect summary: %+v", d)
			}
			for _, item := range append(slices.Clone(d.Items), tracker.DrawItem{ID: 103, Kind: "traveler"}) {
				key, b, e := tracker.ReadPortrait(dir, item.Kind, item.ID)
				check(e)
				img, e := ui.DecodeImage(b)
				check(e)
				s.portraits.paths[portraitKey{item.Kind, item.ID}] = portraitPath{path: key, resolved: true}
				s.portraits.images[key] = img
			}
			view := p.view
			if tc.name == "narrow" {
				// Windows enforces a minimum window width of 840 DIPs.
				// Exercise the same Camp content independently at phone width.
				view = func() {
					p.bindView()
					ui.Themed(p.skin()).Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.skin().Background), style.Padding(8)).Children(p.trackerView)
				}
			}
			v := ui.NewTester(view, tc.w, tc.h)
			defer v.Close()
			v.SetScale(tc.scale)
			shot := func(name string) {
				if out != "" {
					var buf bytes.Buffer
					check(png.Encode(&buf, v.Image()))
					save(name, buf.Bytes())
				}
			}
			v.Advance(300 * time.Millisecond)
			if !tc.camp {
				shot("overview")
				check(v.Click("招募记录"))
				v.Advance(400 * time.Millisecond)
			}
			if !v.HasText("34 抽") || !v.HasText("副UP") || !v.HasText("五星图鉴") || !v.HasText("已垫 9 抽") {
				t.Fatal(v.Texts())
			}
			shot(tc.name)
			if tc.name == "camp" {
				v.Resize(launcherMinWidth, launcherMinHeight)
				v.Advance(300 * time.Millisecond)
				if _, ok := v.AccessNamed("分享卡"); !ok {
					t.Fatal("missing share action at minimum size")
				}
				v.Resize(tc.w, tc.h)
				v.Advance(300 * time.Millisecond)
			}
			check(v.Click("分享卡"))
			v.Advance(300 * time.Millisecond)
			if !v.HasText("分享卡预览") || v.Checked("最近五星和图鉴") {
				t.Fatal("expected private preview")
			}
			check(v.Click("最近五星和图鉴"))
			check(v.Click("最近 9 次五星"))
			deadline := time.Now().Add(20 * time.Second)
			for {
				if item, ok := v.AccessNamed("保存 PNG"); ok && !item.Disabled {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("preview not ready", v.Texts())
				}
				runtime.Gosched()
				v.Advance(30 * time.Millisecond)
			}
			if tc.name == "desktop" {
				shot("preview")
			}
			check(v.Click("关闭分享卡"))
			v.Advance(400 * time.Millisecond)
			check(v.Click("详细记录"))
			v.Advance(400 * time.Millisecond)
			check(v.Click("仅看四星"))
			if !s.query.FourOnly || s.query.FiveOnly {
				t.Fatal(s.query)
			}
			s.records, err = client.RecordsQuery(ctx, s.query)
			check(err)
			p.publish()
			v.Advance(300 * time.Millisecond)
			for _, row := range s.records.Records {
				if row.Five || (row.Kind != "disc" && row.Kind != "traveler") {
					t.Fatalf("four-star portrait missing its catalog kind: %+v", row)
				}
			}
			if !v.HasText("琥珀") || v.HasText("朝霭") || s.records.Total != 11 {
				t.Fatal(v.Texts())
			}
			if tc.name == "camp" {
				shot("four")
			}
			checkBindings(t, v)
			if tc.name != "narrow" {
				img, e := renderDrawCard(ctx, d, cardOptions{scope: "全部卡池", gallery: true, details: true, dark: tc.dark}, dir)
				check(e)
				cfg, e := png.DecodeConfig(bytes.NewReader(img.data))
				check(e)
				if cfg.Width != 2*shareWidth || cfg.Height != int(img.height)*2 {
					t.Fatal(cfg)
				}
				save("share-"+tc.name, img.data)
			}
		})
	}
}

func TestRecruitEmptyAndPrivateCard(t *testing.T) {
	p := &panel{tools: true, theme: func(bool) *ui.Theme { return ui.DarkTheme() }}
	s := newTracker(p, t.TempDir())
	p.tracker = s
	s.ready = true
	s.tab = 1
	s.campLabel = "模拟档案"
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	defer v.Close()
	if !v.HasText("暂无招募记录") || v.HasText("分享卡") {
		t.Fatal(v.Texts())
	}
	checkBindings(t, v)
	report := &tracker.DrawReport{Pulls: 99999, Five: 123, Four: 456, Scale: 100}
	render := func(options cardOptions) *drawPreview {
		img, err := renderDrawCard(t.Context(), report, options, s.output)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	private := render(cardOptions{}).data
	for i := 0; i < 140; i++ {
		report.Recent = append(report.Recent, tracker.Record{RecentFive: tracker.RecentFive{Name: "缺图测试·很长的旅人名字", PoolName: "很长的卡池标题", Time: 1999999999, ItemID: 9000 + i, Kind: "traveler"}, Interval: new(1 + i%100)})
		report.Items = append(report.Items, tracker.DrawItem{Name: "缺图", Kind: "traveler", ID: 9000 + i, Count: 10})
	}
	if !bytes.Equal(private, render(cardOptions{}).data) {
		t.Fatal("unchecked sections changed pixels")
	}
	long := render(cardOptions{gallery: true, details: true, dark: true})
	cfg, err := png.DecodeConfig(bytes.NewReader(long.data))
	if err != nil || cfg.Height < 4000 || cfg.Height > 5500 || cfg.Width != 1000 {
		t.Fatal(cfg, err)
	}
}
