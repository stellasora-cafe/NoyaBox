// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLaunchBarContainsDiagnostics(t *testing.T) {
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, version: "2.0", region: regionJP, status: "启动失败"}
	baseline := ui.NewTester(p.view, launcherWidth, launcherHeight)
	lines := []string{"检测到日服热更，194 个外部汉化文件缺少备份"}
	for i := range 194 {
		lines = append(lines, fmt.Sprintf("Persistent_Store/AssetBundles/%d 缺少备份", i))
	}
	for _, sep := range []string{"\r\n", "\n", "\r", "\u2028"} {
		p.status = strings.Join(lines, sep)
		if got := launchBarLine(p.status); got != lines[0] {
			t.Fatalf("summary %q", got)
		}
	}
	for _, status := range []string{p.status, strings.Repeat("错", 2048)} {
		p.status = status
		view := ui.NewTester(p.view, launcherWidth, launcherHeight)
		if view.HasText(status) {
			t.Fatal("raw diagnostics leaked onto the launch card")
		}
		for _, label := range []string{"启动游戏", "更多操作"} {
			want, found := baseline.Find(label)
			got, ok := view.Find(label)
			if !found || !ok || got != want || got.X+got.W > launcherWidth || got.Y+got.H > launcherHeight {
				t.Fatalf("%s moved: %+v -> %+v", label, want, got)
			}
		}
	}
	if got := launchBarLine(p.status); len([]rune(got)) > 96 || !strings.HasSuffix(got, "…") {
		t.Fatal(got)
	}
}

func TestLauncherPaintsWallpaperAndKeepsNativeActions(t *testing.T) {
	wallpaper := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := range 20 {
		for x := range 20 {
			wallpaper.SetRGBA(x, y, color.RGBA{R: 220, G: 90, B: 85, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, wallpaper); err != nil {
		t.Fatal(err)
	}
	bitmap, err := decodeArtwork(encoded.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, background: bitmap, version: "2.0.0"}
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	if c := view.Image().RGBAAt(700, 280); c.R <= 100 {
		t.Fatalf("wallpaper was covered by the surface: %v", c)
	}
	for _, label := range []string{"游戏工具", "启动游戏", "更多操作"} {
		if _, ok := view.Find(label); !ok {
			t.Fatalf("native launcher control missing: %s", label)
		}
	}
	for _, flags := range []struct{ tools, diagnostics bool }{{}, {tools: true}, {diagnostics: true}} {
		p.tools, p.diagnostics = flags.tools, flags.diagnostics
		page := ui.NewTester(p.view, launcherWidth, launcherHeight)
		minimize, hasMinimize := page.Find("最小化")
		closeButton, hasClose := page.Find("关闭窗口")
		settings, hasSettings := page.Find("设置")
		if !hasSettings || settings.X+settings.W != minimize.X {
			t.Fatalf("settings button should adjoin minimize: settings=%+v minimize=%+v", settings, minimize)
		}
		if !hasMinimize || !hasClose || minimize.X+minimize.W > closeButton.X || closeButton.X+closeButton.W > launcherWidth {
			t.Fatalf("invalid caption controls on %+v: minimize=%+v close=%+v", flags, minimize, closeButton)
		}
		if !flags.tools && !flags.diagnostics {
			x, y := int(closeButton.X+closeButton.W/2), int(closeButton.Y+closeButton.H/2)
			if c := page.Image().RGBAAt(x, y); c.G < 160 {
				t.Fatalf("close glyph is missing its center crossing: %v", c)
			}
		}
	}
}

func TestSettingsAndGameToolsAreSeparate(t *testing.T) {
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, tools: true}
	page := ui.NewTester(p.view, launcherWidth, launcherHeight)
	if _, ok := page.Find("选择目录"); ok {
		t.Fatal("launcher configuration visible on game tools page")
	}
	p.settingsOpen = true
	p.gameUpdate = "游戏：国服最新版本 2.0.0"
	p.toolboxUpdate, p.releaseURL = toolboxReleaseStatus("v1.0.0", "v1.1.0")
	page = ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"选择目录", "下载限速，当前不限速", "启动前校验，当前本地清单", "本地诊断", "打开工具箱发布页", "返回游戏工具"} {
		r, ok := page.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.Y < 0 || r.Y+r.H > launcherHeight {
			t.Errorf("settings control %q missing or outside window: %+v", label, r)
		}
	}
}
