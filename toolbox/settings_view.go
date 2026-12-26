// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"strconv"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

// Diagnostics returns to the previously selected settings tab.
const diagnosticsTab = 2

func (p *panel) settingsPage() {
	t, v := p.skin(), p.signals
	tab := v.settingsTab
	current := ui.NewMemo(func() int {
		if v.diagnostics.Get() {
			return diagnosticsTab
		}
		return tab.Get()
	})
	p.showSection(section{
		title:   noyabox.NameZH + "设置",
		current: current.Get,
		selectItem: func(i int) {
			if i != diagnosticsTab {
				tab.Set(i)
			}
			p.diagnostics, p.settingsOpen = i == diagnosticsTab, i != diagnosticsTab
			p.publish()
		},
		items: []sectionItem{
			{key: "settings-game", title: "游戏与下载", icon: iconFolder, body: func() {
				p.settingsBody(func() {
					ui.Dynamic(func() {
						v.options.Get()
						p.regionSettings(t)
						p.sharedSettings(t)
					})
				})
			}},
			{key: "settings-home", title: "启动器首页", icon: starMark, body: func() {
				p.settingsBody(func() { p.homeSettings(t) })
			}},
			{key: "diagnostics", title: "本地诊断", icon: iconRecords, body: p.diagnosticsView, actions: func() {
				primaryButton("导出诊断").Key("export").OnClick(p.exportDiagnostics)
			}},
			{key: "settings-about", title: "关于", icon: iconInfo, body: p.aboutPage},
		},
		footer: func(narrow func() bool) {
			ui.Show(func() bool { return !narrow() }, func() {
				ui.Text(noyabox.NameEN+" · "+noyabox.NameJA).Style(s.Padding(10, 4), s.TextColor(t.TextMuted), s.FontSize(11))
			})
		},
	})
}

func (p *panel) settingsBody(draw func()) {
	v := p.signals
	ui.ScrollView().Key("settings-body").Style(s.Width(s.Fill), s.MinHeight(0), s.Grow(1)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(20), s.Padding(1, 6, 18, 1)).Children(func() {
			draw()
			ui.Show(func() bool { return v.status.Get() != "" }, func() {
				ui.Text(v.status).Style(s.Width(s.Fill), s.TextColor(s.Palette.TextMuted), s.FontSize(13))
			})
		})
	})
}

func settingCard(t *ui.Theme, icon *ui.SVG, title string, fn func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(9)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			symbol(icon, 16, t.Text)
			sectionTitle(title)
		})
		card().Style(s.Width(s.Fill), s.Gap(10), s.Padding(13, 16)).Children(fn)
	})
}

func settingLine(label, detail string, controls func()) {
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(36), s.Align(s.Center), s.Gap(16)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Basis(0), s.Gap(3)).Children(func() {
			ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Medium))
			if detail != "" {
				ui.Text(detail).Style(s.Width(s.Fill), s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			}
		})
		controls()
	})
}

func (p *panel) regionSettings(t *ui.Theme) {
	region := p.regionLabel()
	busy := p.cancel != nil || p.launchRequested
	unavailable := busy || p.version == "" || p.pending != ""
	settingCard(t, iconFolder, region+" · 游戏目录", func() {
		dir := p.directory
		if dir == "" {
			dir = "尚未选择" + region + "游戏目录"
		}
		ui.Text(dir).Style(s.Width(s.Fill), s.FontSize(14)).Selectable()
		trackerRow(func() {
			actionButton("选择目录").Key("directory").Disabled(busy).OnClick(p.choose)
			actionButton("打开目录").Key("open").Disabled(!p.folderExists).OnClick(p.openFolder)
			actionButton(shortcutGame).Key("shortcut").Disabled(unavailable).OnClick(func() { defer p.publish(); p.run(shortcutGame) })
		})
	})
	settingCard(t, iconTools, region+" · 更新与维护", func() {
		trackerRow(func() {
			primaryButton("检查更新").Key("update").Disabled(busy || p.checking || p.toolboxChecking).OnClick(func() { defer p.publish(); p.checkUpdates(true) })
			actionButton(verifyGame).Key("verify").Disabled(unavailable).OnClick(func() { defer p.publish(); p.run(verifyGame) })
			if p.region == regionBili {
				actionButton(biliLauncher).Key("bili-launcher").Disabled(unavailable).OnClick(p.openBiliLauncher)
				return
			}
			actionButton(repairGame).Key("repair").Disabled(busy || !p.installed || p.pending != "").OnClick(func() { p.confirmWrite(repairGame) })
			actionButton(uninstallGame).Key("uninstall").Disabled(p.signals.uninstallDisabled).OnClick(func() { p.confirmWrite(uninstallGame) })
		})
		if p.region == regionBili {
			ui.Text("B服启动前检查渠道、版本和程序数字签名。更新和完整修复请使用哔哩哔哩启动器。").Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(t.TextMuted))
		}
		for _, line := range []string{p.gameUpdate, p.toolboxUpdate} {
			if line != "" {
				ui.Text(line).Style(s.Width(s.Fill), s.FontSize(13))
			}
		}
		if p.releaseURL != "" {
			actionButton("打开工具箱发布页").Key("release").OnClick(func() {
				if err := mygo.Shell.OpenExternal(p.releaseURL); err != nil {
					p.status = "无法打开工具箱发布页。"
					p.publish()
				}
			})
		}
		if busy && p.action == uninstallGame {
			progressMeter(p.signals)
		}
	})
}

func (p *panel) homeSettings(t *ui.Theme) {
	local := ui.NewMemo(func() (installed [len(launcherRegions)]bool) {
		for i, c := range p.signals.games.Get().clients {
			installed[i] = c.local()
		}
		return
	})
	ui.Dynamic(func() {
		installed := local.Get()
		homes := []launcherRegion{""}
		labels := []string{"上次使用"}
		for i, ok := range installed {
			if ok {
				r := launcherRegions[i]
				homes = append(homes, r)
				labels = append(labels, r.profile().label)
			}
		}
		if len(homes) < 3 {
			return
		}
		settingCard(t, iconRegions, "区服偏好", func() {
			settingLine("默认区服", "从区服快捷方式打开时，优先使用快捷方式指定的区服。", func() {
				index := 0
				for i, r := range homes {
					if p.appearance.Home == r {
						index = i
					}
				}
				value := ui.NewSignal(index)
				width := float32(82)
				if len(labels) > 5 {
					width = 66
				}
				glassSegments(value, width, 30, labels).Key("default-region").Label("默认区服").OnChange(func() {
					p.appearance.Home = homes[value.Peek()]
					p.saveAppearance()
				})
			})
			quick := ui.NewSignal(!p.appearance.HideQuick)
			toggle(quick, "在本机游戏列表中显示快捷启动按钮").Key("show-quick").OnChange(func() {
				p.appearance.HideQuick = !quick.Peek()
				p.saveAppearance()
			})
		})
	})
	settingCard(t, starMark, "首页显示", func() {
		news := ui.NewSignal(!p.appearance.HideNews)
		toggle(news, "宽窗口自动显示游戏资讯").Key("show-news").OnChange(func() { p.appearance.HideNews = !news.Peek(); p.saveAppearance() })
		ui.Text("小窗口可通过标题栏的铃铛查看公告和活动。").Style(s.FontSize(13), s.TextColor(t.TextMuted))
	})
}

func (p *panel) sharedSettings(t *ui.Theme) {
	settingCard(t, iconGear, "通用设置 · 所有区服共用", func() {
		busy := p.cancel != nil || p.launchRequested
		choice := func(label, current string, options []string, save func(int) error) {
			settingLine(label, "", func() {
				value := ui.NewSignal(current)
				p.selectBox(value, options).Style(s.Width(172)).Label(label + "，当前" + current).Disabled(busy).OnChange(func() {
					for i, option := range options {
						if option == value.Peek() {
							if err := save(i); err != nil {
								p.status = "无法保存" + label + "，本次仍可使用。"
							}
							p.publish()
							return
						}
					}
				})
			})
		}
		limits := []int{0, 1, 5, 10, 25, 50}
		var speeds []string
		for _, n := range limits {
			speeds = append(speeds, speedLabel(n))
		}
		choice("下载限速", speedLabel(p.rateLimit), speeds, func(i int) error {
			p.rateLimit = limits[i]
			return os.WriteFile(p.rateFile, []byte(strconv.Itoa(p.rateLimit)), 0600)
		})
		choice("启动方式", launchModeLabel(p.launchMode), []string{launchModeLabel("direct"), launchModeLabel("steam")}, func(i int) error {
			p.launchMode = []string{"direct", "steam"}[i]
			return saveLaunchMode(p.dataDirectory, p.launchMode)
		})
		choice("启动前校验", checkLabel(p.launchCheck), []string{checkLabel(""), checkLabel(remoteCheck), checkLabel(executableCheck)}, func(i int) error {
			p.launchCheck = []string{"", remoteCheck, executableCheck}[i]
			return os.WriteFile(p.checkFile, []byte(p.launchCheck), 0600)
		})
	})
}
