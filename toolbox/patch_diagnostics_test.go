// SPDX-License-Identifier: MIT
package toolbox

import (
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"github.com/stellasora-cafe/noyabox/jploc"
	"testing"
)

func TestDiagnosticDisabledAndRecovery(t *testing.T) {
	a := evidence.NewPatch("jp", []string{"fonts_builtin"})
	a.Parts = "404"
	a.Manifest = "404"
	a.Lookup = "next_missing"
	s := locSnapshot{region: regionJP, base: jploc.AdaptiveInfo{Game: "3.1.0", Client: "3.0.0", Revision: 2}}
	s.local.Local = jploc.LocalInfo{GameVersion: s.base.Game, ClientVersion: s.base.Client, ResVer: "2704211015"}
	s.probe = jploc.ProbeResult{Status: jploc.ProbeMatch, Remote: jploc.RemoteInfo{GameVersion: s.base.Game, ClientVersion: s.base.Client, ResVer: s.local.Local.ResVer}}
	k, patch, ok := availability(s, a, false)
	if !ok || k != d.PatchBlocked || patch.Reason != "missing_package" {
		t.Fatal(patch)
	}
	for _, state := range []jploc.ProbeStatus{jploc.ProbeMaintenance, jploc.ProbeUpdate} {
		copy := s
		copy.probe.Status = state
		if k, _, ok := availability(copy, a, true); !ok || k != d.PatchWaiting {
			t.Fatal("expected wait")
		}
	}
	s.adaptiveBeside = true
	if k, p, ok := availability(s, a, true); k != d.PatchRecovered || !ok || p.Source != "adjacent" {
		t.Fatal("no recovery")
	}
	if _, _, ok := availability(s, a, false); ok {
		t.Fatal("normal 404")
	}
	s.adaptiveBeside = false
	s.base = jploc.AdaptiveInfo{}
	if k, _, ok := availability(s, a, false); !ok || k != d.PatchWaiting {
		t.Fatal("unpublished release")
	}
}
