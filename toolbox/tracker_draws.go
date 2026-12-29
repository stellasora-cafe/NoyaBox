// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

var prism = ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
	{At: 0, Color: style.Hex("#53daca")}, {At: .34, Color: style.Hex("#70c8fa")}, {At: .68, Color: style.Hex("#ae9dfb")}, {At: 1, Color: style.Hex("#f9a4c3")},
}}
var goldDraw = ui.LinearGradient{Angle: 90, From: style.Hex("#e4a341"), To: style.Hex("#ffda79")}
var blueDraw = ui.LinearGradient{Angle: 90, From: style.Hex("#63a6f6"), To: style.Hex("#77c4fa")}

func muted(text string) ui.Element {
	return ui.Text(text).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
}
func (s *trackerController) drawAvatar(kind string, id int, name string, size float32, five bool) {
	g := prism
	if !five {
		g = goldDraw
	}
	radius := size / 2
	if shapeOf(kind) == avatarSquare {
		radius = size * .22
	}
	ui.Box().Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Radius(radius), ui.GradientFill(g)).Children(func() {
		s.avatar(kind, id, name, size-5, style.Transparent)
	})
}
func drawMean(d *tracker.DrawReport) string {
	if d.Five == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f", float64(d.Pulls)/float64(d.Five))
}
func drawBreakdown(d *tracker.DrawReport) string {
	line := fmt.Sprintf("主 UP  %d     副 UP  %d     歪  %d     未知  %d", d.UP, d.Secondary, d.Off, d.Unknown)
	if d.UP+d.Secondary+d.Off+d.Unknown < d.Five {
		return "限时池   " + line
	}
	return line
}
func (s *trackerController) drawHeader(d *tracker.DrawReport, scope string, share bool) {
	t := ui.Untrack(ui.Current().Theme)
	ink, sub, from, to := drawColors(t.Dark)
	c := ui.Current()
	compact := func() bool { return c.Size().Get().Height < 810 }
	ui.Column().Style(style.Width(style.Fill), style.Radius(cardRadius), style.Gap(12), style.Padding(15, 20), style.When(compact, style.Gap(5), style.Padding(8, 16)), ui.GradientFill(ui.LinearGradient{Angle: 112, From: from, To: to})).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Clip(r, cardRadius, func() {
			for _, diameter := range []float32{215, 251, 308} {
				p.Border(ui.Rect{X: r.X + r.W - 100 - diameter/2, Y: r.Y + 89 - diameter/2, W: diameter, H: diameter}, ink.Alpha(.06), 1, diameter/2)
			}
		})
	}).Children(func() {
		trackerRow(func() {
			ui.Text("✦  "+scope).Style(style.FontSize(17), style.FontWeight(700), style.TextColor(ink))
			muted("UID  ••••••").Style(style.TextColor(sub))
			ui.Spacer()
			if share {
				actionButton("分享卡").Key("draw-share").OnClick(func() { s.modal = "分享卡"; s.p.publish() })
			}
		})
		trackerRow(func() {
			stat := func(label, value string, g *ui.LinearGradient) {
				ui.Column().Style(style.Grow(1), style.MinWidth(80), style.Gap(3)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
						if g != nil {
							ui.Box().Style(style.Width(17), style.Height(8), style.Radius(4), ui.GradientFill(*g))
						}
						muted(label).Style(style.TextColor(sub))
					})
					ui.Text(value).Style(style.FontWeight(700), style.FontSize(24), style.FontFeatures("tnum"), style.TextColor(ink))
				})
			}
			stat("总抽数", strconv.Itoa(d.Pulls), nil)
			stat("五星", strconv.Itoa(d.Five), &prism)
			stat("平均每五星", drawMean(d), nil)
			stat("四星", strconv.Itoa(d.Four), &goldDraw)
			if len(d.Recent) > 0 {
				r := d.Recent[0]
				ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					s.drawAvatar(r.Kind, r.ItemID, r.Name, 56, true)
					ui.Column().Style(style.MaxWidth(134), style.Gap(3)).Children(func() {
						muted("最近五星").Style(style.TextColor(sub))
						ui.Text(r.Name).Tooltip(r.Name).Style(style.TextColor(ink), style.FontWeight(700), style.FontSize(15), style.SingleLine(true), style.Ellipsis("…"))
					})
				})
			}
		})
		trackerRow(func() {
			if d.UP+d.Off+d.Secondary+d.Unknown > 0 {
				ui.Text(drawBreakdown(d)).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(ink))
			} else if d.Pulls > 0 {
				muted(fmt.Sprintf("五星占比  %.2f%%", float64(d.Five)*100/float64(d.Pulls))).Style(style.TextColor(sub))
			}
			ui.Spacer()
			ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Box().Style(style.Width(17), style.Height(8), style.Radius(4), ui.GradientFill(blueDraw))
				muted("三星仅计入抽数").Style(style.TextColor(sub))
			})
		})
	})
}

func drawColors(dark bool) (ink, sub, from, to style.Color) {
	if dark {
		return style.Hex("#f3f4ff"), style.Hex("#c7d4ed"), style.Hex("#193f4b"), style.Hex("#3d3659")
	}
	return style.Hex("#333b69"), style.Hex("#515b7a"), style.Hex("#d8f7f7"), style.Hex("#f5edff")
}

func (s *trackerController) collection(items []tracker.DrawItem) {
	expanded := ui.NewSignal(false)
	c := ui.Current()
	compact := func() bool { return c.Size().Get().Height < 810 }
	card().Style(style.Width(style.Fill), style.When(compact, style.Padding(8, 14), style.Gap(6))).Children(func() {
		trackerRow(func() {
			sectionTitle("五星图鉴")
			muted(fmt.Sprintf("%d 种", len(items)))
			ui.Spacer()
			if len(items) > 10 {
				ui.Dynamic(func() {
					label := "展开全部"
					if expanded.Get() {
						label = "收起"
					}
					actionButton(label).OnClick(func() { expanded.Set(!expanded.Peek()) })
				})
			}
		})
		ui.Dynamic(func() {
			n := min(len(items), 10)
			if expanded.Get() {
				n = len(items)
			}
			trackerRow(func() {
				for _, item := range items[:n] {
					ui.Box().Role(ui.RoleImage).Label(fmt.Sprintf("%s × %d", item.Name, item.Count)).Tooltip(fmt.Sprintf("%s × %d", item.Name, item.Count)).Style(style.Width(58), style.Height(54)).Children(func() {
						s.drawAvatar(item.Kind, item.ID, item.Name, 49, true)
						ui.Textf("×%d", item.Count).Style(style.Position(style.Absolute), style.Right(0), style.Bottom(0), style.Padding(1, 5), style.Radius(7), style.FontSize(12), style.FontWeight(700), style.Background(style.Hex("#424972")), style.TextColor(style.Hex("#ffffff")))
					})
				}
			})
		})
	})
}

func (s *trackerController) progressLine(d *tracker.DrawReport) {
	trackerRow(func() {
		sectionTitle("五星间隔")
		if d.Scale > 0 {
			muted(fmt.Sprintf("0 – %d 抽  ·  首段仅计可见记录", d.Scale))
		} else if d.Five > 0 {
			muted("抽取顺序未知")
		} else {
			muted("暂无五星记录")
		}
		ui.Spacer()
		for _, cat := range d.Progress {
			value := "未知"
			if cat.SinceFive != nil {
				value = intervalText(cat.SinceFive)
			}
			pill(cat.Name+"  已垫 "+value, paletteOf(ui.Untrack(ui.Current().Theme)).well)
		}
	})
}
func (s *trackerController) drawRow(e tracker.PoolEntry, subtitle string, five bool) {
	pal := paletteOf(ui.Untrack(ui.Current().Theme))
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(11)).Children(func() {
		s.drawAvatar(e.Kind, e.ItemID, e.Name, 42, five)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(7)).Children(func() {
				ui.Text(e.Name).Tooltip(e.Name).Style(style.FontWeight(650), style.FontSize(14), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				if five {
					resultPill(e.Result)
				} else {
					resultPill("四星")
				}
				ui.Spacer()
				if e.Partial {
					muted("首段")
				}
				if five {
					ui.Text(intervalText(e.Interval)).Style(style.FontWeight(700), style.FontSize(15), style.FontFeatures("tnum"), style.NoShrink(true))
				}
			})
			if five && e.Interval != nil {
				scale := max(1, *e.Interval)
				if d := s.records.Analysis; d != nil {
					scale = max(scale, d.Scale)
				}
				drawMeter(*e.Interval, scale, pal.line)
			}
			muted(subtitle).Tooltip(recordTime(e.Time)).Style(style.SingleLine(true), style.Ellipsis("…"))
		})
	})
}
func drawMeter(n, scale int, track style.Color) {
	ui.Box().Style(style.Width(style.Fill), style.Height(9)).Role(ui.RoleMeter).Label("五星间隔").Range(0, float64(scale), float64(n)).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, track, 5)
		r.W *= float32(n) / float32(scale)
		p.FillGradient(r, prism, min(5, r.W/2))
	})
}
