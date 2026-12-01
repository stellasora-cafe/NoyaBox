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

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/ss-cafe-tool/tracker"
)

// readBar reads a cache from the running game, reloads the saved one, and
// filters it by name; extra adds the page's own controls on the right.
func (s *trackerController) readBar(c *ui.Context, label string, search *string, read func(), extra func()) {
	card(c).FillWidth().Padding(10, 12, 10, 12).Children(func() {
		trackerRow(c, func() {
			ui.PrimaryButton(c, "读取"+label).Disabled(s.busy || s.pid == 0).OnClick(read)
			ui.Button(c, "重新加载缓存").Disabled(s.busy).OnClick(s.reload)
			ui.TextInput(c, search).Width(200).Placeholder("搜索旅人")
			ui.Spacer(c)
			extra()
		})
	})
}

func matchesName(name, query string) bool {
	return strings.Contains(strings.ToLower(name), strings.ToLower(strings.TrimSpace(query)))
}

func (s *trackerController) rosterView(c *ui.Context) {
	t := c.Theme()
	pal := paletteOf(t)
	s.readBar(c, "角色", &s.rosterSearch, func() {
		pid, client := s.pid, s.client
		runTracker(s, "读取角色", func(ctx context.Context) (tracker.RosterData, error) { return client.RosterRead(ctx, pid) }, func(r tracker.RosterData) string {
			s.roster = r
			return fmt.Sprintf("已读取 %d 位旅人", len(r.Characters))
		})
	}, func() {
		if n := len(s.roster.Characters); n > 0 {
			ui.Textf(c, "%d 位旅人", n).FontSize(13).TextColor(t.TextMuted)
		}
		if s.roster.UpdatedAt != "" {
			ui.Text(c, "更新于 "+s.roster.UpdatedAt).FontSize(13).TextColor(t.TextMuted)
		}
	})
	var matches []tracker.Character
	for _, v := range s.roster.Characters {
		if matchesName(v.Name, s.rosterSearch) {
			matches = append(matches, v)
		}
	}
	if len(matches) == 0 {
		ui.Text(c, "没有符合条件的旅人").TextColor(t.TextMuted)
		return
	}
	chosen := matches[0]
	for _, v := range matches {
		if v.ID == s.character {
			chosen = v
			break
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(14).Children(func() {
		card(c).Width(244).Shrink(0).Padding(8).Children(func() {
			ui.List(c, nil, len(matches), func(i int) {
				v := matches[i]
				active := v.ID == chosen.ID
				row := ui.ButtonBase(c.Key(v.ID)).Label(v.Name).FillWidth().Height(52).Padding(0, 10, 0, 7).Radius(10).
					Justify(ui.Start).AlignItems(ui.Center).Gap(10).AccessSelected(active).OnClick(func() { s.character = v.ID })
				switch {
				case active:
					row.Background(pal.accentSoft)
				case row.Hovered():
					row.Background(t.SurfaceHover.Alpha(.7))
				}
				row.Children(func() {
					ring := ui.Transparent
					if active {
						ring = pal.accent
					}
					s.avatar(c, "traveler", v.ID, v.Name, 38, ring)
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						name := ui.Text(c, v.Name).FontSize(14).Bold().SingleLine().Ellipsis("…")
						if active {
							name.TextColor(pal.accent)
						}
						ui.Textf(c, "Lv.%d · 突破 %d", v.Level, v.Advance).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
					})
					if v.Favorite {
						ui.Text(c, "★").FontSize(14).TextColor(pal.gold)
					}
				})
			}).FillWidth().Height(min(float32(len(matches))*52+8, 470))
		})
		ui.Column(c.Key(chosen.ID)).Grow(1).MinWidth(0).Gap(14).Transition(s.p.slideIn(pageMotion, 12, 0)).Children(func() {
			s.travelerDetail(c, chosen)
		})
	})
}

func (s *trackerController) travelerDetail(c *ui.Context, v tracker.Character) {
	t := c.Theme()
	pal := paletteOf(t)
	card(c).FillWidth().Padding(18).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(18).Children(func() {
			s.avatar(c, "traveler", v.ID, v.Name, 72, pal.accent.Alpha(.8))
			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				ui.Text(c, v.Name).FontSize(22).Bold().SingleLine().Ellipsis("…")
				ui.Row(c).Gap(6).Children(func() {
					pill(c, fmt.Sprintf("Lv.%d", v.Level), pal.accent)
					pill(c, fmt.Sprintf("突破 %d", v.Advance), pal.well)
					if v.Favorite {
						pill(c, "★ 收藏", pal.gold)
					}
				})
			})
			if len(v.Skills) > 0 {
				ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(6).Children(func() {
					ui.Text(c, "技能等级").FontSize(12).TextColor(t.TextMuted)
					ui.Row(c).Gap(6).Children(func() {
						for _, level := range v.Skills {
							ui.Box(c).Size(38, 32).Radius(9).Center().Background(pal.sunken).Children(func() {
								ui.Text(c, strconv.Itoa(level)).FontSize(15).Bold().FontFeatures("tnum")
							})
						}
					})
				})
			}
		})
	})
	ui.Grid(c).FillWidth().Columns(2).Gap(14).Children(func() {
		card(c).MinWidth(0).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				sectionTitle(c, "天赋")
				ui.Spacer(c)
				ui.Textf(c, "%d / %d", v.Talent.Active, v.Talent.Max).FontSize(13).Bold().FontFeatures("tnum").TextColor(pal.accent)
			})
			if v.Talent.Max > 0 {
				ui.Row(c).FillWidth().Gap(4).Children(func() {
					for i := range v.Talent.Max {
						color := pal.sunken
						if i < v.Talent.Active {
							color = pal.accent
						}
						ui.Box(c).Grow(1).Height(5).Radius(3).Background(color)
					}
				})
			}
			for i, name := range v.Talent.Names {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					ui.Text(c, name).FontSize(14).Bold()
					if i < len(v.Talent.Descs) {
						ui.Text(c, v.Talent.Descs[i]).FontSize(13).TextColor(t.TextMuted).FillWidth()
					}
				})
			}
		})
		card(c).MinWidth(0).Children(func() {
			sectionTitle(c, "潜能")
			if len(v.Potentials) == 0 {
				ui.Text(c, "暂无潜能").FontSize(13).TextColor(t.TextMuted)
			}
			for _, key := range slices.Sorted(maps.Keys(v.Potentials)) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					ui.Text(c, key).FontSize(12).TextColor(t.TextMuted)
					ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
						for _, name := range v.Potentials[key] {
							pill(c, name, pal.accent)
						}
					})
				})
			}
		})
	})
	card(c).FillWidth().Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			sectionTitle(c, "纹章与词条")
			ui.Spacer(c)
			if len(v.Emblems) > 0 {
				ui.Textf(c, "%d 件", len(v.Emblems)).FontSize(13).TextColor(t.TextMuted)
			}
		})
		if len(v.Emblems) == 0 {
			ui.Text(c, "暂无纹章").FontSize(13).TextColor(t.TextMuted)
			return
		}
		ui.Grid(c).FillWidth().Columns(3).Gap(10).Children(func() {
			for _, e := range v.Emblems {
				s.emblemTile(c, e)
			}
		})
	})
}

func (s *trackerController) emblemTile(c *ui.Context, e tracker.Emblem) {
	t := c.Theme()
	pal := paletteOf(t)
	ui.Column(c).MinWidth(0).Padding(12).Gap(8).Radius(12).Background(pal.sunken.Alpha(.7)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			portraitTile(c, s.portraits.emblemPortrait(e), avatarIcon, e.Name, 44, ui.Transparent)
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, e.Name).FontSize(14).Bold().SingleLine().Ellipsis("…")
				ui.Row(c).Gap(4).Children(func() {
					if e.SlotName != "" {
						pill(c, e.SlotName, pal.well)
					}
					if e.Locked {
						pill(c, "锁定", t.TextMuted)
					}
				})
			})
		})
		if len(e.AffixNames) > 0 && len(e.Attrs) == 0 {
			ui.Text(c, strings.Join(e.AffixNames, "、")).FontSize(12).TextColor(t.TextMuted).FillWidth()
		}
		line := func(name, value string) {
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, name).FontSize(12).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				ui.Text(c, value).FontSize(12).Bold().FontFeatures("tnum").Shrink(0)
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

func (s *trackerController) affinityView(c *ui.Context) {
	t := c.Theme()
	pal := paletteOf(t)
	heart := ui.Hex("#e8679a")
	s.readBar(c, "好感度", &s.affinitySearch, func() {
		pid, client := s.pid, s.client
		runTracker(s, "读取好感度", func(ctx context.Context) (tracker.AffinityData, error) { return client.AffinityRead(ctx, pid) }, func(r tracker.AffinityData) string {
			s.affinity = r
			return fmt.Sprintf("已读取 %d 条好感度", len(r.Entries))
		})
	}, func() {
		ui.Checkbox(c, &s.favorites, "仅看收藏")
	})
	if uid := activeUID(s.app); uid != "" && s.affinity.UID != "" && uid != s.affinity.UID {
		ui.Row(c).FillWidth().Padding(10, 14, 10, 14).Radius(10).Background(pal.coral.Alpha(.12)).Children(func() {
			ui.Textf(c, "⚠ 缓存 UID %s 与当前账号 UID %s 不一致", s.affinity.UID, uid).Bold().TextColor(pal.coral)
		})
	}
	var entries []tracker.AffinityEntry
	for _, e := range s.affinity.Entries {
		if (!s.favorites || e.Favorite) && matchesName(e.Name, s.affinitySearch) {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		ui.Text(c, "没有符合条件的好感度记录").TextColor(t.TextMuted)
		return
	}
	ui.Grid(c).FillWidth().Columns(2).Gap(12).Children(func() {
		for _, e := range entries {
			card(c.Key(e.ID)).MinWidth(0).Padding(12, 16, 12, 12).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
					s.avatar(c, "traveler", e.ID, e.Name, 44, heart.Alpha(.55))
					ui.Column(c).Grow(1).MinWidth(0).Gap(7).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, e.Name).FontSize(14).Bold().SingleLine().Ellipsis("…")
							if e.Favorite {
								ui.Text(c, "★").FontSize(13).TextColor(pal.gold)
							}
							ui.Spacer(c)
							pill(c, fmt.Sprintf("Lv.%d", e.Level), heart)
						})
						s.meter(c, e.Ratio, heart, 6)
						ui.Row(c).FillWidth().Children(func() {
							ui.Spacer(c)
							ui.Textf(c, "%d / %d", e.Exp, e.Need).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum")
						})
					})
				})
			})
		}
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

func statusColor(c *ui.Context, status string) ui.Color {
	pal := paletteOf(c.Theme())
	switch status {
	case "进行中":
		return pal.up
	case "即将开始":
		return pal.accent
	case "常驻":
		return pal.well
	}
	return c.Theme().TextMuted
}

func (s *trackerController) calendarView(c *ui.Context) {
	t := c.Theme()
	pal := paletteOf(t)
	card(c).FillWidth().Padding(10, 12, 10, 12).Children(func() {
		trackerRow(c, func() {
			ui.Button(c, "刷新活动日历").Disabled(s.busy || s.calendar.Loading).OnClick(func() {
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
				ui.Spinner(c)
				ui.Text(c, "正在更新活动…").FontSize(13)
			}
			ui.Spacer(c)
			if s.calendar.UpdatedAt > 0 {
				ui.Text(c, "更新于 "+recordTime(s.calendar.UpdatedAt)).FontSize(13).TextColor(t.TextMuted).FontFeatures("tnum")
			}
		})
	})
	if s.calendar.Error != "" {
		ui.Row(c).FillWidth().Padding(10, 14, 10, 14).Radius(10).Background(pal.coral.Alpha(.12)).Children(func() {
			ui.Text(c, s.calendar.Error).TextColor(pal.coral).FillWidth()
		})
	}
	if len(s.calendar.Items) == 0 {
		ui.Text(c, "暂无活动").TextColor(t.TextMuted)
		return
	}
	c.After(time.Minute)
	now := time.Now().Unix()
	ui.Grid(c).FillWidth().Columns(2).Gap(12).Children(func() {
		for _, v := range s.calendar.Items {
			status, countdown := eventStatus(v, now)
			color := statusColor(c, status)
			card(c).MinWidth(0).Padding(12).Gap(0).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(14).Children(func() {
					cover := ui.Box(c).Size(168, 94).Shrink(0).Radius(10).Clip()
					if img := s.images[v.Cover]; img != nil {
						cover.Background(pal.sunken).Children(func() { ui.Image(c, img).Size(168, 94).Fit(ui.Cover) })
					} else {
						cover.LinearGradient(ui.LinearGradient{Angle: 135, Oklab: true, From: color.Alpha(.32), To: pal.well.Alpha(.22)}).Center().Children(func() {
							ui.Text(c, monogram(v.Name)).FontSize(30).Bold().TextColor(ui.Hex("#ffffff").Alpha(.9))
						})
					}
					ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
						ui.Text(c, v.Name).FontSize(15).Bold().MaxLines(2).Ellipsis("…")
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							pill(c, status, color)
							if countdown != "" {
								ui.Text(c, countdown).FontSize(12).TextColor(t.TextMuted).FontFeatures("tnum").SingleLine().Ellipsis("…")
							}
						})
						if v.Description != "" {
							ui.Text(c, v.Description).FontSize(12).TextColor(t.TextMuted).MaxLines(2).Ellipsis("…").FillWidth()
						}
						if u, err := url.Parse(v.URL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
							ui.Link(c, "打开官方公告", v.URL).FontSize(13)
						}
					})
				})
			})
		}
	})
}
