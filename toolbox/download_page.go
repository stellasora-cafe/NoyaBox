// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (p *panel) openDownloads() {
	if !p.canSwitchRegion() || p.launchRequested {
		return
	}
	if v := p.signals; v != nil {
		v.downloadTab.Set(0)
		v.download.Set(p.initialDownload())
	}
	p.regionsOpen = true
	p.publish()
}

func (p *panel) initialDownload() downloadDraft {
	for i, client := range p.games().clients {
		if !client.local() {
			return p.downloadDraft(launcherRegions[i])
		}
	}
	return p.downloadDraft(p.region)
}

func (p *panel) downloadLocked() bool {
	v := p.signals
	return v.locked.Get() || v.games.Get().waiting
}

// A draft is local to the download page. Browsing another package never
// changes the active game, last-used region, patch settings or wallpaper.
type downloadDraft struct {
	region    launcherRegion
	directory string
}

func (p *panel) downloadDraft(r launcherRegion) downloadDraft {
	return downloadDraft{r, p.games().client(r).directory}
}

func (p *panel) folderDialog(title, start string, accept func(string) error) {
	if !p.canSwitchRegion() || p.launchRequested {
		return
	}
	ctx := p.regionCtx
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Parent: p.window, Directory: true, DefaultPath: start})
	if ctx != p.regionCtx || p.window.IsDestroyed() || !p.canSwitchRegion() || p.launchRequested {
		return
	}
	if err == nil && len(paths) > 0 {
		err = accept(paths[0])
	}
	if err != nil {
		p.alertTitle, p.alertMessage = title, err.Error()
	}
	p.publish()
}

func (p *panel) importGame() {
	p.folderDialog("导入已有游戏", "", p.importDirectory)
}

// Empty folders are download drafts. Keep the current copy playable until
// the player confirms the download and a new install or resume marker exists.
func (p *panel) chooseLocation(d downloadDraft) {
	title := "选择" + packageName(d.region) + "游戏目录或新安装的位置"
	if d.region == regionBili {
		title = "选择已有的 B服游戏目录"
	}
	p.folderDialog(title, d.directory, func(path string) error {
		return p.selectLocation(d.region, path)
	})
}

func (p *panel) selectLocation(r launcherRegion, path string) error {
	if !p.canSwitchRegion() || p.launchRequested || !slices.Contains(launcherRegions[:], r) {
		return errors.New("当前无法更改游戏目录。")
	}
	dir, err := r.profile().selectedDirectory(path)
	if err != nil {
		return err
	}
	local := r.profile().inspectLocal(dir)
	d := downloadDraft{r, dir}
	if local.installed || local.pending != "" {
		p.switchRegion(r)
		p.useDirectory(dir)
		if p.regionsOpen {
			p.signals.download.Set(d)
		}
		return nil
	}
	p.settingsOpen, p.diagnostics, p.regionsOpen = false, false, true
	p.signals.download.Set(d)
	p.signals.downloadTab.Set(0)
	p.closeTools()
	return nil
}

// Only accept a recognised package. An empty folder is a download destination,
// never a reason to create an entry in the installed-game picker.
func (p *panel) importDirectory(path string) error {
	var match downloadDraft
	for _, r := range launcherRegions {
		dir, err := r.profile().selectedDirectory(path)
		if err != nil {
			continue
		}
		local := r.profile().inspectLocal(dir)
		if local.version == "" && local.pending == "" {
			continue
		}
		if match.region != "" {
			return errors.New("这个文件夹中有多个区服，请直接选择游戏子目录，或用「自动检测」一次关联多个区服。")
		}
		match = downloadDraft{r, dir}
	}
	if match.region == "" {
		return errors.New("未找到可导入的游戏。请选择包含游戏配置和清单的目录，B服请选择包含 xtlr.exe 的 StellaSora Game 目录。")
	}
	if current := p.games().client(match.region); current.local() && !sameDirectory(current.directory, match.directory) {
		return errors.New("已关联" + match.region.profile().label + "游戏。请在「本机游戏」中选择「更改位置」。")
	}
	if !p.canSwitchRegion() || p.launchRequested {
		return errors.New("当前无法切换游戏。")
	}
	p.switchRegion(match.region)
	p.useDirectory(match.directory)
	p.regionsOpen = false
	return nil
}

func sameDirectory(a, b string) bool {
	first, e1 := os.Stat(a)
	second, e2 := os.Stat(b)
	return filepath.Clean(a) == filepath.Clean(b) || e1 == nil && e2 == nil && os.SameFile(first, second)
}

func packageStatus(c clientInfo) string {
	switch {
	case c.running:
		return "运行中   ·   " + c.version
	case c.pending != "":
		return pausedCaption(c.pending)
	case c.version != "":
		return versionLine(c)
	case c.installed:
		return "待修复"
	case c.latest != "":
		return "可安装 " + c.latest
	}
	return "可下载"
}

func packageName(r launcherRegion) string {
	if r == regionCN {
		return "国服 · 官服"
	}
	if r == regionBili {
		return "国服 · B服"
	}
	return r.profile().label
}

func (p *panel) installedGames() {
	v := p.signals
	installed := ui.NewMemoFunc(func() []launcherRegion {
		var regions []launcherRegion
		for i, client := range v.games.Get().clients {
			if client.local() {
				regions = append(regions, launcherRegions[i])
			}
		}
		return regions
	}, slices.Equal[[]launcherRegion])
	ui.Show(func() bool { return len(installed.Get()) == 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(14)).Children(func() {
			ui.Box().Style(s.Width(78), s.Height(78)).Draw(drawBadge)
			sectionTitle("尚未安装游戏")
			actionButton("选择区服").Key("browse-games").OnClick(func() { v.downloadTab.Set(0) })
		})
	}, func() {
		ui.ScrollView().Key("installed-list").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(1, 4, 12, 1), s.Gap(12)).Children(func() {
				ui.For(installed.Get, func(r launcherRegion) launcherRegion { return r }, p.installedCard)
			})
		})
	})
}

func (p *panel) installedCard(r launcherRegion) {
	t, v := p.skin(), p.signals
	info := func() clientInfo { return v.games.Get().client(r) }
	card().Style(s.Width(s.Fill), s.Padding(16, 18)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(46), s.Height(46)).Draw(drawBadge)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				sectionTitle(packageName(r))
				ui.Text(func() string { return packageStatus(info()) }).Style(s.FontSize(13), s.TextColor(t.TextMuted))
			})
			p.useInstalledGame(r, "use-"+string(r))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(9), s.Align(s.Center), s.Padding(6, 8, 6, 12), s.Radius(rowRadius)).Material(smoothFill(t.Text.Alpha(.045))).Children(func() {
			symbol(iconFolder, 16, t.TextMuted)
			path := func() string { return info().directory }
			ui.Text(path).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…")).Tooltip(path).Selectable()
			actionButton("更改位置").Key("location-" + string(r)).Label("更改" + r.profile().label + "安装位置").
				Disabled(p.downloadLocked).Tooltip("选择已有游戏或新的下载位置").
				OnClick(func() { p.chooseLocation(p.downloadDraft(r)) })
		})
	})
}

func (p *panel) useInstalledGame(r launcherRegion, key string) {
	ui.Dynamic(func() {
		title := "切换到" + r.profile().label
		if r == p.signals.region.Get() {
			title = "返回游戏"
		}
		primaryButton(title).Key(key).Disabled(p.downloadLocked).OnClick(func() {
			if !p.canSwitchRegion() || p.launchRequested || !p.games().client(r).local() {
				return
			}
			p.regionsOpen = false
			p.selectLocalGame(r, false)
		})
	})
}

func (p *panel) downloadFooter(t *ui.Theme, draft *ui.Signal[downloadDraft]) {
	v := p.signals
	ui.Dynamic(func() {
		d := draft.Get()
		info := v.games.Get().client(d.region)
		label := packageName(d.region)
		choose := func() { p.chooseLocation(d) }
		current := info.local() && (d.directory == "" || d.directory == info.directory)
		if info.local() && !current {
			label += " · 新副本"
		}
		ui.Row().Style(s.Width(s.Fill), s.Height(76), s.Padding(10, 16), s.Gap(14), s.Align(s.Center), s.Radius(cardRadius), p.slideIn(viewMotion, 0, 9)).Material(smoothFill(t.Surface.Alpha(.75))).Children(func() {
			symbol(iconFolder, 22, t.Text)
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(label).Style(s.FontWeight(s.Medium), s.FontSize(15))
				dir := d.directory
				if current {
					dir = info.directory
				}
				if d.region == regionBili && !current {
					dir = "使用哔哩哔哩启动器安装，安装后可自动检测"
				} else if dir == "" {
					dir = "选择游戏的安装位置"
				}
				ui.Text(dir).Style(s.Width(s.Fill), s.TextColor(t.TextMuted), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…")).Tooltip(dir)
			})
			switch {
			case current:
				actionButton("更改位置").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
				p.useInstalledGame(d.region, "use-game")
			case d.region == regionBili:
				actionButton("选择已有目录").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
				primaryButton("前往下载").Key("bili-download").Disabled(p.downloadLocked).OnClick(func() {
					if err := mygo.Shell.OpenExternal(biliProfile.site); err != nil {
						p.alertTitle, p.alertMessage = "无法打开下载页", err.Error()
						p.publish()
					}
				})
			case d.directory == "":
				primaryButton("选择安装目录").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
			default:
				if info.local() {
					actionButton("取消").Key("discard-location").OnClick(func() { draft.Set(p.downloadDraft(d.region)) })
				}
				actionButton("更改位置").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
				primaryButton(installGame).Key("install").Disabled(p.downloadLocked).OnClick(func() { p.installDraft(d) })
			}
		})
	})
}

func (p *panel) installDraft(d downloadDraft) {
	if !p.canSwitchRegion() || p.launchRequested || !p.regionsOpen || p.signals == nil || p.signals.download.Peek() != d {
		return
	}
	if !d.region.valid() || d.region.profile().api == "" {
		return
	}
	defer p.publish()
	dir, err := d.region.profile().selectedDirectory(d.directory)
	if err != nil || !sameDirectory(dir, d.directory) {
		p.alertTitle, p.alertMessage = "无法安装游戏", "请重新选择有效的安装目录。"
		if err != nil {
			p.alertMessage = err.Error()
		}
		return
	}
	// Reinspect before committing. An installation that appeared while the
	// picker was open must never be overwritten or resumed implicitly.
	local := d.region.profile().inspectLocal(dir)
	current := p.games().client(d.region)
	if local.installed || local.pending != "" || current.local() && sameDirectory(current.directory, dir) {
		p.alertTitle, p.alertMessage = "请重新选择位置", "这个目录已有游戏或未完成的任务。请选择其他位置，或重新选择此目录以关联游戏。"
		return
	}
	p.switchRegion(d.region)
	if !current.local() {
		p.useDirectory(dir)
	}
	p.regionsOpen = false
	p.runAt(installGame, "", dir)
}

func (p *panel) finishCopy(directory string) {
	local := p.profile().inspectLocal(directory)
	if local.version != "" || local.pending == installGame {
		p.useDirectory(directory)
		return
	}
	p.refresh()
}
