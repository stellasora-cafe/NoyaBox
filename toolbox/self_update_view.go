// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/stellasora-cafe/noyabox"
	"github.com/stellasora-cafe/noyabox/internal/updatefeed"
	"github.com/stellasora-cafe/noyabox/tracker"
)

type toolboxUpdater struct {
	pendingUpdate                updatefeed.Release
	installingUpdate, restarting bool
}

func releaseBuild() bool {
	return runtime.GOOS == "windows" && runtime.GOARCH == "amd64" && !noyabox.DevBuild && stableTag.MatchString(buildVersion)
}

func (p *panel) updateClient() updateClient {
	return updateClient{client: httpClient, key: updatefeed.PublicKey(), local: currentToolboxVersion(), dir: p.dataDirectory, limiter: &p.limiter}
}

// The resident launcher may stay in the tray for days. Run one check on
// startup after consent, then use the window's context for all later work.
func (p *panel) startToolboxUpdates() {
	if !releaseBuild() {
		return
	}
	c, ctx := p.updateClient(), p.parent
	go func() {
		if exe, err := os.Executable(); err == nil {
			c.finish(exe)
			syncInstalledVersion(c.local)
		}
		timer := time.NewTicker(6 * time.Hour)
		defer timer.Stop()
		for {
			p.render(ctx, func() { p.checkSelfUpdate(false) })
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
	}()
}

func (p *panel) checkSelfUpdate(interactive bool) {
	if p.toolboxChecking || p.installingUpdate || (!interactive && !releaseBuild()) {
		return
	}
	c, ctx := p.updateClient(), p.parent
	report := p.beginReport("check")
	ctx, report.trace = p.reports.Begin(ctx, "check", "", evidence.Patch{})
	evidence.Phase(ctx, "app", "verify_feed")
	var failure error
	c.failure = func(err error) { failure = evidence.Capture(err) }
	p.toolboxChecking = true
	p.toolboxUpdate, p.releaseURL = "工具箱：正在检查…", ""
	p.publish()
	go func() {
		defer evidence.Guard(ctx)
		var r updatefeed.Release
		var status, link string
		if releaseBuild() {
			r, status, link = c.check(ctx, interactive, func(tag string) {
				p.render(ctx, func() { p.toolboxUpdate = "工具箱：正在下载 " + tag + "…" })
			})
		} else {
			status, link = checkToolboxUpdate(ctx, c.local, c.client, toolboxUpdateMirrorURL, toolboxGitHubReleaseURL)
		}
		p.render(ctx, func() {
			if failure != nil {
				report.finish(p, failure, nil)
			} else {
				report.trace.Finish("ok", nil)
			}
			notify := r.Tag != "" && r.Tag != p.pendingUpdate.Tag
			p.pendingUpdate = r
			p.toolboxUpdate, p.releaseURL, p.toolboxChecking = status, link, false
			if interactive || notify {
				p.record("检查工具箱更新", status)
			}
			if notify && r.Tag != p.appearance.SeenUpdate && (!p.window.IsVisible() || p.window.IsMinimized()) {
				n := mygo.NewNotification(mygo.NotificationOptions{Title: noyabox.NameZH + " " + r.Tag + " 已就绪", Body: "打开工具箱，点击「重启更新」即可安装。", Silent: true})
				n.OnClick(p.showWindow)
				_ = n.Show()
			}
		})
	}()
}

func (p *panel) updateBlocked() bool {
	s := p.tracker
	return p.prompt != "" || p.cancel != nil || len(p.transfers) != 0 || p.confirmingWrite || p.launchRequested ||
		p.launchDecision != nil || p.campState.Busy || p.campPrompt.Action != "" ||
		s != nil && (s.busy || s.closing || s.task.State == tracker.TaskRunning || s.modal != "")
}

func (p *panel) installSelfUpdate() {
	if p.installingUpdate || p.pendingUpdate.Tag == "" {
		return
	}
	if p.toolboxChecking || p.updateBlocked() {
		p.alertTitle, p.alertMessage = "暂时无法重启", "请等当前任务结束后再点击「重启更新」。"
		p.publish()
		return
	}
	if !releaseBuild() {
		return
	}
	c, r, ctx := p.updateClient(), p.pendingUpdate, p.parent
	report := p.beginReport("apply")
	ctx, report.trace = p.reports.Begin(ctx, "apply", "", evidence.Patch{})
	evidence.Phase(ctx, "app", "verify_file")
	p.installingUpdate = true
	p.publish()
	go func() {
		defer evidence.Guard(ctx)
		exe, err := os.Executable()
		var swap updateSwap
		if err == nil {
			swap, err = c.prepare(exe, r)
			err = evidence.Capture(err)
		}
		p.render(ctx, func() {
			if swap.staged != "" {
				defer os.Remove(swap.staged)
			}
			if p.updateBlocked() {
				report.trace.Finish("skipped", nil)
				p.installingUpdate = false
				p.alertTitle, p.alertMessage = "暂时无法重启", "请等当前任务结束后再点击「重启更新」。"
				return
			}
			if err == nil {
				evidence.Phase(ctx, "app", "swap")
				err = evidence.Capture(swap.commit())
			}
			if err != nil {
				p.installingUpdate = false
				p.pendingUpdate = updatefeed.Release{}
				p.toolboxUpdate = "工具箱：更新失败，可重新检查更新。"
				report.finish(p, err, nil)
				if p.prompt != "fault" {
					p.alertTitle, p.alertMessage = "更新未完成", "请检查程序目录是否可写，或在「关于」中重新检查更新。"
				}
				return
			}
			report.trace.Finish("ok", nil)
			p.restarting = true
			// Allow the tracker to finish closing before requesting a relaunch.
			// Otherwise its normal close veto would cancel MyGo's relaunch request.
			if p.tracker == nil || !p.tracker.stopBeforeClose() {
				p.relaunchUpdated()
			}
		})
	}()
}

func (p *panel) relaunchUpdated() {
	// Never replay a Steam shortcut's --launch-game on a toolbox restart.
	mygo.App.Relaunch("--data-dir", p.dataDirectory)
}
