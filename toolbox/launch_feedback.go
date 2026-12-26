// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A successful process handoff can precede the first process sample. Keep
// that acknowledgement bound to its own installation, including on a switch.
type launchReceipt struct {
	region    launcherRegion
	directory string
}

type actionNotice struct {
	title, detail string
}

func startsGame(action string) bool {
	return action == launchGameAction || action == confirmPatchAction
}

func (p *panel) actionOutcome(action string, err error) {
	p.outcome = actionNotice{}
	switch {
	case errors.Is(err, context.Canceled), p.launchDecision != nil, p.modified, p.alertTitle != "":
		return
	case err != nil:
		title := "没能完成" + action
		switch {
		case startsGame(action):
			title = "游戏未能启动"
		case action == installGame || action == updateGame:
			title = "下载中断了"
		case action == repairGame:
			title = "修复未完成"
		case action == discardDownload:
			title = "未能清除下载"
		case isLocAction(action):
			title = "补丁未能应用"
		}
		p.outcome = actionNotice{title, err.Error()}
	case startsGame(action):
		p.receipt = launchReceipt{p.region, p.directory}
		if p.status != "" {
			p.outcome = actionNotice{"启动提醒", p.status}
		}
	case action == verifyGame:
		p.outcome = actionNotice{"校验完成", p.status}
	case action == shortcutGame:
		p.outcome = actionNotice{title: "快捷方式已添加到桌面"}
	case action == steamRegister:
		p.outcome = actionNotice{"Steam 快捷方式已更新", p.status}
	case action == updateGame:
		p.outcome = actionNotice{"更新完成", p.status}
	case action == uninstallGame:
		p.outcome = actionNotice{"游戏已卸载", p.status}
	case action == discardDownload:
		p.outcome = actionNotice{title: "已清除未完成的下载"}
	}
}

func (p *panel) watchFeedback(v *viewSignals) {
	c := ui.Current()
	var release, dismiss func()
	ui.Watch(v.receipt.Get, func(next, prev launchReceipt) {
		if release != nil {
			release()
		}
		if next.directory == "" {
			return
		}
		release = c.After(3200*time.Millisecond, func() {
			if p.signals == v && p.receipt == next {
				p.receipt = launchReceipt{}
				p.publish()
			}
		})
	})
	ui.Watch(v.outcome.Get, func(next, prev actionNotice) {
		if dismiss != nil {
			dismiss()
		}
		if next.title == "" {
			return
		}
		dismiss = c.After(7*time.Second, func() {
			if p.signals == v && p.outcome == next {
				p.outcome = actionNotice{}
				p.publish()
			}
		})
	})
	ui.OnCleanup(func() {
		if release != nil {
			release()
		}
		if dismiss != nil {
			dismiss()
		}
	})
}

// Keep diagnostics and detailed messages out of the launch surface.
func (p *panel) actionNoticeView(t *ui.Theme) {
	v := p.signals
	ui.Dynamic(func() {
		n := v.outcome.Get()
		if n.title == "" {
			return
		}
		ui.Row().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(toolbarHeight+16), s.Justify(s.Center), s.Origin(.5, 0), p.popupMotion(ui.SideBottom)).Children(func() {
			ui.Row().Style(s.Padding(6, 8, 6, 18), s.Gap(10), s.Radius(15), s.Align(s.Center), floatShadow()).Material(popupGlass(t, .55)).Children(func() {
				ui.Text(n.title).Style(s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(t.Text))
				if n.detail != "" {
					actionButton("查看详情").Key("notice-detail").OnClick(func() {
						p.alertTitle, p.alertMessage = n.title, n.detail
						p.outcome = actionNotice{}
						p.publish()
					})
				}
				iconButton(iconClose, "收起提醒").OnClick(func() { p.outcome = actionNotice{}; p.publish() })
			})
		})
	})
}
