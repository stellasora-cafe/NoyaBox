// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"strings"
	"time"

	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func (p *panel) reportLimit() string {
	if p.rateLimit == 0 {
		return "off"
	}
	return d.Number(p.rateLimit)
}

// One local check per completed minute, piggybacking on the existing UI
// heartbeat. Only qualifying windows reach Record. Never issue a test request.
func (p *panel) observeNetwork() {
	if p.reports == nil {
		return
	}
	_, on, epoch, _ := p.reports.Status()
	if !on {
		return
	}
	minute, rows := evidence.Traffic.Summary(p.reportLimit(), true)
	if minute <= p.lastMinute {
		return
	}
	p.lastMinute = minute
	for _, s := range rows {
		p.reports.Record(d.Snapshot{Event: d.Event{Kind: d.Pressure, Op: "network", Elapsed: "ge60s"}, Network: []evidence.Stats{s}, Release: currentToolboxVersion(), Installed: installedToolbox()}, epoch)
	}
}
func historyCaption(e d.Event) string {
	switch e.Kind {
	case d.PatchSuccess:
		return "补丁文件已处理"
	case d.PatchRecovered:
		return "补丁已恢复可用"
	case d.PatchWaiting:
		return "等待补丁适配"
	case d.PatchSummary:
		return "补丁检查"
	case d.Traffic:
		return "网络摘要"
	case d.Finish:
		return "操作已完成"
	}
	title, _, _ := strings.Cut(faultTip(e), "。")
	return title
}
func (p *panel) offerBusy() bool {
	return p.installingUpdate || p.toolboxChecking || p.scanning || p.updateBlocked() || p.alertTitle != "" || p.regionsOpen || p.locLoading || p.restarting || p.overlayBusy != nil && p.overlayBusy()
}
func (p *panel) tryOffer() {
	if p.reports == nil || p.checkingPrompt || p.offerBusy() || p.tools || p.diagnostics || p.settingsOpen {
		return
	}
	if crash := p.reports.TakeCrash(); crash != nil {
		p.offerReady = false
		p.current = *crash
		if !p.reports.Preferences().NoPrompt {
			p.selected = *crash
			p.prompt = "fault"
			p.reportChange()
		}
		return
	}
	if p.checkedPrompt && !p.offerReady && (p.offerRetryAt.IsZero() || time.Now().Before(p.offerRetryAt)) {
		return
	}
	if p.offerReady {
		p.offerReady = false
		if p.reports.BeginOffer() {
			p.prompt = "consent"
			p.reportChange()
		}
		return
	}
	p.checkedPrompt = true
	if p.reports.ShouldAsk() {
		p.checkOffer(false)
	}
}
func (p *panel) checkOffer(manual bool) {
	if p.reports == nil || p.checkingPrompt {
		return
	}
	p.checkingPrompt = true
	p.offerRetryAt = time.Time{}
	p.checkedPrompt = true
	p.offerReady = false
	p.notice = ""
	p.reportChange()
	end := func(ready bool) {
		p.checkingPrompt = false
		if ready {
			if manual {
				if p.diagnostics && p.prompt == "" && !p.installingUpdate {
					p.reports.BeginOffer()
					p.prompt = "consent"
				}
			} else {
				p.offerReady = true
				p.tryOffer()
			}
		} else if manual {
			p.notice = "暂时无法开启，仍可导出到本机。"
		} else {
			// Reuse the visible-window heartbeat. No timer or persisted decision
			// on a transient failure, and no periodic probing after this budget.
			delays := [...]time.Duration{6 * time.Second, 30 * time.Second, 2 * time.Minute}
			if p.offerFailures < len(delays) {
				p.offerRetryAt = time.Now().Add(delays[p.offerFailures])
				p.offerFailures++
			}
		}
		p.reportChange()
	}
	if availabilityStub != nil && !useFixtureTransport {
		end(availabilityStub())
		return
	}
	ctx := p.parent
	go func(ctx context.Context) {
		ok := p.reports.Available(ctx)
		p.render(ctx, func() { end(ok) })
	}(ctx)
}

// Non-nil only in synthetic UI tests.
var availabilityStub func() bool
var useFixtureTransport bool
