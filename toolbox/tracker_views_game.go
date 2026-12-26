// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

// readBar reads a cache from the running game, reloads the saved one, and
// filters it by name; extra adds the page's own controls on the right.
func (s *trackerController) readBar(label string, search *string, read func(), extra func()) {
	card().Style(style.Width(style.Fill), style.Padding(10, 12, 10, 12)).Children(func() {
		trackerRow(func() {
			ui.PrimaryButton("读取" + label).Disabled(s.busy || s.pid == 0).OnClick(read)
			ui.Button("重新加载缓存").Disabled(s.busy).OnClick(s.reload)
			searchValue := ui.NewSignal(*search)
			ui.TextInput(searchValue).Placeholder("搜索旅人").Style(style.Width(200)).OnChange(func() { defer s.p.publish(); *search = searchValue.Peek() })
			ui.Spacer()
			extra()
		})
	})
}

func matchesName(name, query string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(strings.TrimSpace(query)))
}

func (s *trackerController) rosterView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	s.readBar("角色", &s.rosterSearch, func() {
		pid, client := s.pid, s.client
		runTracker(s, "读取角色", func(ctx context.Context) (tracker.RosterData, error) { return client.RosterRead(ctx, pid) }, func(r tracker.RosterData) string {
			s.roster = r
			return fmt.Sprintf("已读取 %d 位旅人", len(r.Characters))
		})
	}, func() {

		if n := len(s.roster.Characters); n > 0 {
			ui.Textf("%d 位旅人", n).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
		}

		if s.roster.UpdatedAt != "" {
			ui.Text("更新于 "+s.roster.UpdatedAt).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
		}
	})
	ui.Dynamic(func() {
		s.p.signals.roster.Get()
		s.p.signals.filters.Get()
		var matches []tracker.Character
		for _, v := range s.roster.Characters {
			if matchesName(v.Name, s.rosterSearch) {
				matches = append(matches, v)
			}
		}
		if len(matches) == 0 {
			ui.Text("没有符合条件的旅人").Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		chosen := matches[0]
		for _, v := range matches {
			if v.ID == s.character {
				chosen = v
				break
			}
		}
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(14)).Children(func() {
			card().Style(style.Width(244), style.NoShrink(true), style.Padding(8)).Children(func() {

				ui.List(matches, func(v tracker.Character) int { return v.ID }, func(v tracker.Character, _ ui.ListRow) {
					active := v.ID == chosen.ID
					row := ui.ButtonBase().Key(v.ID).Label(v.Name).Style(style.Width(style.Fill), style.Height(52), style.Padding(0, 10, 0, 7), style.Radius(10), style.Justify(style.Start), style.Align(style.Center), style.Gap(10)).AccessSelected(active).OnClick(func() { defer s.p.publish(); s.character = v.ID })

					switch {
					case active:

						row.Style(style.Background(pal.accentSoft))
					default:
						row.Style(style.Hover(style.Background(style.Palette.SurfaceHover.Alpha(.7))))
					}
					row.Children(func() {
						ring := style.Transparent
						if active {
							ring = pal.accent
						}
						s.avatar("traveler", v.ID, v.Name, 38, ring)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							name := ui.Text(v.Name).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
							if active {

								name.Style(style.TextColor(pal.accent))
							}
							ui.Textf("Lv.%d · 突破 %d", v.Level, v.Advance).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
						})
						if v.Favorite {

							ui.Text("★").Style(style.FontSize(14), style.TextColor(pal.gold))
						}
					})
				}).Style(style.Width(style.Fill), style.Height(min(float32(len(matches))*52+8, 470)))
			})

			ui.Column().Key(chosen.ID).Style(style.Grow(1), style.MinWidth(0), style.Gap(14)).Style(s.p.slideIn(pageMotion, 12, 0)).Children(func() {
				s.travelerDetail(chosen)
			})
		})
	})
}

func (s *trackerController) travelerDetail(v tracker.Character) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	card().Style(style.Width(style.Fill), style.Padding(18)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(18)).Children(func() {
			s.avatar("traveler", v.ID, v.Name, 72, pal.accent.Alpha(.8))
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
				ui.Text(v.Name).Style(style.FontSize(22), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
				ui.Row().Style(style.Gap(6)).Children(func() {
					pill(fmt.Sprintf("Lv.%d", v.Level), pal.accent)
					pill(fmt.Sprintf("突破 %d", v.Advance), pal.well)
					if v.Favorite {
						pill("★ 收藏", pal.gold)
					}
				})
			})
			if len(v.Skills) > 0 {
				ui.Column().Style(style.NoShrink(true), style.Align(style.End), style.Gap(6)).Children(func() {
					ui.Text("技能等级").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					ui.Row().Style(style.Gap(6)).Children(func() {
						for _, level := range v.Skills {

							ui.Box().Style(style.Width(38), style.Height(32), style.Radius(9), style.Align(style.Center), style.Justify(style.Center), style.Background(pal.sunken)).Children(func() {
								ui.Text(strconv.Itoa(level)).Style(style.FontSize(15), style.FontWeight(style.Bold), style.FontFeatures("tnum"))
							})
						}
					})
				})
			}
		})
	})
	ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(14)).Children(func() {
		card().Style(style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				sectionTitle("天赋")
				ui.Spacer()

				ui.Textf("%d / %d", v.Talent.Active, v.Talent.Max).Style(style.FontSize(13), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.TextColor(pal.accent))
			})
			if v.Talent.Max > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					for i := range v.Talent.Max {
						color := pal.sunken
						if i < v.Talent.Active {
							color = pal.accent
						}

						ui.Box().Style(style.Grow(1), style.Height(5), style.Radius(3), style.Background(color))
					}
				})
			}
			for i, name := range v.Talent.Names {
				ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
					ui.Text(name).Style(style.FontSize(14), style.FontWeight(style.Bold))
					if i < len(v.Talent.Descs) {
						ui.Text(v.Talent.Descs[i]).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill))
					}
				})
			}
		})
		card().Style(style.MinWidth(0)).Children(func() {
			sectionTitle("潜能")
			if len(v.Potentials) == 0 {
				ui.Text("暂无潜能").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			}
			for _, key := range slices.Sorted(maps.Keys(v.Potentials)) {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					ui.Text(key).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
						for _, name := range v.Potentials[key] {
							pill(name, pal.accent)
						}
					})
				})
			}
		})
	})
	card().Style(style.Width(style.Fill)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			sectionTitle("纹章与词条")
			ui.Spacer()
			if len(v.Emblems) > 0 {
				ui.Textf("%d 件", len(v.Emblems)).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			}
		})
		if len(v.Emblems) == 0 {
			ui.Text("暂无纹章").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(3, style.Fr(1))), style.Gap(10)).Children(func() {
			for _, e := range v.Emblems {
				s.emblemTile(e)
			}
		})
	})
}

func (s *trackerController) emblemTile(e tracker.Emblem) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)

	ui.Column().Style(style.MinWidth(0), style.Padding(12), style.Gap(8), style.Radius(12), style.Background(pal.sunken.Alpha(.7))).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Dynamic(func() {
				s.p.signals.portraits.Get()
				portraitTile(s.portraits.emblemPortrait(e), avatarIcon, e.Name, 44, style.Transparent)
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text(e.Name).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
				ui.Row().Style(style.Gap(4)).Children(func() {
					if e.SlotName != "" {
						pill(e.SlotName, pal.well)
					}
					if e.Locked {
						pill("锁定", style.Palette.TextMuted)
					}
				})
			})
		})
		if len(e.AffixNames) > 0 && len(e.Attrs) == 0 {
			ui.Text(strings.Join(e.AffixNames, "、")).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill))
		}
		line := func(name, value string) {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Text(name).Style(style.FontSize(12), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(value).Style(style.FontSize(12), style.FontWeight(style.Bold), style.FontFeatures("tnum"), style.NoShrink(true))
			})
		}
		for _, a := range e.Attrs {
			line(a.Name, strconv.FormatFloat(a.Value, 'g', -1, 64))
		}
		for _, a := range e.SkillAffixes {
			line(a.Name, fmt.Sprintf("Lv.%d", a.Level))
		}
		for _, a := range e.PotentialAffixes {
			line(strings.TrimSpace(a.Name+" "+a.PotentialName), fmt.Sprintf("Lv.%d", a.Level))
		}
	})
}

func (s *trackerController) affinityView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	heart := style.Hex("#e8679a")
	s.readBar("好感度", &s.affinitySearch, func() {
		pid, client := s.pid, s.client
		runTracker(s, "读取好感度", func(ctx context.Context) (tracker.AffinityData, error) { return client.AffinityRead(ctx, pid) }, func(r tracker.AffinityData) string {
			s.affinity = r
			return fmt.Sprintf("已读取 %d 条好感度", len(r.Entries))
		})
	}, func() {

		favoritesValue := ui.NewSignal(s.favorites)
		ui.Checkbox(favoritesValue, "仅看收藏").OnChange(func() { defer s.p.publish(); s.favorites = favoritesValue.Peek() })
	})

	ui.Dynamic(func() {
		s.p.signals.affinity.Get()
		s.p.signals.filters.Get()
		if uid := activeUID(s.app); uid != "" && s.affinity.UID != "" && uid != s.affinity.UID {

			ui.Row().Style(style.Width(style.Fill), style.Padding(10, 14, 10, 14), style.Radius(10), style.Background(pal.coral.Alpha(.12))).Children(func() {

				ui.Textf("⚠ 缓存 UID %s 与当前账号 UID %s 不一致", s.affinity.UID, uid).Style(style.FontWeight(style.Bold), style.TextColor(pal.coral))
			})
		}
		var entries []tracker.AffinityEntry
		for _, e := range s.affinity.Entries {
			if (!s.favorites || e.Favorite) && matchesName(e.Name, s.affinitySearch) {
				entries = append(entries, e)
			}
		}
		if len(entries) == 0 {
			ui.Text("没有符合条件的好感度记录").Style(style.TextColor(style.Palette.TextMuted))
			return
		}
		ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(12)).Children(func() {
			for _, e := range entries {

				card().Style(style.MinWidth(0), style.Padding(12, 16, 12, 12)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(14)).Children(func() {
						s.avatar("traveler", e.ID, e.Name, 44, heart.Alpha(.55))
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(7)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(e.Name).Style(style.FontSize(14), style.FontWeight(style.Bold), style.SingleLine(true), style.Ellipsis("…"))
								if e.Favorite {

									ui.Text("★").Style(style.FontSize(13), style.TextColor(pal.gold))
								}
								ui.Spacer()
								pill(fmt.Sprintf("Lv.%d", e.Level), heart)
							})
							s.meter(e.Ratio, heart, 6)
							ui.Row().Style(style.Width(style.Fill)).Children(func() {
								ui.Spacer()
								ui.Textf("%d / %d", e.Exp, e.Need).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
							})
						})
					})
				})
			}
		})
	})
}

func eventStatus(v tracker.CalendarItem, now int64) (string, string) {
	var seconds int64
	var label, until string
	switch {
	case v.Kind == "permanent":
		return "常驻", ""
	case v.StartAt > now:
		label, until, seconds = "即将开始", "距开始", v.StartAt-now
	case v.EndAt <= 0:
		return "常驻", ""
	case v.EndAt <= now:
		return "已结束", recordTime(v.EndAt)
	default:
		label, until, seconds = "进行中", "距结束", v.EndAt-now
	}
	return label, fmt.Sprintf("%s %d 天 %d 小时 %d 分钟", until, seconds/86400, seconds/3600%24, seconds/60%60)
}

func statusColor(status string) style.Color {
	c := ui.Current()
	pal := paletteOf(ui.Untrack(c.Theme))
	switch status {
	case "进行中":
		return pal.up
	case "即将开始":
		return pal.accent
	case "常驻":
		return pal.well
	}
	return style.Palette.TextMuted
}

func (s *trackerController) calendarView() {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	pal := paletteOf(t)
	card().Style(style.Width(style.Fill), style.Padding(10, 12, 10, 12)).Children(func() {
		trackerRow(func() {
			ui.Button("刷新活动日历").Disabled(s.busy || s.calendar.Loading).OnClick(func() {
				defer s.p.publish()
				client := s.client
				runTracker(s, "刷新日历", func(ctx context.Context) (tracker.CalendarRefreshResult, error) {
					r, err := client.CalendarRefresh(ctx, true)
					if err == nil && r.OperationID != "" {
						err = client.WaitJob(ctx, r.OperationID, nil)
					}
					return r, err
				}, nil)
			})

			if s.calendar.Loading {
				ui.Spinner()
				ui.Text("正在更新活动…").Style(style.FontSize(13))
			}
			ui.Spacer()

			if s.calendar.UpdatedAt > 0 {
				ui.Text("更新于 "+recordTime(s.calendar.UpdatedAt)).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"))
			}
		})
	})

	if s.calendar.Error != "" {

		ui.Row().Style(style.Width(style.Fill), style.Padding(10, 14, 10, 14), style.Radius(10), style.Background(pal.coral.Alpha(.12))).Children(func() {

			ui.Text(s.calendar.Error).Style(style.TextColor(pal.coral), style.Width(style.Fill))
		})
	}

	if len(s.calendar.Items) == 0 {
		ui.Text("暂无活动").Style(style.TextColor(style.Palette.TextMuted))
		return
	}

	minute := ui.NewSignal(c.Now().Unix())
	ui.Dynamic(func() {
		s.p.signals.covers.Get()
		now := minute.Get()
		ui.OnCleanup(c.After(time.Minute, func() { minute.Set(c.Now().Unix()) }))
		ui.Box().Style(style.Width(style.Fill), style.Columns(style.Repeat(2, style.Fr(1))), style.Gap(12)).Children(func() {

			for _, v := range s.calendar.Items {
				status, countdown := eventStatus(v, now)
				color := statusColor(status)
				card().Style(style.MinWidth(0), style.Padding(12), style.Gap(0)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(14)).Children(func() {
						cover := ui.Box().Style(style.Width(168), style.Height(94), style.NoShrink(true), style.Radius(10), style.Overflow(style.Clip))
						if img := s.images[v.Cover]; img != nil {

							cover.Style(style.Background(pal.sunken)).Children(func() {
								ui.Image(func() ui.ImageSource { return img }).Fit(ui.Cover).Style(style.Width(168), style.Height(94))
							})
						} else {

							cover.Style(ui.GradientFill(ui.LinearGradient{Angle: 135, Oklab: true, From: color.Alpha(.32), To: pal.well.Alpha(.22)}), style.Align(style.Center), style.Justify(style.Center)).Children(func() {

								ui.Text(monogram(v.Name)).Style(style.FontSize(30), style.FontWeight(style.Bold), style.TextColor(style.Hex("#ffffff").Alpha(.9)))
							})
						}
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(6)).Children(func() {
							ui.Text(v.Name).Style(style.FontSize(15), style.FontWeight(style.Bold), style.MaxLines(2), style.Ellipsis("…"))
							ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
								pill(status, color)
								if countdown != "" {
									ui.Text(countdown).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.FontFeatures("tnum"), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
							if v.Description != "" {
								ui.Text(v.Description).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.MaxLines(2), style.Ellipsis("…"), style.Width(style.Fill))
							}
							if u, err := url.Parse(v.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
								ui.Link("打开官方公告", v.URL).Style(style.FontSize(13))
							}
						})
					})
				})
			}
		})
	})
}
