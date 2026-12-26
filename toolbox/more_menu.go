// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	iconRefresh  = glyph(`<path d="M20 5v6h-6M4 19v-6h6M20 11a8 8 0 0 0-14-4M4 13a8 8 0 0 0 14 4"/>`)
	iconBrowse   = glyph(`<rect x="3" y="3" width="18" height="18" rx="4"/><path d="M8 16l8-8M9 8h7v7"/>`)
	iconShortcut = glyph(`<rect x="2" y="4" width="20" height="14" rx="2"/><path d="M8 21h8M12 18v3M9 13l6-5M10 8h5v5"/>`)
	iconSteam    = glyph(`<circle cx="16.5" cy="7.5" r="5"/><circle cx="7" cy="17" r="4"/><path d="m4 15 3 2m4 0 8-5M7 13l5-8"/>`)
	iconAdd      = glyph(`<circle cx="12" cy="12" r="9.5"/><path d="M7.5 12h9M12 7.5v9"/>`)
	iconVerify   = glyph(`<path d="M12 2 3.5 5v6q0 7 8.5 11 8.5-4 8.5-11V5ZM8.5 12l2.3 2.3 4.9-5"/>`)
	iconRepair   = glyph(`<path d="M21 6a6 6 0 0 1-7.5 7.5L6 21a2.1 2.1 0 0 1-3-3l7.5-7.5A6 6 0 0 1 18 3l-4 4 3 3Z"/>`)
	iconTrash    = glyph(`<path d="M3 6h18M9 6V3h6v3M5 6l1 13q0 2 2 2h8q2 0 2-2l1-13M10 10v7m4-7v7"/>`)
)

func (p *panel) moreMenu(locked func() bool) {
	trigger := iconButton(iconMore, "更多操作").Key("more").Disabled(locked).Style(controlMotion())
	p.actionPopup(trigger, ui.NewSignal(false), ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 21}, 246, p.moreItems)
}

func (p *panel) moreItems(menu *actionMenu) {
	c := ui.Current()
	// Keep all eleven rows above the dock even at the minimum window height.
	menu.row = s.Height(ui.NewMemo(func() float32 {
		return min(36, 23+max(0, c.Size().Get().Height-launcherMinHeight)/11)
	}))
	unavailable := p.version == "" || p.pending != ""
	menu.item(iconRefresh, "检查更新", p.checking || p.toolboxChecking, func() { p.checkUpdates(true) })
	menu.item(iconFolder, "选择安装目录", false, p.choose)
	menu.item(iconBrowse, "打开游戏目录", !p.folderExists, p.openFolder)
	menu.item(iconShortcut, "创建"+p.regionLabel()+"桌面快捷方式", unavailable, func() { p.run(shortcutGame) })
	menu.item(iconGlobe, "星塔旅人"+p.regionLabel()+"官网", false, func() { _ = mygo.Shell.OpenExternal(p.profile().site) })
	menu.separator()
	menu.item(iconPlay, directGame, unavailable, func() { p.confirmWrite(directGame) })
	menu.item(iconSteam, steamGame, unavailable, func() { p.confirmWrite(steamGame) })
	menu.item(iconAdd, steamRegister, unavailable, func() { p.confirmWrite(steamRegister) })
	menu.separator()
	menu.item(iconVerify, verifyGame, unavailable, func() { p.run(verifyGame) })
	if p.region == regionBili {
		menu.item(iconRepair, biliLauncher, unavailable, p.openBiliLauncher)
		return
	}
	menu.item(iconRepair, repairGame, !p.installed || p.pending != "", func() { p.confirmWrite(repairGame) })
	menu.item(iconTrash, uninstallGame, ui.Untrack(p.signals.uninstallDisabled), func() { p.confirmWrite(uninstallGame) }).Key("more-uninstall")
}
