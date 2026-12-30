// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"github.com/stellasora-cafe/noyabox/tracker"
)

const shareWidth = 500
const shareItems = 36

type cardOptions struct {
	scope                  string
	gallery, details, dark bool
}
type drawPreview struct {
	data   []byte
	bitmap *ui.Bitmap
	height float32
}

func (s *trackerController) drawScope() string {
	switch s.query.Category {
	case "activity":
		return "活动卡池"
	case "other":
		return "其他卡池"
	}
	for _, v := range s.app.Summary.Categories {
		if v.Key == s.query.Category {
			return v.Name
		}
	}
	return "全部卡池"
}

// Freeze the selected report for the lifetime of this modal. No UID,
// nickname, timestamp, query, account label or path goes to the painter.
func (s *trackerController) shareDialog() {
	c := ui.Current()
	d := s.records.Analysis
	if d == nil {
		return
	}
	t := ui.Untrack(c.Theme)
	gallery, details := ui.NewSignal(false), ui.NewSignal(false)
	status := ui.NewSignal("")
	saving := ui.NewSignal(false)
	preview := ui.NewSignal[*drawPreview](nil)
	output, scope := s.output, s.drawScope()
	ctx, closeDialog := context.WithCancel(context.Background())
	ui.OnCleanup(closeDialog)
	var cancelRender context.CancelFunc
	generate := func() {
		if cancelRender != nil {
			cancelRender()
		}
		var renderCtx context.Context
		renderCtx, cancelRender = context.WithCancel(ctx)
		opts := cardOptions{scope, gallery.Peek(), details.Peek(), t.Dark}
		// A changed selection must never leave the previous PNG saveable.
		preview.Set(nil)
		status.Set("")
		report := s.p.beginReport("")
		report.snap.Event.Op = "sync"
		renderCtx, report.trace = s.p.reports.Begin(renderCtx, "sync", report.snap.Event.Region, evidence.Patch{})
		evidence.Phase(renderCtx, "tracker", "export")
		evidence.Note(renderCtx, evidence.Step{Detail: "生成分享卡"})
		go func() {
			defer evidence.Guard(renderCtx)
			img, err := renderDrawCard(renderCtx, d, opts, output)
			err = evidence.Capture(err)
			c.Post(func() {
				if renderCtx.Err() != nil {
					report.trace.Finish("cancelled", nil)
					return
				}
				report.finish(s.p, err, nil)
				if err != nil {
					status.Set("无法生成图片")
					return
				}
				preview.Set(img)
			})
		}()
	}
	// Defer until outside this component's construction.
	ui.OnCleanup(c.After(0, generate))
	s.p.animatedModal(func() { s.modal = "" }, t, func() {
		width := func() float32 { return min(shareWidth, c.Size().Get().Width-76) }
		ui.Column().Style(style.Width(width), style.Gap(10)).Children(func() {
			trackerRow(func() {
				sectionTitle("分享卡预览")
				ui.Spacer()
				iconButton(iconClose, "关闭分享卡").OnClick(func() { s.modal = ""; s.p.publish() })
			})
			trackerRow(func() {
				checkBox(gallery, "最近五星和图鉴").Key("include-draw-items").Disabled(d.Five == 0).OnChange(generate)
				checkBox(details, fmt.Sprintf("最近 %d 次五星", min(d.Five, tracker.RecentLimit))).Key("include-draw-detail").Disabled(d.Five == 0).OnChange(generate)
			})
			ui.ScrollView().Key("draw-preview").Style(style.Width(style.Fill), style.Height(func() float32 {
				h := float32(270)
				if img := preview.Get(); img != nil {
					h = img.height
				}
				return max(100, min(640, c.Size().Get().Height-252, h*(width()-16)/shareWidth))
			})).Children(func() {
				ui.Dynamic(func() {
					img := preview.Get()
					if img == nil {
						muted("正在生成预览…")
						return
					}
					ui.Image(img.bitmap).Fit(ui.Contain).Key("rendered-draw-card").Label("分享卡预览图").Role(ui.RoleImage).Style(style.Width(func() float32 { return width() - 16 }), style.Height(func() float32 { return img.height * (width() - 16) / shareWidth }))
				})
			})
			trackerRow(func() {
				ui.Text(status).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
				ui.Spacer()
				primaryButton("保存 PNG").Key("save-draw-card").Disabled(func() bool { return preview.Get() == nil || saving.Get() }).OnClick(func() {
					img := preview.Peek()
					if img == nil {
						return
					}
					path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: s.p.window, Title: "保存分享卡", DefaultPath: "星塔旅人-招募记录.png", Filters: []mygo.FileFilter{{Name: "PNG 图片", Extensions: []string{"png"}}}})
					if ctx.Err() != nil {
						return
					}
					if err != nil {
						status.Set("无法打开保存窗口")
						return
					}
					if path == "" {
						return
					}
					saving.Set(true)
					report := s.p.beginReport("")
					report.snap.Event.Op = "sync"
					saveCtx, t := s.p.reports.Begin(ctx, "sync", report.snap.Event.Region, evidence.Patch{})
					report.trace = t
					evidence.Phase(saveCtx, "tracker", "write")
					evidence.Note(saveCtx, evidence.Step{Detail: "保存分享卡"})
					go func() {
						defer evidence.Guard(saveCtx)
						err := evidence.Capture(os.WriteFile(path, img.data, 0600))
						c.Post(func() {
							if ctx.Err() != nil {
								return
							}
							report.finish(s.p, err, nil)
							saving.Set(false)
							if err != nil {
								status.Set("保存失败，请检查保存位置")
							} else {
								status.Set("已保存到本机")
							}
						})
					}()
				})
			})
		})
	})
}

func renderDrawCard(ctx context.Context, d *tracker.DrawReport, opts cardOptions, dir string) (*drawPreview, error) {
	var items []tracker.DrawItem
	var rows []tracker.Record
	if opts.gallery {
		items = d.Items[:min(len(d.Items), shareItems)]
	}
	if opts.details {
		rows = d.Recent[:min(len(d.Recent), tracker.RecentLimit)]
	}
	height := 270
	if len(items) > 0 {
		height += 56 + ((len(items)+5)/6)*76
	}
	if len(rows) > 0 {
		height += 62 + len(rows)*58 + ((len(d.Progress)+1)/2)*24
	}
	portraits := map[int]ui.ImageSource{}
	load := func(kind string, id int) {
		if _, ok := portraits[id]; ok || ctx.Err() != nil {
			return
		}
		portraits[id] = nil
		if _, data, err := tracker.ReadPortrait(dir, kind, id); err == nil {
			portraits[id], _ = ui.DecodeImage(data)
		}
	}
	for _, item := range items {
		load(item.Kind, item.ID)
	}
	for _, r := range rows {
		load(r.Kind, r.ItemID)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img := ui.RenderDraw(shareWidth, height, 2, func(p *ui.Painter, b ui.Rect) {
		ink, sub, from, to := drawColors(opts.dark)
		paper, panel, accent := style.Hex("#f2f7fc"), style.Hex("#ffffff"), style.Hex("#087983")
		if opts.dark {
			paper, panel, accent = style.Hex("#172036"), style.Hex("#242f49"), style.Hex("#75e3db")
		}
		rect := func(x, y, w, h float32) ui.Rect { return ui.Rect{X: x, Y: y, W: w, H: h} }
		label := func(v string, x, y, w, size float32, weight int, color style.Color) {
			l := p.ShapeText(v, style.Of(style.FontSize(size), style.FontWeight(weight), style.SingleLine(true), style.Ellipsis("…"), style.FontFeatures("tnum")), w)
			p.Clip(rect(x, y, w, size*1.65), 0, func() { p.Text(l, x, y, color) })
		}
		avatar := func(kind string, id int, name string, x, y, size float32) {
			radius := size / 2
			if kind == "disc" {
				radius = size * .2
			}
			p.FillGradient(rect(x, y, size, size), prism, radius)
			inner := rect(x+2.5, y+2.5, size-5, size-5)
			p.Fill(inner, panel, radius-2.5)
			if src := portraits[id]; src != nil {
				p.Clip(inner, radius-2.5, func() { p.Image(src, inner, ui.Cover) })
			} else {
				label(monogram(name), x+size*.29, y+size*.21, size*.6, size*.42, 700, ink)
			}
		}
		p.Fill(b, paper, 0)
		p.FillGradient(rect(0, 0, b.W, 215), ui.LinearGradient{Angle: 116, From: from, To: to}, 0)
		p.FillGradient(rect(0, 0, b.W, 5), prism, 0)
		for x := float32(0); x < b.W; x += 20 {
			p.Line(x, 5, x, 116, 1, ink.Alpha(.021))
		}
		for y := float32(15); y < 116; y += 20 {
			p.Line(0, y, b.W, y, 1, ink.Alpha(.021))
		}
		for _, size := range []float32{136, 187, 234} {
			p.Border(rect(419-size/2, 59-size/2, size, size), ink.Alpha(.09), 1, size/2)
		}
		label("✦", 331, 22, 25, 19, 600, accent.Alpha(.5))
		label("✦", 465, 60, 23, 14, 600, ink.Alpha(.45))
		label("✦   STELLA SORA    /    "+opts.scope, 26, 21, 326, 13, 700, accent)
		label("星塔旅人  ·  招募记录", 24, 43, 360, 26, 750, ink)
		label("UID   ••••••", 27, 82, 220, 13, 600, sub)
		if len(items) > 0 {
			a := items[0]
			avatar(a.Kind, a.ID, a.Name, 387, 18, 68)
			label("最近五星", 396, 87, 86, 12, 650, sub)
		} else {
			label("✦", 389, 16, 85, 62, 600, accent)
		}
		p.Fill(rect(16, 116, 468, 108), panel, 18)
		for i, k := range []string{"总抽数", "五星", "平均每五星", "四星"} {
			x := float32(34 + i*114)
			label(k, x, 129, 102, 13, 550, sub)
			if i == 1 || i == 3 {
				g := prism
				if i == 3 {
					g = goldDraw
				}
				p.FillGradient(rect(x+36, 134, 20, 8), g, 4)
			}
			label([]string{strconv.Itoa(d.Pulls), strconv.Itoa(d.Five), drawMean(d), strconv.Itoa(d.Four)}[i], x, 148, 105, 24, 750, ink)
		}
		if d.UP+d.Secondary+d.Off+d.Unknown > 0 {
			label(drawBreakdown(d), 34, 190, 435, 14, 600, sub)
		} else {
			label("三星", 34, 190, 36, 13, 550, sub)
			p.FillGradient(rect(70, 195, 20, 8), blueDraw, 4)
		}
		y := float32(236)
		if len(items) > 0 {
			h := float32(44 + ((len(items)+5)/6)*76)
			p.Fill(rect(16, y, 468, h), panel, 18)
			label(fmt.Sprintf("五星图鉴   ·   %d / %d 种", len(items), len(d.Items)), 32, y+12, 430, 16, 700, ink)
			for i, a := range items {
				x, top := float32(35+i%6*74), y+44+float32(i/6)*76
				avatar(a.Kind, a.ID, a.Name, x, top, 54)
				count := strconv.Itoa(a.Count)
				w := float32(19 + len(count)*8)
				p.Fill(rect(x+59-w, top+38, w, 18), style.Hex("#414a71"), 8)
				label("×"+count, x+64-w, top+38, w-5, 12, 700, style.Hex("#ffffff"))
			}
			y += h + 12
		}
		if len(rows) > 0 {
			progressHeight := float32(((len(d.Progress) + 1) / 2) * 24)
			h := float32(52+len(rows)*58) + progressHeight
			p.Fill(rect(16, y, 468, h), panel, 18)
			label(fmt.Sprintf("五星间隔   ·   最近 %d 次", len(rows)), 32, y+12, 260, 16, 700, ink)
			if d.Scale > 0 {
				label(fmt.Sprintf("0 – %d 抽", d.Scale), 373, y+14, 102, 13, 600, sub)
			}
			for i, c := range d.Progress {
				value := "未知"
				if c.SinceFive != nil {
					value = intervalText(c.SinceFive)
				}
				label(c.Name+"  已垫 "+value, 32+float32(i%2)*222, y+41+float32(i/2)*24, 217, 13, 600, sub)
			}
			for i, r := range rows {
				top := y + progressHeight + 49 + float32(i)*58
				avatar(r.Kind, r.ItemID, r.Name, 32, top, 42)
				label(r.Name, 86, top, 108, 14, 650, ink)
				label(r.PoolName, 196, top+1, 150, 12, 500, sub)
				if r.Result != "—" {
					color := accent
					if r.Result == "歪" {
						color = style.Hex("#994622")
						if opts.dark {
							color = style.Hex("#ffba99")
						}
					}
					if r.Result == "未知" {
						color = sub
					}
					label(r.Result, 349, top, 42, 13, 700, color)
				}
				n := intervalText(r.Interval)
				if r.Partial {
					n = "首段 " + n
				}
				label(n, 391, top, 87, 13, 700, ink)
				track := rect(86, top+26, 378, 10)
				if r.Interval != nil && d.Scale > 0 {
					p.Fill(track, ink.Alpha(.08), 5)
					track.W *= float32(*r.Interval) / float32(d.Scale)
					p.FillGradient(track, prism, min(track.W/2, 5))
				}
			}
		}
		footer := style.Of(style.FontSize(12), style.FontWeight(550), style.SingleLine(true), style.FontFeatures("tnum"))
		left := p.ShapeText("旅人营地 × NoyaBox", footer, 0)
		right := p.ShapeText("StellaSora Café", footer, 0)
		y = b.H - 29
		p.Text(left, 26, y, sub)
		if len(left.Lines) > 0 && len(right.Lines) > 0 {
			y += left.Lines[0].Baseline - right.Lines[0].Baseline
		}
		p.Text(right, b.W-26-right.Width, y, sub)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&buf, img); err != nil {
		return nil, err
	}
	return &drawPreview{data: buf.Bytes(), bitmap: ui.NewBitmap(img), height: float32(height)}, nil
}
