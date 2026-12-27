// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"maps"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep dismissals per archive for this window's lifetime. Switching pages or
// receiving a fresh sync snapshot must not reopen a dismissed guide.
func (v *viewSignals) hideGuide(key string, hidden bool) {
	next := maps.Clone(v.hiddenGuides.Peek())
	if hidden {
		next[key] = true
	} else {
		delete(next, key)
	}
	v.hiddenGuides.Set(next)
}

func (p *panel) trackerGuideTarget() string {
	v, a := p.signals, p.tracker
	if a == nil || !v.nav.Get().ready {
		return ""
	}
	app := v.engine.Get().app
	if a.campLabel != "" {
		for _, row := range v.campState.Get().Cards {
			if row.Mirror == a.output && (row.WaitingHistory || app.Summary.Pulls == 0) {
				return "camp:" + row.ID
			}
		}
	}
	if app.Summary.Pulls == 0 {
		return a.output + "/" + app.ActiveAccount
	}
	return ""
}

func (p *panel) trackerGuideAction() {
	v := p.signals
	ui.Show(func() bool { return v.hiddenGuides.Get()[p.trackerGuideTarget()] }, func() {
		actionButton("查看指引").Key("show-history-guide").Style(p.slideIn(pageMotion, 0, -4)).
			OnClick(func() { v.hideGuide(p.trackerGuideTarget(), false) })
	})
}

// The four steps describe controls in the game. Keep them separate from the
// launcher's actions, particularly in the read-only Camp archive.
func historyGuide(automatic bool, closeKey string, dismiss func()) {
	t := ui.Untrack(ui.Current().Theme)
	pal := paletteOf(t)
	ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(13, 16), s.Radius(rowRadius)).Material(smoothFill(pal.sunken)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			symbol(iconRecords, 16, t.Text)
			sectionTitle("在游戏中加载招募记录")
			ui.Spacer()
			iconButton(iconClose, "关闭指引").Key(closeKey).Style(s.Width(26), s.Height(26), s.Radius(13)).OnClick(dismiss)
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			for i, step := range [][2]string{
				{"招募", "主界面右下方"},
				{"保底详情", "卡池页底部"},
				{"招募记录", "弹窗左下角"},
				{"切换卡池", "左上角下拉菜单"},
			} {
				if i > 0 {
					symbol(iconNext, 15, t.TextMuted)
				}
				ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Box().Style(s.Width(23), s.Height(23), s.NoShrink(true), s.Radius(12), s.Background(t.Accent), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(strconv.Itoa(i+1)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(t.AccentText))
					})
					ui.Column().Style(s.MinWidth(0), s.Grow(1), s.Gap(2)).Children(func() {
						ui.Text(step[0]).Style(s.FontSize(14), s.FontWeight(s.Bold))
						ui.Text(step[1]).Style(s.Width(s.Fill), s.TextColor(t.TextMuted), s.FontSize(12))
					})
				})
			}
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			ui.Text("依次查看旅人常驻、秘纹常驻、秘纹限时、旅人限时。等当前列表显示后再切换。").Style(s.Width(s.Fill), s.FontSize(13))
			next := "回到工具箱，选择游戏进程并点击「抓取记录」。"
			if automatic {
				next = "绑定后，工具箱会自动同步已加载的记录，也可以在旅人营地设置中点「立即同步」。"
			}
			ui.Text(next).Style(s.Width(s.Fill), s.FontSize(13), s.TextColor(t.TextMuted))
		})
	})
}
