// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"compress/zlib"
	_ "embed"
	"image"
	"io"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// wallpaperMotion is slower than the views: a new region's artwork dissolves
// over the old one instead of cutting to the plain background.
const wallpaperMotion = 420 * time.Millisecond

func (p *panel) gameTitle(t *ui.Theme) {
	v := p.signals
	title := ui.NewMemo(func() string {
		state, g := v.launch.Get(), v.games.Get()
		switch {
		case g.waiting || state.busy && startsGame(state.action):
			return "正在启动"
		case g.current.started || g.current.running && !g.multiple():
			return "游戏已启动"
		case !g.current.local() && g.current.directory == "" && !state.busy:
			return "星塔旅人"
		}
		return "星塔旅人 · " + v.region.Get().profile().label
	})
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Box().Style(s.Height(30), s.Justify(s.Center), s.Overflow(s.Clip)).Children(func() {
				ui.Dynamic(func() {
					label := title.Get()
					ui.Text(label).Key(label).Style(s.FontWeight(s.Bold), s.FontSize(20), s.SingleLine(true), p.titleMotion())
				})
			})
			ui.Show(func() bool { return v.games.Get().multiple() }, func() { p.localPicker(t) })
		})
		ui.Text(func() string {
			state, c := v.launch.Get(), v.games.Get().current
			switch {
			case state.busy && !startsGame(state.action):
				return taskCaption(state.action, v.fraction.Get(), v.speed.Get())
			case c.installTarget():
				return c.directory
			case !c.local():
				return "尚未安装游戏"
			case c.pending != "":
				return pausedCaption(c.pending)
			case c.modified:
				return "检测到本地补丁"
			case !c.steam && c.version == "":
				return "需要修复游戏文件"
			}
			return versionLine(c)
		}).Style(s.Width(s.Fill), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.TextColor(t.TextMuted)).Tooltip(func() string {
			if c := v.games.Get().current; c.installTarget() {
				return c.directory
			}
			return ""
		})
	})
}

func (p *panel) localPicker(t *ui.Theme) {
	v := p.signals
	open := ui.NewSignal(false)
	c := ui.Current()
	height := ui.NewMemo(func() float32 { return min(52, 40+(c.Size().Get().Height-launcherMinHeight)/12) })
	locked := func() bool { return v.locked.Get() || v.games.Get().waiting }
	b := iconButton(iconDown, "切换游戏").Key("local-games").Disabled(locked).DimDisabled(false).
		Style(s.Width(30), s.Height(30), s.Radius(15), controlMotion()).
		OnClick(func() { open.Set(!open.Peek()) })
	// The trigger is about 19 DIP below the card's top edge. Leave a gap
	// between the two glass contours even when the hovered card lifts.
	ui.PopoverBase(b, open, func(box ui.Element) {
		box.Style(s.Width(276))
		p.popupContent(box, t, ui.SideTop).Style(s.Gap(4)).Children(func() {
			ui.Text("本机游戏").Style(s.FontSize(12), s.TextColor(t.TextMuted), s.Padding(4, 10))
			for _, r := range launcherRegions {
				info := func() clientInfo { return v.games.Get().client(r) }
				ui.Show(func() bool { return info().local() }, func() {
					active := func() bool { return v.region.Get() == r }
					label := r.profile().label
					over := ui.NewSignal(false)
					shade := ui.AnimateTo(func() float32 {
						base := float32(0)
						if active() {
							base = .07
						}
						if over.Get() {
							base += .065
						}
						return base
					}, ui.Animation{Duration: 110 * time.Millisecond, Ease: easeOutCubic})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Radius(paneRadius-7)).
						OnHover(over.Set).MaterialFunc(func() ui.Material { return smoothFill(t.Text.Alpha(shade.Get())) }).Children(func() {
						ui.ButtonBase().Label(label).Key("local-"+string(r)).AccessSelected(active).Disabled(locked).
							Style(s.Grow(1), s.MinWidth(0), s.Height(height), s.Justify(s.Start), s.Align(s.Center), s.Padding(0, 10), s.Gap(10), s.Radius(rowRadius), s.Pressed(s.Scale(.98))).
							OnClick(func() { open.Set(false); p.selectLocalGame(r, false) }).Children(func() {
							ui.Box().Style(s.Width(16)).Children(func() { ui.Show(active, func() { symbol(iconCheck, 16, t.Accent) }) })
							ui.Text(label).Style(s.FontWeight(s.Medium), s.FontSize(15))
							ui.Text(func() string {
								c := info()
								switch {
								case c.transfer != "":
									return v.transferCaption(r)
								case c.running:
									return "运行中"
								case c.pending != "":
									return pausedCaption(c.pending)
								case c.steam:
									return steamEdition
								case c.version == "":
									return "待修复"
								case c.modified:
									return "待确认补丁"
								case newerVersion(c.latest, c.version):
									return "有更新"
								}
								return c.version
							}).Style(s.FontSize(12), s.TextColor(t.TextMuted), s.When(func() bool { return info().running }, s.TextColor(s.Hex("#079470"))), s.SingleLine(true), s.Ellipsis("…"))
						})
						ui.Show(func() bool { return !v.appearance.Get().HideQuick && info().ready() }, func() {
							quick := ui.NewSignal(false)
							ui.ButtonBase().Label("启动"+label).Key("quick-"+string(r)).Disabled(locked).
								Style(s.Width(46), s.Height(height), s.NoShrink(true), s.Radius(rowRadius), s.Pressed(s.Scale(.9))).
								OnHover(quick.Set).OnClick(func() { open.Set(false); p.selectLocalGame(r, true) }).Children(func() {
								symbol(iconPlay, 18, t.Text).Style(s.When(quick, s.TextColor(t.Accent), s.Scale(1.12)),
									ui.Animate(&ui.Transition{Colors: true, Pose: true, Animation: ui.Animation{Duration: 110 * time.Millisecond, Ease: easeOutCubic}}))
							})
						})
					})
				})
			}
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 28, SwallowOutside: true})
}

// Include the region in the transition key. CN and Bilibili can share the
// same decoded pixels while still dissolving between their two views.
func (p *panel) wallpaperView(frame wallpaperFrame) {
	if frame.bitmap == nil {
		return
	}
	bitmap := frame.bitmap

	ui.Box().Key(frame).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0)).
		Style(p.slideIn(wallpaperMotion, 0, 0)).
		Draw(func(canvas *ui.Painter, bounds ui.Rect) {
			drawWallpaper(canvas, bitmap, bounds)
		})
}

// Use the part normally cropped by Cover behind the glass. Keep a little
// headroom on tall windows too, so the bar shows artwork rather than a
// stretched row of pixels, without covering the embedded game logo.
func drawWallpaper(canvas *ui.Painter, bitmap *ui.Bitmap, bounds ui.Rect) {
	iw, ih := bitmap.Size()
	w, h := float32(iw), float32(ih)
	if w <= 0 || h <= 0 || bounds.W <= 0 || bounds.H <= toolbarHeight {
		return
	}
	bar := ui.Rect{X: bounds.X, Y: bounds.Y, W: bounds.W, H: toolbarHeight}
	bounds.Y += bar.H
	bounds.H -= bar.H
	margin := h * .03
	scale := max(bounds.W/w, bounds.H/(h-margin))
	width, height := bounds.W/scale, bounds.H/scale
	left, top := (w-width)/2, max(margin, (h-height)/2)
	bleed := min(top, bar.H/scale)
	canvas.ImageRegion(bitmap, ui.Rect{X: left, Y: top - bleed, W: width, H: bleed}, bar)
	canvas.ImageRegion(bitmap, ui.Rect{X: left, Y: top, W: width, H: height}, bounds)
}

//go:embed noyabox.png
var logoPNG []byte

//go:generate go run ../tools/badge
//go:embed badge.rgba.zlib
var badgeRGBA []byte

func readBadge() *image.RGBA {
	r, err := zlib.NewReader(bytes.NewReader(badgeRGBA))
	if err != nil {
		return nil
	}
	defer r.Close()
	dst := image.NewRGBA(image.Rect(0, 0, 160, 160))
	if _, err := io.ReadFull(r, dst.Pix); err != nil {
		return nil
	}
	return dst
}

var launcherLogo = sync.OnceValue(func() *ui.Bitmap {
	if badge := readBadge(); badge != nil {
		return ui.NewBitmap(badge)
	}
	return nil
})

func drawBadge(canvas *ui.Painter, r ui.Rect) {
	if logo := launcherLogo(); logo != nil {
		canvas.Image(logo, r, ui.Contain)
	}
}

// A lightweight original illustration for startup and offline use.
func drawSky(canvas *ui.Painter, r ui.Rect, t *ui.Theme) {
	ink := t.Accent
	canvas.FillGradient(r, ui.LinearGradient{Angle: 130, From: t.Background, To: t.SurfacePressed}, 0)
	size := min(r.W, r.H)
	x, y := r.X+r.W*.54, r.Y+r.H*.45
	for _, radius := range []float32{.24, .29, .47, .49, .71, .91} {
		rad := size * radius
		canvas.Border(ui.Rect{X: x - rad, Y: y - rad, W: 2 * rad, H: 2 * rad}, ink.Alpha(.2), 1.6, rad)
	}
	for _, radius := range []float32{.21, .41, .65} {
		rad := size * radius
		canvas.Border(ui.Rect{X: x - rad, Y: y - rad, W: 2 * rad, H: 2 * rad}, ink.Alpha(.08), size*.065, rad)
	}
	for _, star := range [][3]float32{{.54, .45, .32}, {.25, .23, .052}, {.68, .26, .046}, {.76, .54, .038}, {.34, .56, .042}, {.16, .48, .024}, {.9, .18, .069}, {.47, .79, .056}} {
		w := size * star[2]
		canvas.Icon(starMark, ui.Rect{X: r.X + r.W*star[0] - w/2, Y: r.Y + r.H*star[1] - w/2, W: w, H: w}, ink.Alpha(.37))
	}
}
