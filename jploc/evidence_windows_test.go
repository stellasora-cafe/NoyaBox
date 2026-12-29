// SPDX-License-Identifier: MIT
package jploc

import (
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPatchModuleEvidence(t *testing.T) {
	dir := cnGame(t)
	src, _ := cnPackage(t, dir)
	ids := []string{"avg", "live2d"}
	manager := NewManagerWithProfile(t.TempDir(), CNUncensorProfile())
	apply := func() (evidence.Patch, error) {
		ctx, trace := evidence.Track(t.Context(), evidence.NewPatch("cn", ids))
		_, err := manager.Apply(ctx, ApplyRequest{dir, src, ids})
		return trace.Snapshot(), err
	}
	p, err := apply()
	must(t, err)
	if p.Selected != 36 || p.Targets != 36 || p.Counts.Written != 2 || p.Modules[2][3] != 1 || p.Modules[5][3] != 1 {
		t.Fatal(p)
	}
	p, err = apply()
	must(t, err)
	if p.Counts.Present != 2 || p.Counts.Written != 0 || p.Reason != "unchanged" {
		t.Fatal(p)
	}
	put(t, dir, "xtlr_Data/avg.unity3d", "synthetic modification")
	p, err = apply()
	if err == nil || p.Stage != "original" || p.Reason != "changed_original" || !p.Failed() || p.Counts.Written != 0 {
		t.Fatal(p)
	}
}
func TestAdaptiveEvidence(t *testing.T) {
	root := t.TempDir()
	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer server.Close()
	m, key, r, l := baseFixture(t, JPProfile())
	m.RemoteClient.BaseURL = server.URL
	testBaseStage(t, root, r, key)
	ctx, trace := evidence.Track(t.Context(), evidence.NewPatch("jp", []string{"core_text"}))
	chosen, err := m.SelectAdaptive(ctx, l, ProbeResult{})
	must(t, err)
	if chosen == nil || chosen.AdaptiveOnline(ctx) {
		t.Fatal("missing parts")
	}
	a := trace.Snapshot()
	if a.Manifest != "404" || a.Lookup != "next_missing" || a.Parts != "404" {
		t.Fatal(a)
	}
	put(t, root, "packages/"+r.Resources.SHA256+".part0", "data")
	put(t, root, "packages/"+r.Runtime.SHA256+".part0", "runtime")
	if !chosen.AdaptiveOnline(ctx) || trace.Snapshot().Parts != "2xx" {
		t.Fatal("part availability", trace.Snapshot())
	}
	r.Revision++
	put(t, root, "packages/"+r.Filename(), "{}")
	if _, err = m.SelectAdaptive(ctx, l, ProbeResult{}); err == nil || trace.Snapshot().Lookup != "signature" {
		t.Fatal("invalid signature")
	}
}
