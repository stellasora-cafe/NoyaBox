// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func casesV3() []Snapshot {
	a := evidence.NewPatch("jp", []string{"core_text"})
	a.Local = evidence.Public("3.1.2", "3.0.0", "2704211015")
	a.Remote = a.Local
	a.Package = a.Local
	a.Probe = "match"
	a.Revision = 3
	a.Manifest = "404"
	a.Lookup = "next_missing"
	a.Parts = "404"
	a.Stage = "availability"
	a.Reason = "missing_package"
	a.After = "fail"
	b := evidence.NewPatch("cn", []string{"avg", "live2d"})
	b.Local = a.Local
	b.Remote = a.Remote
	b.Package = a.Package
	b.Stage = "original"
	b.Reason = "no_backup"
	b.Before = "fail"
	b.Repair = "pass"
	b.Count(2, 0, 16)
	b.Count(5, 1, 2)
	net := evidence.Stats{Category: "artwork", Limit: "5", Peak: 4, Requests: 8, Bytes: 20 << 20, HTTP: [7]int{5, 0, 0, 0, 0, 1}, Failures: [4]int{1, 0, 1, 0}, Duration: "ge15s", Rate: "lt5m"}
	return []Snapshot{
		{Event: Event{Kind: PatchBlocked, Op: "status", Region: "jp", Elapsed: "b1_5s", Patch: &a}},
		{Event: Event{Kind: PatchFailure, Op: "patch", Region: "cn", Elapsed: "b1_5s", Patch: &b}},
		{Event: Event{Kind: Pressure, Op: "network", Elapsed: "ge60s"}, Network: []evidence.Stats{net}},
	}
}
func TestSyntheticExtended(t *testing.T) {
	fixture(t)
	for _, s := range casesV3() {
		s.Release = "v0.0.2"
		b, err := s.make(true, "", true, 2)
		if err != nil {
			t.Fatal(err, s.Event)
		}
		raw, err := b.ZIP()
		if err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("NOYABOX_CONTRACT_DIR"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, s.Event.Kind.Rule().Family+".zip"), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if s.Event.Patch != nil {
			s.Event.Patch.Local.Game = "LEAK_CANARY"
			if _, err := s.Manual("", false); err == nil {
				t.Fatal("free text")
			}
		} else {
			s.Network[0].Category = "unknown?token=CANARY"
			if _, err := s.make(true, "", true, 2); err == nil {
				t.Fatal("free text")
			}
		}
	}
}
func TestPersistentBlockRecoveryAndThrottle(t *testing.T) {
	fixture(t)
	for _, s := range casesV3() {
		m := &Manager{dir: t.TempDir(), base: "https://fixture.invalid", release: "v0.0.2", ctx: t.Context(), secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }}
		if err := m.Set(true); err != nil {
			t.Fatal(err)
		}
		now := time.Now().Unix()
		m.process(job{s, 1}, now)
		if s.Event.Kind == PatchBlocked {
			m.process(job{s, 1}, now+10)
			recovered := s
			recovered.Event.Kind = PatchRecovered
			m.process(job{recovered, 1}, now+20)
			m.process(job{s, 1}, now+70)
		}
		if s.Event.Kind == PatchFailure {
			success := s
			success.Event.Kind = PatchSuccess
			a := *s.Event.Patch
			a.Reason = "none"
			success.Event.Patch = &a
			m.process(job{success, 1}, now+20)
			m.process(job{s, 1}, now+70)
		}
		if len(m.state.Items) != 0 {
			t.Fatal("early report")
		}
		m.process(job{s, 1}, now+140)
		m.process(job{s, 1}, now+215)
		if len(m.state.Items) != 1 {
			t.Fatal("missing report or duplicate", s.Event)
		}
		if err := m.Set(false); err != nil || m.state.Items[0].Body != nil {
			t.Fatal("withdrawal")
		}
	}
}
func TestOfferGate(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != "HEAD" || r.URL.RequestURI() != "/v2/availability" || r.ContentLength != 0 || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected data")
		}
		w.Header().Set("Noyabox-Report-Schema", "4")
		w.Header().Set("Noyabox-Report-Policy", "7")
		w.Header().Set("Noyabox-Daily-Log", "1")
		w.Header().Set("Noyabox-Policy", "6")
		w.Header().Set("Noyabox-Storage-Format", "zip-1")
		w.Header().Set("Noyabox-Retention-Days", "30")
		w.Header().Set("Noyabox-Hardware", "3")
		w.Header().Set("Noyabox-Reference", "1")
		w.Header().Set("Noyabox-Release", "v0.0.2")
		w.WriteHeader(204)
	}))
	defer server.Close()
	m := &Manager{dir: t.TempDir(), release: "v0.0.2"}
	if m.ShouldAsk() || m.Available(context.Background()) {
		t.Fatal("unconfigured")
	}
	m.base = server.URL
	if !m.Available(t.Context()) || !m.BeginOffer() || m.ShouldAsk() || m.on {
		t.Fatal("once")
	}
	m.release = "v0.0.3"
	if m.Available(t.Context()) || m.ShouldAsk() {
		t.Fatal("release mismatch or repeated prompt")
	}
	server.Close()
	if m.Available(t.Context()) || requests != 2 {
		t.Fatal("offline")
	}
}
func TestManualModuleOnly(t *testing.T) {
	s := casesV3()[1]
	s.Event.Kind = PatchSuccess
	s.Event.Patch.Reason = "unchanged"
	s.Event.Patch.Count(2, 2, 16)
	b, err := s.Manual("", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.Preview(), "unchanged") {
		t.Fatal("missing result")
	}
	if _, err := s.make(true, "", true, 2); err == nil {
		t.Fatal("success uploaded")
	}
	raw, _ := json.Marshal(b)
	if bytes.Contains(raw, []byte("CANARY")) {
		t.Fatal("leak")
	}
}
