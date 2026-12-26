// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var iconRegions = glyph(`<path d="M2 5h4v5H2zM10 5h4v5h-4zM18 5h4v5h-4zM2 14h4v5H2zM10 14h4v5h-4zM18 14h4v5h-4z"/>`)

func (v *viewSignals) secondary() bool {
	return v.settings.Get() || v.diagnostics.Get() || v.regions.Get() || v.tools.Get()
}

// Keep the title bar and wallpaper mounted. The home controls and secondary
// pages have separate lifetimes so a hidden launcher can't take focus.
func (p *panel) secondaryPages(t *ui.Theme) {
	v := p.signals
	ui.Show(v.secondary, func() {
		ui.Shortcut(0, ui.KeyEscape, p.back)
		ui.Column().Key("workspace").Style(s.Position(s.Absolute), s.Top(toolbarHeight), s.Left(0), s.Right(0), s.Bottom(0),
			s.Overflow(s.Clip), p.slideIn(workspaceMotion, 0, 0)).Children(func() {
			ui.Show(func() bool { return v.settings.Get() || v.diagnostics.Get() }, p.settingsPage, func() {
				ui.Show(v.regions, p.regionsPage, p.toolsView)
			})
		})
	})
}

func (p *panel) back() {
	if p.confirmingWrite || p.launchDecision != nil || p.alertTitle != "" {
		return
	}
	switch {
	case p.diagnostics:
		p.diagnostics, p.settingsOpen = false, true
	case p.settingsOpen:
		p.settingsOpen = false
	case p.regionsOpen:
		p.regionsOpen = false
	case p.tools:
		p.closeTools()
		return
	}
	p.publish()
}

const (
	railWidth     = 204
	navItemHeight = 40
	navItemGap    = 4
)

type sectionItem struct {
	key, title    string
	icon          *ui.SVG
	disabled      func() bool
	actions, body func()
}

// Each section owns its selection. The shell owns the back target, rail,
// caption, optional title actions and transitions between sibling pages.
type section struct {
	title      string
	items      []sectionItem
	current    func() int
	selectItem func(int)
	footer     func(narrow func() bool)
}

func (p *panel) showSection(page section) {
	c, t := ui.Current(), p.skin()
	narrow := ui.NewMemo(func() bool {
		size := c.Size().Get()
		return size.Width < 1000 || size.Height < 616
	})
	offset := ui.AnimateTo(func() float32 { return float32(page.current()) * (navItemHeight + navItemGap) },
		ui.Animation{Duration: indicatorMotion, Ease: easeOutCubic})
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(railWidth), s.Height(s.Fill), s.NoShrink(true), s.Padding(16, 12), s.Gap(14),
			s.Background(t.Background.Alpha(.28)), s.BorderWidth(0, 1, 0, 0), s.BorderColor(t.Text.Alpha(.055)),
			s.When(narrow, s.Width(62), s.Padding(8), s.Gap(6)), p.reveal(0, -32, 0)).Children(func() {
			p.railHeading(t, page.title, narrow.Get)
			ui.Column().Style(s.Width(s.Fill), s.Gap(navItemGap)).Children(func() {
				navIndicator(t, offset.Get)
				for i, item := range page.items {
					button := navItem(item.key, item.title, item.icon, func() bool { return page.current() == i }, narrow.Get).
						OnClick(func() { page.selectItem(i) })
					if item.disabled != nil {
						button.Disabled(item.disabled)
					}
				}
			})
			if page.footer != nil {
				ui.Spacer()
				page.footer(narrow.Get)
			}
		})
		ui.Column().Style(s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.Align(s.Center),
			s.Padding(18, 24, 14, 22), s.When(narrow, s.Padding(10, 14, 10, 12))).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(1430), s.Height(s.Fill), s.Gap(12), p.reveal(65*time.Millisecond, 0, 20)).Children(func() {
				ui.Dynamic(func() {
					item := page.items[page.current()]
					ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center), s.Gap(10), p.reveal(0, 0, 8)).Children(func() {
						ui.Show(narrow, func() {
							ui.Text(page.title).Style(s.FontSize(15), s.TextColor(t.TextMuted))
							symbol(iconNext, 15, t.TextMuted)
						})
						ui.Text(item.title).Key("title-"+item.title).Style(s.FontSize(24), s.FontWeight(s.Medium), s.SingleLine(true))
						ui.Box().Style(s.Grow(1), s.Height(40)).DragWindow()
						if item.actions != nil {
							item.actions()
						}
					})
					ui.Column().Style(s.Width(s.Fill), s.MinHeight(0), s.Grow(1), s.Gap(12), p.reveal(40*time.Millisecond, 0, 20)).Children(item.body)
				})
			})
		})
	})
}

func navItem(key, label string, icon *ui.SVG, active func() bool, narrow func() bool) ui.Element {
	t := ui.Untrack(ui.Current().Theme)
	item := ui.ButtonBase().Label(label).Key(key).AccessSelected(active).Tooltip(label).
		Style(s.Width(s.Fill), s.Height(navItemHeight), s.Radius(rowRadius), s.Padding(0, 13), s.Align(s.Center), s.Justify(s.Start), s.Gap(12),
			s.When(narrow, s.Justify(s.Center), s.Padding(0)))
	return smoothHover(item, t.Text.Alpha(.065), t.Text.Alpha(.10)).
		Children(func() {
			symbol(icon, 17, t.Text)
			ui.Show(func() bool { return !narrow() }, func() {
				ui.Text(label).Style(s.FontSize(14), s.SingleLine(true), s.When(active, s.FontWeight(s.Bold)))
			})
		})
}

func navIndicator(t *ui.Theme, offset func() float32) {
	ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(offset), s.Height(navItemHeight), s.Radius(rowRadius),
		s.Justify(s.Center)).Material(smoothFill(t.Accent.Alpha(.15))).Children(func() {
		ui.Box().Style(s.Width(3), s.Height(19), s.Radius(2), s.Background(t.Accent))
	})
}

func (p *panel) railHeading(t *ui.Theme, title string, narrow func() bool) {
	v := p.signals
	ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Gap(6), s.Align(s.Center), s.When(narrow, s.Justify(s.Center))).Children(func() {
		ui.Dynamic(func() {
			key, label := "back", "返回启动器"
			if v.diagnostics.Get() {
				label = "返回设置"
			} else if v.settings.Get() {
				key, label = "dismiss", "关闭设置"
				if v.regions.Get() {
					label = "返回下载游戏"
				} else if v.tools.Get() {
					label = "返回游戏工具"
				}
			}
			iconButton(iconBack, label).Key(key).OnClick(p.back)
		})
		ui.Show(func() bool { return !narrow() }, func() {
			ui.Column().Style(s.Gap(1)).Children(func() {
				ui.Text(title).Style(s.FontWeight(s.Bold), s.FontSize(17))
				ui.Text(func() string {
					if v.regions.Get() && !v.settings.Get() && !v.diagnostics.Get() {
						return "星塔旅人"
					}
					return "星塔旅人 · " + v.region.Get().profile().label
				}).Style(s.FontSize(12), s.TextColor(t.TextMuted))
			})
		})
	})
}

// A region may offer several independent packages.
type regionSlot struct {
	key, label string
	client     launcherRegion
}

type regionGroup struct {
	title    string
	packages []regionSlot
}

var primaryRegions = [...]regionGroup{
	{"国服", []regionSlot{{"cn", "官服", regionCN}, {"bili", "B服", regionBili}}},
	{"台服", []regionSlot{{"tw", "台服", regionTW}}},
	{"日服", []regionSlot{{"jp", "日服", regionJP}}},
}
var otherRegions = [...]regionSlot{{"intl", "国际服", regionEN}, {"kr", "韩服", regionKR}}

func (p *panel) regionsPage() {
	v := p.signals
	importAction := func() {
		ui.Show(v.scanning, func() {
			actionButton("检测中…").Key("scanning").Disabled(true)
		}, func() {
			actionButton("自动检测").Key("detect-games").Disabled(p.downloadLocked).
				Tooltip("检查本机磁盘上的常用目录和官方启动器记录").OnClick(func() { p.discoverGames(false, true) })
		})
		actionButton("导入已有游戏").Key("import").Disabled(p.downloadLocked).OnClick(p.importGame)
	}
	p.showSection(section{
		title: "下载游戏", current: v.downloadTab.Get, selectItem: v.downloadTab.Set,
		items: []sectionItem{
			{key: "catalogue", title: "全部区服", icon: iconRegions, actions: importAction, body: p.catalogue},
			{key: "installed", title: "本机游戏", icon: iconFolder, actions: importAction, body: p.installedGames},
		},
	})
}

func (p *panel) catalogue() {
	t, draft := p.skin(), p.signals.download
	ui.ScrollView().Key("packages").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(1, 4, 12, 1), s.Gap(20)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Columns(s.Repeat(3, s.Fr(1))), s.Gap(14)).Children(func() {
				for i, group := range primaryRegions {
					ui.Column().Style(s.Gap(9), p.reveal(time.Duration(50+i*30)*time.Millisecond, 0, 24)).Children(func() {
						sectionTitle(group.title)
						for _, slot := range group.packages {
							p.packageButton(t, draft, slot, len(group.packages) == 1)
						}
					})
				}
			})
			ui.Column().Style(s.Width(s.Fill), s.Gap(9), p.reveal(135*time.Millisecond, 0, 20)).Children(func() {
				sectionTitle("其他区服")
				ui.Box().Style(s.Width(s.Fill), s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(14)).Children(func() {
					for _, slot := range otherRegions {
						p.packageButton(t, draft, slot, false)
					}
				})
			})
			p.downloadFooter(t, draft)
		})
	})
}

func (p *panel) packageButton(t *ui.Theme, draft *ui.Signal[downloadDraft], slot regionSlot, tall bool) {
	v := p.signals
	c := ui.Current()
	height := func() float32 {
		h := max(66, min(110, 66+(c.Size().Get().Height-launcherMinHeight)*.20))
		if tall {
			return h*2 + 9
		}
		return h
	}
	active := func() bool { return draft.Get().region == slot.client }
	ink := t.Text
	label := slot.label
	if tall {
		label += "客户端"
	}
	button := ui.ButtonBase().Label(label).Key("slot-"+slot.key).AccessSelected(active).DimDisabled(false).
		Disabled(p.downloadLocked).
		Style(s.Width(s.Fill), s.Height(height), s.Radius(cardRadius), s.Padding(13, 18), s.Gap(6), s.Align(s.Center), s.Justify(s.Start))
	smoothControl(button, func() (s.Color, s.Color) {
		if active() {
			return t.Surface.Alpha(.84), t.Accent
		}
		return t.Surface.Alpha(.48), t.Text.Alpha(.10)
	}, t.Surface.Alpha(.92), t.SurfaceHover).
		OnClick(func() {
			if !p.canSwitchRegion() || p.launchRequested {
				return
			}
			if draft.Peek().region != slot.client {
				draft.Set(p.downloadDraft(slot.client))
			}
		}).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Justify(s.Center), s.Gap(3)).Children(func() {
			if tall {
				title := "日本語"
				if slot.key == "tw" {
					title = "繁體中文"
				}
				ui.Text(title).Style(s.FontSize(21), s.FontWeight(s.Medium), s.TextColor(ink))
			} else {
				ui.Text(slot.label).Style(s.FontSize(15), s.FontWeight(s.Medium), s.TextColor(ink))
			}
			ui.Text(func() string {
				info := v.games.Get().client(slot.client)
				if slot.client == regionBili && !info.local() {
					return "通过哔哩哔哩安装"
				}
				return packageStatus(info)
			}).Style(s.TextColor(t.TextMuted), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.Show(active, func() { symbol(iconCheck, 20, t.Accent) }, func() {
			symbol(iconNext, 18, t.TextMuted)
		})
	})
}
