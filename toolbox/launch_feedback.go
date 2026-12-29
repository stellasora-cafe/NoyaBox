// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"io/fs"
	"syscall"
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

// actionHint is limited to authored messages and counts, never OS or server text.
type actionHint string

func (h actionHint) Error() string { return string(h) }

func actionFailureDetail(action string, err error) string {
	var hint actionHint
	var failure diagnosed
	if errors.As(err, &failure) {
		switch failure.kind {
		case kindReadback:
			return "下载的文件校验失败，请重新下载。"
		case kindRange:
			return "无法继续下载，请检查网络后重试。"
		}
	}
	switch {
	case errors.As(err, &hint):
		return string(hint)
	case errors.Is(err, errInstallResidue):
		return errInstallResidue.Error()
	case transportFailure(err):
		return "请检查网络连接后重试。"
	case errors.Is(err, syscall.Errno(112)):
		return "磁盘空间不足，请腾出空间后重试。"
	case errors.Is(err, syscall.Errno(32)):
		return "文件正被占用，请关闭使用它的程序后重试。"
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.Errno(5)):
		return "文件访问被拒绝，请检查文件夹权限后重试。"
	case action == steamRegister:
		return "请登录一次 Steam，完全退出后再试。"
	case action == shortcutGame:
		return "请检查桌面文件夹的写入权限后重试。"
	case startsGame(action), action == verifyGame:
		return "请检查游戏目录，必要时修复游戏。"
	case isLocAction(action):
		return "请核对游戏版本和补丁状态后重试。"
	case action == uninstallGame, action == discardDownload:
		return "请关闭游戏，检查安装目录后重试。"
	default:
		return "请检查安装目录和网络连接后重试。"
	}
}

func (p *panel) actionOutcome(action string, err error) {
	p.outcome = actionNotice{}
	if errors.Is(err, context.Canceled) || p.launchDecision != nil || p.modified {
		return
	}
	if err != nil {
		p.status = actionFailureDetail(action, err)
	}
	if p.alertTitle != "" {
		return
	}
	switch {
	case err != nil:
		title := "没能完成" + action
		switch {
		case startsGame(action):
			title = "游戏未能启动"
		case action == installGame || action == updateGame:
			title = "下载中断了"
		case action == repairGame:
			title = "修复未完成"
		case action == verifyGame:
			title = "游戏文件校验异常"
		case action == steamRegister:
			title = "Steam 快捷方式更新失败"
		case action == shortcutGame:
			title = "桌面快捷方式创建失败"
		case action == uninstallGame:
			title = "游戏卸载未完成"
		case action == discardDownload:
			title = "未能清除下载"
		case isLocAction(action):
			title = "补丁未能应用"
		}
		p.outcome = actionNotice{title, p.status}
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
