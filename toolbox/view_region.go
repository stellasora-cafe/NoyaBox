// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The region switcher shares the caption buttons' height and pill shape,
// floating directly above the launch bar title as a compact glass control over
// the wallpaper.
const (
	regionSegmentWidth  = 62
	regionSegmentHeight = 30
	regionTrackInset    = 3
	regionTrackHeight   = regionSegmentHeight + 2*regionTrackInset
)

// wallpaperMotion is slower than the views: a new region's artwork dissolves
// over the old one instead of cutting to the plain background.
const wallpaperMotion = 420 * time.Millisecond

var launcherRegions = []launcherRegion{regionCN, regionJP}

// regionSwitcher is a two-segment slider: a glass track whose accent thumb
// glides under the chosen region. It is a radio group, so the arrow keys move
// between regions too. While a game operation runs it stays visible but
// locked, as the operation belongs to the region it started in.
func (p *panel) regionSwitcher(t *ui.Theme) {

	if p.signals == nil {
		p.bindView()
	}
	v := p.signals
	choice := ui.NewSignal(max(0, slices.Index(launcherRegions, p.region)))
	ui.Watch(v.region.Get, func(r, prev launcherRegion) { choice.Set(max(0, slices.Index(launcherRegions, r))) })
	parts := ui.SegmentedBase(choice)
	width := float32(len(launcherRegions)*regionSegmentWidth + 2*regionTrackInset)
	track := parts.Group.Key("region").Label("区服").Style(s.Width(width), s.Height(regionTrackHeight), s.Padding(regionTrackInset), s.Radius(regionTrackHeight/2), s.Background(t.Surface.Alpha(.88)), s.Align(s.Center)).OnChange(func() {
		p.switchRegion(launcherRegions[choice.Peek()])
		choice.Set(max(0, slices.Index(launcherRegions, p.region)))
		p.publish()
	})
	track.Tooltip(func() string {
		if v.confirm.Get() {
			return "请先关闭确认对话框"
		}
		if state := v.launch.Get(); state.busy {
			return "正在" + state.action + "，完成后才能切换区服"
		}
		return ""
	})
	x := ui.AnimateTo(func() float32 { return float32(choice.Get() * regionSegmentWidth) }, ui.Animation{Duration: indicatorMotion, Ease: easeOutCubic})
	track.Children(func() {
		ui.Box().Style(s.Position(s.Absolute), s.Left(func() float32 { return regionTrackInset + x.Get() }), s.Top(regionTrackInset), s.Width(regionSegmentWidth), s.Height(regionSegmentHeight), s.Radius(regionSegmentHeight/2), s.Dynamic(func() s.Attr {
			if v.locked.Get() {
				return s.Background(t.TextMuted.Alpha(.24))
			}
			return s.Of(ui.GradientFill(ui.LinearGradient{Angle: 180, From: t.AccentHover, To: t.Accent}), s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: t.Accent.Alpha(.38)}))
		}))
		for i, r := range launcherRegions {
			label := r.profile().label
			active := func() bool { return choice.Get() == i }
			parts.Segment().Key(string(r)).Label(label).Style(s.Width(regionSegmentWidth), s.Height(regionSegmentHeight), s.Radius(regionSegmentHeight/2), s.ZIndex(1), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(t.Text.Alpha(.06))), s.Pressed(s.Background(t.Text.Alpha(.1)))).Disabled(v.locked).DimDisabled(false).Children(func() {
				ui.Text(label).Style(s.FontSize(14), s.SingleLine(true), s.When(active, s.FontWeight(s.Bold)), s.Dynamic(func() s.Attr {
					switch {
					case v.locked.Get() && active():
						return s.TextColor(t.Text.Alpha(.62))
					case v.locked.Get():
						return s.TextColor(t.TextMuted.Alpha(.42))
					case active():
						return s.TextColor(t.AccentText)
					}
					return s.TextColor(t.TextMuted)
				}))
			})
		}
	})
}

// wallpaperView paints the region's artwork under the launcher. Keyed by the
// bitmap, each new wallpaper fades in over the one fading out, so switching
// regions or refreshing the artwork never flashes the bare background.
func (p *panel) wallpaperView() {
	if p.background == nil {
		return
	}
	bitmap := p.background

	ui.Box().Key(bitmap).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0)).
		Style(p.slideIn(wallpaperMotion, 0, 0)).
		Draw(func(canvas *ui.Painter, bounds ui.Rect) {
			canvas.Image(bitmap, bounds, ui.Cover)
			canvas.FillGradient(bounds, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
				{At: 0, Color: s.RGBA(9, 18, 38, .63)},
				{At: .22, Color: s.RGBA(9, 18, 38, .06)},
				{At: .62, Color: s.RGBA(9, 18, 38, .06)},
				{At: 1, Color: s.RGBA(9, 18, 38, .80)},
			}}, 0)
		})
}
