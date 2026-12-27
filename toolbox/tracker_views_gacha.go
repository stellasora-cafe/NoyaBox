// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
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

func poolEntryDetail(e tracker.PoolEntry) string {
	if e.Interval == nil {
		return recordDate(e.Time)
	}
	detail := intervalText(e.Interval)
	if e.Time > 0 {
		detail += " · " + time.Unix(e.Time, 0).Format("01-02")
	}
	return detail
}

func averageText(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1f", *v)
}

// kpi is one figure of the overview's strip.
func kpi(label, value string, color style.Color) {
	card().Style(style.Gap(4), style.Padding(14, 16, 14, 16)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		text := ui.Text(value).Style(style.FontSize(24), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"))
		if color.A > 0 {

			text.Style(style.TextColor(color))
		}
	})
}

func (s *trackerController) overview() {
	c := ui.Current()
	a := s.app.Summary
	pal := paletteOf(ui.Untrack(c.Theme))
	uid := a.UID
	if uid == "" {
		uid = "—"
	}
	ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(5, style.Fr(1))), style.Gap(12)).Children(func() {
		kpi("总抽数", strconv.Itoa(a.Pulls), style.Transparent)
		kpi("五星数", strconv.Itoa(a.Five), pal.gold)
		kpi("出金率", fmt.Sprintf("%.2f%%", a.Rate), style.Transparent)
		kpi("平均抽数", averageText(a.Average), style.Transparent)
		kpi("当前 UID", uid, style.Transparent)
	})
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Stretch), style.Gap(14)).Children(func() {
		card().Style(style.Grow(1.25), style.Basis(0), style.MinWidth(0)).Children(func() {
			sectionTitle("卡池保底")

			if len(a.Categories) == 0 {
				ui.Text("暂无卡池记录").Style(style.TextColor(style.Palette.TextMuted))
				return
			}
			ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(10)).Children(func() {
				for _, v := range a.Categories {
					s.pityTile(v)
				}
			})
		})
		card().Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
			sectionTitle("最近五星")

			if len(s.home.RecentFive) == 0 {
				ui.Text("暂无五星记录").Style(style.TextColor(style.Palette.TextMuted))
				return
			}
			recent := s.home.RecentFive
			for _, r := range recent[:min(5, len(recent))] {
				s.recentFive(r)
			}
		})
	})
	ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(14)).Children(func() {
		s.cacheCard("旅人缓存", s.home.Roster, true)
		s.cacheCard("好感度缓存", s.home.Affinity, false)
	})
	trackerCard("活动卡池", func() {

		if len(a.Activity) == 0 {
			ui.Text("暂无活动卡池记录").Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(3, style.Fr(1))), style.Gap(10)).Children(func() {

			for _, v := range a.Activity {

				ui.Column().Style(style.Padding(10, 14, 10, 14), style.Gap(3), style.Radius(rowRadius)).Material(smoothFill(pal.sunken)).Children(func() {
					ui.Text(v.Name).Style(style.FontWeight(style.Bold), style.FontSize(14), style.SingleLine(true), style.Ellipsis("…"))
					ui.Textf("%d 抽 · %d 五星", v.Pulls, v.FiveStars).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
				})
			}
		})
	})
}

// pityTile shows a banner's pity against its limit, colored by how close the
// guarantee is.
func (s *trackerController) pityTile(v tracker.Category) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	ratio := 0.0
	if v.Limit > 0 {
		ratio = float64(v.Pity) / float64(v.Limit)
	}
	color := pityColor(ratio)

	ui.Column().Key("pity-"+v.Key+v.Name).Style(style.Padding(12, 14, 12, 14), style.Gap(8), style.Radius(cardRadius)).Material(smoothFill(pal.sunken.Alpha(.75))).Children(func() {
		ui.Text(v.Name).Style(style.FontSize(13), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
		ui.Row().Style(style.Align(style.End), style.Gap(4)).Children(func() {
			ui.Text(strconv.Itoa(v.Pity)).Style(style.FontSize(26), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(color))
			ui.Textf("/ %d", v.Limit).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.Margin(0, 0, 4, 0))
		})
		s.meter(ratio, color, 6)
		ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			ui.Textf("%d 抽", v.Pulls).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
			ui.Text("·").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
			ui.Textf("%d 五星", v.Five).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
			ui.Spacer()
			ui.Text("平均 "+averageText(v.Average)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
		})
	})
}

func (s *trackerController) recentFive(r tracker.RecentFive) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	color := resultColor(r.Result)

	ui.Row().Key("recent-"+r.Key+r.Name+strconv.FormatInt(r.Time, 10)).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12), style.Padding(6, 10, 6, 6), style.Radius(cardRadius)).Material(smoothFill(paletteOf(t).sunken.Alpha(.6))).Children(func() {
		s.avatar(r.Kind, r.ItemID, r.Name, 48, color.Alpha(.75))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(r.Name).Style(style.FontSize(15), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(r.PoolName).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Column().Style(style.NoShrink(true), style.Align(style.End), style.Gap(4)).Children(func() {
			resultPill(r.Result)
			ui.Text(recordDate(r.Time)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
		})
	})
}

// cacheCard summarizes the roster or affinity cache with a strip of portraits.
func (s *trackerController) cacheCard(title string, cache tracker.CacheSummary, roster bool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	card().Style(style.MinWidth(0)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			sectionTitle(title)
			ui.Spacer()
			if cache.UpdatedAt != "" {
				ui.Text(cache.UpdatedAt).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
			}
		})
		if !cache.Available {
			text := "尚无缓存"
			if cache.Error != "" {
				text = cache.Error
			}
			ui.Text(text).Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.End), style.Gap(16)).Children(func() {
			ui.Row().Style(style.Align(style.End), style.Gap(4)).Children(func() {
				ui.Text(strconv.Itoa(cache.Count)).Style(style.FontSize(24), style.FontWeight(style.Bold), style.FontFeatures("tnum"))
				ui.Text("位旅人").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted), style.Margin(0, 0, 4, 0))
			})
			pill(fmt.Sprintf("最高 Lv.%d", cache.HighestLevel), pal.accent).Style(style.Margin(0, 0, 4, 0))
			if roster && cache.Emblems > 0 {
				pill(fmt.Sprintf("纹章 %d 件", cache.Emblems), pal.well).Style(style.Margin(0, 0, 4, 0))
			}
		})
		portraits := cache.Portraits
		if len(portraits) == 0 {
			return
		}
		const shown = 9
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			for _, v := range portraits[:min(shown, len(portraits))] {
				ui.Box().Tooltip(fmt.Sprintf("%s · Lv.%d", v.Name, v.Level)).Children(func() {
					s.avatar("traveler", v.ID, v.Name, 38, pal.line)
				})
			}
			if extra := max(len(portraits), cache.Count) - min(shown, len(portraits)); extra > 0 {

				ui.Box().Style(style.Width(38), style.Height(38), style.Radius(19), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.sunken)).Children(func() {
					ui.Textf("+%d", extra).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
				})
			}
		})
	})
}

func (s *trackerController) recordsView() {
	q := &s.query
	reset := func() {
		q.Page = 1
		s.reload()
	}
	card().Style(style.Width(style.Fill), style.Padding(10, 12, 10, 12)).Children(func() {
		trackerRow(func() {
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

			selectedValue := ui.NewSignal(selected)
			s.p.selectBox(selectedValue, labels).Style(style.Width(156)).OnChange(func() {
				defer s.p.publish()
				selected = selectedValue.Peek()
				for i, k := range labels {
					if selected == k {
						q.Category = keys[i]
						reset()
						return
					}
				}
			})

			queryValue := ui.NewSignal(q.Query)
			textInput(queryValue).Placeholder("搜索旅人或卡池").Label("搜索旅人或卡池").Style(style.Width(210)).OnChange(func() { defer s.p.publish(); q.Query = queryValue.Peek(); reset() })

			fiveOnlyValue := ui.NewSignal(q.FiveOnly)
			checkBox(fiveOnlyValue, "仅看五星").Disabled(func() bool { return s.p.signals.mode.Get() == 0 }).OnChange(func() { defer s.p.publish(); q.FiveOnly = fiveOnlyValue.Peek(); reset() })

			ascendingValue := ui.NewSignal(q.Ascending)
			checkBox(ascendingValue, "时间升序").OnChange(func() { defer s.p.publish(); q.Ascending = ascendingValue.Peek(); reset() })
			ui.Spacer()

			modeValue := ui.NewSignal(s.mode)
			segments(modeValue, "卡池分组", "详细记录").Key("record-mode").Label("记录视图").OnChange(func() {
				defer s.p.publish()
				s.mode = modeValue.Peek()
				q.Mode = []tracker.RecordsMode{tracker.RecordsFive, tracker.RecordsAll}[s.mode]
				s.records = tracker.RecordsQueryResult{}
				reset()
			})
		})
	})
	ui.Dynamic(func() {
		s.p.signals.records.Get()
		s.p.signals.mode.Get()
		r := s.records
		pages := max(1, (r.Total+q.PageSize-1)/q.PageSize)

		ui.Column().Key(s.mode).Style(style.Width(style.Fill), style.Gap(14)).Style(s.p.slideIn(pageMotion, 0, 8)).Children(func() {

			if s.mode == 1 {
				s.recordsTable(r)
			} else if len(r.Pools) > 0 {
				ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(14)).Children(func() {
					for _, v := range r.Pools {
						s.poolCard(v)
					}
				})
			}

			if r.Total == 0 && s.app.Summary.Pulls > 0 {
				ui.Text("没有符合条件的招募记录").Style(style.TextColor(style.Palette.TextMuted))
			}
		})
		trackerRow(func() {
			ui.Spacer()
			actionButton("上一页").Disabled(q.Page <= 1).OnClick(func() {
				defer s.p.publish()
				q.Page--
				s.reload()
			})
			ui.Textf("第 %d / %d 页 · 共 %d 项", q.Page, pages, r.Total).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
			actionButton("下一页").Disabled(q.Page >= pages).OnClick(func() {
				defer s.p.publish()
				q.Page++
				s.reload()
			})
		})
	})
}

// poolCard lists a banner's five-star pulls as portrait chips.
func (s *trackerController) poolCard(v tracker.Pool) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	card().Style(style.MinWidth(0), style.Gap(12)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Text(v.Name).Tooltip(v.Name).Style(style.FontSize(16), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
					if v.Well {
						pill("井", pal.well)
					}
				})
				if v.Start != "" || v.End != "" {
					ui.Text(v.Start+" – "+v.End).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
				}
			})
			stat := func(value, label string) {
				ui.Column().Style(style.NoShrink(true), style.Align(style.End), style.Gap(0), style.Padding(0, 0, 0, 10)).Children(func() {
					ui.Text(value).Style(style.FontSize(18), style.FontWeight(style.Bold), style.FontFeatures("tnum"))
					ui.Text(label).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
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
			ui.Text("尚未出五星").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(8)).Children(func() {
			for _, e := range v.Entries {
				color := resultColor(e.Result)
				row := ui.Row().Style(style.MinWidth(0), style.Align(style.Center), style.Gap(8), style.Padding(6, 10, 6, 6), style.Radius(cardRadius)).Material(smoothFill(pal.sunken.Alpha(.7)))
				if e.Kind == "reward" {
					row.Style(style.ColumnSpan(2))
				}
				row.Children(func() {
					s.avatar(e.Kind, e.ItemID, e.Name, 40, color.Alpha(.7))
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(e.Name).Tooltip(e.Name).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
							ui.Text(poolEntryDetail(e)).Tooltip(recordTime(e.Time)).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true))
							ui.Spacer()
							resultPill(e.Result)
						})
					})
				})
			}
		})
		if v.EntriesTotal > len(v.Entries) {
			ui.Textf("已显示 %d / %d 条，完整记录见详细记录", len(v.Entries), v.EntriesTotal).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// recordsTable lists every pull, five-stars in gold.
func (s *trackerController) recordsTable(r tracker.RecordsQueryResult) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	cols := []ui.TableColumn{{Title: "时间", Width: 150}, {Title: "名称", Width: 230}, {Title: "卡池"}, {Title: "星级", Width: 70}, {Title: "结果", Width: 70}, {Title: "间隔", Width: 80}}
	card().Style(style.Width(style.Fill), style.Padding(6, 8, 6, 8)).Children(func() {
		ui.Table(recordIndexes(len(r.Records)), func(i int) int { return i }, cols, func(i, j int) {
			v := r.Records[i]
			switch j {
			case 1:
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					if v.Five {
						s.avatar(v.Kind, v.ItemID, v.Name, 22, style.Transparent)
					}
					name := ui.Text(v.Name).Style(style.SingleLine(true), style.Ellipsis("…"))
					if v.Five {

						name.Style(style.FontWeight(style.Bold), style.TextColor(pal.gold))
					}
				})
			case 3:
				if v.Five {
					pill("五星", pal.gold)
				} else {
					ui.Text("—").Style(style.TextColor(style.Palette.TextMuted))
				}
			case 4:
				if v.Five && v.Result != "" && v.Result != "—" {
					resultPill(v.Result)
				} else {
					ui.Text(v.Result).Style(style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
			default:
				text := []string{recordTime(v.Time), v.Name, v.PoolName, "", "", intervalText(v.Interval)}[j]
				cell := ui.Text(text).Style(style.SingleLine(true), style.Ellipsis("…"), style.FontFeatures("tnum"))
				if !v.Five {

					cell.Style(style.TextColor(style.Palette.TextMuted))
				}
			}
		}).Style(style.Width(style.Fill), style.Height(396))
	})
}

func recordIndexes(n int) []int {
	rows := make([]int, n)
	for i := range rows {
		rows[i] = i
	}
	return rows
}
