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
		v.downloadRegion.Set(p.initialDownload())
	}
	p.regionsOpen = true
	p.publish()
}

func (p *panel) initialDownload() launcherRegion {
	g := p.games()
	if g.current.installTarget() {
		return p.region
	}
	for i, client := range g.clients {
		if !client.local() {
			return launcherRegions[i]
		}
	}
	return p.region
}

func (p *panel) downloadLocked() bool {
	v := p.signals
	return v.locked.Get() || v.games.Get().waiting
}

var openGameFolder = mygo.Dialog.Open

func (p *panel) folderDialog(title, start string, accept func(string) error) {
	if !p.canSwitchRegion() || p.launchRequested {
		return
	}
	ctx := p.regionCtx
	paths, err := openGameFolder(mygo.OpenDialogOptions{Title: title, Parent: p.window, Directory: true, DefaultPath: start})
	if ctx != p.regionCtx || p.window != nil && p.window.IsDestroyed() || !p.canSwitchRegion() || p.launchRequested {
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

func (p *panel) chooseLocation(r launcherRegion) {
	if p.transfers[r] != nil {
		return
	}
	title := "选择" + packageName(r) + "游戏目录或新安装的位置"
	p.folderDialog(title, p.games().client(r).directory, func(path string) error {
		return p.selectLocation(r, path)
	})
}

// Browsing packages only changes the highlighted region. Confirming a folder
// replaces that region's saved path, even before a download has started.
func (p *panel) selectLocation(r launcherRegion, path string) error {
	if !p.canSwitchRegion() || p.launchRequested || !r.valid() {
		return errors.New("当前无法更改游戏目录。")
	}
	dir, err := r.profile().selectedDirectory(path)
	if err != nil {
		return err
	}
	if err := p.transferConflict(r, dir); err != nil {
		return err
	}
	p.switchRegion(r)
	p.useDirectory(dir)
	if v := p.signals; v != nil {
		v.downloadRegion.Set(r)
	}
	if p.games().current.local() {
		return nil
	}
	p.settingsOpen, p.diagnostics, p.regionsOpen = false, false, true
	if v := p.signals; v != nil {
		v.downloadTab.Set(0)
	}
	p.closeTools()
	return nil
}

// Only accept a recognised package. An empty folder is a download destination,
// never a reason to create an entry in the installed-game picker.
func (p *panel) importDirectory(path string) error {
	var match launcherRegion
	var directory string
	for _, r := range launcherRegions {
		dir, err := r.profile().selectedDirectory(path)
		if errors.Is(err, errTwoGlobalInstalls) {
			return err
		}
		if err != nil {
			continue
		}
		local := r.profile().inspectLocal(dir)
		if !local.steam && local.version == "" && local.pending == "" {
			continue
		}
		if match != "" {
			return errors.New("这个文件夹中有多个区服，请直接选择游戏子目录，或用「自动检测」一次关联多个区服。")
		}
		match, directory = r, dir
	}
	if match == "" {
		if steamGlobalPath(path) || steamCommon(filepath.Clean(path)) {
			return errors.New("未找到 Steam 版国际服游戏，请在 Steam 中检查安装后重试。")
		}
		return errors.New("未找到可导入的游戏。请选择包含游戏配置和清单的目录，B服请选择包含 xtlr.exe 的 StellaSora Game 目录。")
	}
	if err := p.transferConflict(match, directory); err != nil {
		return err
	}
	if current := p.games().client(match); current.local() && !sameDirectory(current.directory, directory) {
		return errors.New("已关联" + match.profile().label + "游戏。请在「本机游戏」中选择「更改位置」。")
	}
	if !p.canSwitchRegion() || p.launchRequested {
		return errors.New("当前无法切换游戏。")
	}
	p.switchRegion(match)
	p.useDirectory(directory)
	p.regionsOpen = false
	return nil
}

func sameDirectory(a, b string) bool {
	first, e1 := os.Stat(a)
	second, e2 := os.Stat(b)
	return filepath.Clean(a) == filepath.Clean(b) || e1 == nil && e2 == nil && os.SameFile(first, second)
}

func (v *viewSignals) transferCaption(r launcherRegion) string {
	return v.transferCaptions[slices.Index(launcherRegions[:], r)].Get()
}

func (v *viewSignals) packageStatus(r launcherRegion) string {
	c := v.games.Get().client(r)
	switch {
	case c.transfer != "":
		return v.transferCaption(r)
	case c.running && c.steam:
		return "运行中   ·   " + steamEdition
	case c.running:
		return "运行中   ·   " + c.version
	case c.pending != "":
		return pausedCaption(c.pending)
	case c.steam || c.version != "":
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
				ui.Text(func() string { return v.packageStatus(r) }).Style(s.FontSize(13), s.TextColor(t.TextMuted))
			})
			p.useInstalledGame(r, "use-"+string(r))
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(9), s.Align(s.Center), s.Padding(6, 8, 6, 12), s.Radius(rowRadius)).Material(smoothFill(t.Text.Alpha(.045))).Children(func() {
			symbol(iconFolder, 16, t.TextMuted)
			path := func() string { return info().directory }
			ui.Text(path).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…")).Tooltip(path).Selectable()
			actionButton("更改位置").Key("location-" + string(r)).Label("更改" + r.profile().label + "安装位置").
				Disabled(func() bool { return p.downloadLocked() || info().transfer != "" }).Tooltip("选择已有游戏或新的下载位置").
				OnClick(func() { p.chooseLocation(r) })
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

func (p *panel) downloadFooter(t *ui.Theme) {
	v := p.signals
	ui.Dynamic(func() {
		r := v.downloadRegion.Get()
		info := v.games.Get().client(r)
		choose := func() { p.chooseLocation(r) }
		ui.Row().Style(s.Width(s.Fill), s.Height(76), s.Padding(10, 16), s.Gap(14), s.Align(s.Center), s.Radius(cardRadius), p.slideIn(viewMotion, 0, 9)).Material(smoothFill(t.Surface.Alpha(.75))).Children(func() {
			symbol(iconFolder, 22, t.Text)
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Text(packageName(r)).Style(s.FontWeight(s.Medium), s.FontSize(15))
				dir := info.directory
				if dir == "" {
					dir = "选择游戏的安装位置"
				}
				ui.Text(dir).Style(s.Width(s.Fill), s.TextColor(t.TextMuted), s.FontSize(13), s.SingleLine(true), s.Ellipsis("…")).Tooltip(dir)
			})
			switch {
			case info.transfer != "":
				transfer := p.transfers[r]
				actionButton("暂停").Key("pause-download").Disabled(p.downloadLocked).OnClick(func() {
					if transfer != nil && p.transfers[r] == transfer {
						transfer.cancel()
					}
				})
				p.useInstalledGame(r, "use-game")
			case info.local():
				actionButton("更改位置").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
				p.useInstalledGame(r, "use-game")
			case info.directory == "":
				primaryButton("选择安装目录").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
			default:
				actionButton("更改位置").Key("pick-folder").Disabled(p.downloadLocked).OnClick(choose)
				primaryButton(installGame).Key("install").Disabled(p.downloadLocked).OnClick(func() { p.installSelected(r, info.directory) })
			}
		})
	})
}

// The home card and the catalogue must start the same installation. Recheck
// the exact location shown on the button before allowing a write.
func (p *panel) installSelected(r launcherRegion, directory string) {
	if !p.canSwitchRegion() || p.launchRequested || !r.valid() || p.signals == nil {
		return
	}
	selected := p.region
	if p.regionsOpen {
		selected = p.signals.downloadRegion.Peek()
	}
	current := p.games().client(r)
	if r != selected || !current.installTarget() || current.directory != directory {
		return
	}
	defer p.publish()
	dir, err := r.profile().selectedDirectory(directory)
	if err != nil || !sameDirectory(dir, directory) {
		p.alertTitle, p.alertMessage = "无法安装游戏", "请重新选择有效的安装目录。"
		if err != nil {
			p.alertMessage = err.Error()
		}
		return
	}
	if local := r.profile().inspectLocal(dir); local.installed || local.pending != "" {
		p.alertTitle, p.alertMessage = "请重新选择位置", "这个目录已有游戏或未完成的任务。请选择其他位置，或重新选择此目录以关联游戏。"
		return
	}
	p.switchRegion(r)
	p.regionsOpen = false
	p.run(installGame)
}
