// SPDX-License-Identifier: MIT
package toolbox

import (
	"fmt"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"github.com/stellasora-cafe/noyabox/jploc"
	"time"
)

type repairObservation struct {
	region      launcherRegion
	dir, result string // Only used for an in-memory equality check.
	at          time.Time
}

func observeBuilds(a *evidence.Patch, l jploc.LocalInfo, r jploc.ProbeResult) {
	a.Local = evidence.Public(l.GameVersion, l.ClientVersion, l.ResVer)
	a.Remote = evidence.Public(r.Remote.GameVersion, r.Remote.ClientVersion, r.Remote.ResVer)
	switch r.Status {
	case jploc.ProbeMatch, jploc.ProbeMaintenance, jploc.ProbeUpdate:
		a.Probe = string(r.Status)
	}
}
func observeBase(a *evidence.Patch, b jploc.AdaptiveInfo) {
	a.Package = evidence.Public(b.Game, b.Client, b.Baseline)
	a.Revision = b.Revision
}

// Return a local diagnostic only for a real lookup, or recovery of the
// same installation. A missing next manifest is a normal end-of-chain.
func availability(s locSnapshot, a evidence.Patch, wasBlocked bool) (d.Kind, evidence.Patch, bool) {
	observeBuilds(&a, s.local.Local, s.probe)
	observeBase(&a, s.base)
	a.Hotfix = min(65535, max(0, s.hotfix))
	a.Stage = "availability"
	ready := s.adaptive || s.adaptiveBeside || s.adaptiveOnline
	switch {
	case s.adaptive:
		a.Source = "cache"
	case s.adaptiveBeside:
		a.Source = "adjacent"
	case s.adaptiveOnline:
		a.Source = "online"
	case s.base.Game == "" && s.latest.ReleaseID != "" && staticPatchMatches(s.local.Local, s.latest, s.probe) && s.baseErr == nil:
		ready = true
		a.Source = "static"
		a.Package = evidence.Public(s.latest.GameVersion, "", s.latest.ResVer)
	}
	switch {
	case s.probe.Status == jploc.ProbeMaintenance:
		a.Reason = "maintenance"
		return d.PatchWaiting, a, true
	case s.probe.Status == jploc.ProbeUpdate:
		a.Reason = "waiting_update"
		return d.PatchWaiting, a, true
	case a.Selected == 0:
		a.Reason = "no_modules"
		return d.PatchWaiting, a, true
	case s.localErr != nil:
		a.Reason = "read_failed"
	case s.baseErr != nil:
		if a.Reason != "signature" && a.Reason != "mismatch" && a.Reason != "invalid_manifest" {
			a.Reason = "lookup"
		}
	case ready && (s.base.Game == "" || s.base.Matches(s.local.Local)):
		if s.hotfixErr != nil {
			a.Reason = "hotfix_failed"
			return d.PatchSummary, a, true
		}
		a.Reason = "none"
		a.After = "pass"
		return d.PatchRecovered, a, wasBlocked
	case s.base.Game == "" && s.remoteErr == nil:
		a.Reason = "unpublished"
		return d.PatchWaiting, a, true
	case s.base.Game == "":
		a.Reason = "unavailable"
	case a.Parts == "404":
		a.Reason = "missing_package"
	case a.Parts == "2xx":
		a.Reason = "bad_length"
	default:
		a.Reason = "unavailable"
	}
	a.After = "fail"
	if a.Blocked() {
		return d.PatchBlocked, a, true
	}
	return d.PatchSummary, a, true
}
func (p *panel) recordAvailability(s locSnapshot, a evidence.Patch, grant uint64, started time.Time) {
	if p.reports == nil || s.dir == "" || p.pending != "" || !p.canRunAction() {
		return
	}
	k, a, ok := availability(s, a, p.blocked[s.region] == s.dir)
	if !ok {
		return
	}
	if p.blocked == nil {
		p.blocked = make(map[launcherRegion]string)
	}
	if k == d.PatchRecovered {
		delete(p.blocked, s.region)
	} else if a.After == "fail" {
		p.blocked[s.region] = s.dir
	}
	e := d.Event{Op: "status", Region: string(s.region), Kind: k, Elapsed: d.Duration(time.Since(started)), Patch: &a}
	if !e.Valid() {
		return
	}
	snap := d.Snapshot{Event: e, Release: currentToolboxVersion(), Installed: installedToolbox()}
	if k == d.PatchBlocked || k == d.PatchSummary {
		snap.Identify()
	}
	if p.current.Event.Local == "" {
		p.current = snap
	}
	p.reports.Record(snap, grant)
}
func patchSummary(e d.Event) string {
	a := e.Patch
	if a == nil {
		return ""
	}
	c := a.Counts
	return fmt.Sprintf("\n候选 %d，缺失 %d，已有 %d，写入 %d，还原 %d。\n仅核对文件，游戏画面请在游戏内确认。", c.Candidates, c.Missing, c.Present, c.Written, c.Restored)
}

func waitingPatch(a evidence.Patch) bool {
	switch a.Reason {
	case "waiting_update", "unpublished", "maintenance", "no_modules", "preload":
		return true
	}
	return a.Stage == "version" && a.Reason == "mismatch" && (a.Probe == "maintenance" || a.Probe == "update")
}
