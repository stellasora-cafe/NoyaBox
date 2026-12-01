// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/ss-cafe-tool/tracker"
)

func intervalText(v *int) string {
	if v == nil {
		return "—"
	}
	return strconv.Itoa(*v) + " 抽"
}

func recordTime(n int64) string {
	if n <= 0 {
		return "—"
	}
	return time.Unix(n, 0).Format("2006-01-02 15:04")
}

func recordDate(n int64) string {
	if n <= 0 {
		return "—"
	}
	return time.Unix(n, 0).Format("2006-01-02")
}

func averageText(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f", *v)
}

// kpi is one figure of the overview's strip.
func kpi(c *ui.Context, label, value string, color ui.Color) {
	card(c).Gap(4).Padding(14, 16, 14, 16).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(c.Theme().TextMuted)
		text := ui.Text(c, value).FontSize(24).Bold().FontFeatures("tnum").SingleLine().Ellipsis("…")
		if color.A > 0 {
			text.TextColor(color)
		}
	})
}

func (s *trackerController) overview(c *ui.Context) {
	a := s.app.Summary
	pal := paletteOf(c.Theme())
	uid := a.UID
	if uid == "" {
		uid = "—"
	}
	ui.Grid(c).FillWidth().Columns(5).Gap(12).Children(func() {
		kpi(c, "总抽数", strconv.Itoa(a.Pulls), ui.Transparent)
		kpi(c, "五星数", strconv.Itoa(a.Five), pal.gold)
		kpi(c, "出金率", fmt.Sprintf("%.2f%%", a.Rate), ui.Transparent)
		kpi(c, "平均抽数", averageText(a.Average), ui.Transparent)
		kpi(c, "当前 UID", uid, ui.Transparent)
	})
	ui.Row(c).FillWidth().AlignItems(ui.Stretch).Gap(14).Children(func() {
		card(c).Grow(1.25).Basis(0).MinWidth(0).Children(func() {
			sectionTitle(c, "卡池保底")
			if len(a.Categories) == 0 {
				ui.Text(c, "暂无卡池记录").TextColor(c.Theme().TextMuted)
				return
			}
			ui.Grid(c).FillWidth().Columns(2).Gap(10).Children(func() {
				for _, v := range a.Categories {
					s.pityTile(c, v)
				}
			})
		})
		card(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
			sectionTitle(c, "最近五星")
			if len(s.home.RecentFive) == 0 {
				ui.Text(c, "暂无五星记录").TextColor(c.Theme().TextMuted)
				return
			}
			recent := s.home.RecentFive
			for _, r := range recent[:min(5, len(recent))] {
				s.recentFive(c, r)
			}
		})
	})
	ui.Grid(c).FillWidth().Columns(2).Gap(14).Children(func() {
		s.cacheCard(c, "旅人缓存", s.home.Roster, true)
		s.cacheCard(c, "好感度缓存", s.home.Affinity, false)
	})
	trackerCard(c, "活动卡池", func() {
		if len(a.Activity) == 0 {
			ui.Text(c, "暂无活动卡池记录").TextColor(c.Theme().TextMuted)
			return
		}
		ui.Grid(c).FillWidth().Columns(3).Gap(10).Children(func() {
			for _, v := range a.Activity {
				ui.Column(c).Padding(10, 14, 10, 14).Gap(3).Radius(10).Background(pal.sunken).Children(func() {
					ui.Text(c, v.Name).Bold().FontSize(14).SingleLine().Ellipsis("…")
					ui.Textf(c, "%d 抽 · %d 五星", v.Pulls, v.FiveStars).FontSize(12).TextColor(c.Theme().TextMuted).FontFeatures("tnum")
				})
			}
		})
	})
}

// pityTile shows a banner's pity against its limit, colored by how close the
// guarantee is.
func (s *trackerController) pityTile(c *ui.Context, v tracker.Category) {
	t := c.Theme()
	pal := paletteOf(t)
	ratio := 0.0
	if v.Limit > 0 {
		ratio = float64(v.Pity) / float64(v.Limit)
	}
	color := pityColor(c, ratio)
	ui.Column(c.Key("pity-"+v.Key+v.Name)).Padding(12, 14, 12, 14).Gap(8).Radius(12).Background(pal.sunken.Alpha(.75)).Children(func() {
		ui.Text(c, v.Name).FontSize(13).Bold().SingleLine().Ellipsis("…")
		ui.Row(c).AlignItems(ui.End).Gap(4).Children(func() {
			ui.Text(c, strconv.Itoa(v.Pity)).FontSize(26).Bold().FontFeatures("tnum").TextColor(color)
			ui.Textf(c, "/ %d", v.Limit).FontSize(14).TextColor(t.TextMuted).FontFeatures("tnum").Margin(0, 0, 4, 0)
		})
		s.meter(c, ratio, color, 6)
		ui.Row(c).FillWidth().Gap(6).Children(func() {
			ui.Textf(c, "%d 抽", v.Pulls).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
			ui.Text(c, "·").FontSize(12).TextColor(t.TextMuted)
			ui.Textf(c, "%d 五星", v.Five).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
			ui.Spacer(c)
			ui.Text(c, "平均 "+averageText(v.Average)).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
		})
	})
}

func (s *trackerController) recentFive(c *ui.Context, r tracker.RecentFive) {
	t := c.Theme()
	color := resultColor(c, r.Result)
	ui.Row(c.Key("recent-"+r.Key+r.Name+strconv.FormatInt(r.Time, 10))).FillWidth().AlignItems(ui.Center).Gap(12).
		Padding(6, 10, 6, 6).Radius(12).Background(paletteOf(t).sunken.Alpha(.6)).Children(func() {
		s.avatar(c, r.Kind, r.ItemID, r.Name, 48, color.Alpha(.75))
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, r.Name).FontSize(15).Bold().SingleLine().Ellipsis("…")
			ui.Text(c, r.PoolName).FontSize(12).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
		})
		ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(4).Children(func() {
			resultPill(c, r.Result)
			ui.Text(c, recordDate(r.Time)).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
		})
	})
}

// cacheCard summarizes the roster or affinity cache with a strip of portraits.
func (s *trackerController) cacheCard(c *ui.Context, title string, cache tracker.CacheSummary, roster bool) {
	t := c.Theme()
	pal := paletteOf(t)
	card(c).MinWidth(0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			sectionTitle(c, title)
			ui.Spacer(c)
			if cache.UpdatedAt != "" {
				ui.Text(c, cache.UpdatedAt).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
			}
		})
		if !cache.Available {
			text := "尚无缓存"
			if cache.Error != "" {
				text = cache.Error
			}
			ui.Text(c, text).TextColor(t.TextMuted)
			return
		}
		ui.Row(c).FillWidth().AlignItems(ui.End).Gap(16).Children(func() {
			ui.Row(c).AlignItems(ui.End).Gap(4).Children(func() {
				ui.Text(c, strconv.Itoa(cache.Count)).FontSize(24).Bold().FontFeatures("tnum")
				ui.Text(c, "位旅人").FontSize(13).TextColor(t.TextMuted).Margin(0, 0, 4, 0)
			})
			pill(c, fmt.Sprintf("最高 Lv.%d", cache.HighestLevel), pal.accent).Margin(0, 0, 4, 0)
			if roster && cache.Emblems > 0 {
				pill(c, fmt.Sprintf("纹章 %d 件", cache.Emblems), pal.well).Margin(0, 0, 4, 0)
			}
		})
		portraits := cache.Portraits
		if len(portraits) == 0 {
			return
		}
		const shown = 9
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			for _, v := range portraits[:min(shown, len(portraits))] {
				ui.Box(c).Tooltip(fmt.Sprintf("%s · Lv.%d", v.Name, v.Level)).Children(func() {
					s.avatar(c, "traveler", v.ID, v.Name, 38, pal.line)
				})
			}
			if extra := max(len(portraits), cache.Count) - min(shown, len(portraits)); extra > 0 {
				ui.Box(c).Size(38, 38).Radius(19).Center().Background(pal.sunken).Children(func() {
					ui.Textf(c, "+%d", extra).FontSize(12).Bold().TextColor(t.TextMuted)
				})
			}
		})
	})
}

func (s *trackerController) recordsView(c *ui.Context) {
	q := &s.query
	reset := func() {
		q.Page = 1
		s.reload()
	}
	card(c).FillWidth().Padding(10, 12, 10, 12).Children(func() {
		trackerRow(c, func() {
			labels := []string{"全部卡池", "活动卡池"}
			keys := []string{"all", "activity"}
			selected := labels[0]
			for _, v := range s.app.Summary.Categories {
				if v.Key != "activity" && v.Key != "all" {
					labels = append(labels, v.Name)
					keys = append(keys, v.Key)
				}
			}
			for i, k := range keys {
				if q.Category == k {
					selected = labels[i]
				}
			}
			ui.Select(c, &selected, labels).Width(156).OnChange(func() {
				for i, k := range labels {
					if selected == k {
						q.Category = keys[i]
						reset()
						return
					}
				}
			})
			ui.TextInput(c, &q.Query).Placeholder("搜索旅人或卡池").Width(210).OnChange(reset)
			ui.Checkbox(c, &q.FiveOnly, "仅看五星").Disabled(s.mode == 0).OnChange(reset)
			ui.Checkbox(c, &q.Ascending, "时间升序").OnChange(reset)
			ui.Spacer(c)
			ui.Segmented(c, &s.mode, "卡池分组", "详细记录").OnChange(func() {
				q.Mode = []tracker.RecordsMode{tracker.RecordsFive, tracker.RecordsAll}[s.mode]
				s.records = tracker.RecordsQueryResult{}
				reset()
			})
		})
	})
	r := s.records
	pages := max(1, (r.Total+q.PageSize-1)/q.PageSize)
	ui.Column(c.Key(s.mode)).FillWidth().Gap(14).Transition(s.p.slideIn(pageMotion, 0, 8)).Children(func() {
		if s.mode == 1 {
			s.recordsTable(c, r)
		} else if len(r.Pools) > 0 {
			ui.Grid(c).FillWidth().Columns(2).Gap(14).Children(func() {
				for _, v := range r.Pools {
					s.poolCard(c, v)
				}
			})
		}
		if r.Total == 0 {
			ui.Text(c, "没有符合条件的招募记录").TextColor(c.Theme().TextMuted)
		}
	})
	trackerRow(c, func() {
		ui.Spacer(c)
		ui.Button(c, "上一页").Disabled(q.Page <= 1).OnClick(func() {
			q.Page--
			s.reload()
		})
		ui.Textf(c, "第 %d / %d 页 · 共 %d 项", q.Page, pages, r.Total).FontSize(13).TextColor(c.Theme().TextMuted).FontFeatures("tnum")
		ui.Button(c, "下一页").Disabled(q.Page >= pages).OnClick(func() {
			q.Page++
			s.reload()
		})
	})
}

// poolCard lists a banner's five-star pulls as portrait chips.
func (s *trackerController) poolCard(c *ui.Context, v tracker.Pool) {
	t := c.Theme()
	pal := paletteOf(t)
	card(c).MinWidth(0).Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, v.Name).FontSize(16).Bold().SingleLine().Ellipsis("…")
					if v.Well {
						pill(c, "井", pal.well)
					}
				})
				if v.Start != "" || v.End != "" {
					ui.Text(c, v.Start+" – "+v.End).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
				}
			})
			stat := func(value, label string) {
				ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(0).Padding(0, 0, 0, 10).Children(func() {
					ui.Text(c, value).FontSize(18).Bold().FontFeatures("tnum")
					ui.Text(c, label).FontSize(11).TextColor(t.TextMuted)
				})
			}
			stat(strconv.Itoa(v.Pulls), "抽数")
			stat(strconv.Itoa(v.Five), "五星")
			average := "—"
			if v.Five > 0 {
				average = fmt.Sprintf("%.1f", float64(v.Pulls)/float64(v.Five))
			}
			stat(average, "平均")
		})
		if len(v.Entries) == 0 {
			ui.Text(c, "尚未出五星").FontSize(13).TextColor(t.TextMuted)
			return
		}
		ui.Grid(c).FillWidth().Columns(2).Gap(8).Children(func() {
			for _, e := range v.Entries {
				color := resultColor(c, e.Result)
				ui.Row(c).MinWidth(0).AlignItems(ui.Center).Gap(10).Padding(6, 10, 6, 6).Radius(12).Background(pal.sunken.Alpha(.7)).Children(func() {
					s.avatar(c, e.Kind, e.ItemID, e.Name, 40, color.Alpha(.7))
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, e.Name).FontSize(14).Bold().SingleLine().Ellipsis("…")
						ui.Text(c, intervalText(e.Interval)+" · "+recordDate(e.Time)).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine()
					})
					resultPill(c, e.Result)
				})
			}
		})
		if v.EntriesTotal > len(v.Entries) {
			ui.Textf(c, "已显示 %d / %d 条，完整记录见详细记录", len(v.Entries), v.EntriesTotal).FontSize(12).TextColor(t.TextMuted)
		}
	})
}

// recordsTable lists every pull, five-stars in gold.
func (s *trackerController) recordsTable(c *ui.Context, r tracker.RecordsQueryResult) {
	t := c.Theme()
	pal := paletteOf(t)
	cols := []ui.TableColumn{{Title: "时间", Width: 150}, {Title: "名称", Width: 230}, {Title: "卡池"}, {Title: "星级", Width: 70}, {Title: "结果", Width: 70}, {Title: "间隔", Width: 80}}
	card(c).FillWidth().Padding(6, 8, 6, 8).Children(func() {
		ui.Table(c, nil, cols, len(r.Records), func(i, j int) {
			v := r.Records[i]
			switch j {
			case 1:
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if v.Five {
						s.avatar(c, v.Kind, v.ItemID, v.Name, 22, ui.Transparent)
					}
					name := ui.Text(c, v.Name).SingleLine().Ellipsis("…")
					if v.Five {
						name.Bold().TextColor(pal.gold)
					}
				})
			case 3:
				if v.Five {
					pill(c, "五星", pal.gold)
				} else {
					ui.Text(c, "—").TextColor(t.TextMuted)
				}
			case 4:
				if v.Five && v.Result != "" && v.Result != "—" {
					resultPill(c, v.Result)
				} else {
					ui.Text(c, v.Result).TextColor(t.TextMuted).SingleLine()
				}
			default:
				text := []string{recordTime(v.Time), v.Name, v.PoolName, "", "", intervalText(v.Interval)}[j]
				cell := ui.Text(c, text).SingleLine().Ellipsis("…").FontFeatures("tnum")
				if !v.Five {
					cell.TextColor(t.TextMuted)
				}
			}
		}).FillWidth().Height(396)
	})
}
