// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
)

// Transfers belong to a package, not to the region currently on screen.
// Only the UI thread reads or updates this state. Workers post results using
// the original pointer so delayed callbacks cannot affect a later download.
type gameTransfer struct {
	region               launcherRegion
	directory, action    string
	cancel               context.CancelFunc
	phase, status, speed string
	fraction             float64
}

func (p *panel) canRunAction() bool {
	return p.canSwitchRegion() && p.transfers[p.region] == nil
}

func (p *panel) transferConflict(r launcherRegion, dir string) error {
	for owner, job := range p.transfers {
		if r == owner || dir != "" && (strings.EqualFold(filepath.Clean(dir), filepath.Clean(job.directory)) || sameDirectory(dir, job.directory)) {
			return errors.New(packageName(owner) + "正在使用该目录，请先暂停任务。")
		}
	}
	return nil
}

func (p *panel) beginTransfer(action string, cancel context.CancelFunc) *gameTransfer {
	if p.transfers == nil {
		p.transfers = make(map[launcherRegion]*gameTransfer)
	}
	t := &gameTransfer{region: p.region, directory: p.directory, action: action, cancel: cancel, status: action + "…"}
	p.transfers[t.region] = t
	// A lookup that started before this write must not restore its old result,
	// even if the job finishes before the lookup does.
	p.regionCache[t.region].locationRevision++
	p.saveLocalState()
	return t
}

// Return true only when the normal foreground completion path still owns
// this exact location. Otherwise update the originating package in place.
func (p *panel) finishTransfer(t *gameTransfer, message string, err error) bool {
	if p.transfers[t.region] != t {
		return false
	}
	delete(p.transfers, t.region)
	if p.region == t.region && p.directory == t.directory {
		return true
	}
	entry := p.regionCache[t.region]
	if entry == nil || entry.local.directory != t.directory {
		return false
	}
	entry.local = t.region.profile().inspectLocal(t.directory)
	switch {
	case errors.Is(err, context.Canceled):
		message = "操作已取消。"
	case err != nil:
		message = err.Error()
		entry.local.status = actionFailureDetail(t.action, err)
		entry.transferNotice = actionNotice{title: packageName(t.region) + " · " + t.action + "中断", detail: entry.local.status}
	default:
		entry.local.status = message
	}
	p.recordRegion(t.region, t.action, message)
	return false
}

// Preserve the close guard while any worker is still writing, even when the
// selected client is idle. Uninstallation must run to completion.
func (p *panel) stopGameActions() bool {
	busy := p.cancel != nil || len(p.transfers) != 0
	for _, t := range p.transfers {
		t.cancel()
	}
	if p.cancel != nil && p.action != uninstallGame {
		p.cancel()
	}
	return busy
}
