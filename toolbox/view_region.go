// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"slices"
	"time"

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
func (p *panel) regionSwitcher(ctx *ui.Context, t *ui.Theme) {
	locked := !p.canSwitchRegion()
	p.regionChoice = max(0, slices.Index(launcherRegions, p.region))
	parts := ui.SegmentedBase(ctx.Key("region"), &p.regionChoice, len(launcherRegions))
	trackWidth := float32(len(launcherRegions)*regionSegmentWidth + 2*regionTrackInset)
	track := parts.Track.Label("区服").Size(trackWidth, regionTrackHeight).Padding(regionTrackInset).Radius(regionTrackHeight / 2).
		Background(t.Surface.Alpha(.88)).AlignItems(ui.Center).
		OnChange(func() { p.switchRegion(launcherRegions[p.regionChoice]) })
	if p.confirmingWrite {
		track.Tooltip("请先关闭确认对话框")
	} else if locked {
		track.Tooltip("正在" + p.action + "，完成后才能切换区服")
	}
	x := p.glide(track, "region-thumb", float32(p.regionChoice*regionSegmentWidth), indicatorMotion)
	track.Children(func() {
		thumb := ui.Box(ctx).Absolute().Left(regionTrackInset+x).Top(regionTrackInset).
			Size(regionSegmentWidth, regionSegmentHeight).Radius(regionSegmentHeight / 2)
		if locked {
			thumb.Background(t.TextMuted.Alpha(.24))
		} else {
			thumb.LinearGradient(ui.LinearGradient{Angle: 180, From: t.AccentHover, To: t.Accent}).
				Shadow(0, 2, 10, 0, t.Accent.Alpha(.38))
		}
		// The labels stack above the thumb, which is positioned and so would
		// otherwise paint over them.
		for i, region := range launcherRegions {
			label := region.profile().label
			active := i == p.regionChoice
			segment := parts.Segment(i).Label(label).Size(regionSegmentWidth, regionSegmentHeight).
				Radius(regionSegmentHeight / 2).ZIndex(1).Disabled(locked).DimDisabled(false)
			ink := t.TextMuted
			switch {
			case locked && active:
				ink = t.Text.Alpha(.62)
			case locked:
				ink = t.TextMuted.Alpha(.42)
			case active:
				ink = t.AccentText
			case segment.Pressed():
				segment.Background(t.Text.Alpha(.10))
				ink = t.Text
			case segment.Hovered():
				segment.Background(t.Text.Alpha(.06))
				ink = t.Text
			}
			segment.Children(func() {
				text := ui.Text(ctx, label).FontSize(14).SingleLine().TextColor(ink)
				if active {
					text.Bold()
				}
			})
		}
	})
}

// wallpaperView paints the region's artwork under the launcher. Keyed by the
// bitmap, each new wallpaper fades in over the one fading out, so switching
// regions or refreshing the artwork never flashes the bare background.
func (p *panel) wallpaperView(ctx *ui.Context) {
	if p.background == nil {
		return
	}
	bitmap := p.background
	ui.Box(ctx.Key(bitmap)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		Transition(p.slideIn(wallpaperMotion, 0, 0)).
		Draw(func(canvas *ui.Painter, bounds ui.Rect) {
			canvas.Image(bitmap, bounds, ui.Cover)
			canvas.FillGradient(bounds, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
				{At: 0, Color: ui.RGBA(9, 18, 38, .63)},
				{At: .22, Color: ui.RGBA(9, 18, 38, .06)},
				{At: .62, Color: ui.RGBA(9, 18, 38, .06)},
				{At: 1, Color: ui.RGBA(9, 18, 38, .80)},
			}}, 0)
		})
}
