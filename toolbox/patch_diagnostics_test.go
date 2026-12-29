// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"net"
	"net/url"
	"os"
	"syscall"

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

func TestDiagnosticPatchWriteVersusOffline(t *testing.T) {
	p := dashboardPanel(t)
	p.region = regionCN
	p.reports = &d.Manager{}
	for _, c := range []struct {
		err  error
		want d.Kind
	}{
		{&os.PathError{Op: "rename", Path: "LEAK_CANARY", Err: syscall.Errno(32)}, d.PatchFailure},
		{&os.PathError{Op: "open", Path: "LEAK_CANARY", Err: syscall.Errno(5)}, d.PatchFailure},
		{&url.Error{Op: "Get", URL: "https://test.invalid/CANARY", Err: syscall.Errno(32)}, d.PatchSummary},
		{&net.DNSError{Name: "CANARY"}, d.PatchSummary},
		{context.DeadlineExceeded, d.PatchSummary},
	} {
		op := p.beginReport(locInstall)
		ctx, trace := evidence.Track(t.Context(), evidence.NewPatch("cn", []string{"standing"}))
		op.trace = trace
		evidence.Mark(ctx, "write", "write_failed")
		failure := evidence.WrapFailure(ctx, c.err)
		evidence.Mark(ctx, "restore", "no_backup")
		op.finish(p, failure, nil)
		e := p.current.Event
		if e.Kind != c.want || e.Patch == nil || e.Patch.Stage != "write" || !e.Valid() {
			t.Fatal("unexpected patch classification", e)
		}
	}
}
