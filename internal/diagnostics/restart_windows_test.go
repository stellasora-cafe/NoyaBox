// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Only synthetic data, with normal Windows user-scoped DPAPI. A pending
// report is never allowed to reach the sender during this test.
func TestProtectedConsentAcrossRestarts(t *testing.T) {
	s := fixture(t)
	endpoint, disclosure := Endpoint, Disclosure
	t.Cleanup(func() { Endpoint, Disclosure = endpoint, disclosure })
	Endpoint, Disclosure = "https://test.invalid", "合成测试"
	dir := t.TempDir()
	run := func(version string, expected bool, f func(*Manager)) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		m := Open(ctx, dir, version, true, func() {})
		defer func() { cancel(); <-m.done }()
		ready, on, _, _ := m.Status()
		if !ready || on != expected {
			t.Fatal("unexpected consent on restart", ready, on)
		}
		if f != nil {
			f(m)
		}
	}
	enable := func(m *Manager) {
		if err := m.Set(true); err != nil {
			t.Fatal(err)
		}
	}
	run(s.Release, false, func(m *Manager) {
		enable(m)
		_, _, epoch, _ := m.Status()
		now := time.Now().Unix()
		m.process(job{s, epoch}, now-1)
		m.process(job{s, epoch}, now)
		_, _, _, items := m.Status()
		if len(items) != 1 || !items[0].Pending {
			t.Fatal("not queued")
		}
	})
	encrypted, err := os.ReadFile(filepath.Join(dir, stateFile))
	if err != nil || bytes.Contains(encrypted, []byte("pending")) || bytes.Contains(encrypted, []byte("test.invalid")) {
		t.Fatal("queue must be protected")
	}
	run(s.Release, true, nil)
	run("v0.0.3", false, func(m *Manager) {
		_, _, _, items := m.Status()
		if len(items) != 1 || items[0].Pending {
			t.Fatal("pre-upgrade report retained")
		}
	})
	run(s.Release, false, enable)
	Disclosure = "合成测试（范围调整）"
	run(s.Release, false, enable)
	marker := read(dir, grantFile, 4096)
	if len(marker) == 0 {
		t.Fatal("missing marker")
	}
	run(s.Release, true, func(m *Manager) {
		if err := m.Set(false); err != nil {
			t.Fatal(err)
		}
	})
	// A stale, restored marker on its own cannot resurrect opted-out state.
	if err := save(dir, grantFile, marker); err != nil {
		t.Fatal(err)
	}
	run(s.Release, false, nil)
}

func TestProtectedLegacyCannotJoinStatistics(t *testing.T) {
	old, notice := Endpoint, Disclosure
	t.Cleanup(func() { Endpoint, Disclosure = old, notice })
	Endpoint, Disclosure = "https://test.invalid", "synthetic"

	for _, previous := range []struct {
		name, version, suffix string
		days                  int64
	}{
		{"prior-summary-only", "1.6/diagnostics-3/ref-1/30d/hardware-3/zip-1", "/diagnosis+statistics", 30},
		{"prior-fault-only", "1.6/diagnostics-3/ref-1/30d/hardware-2/zip-1", "/diagnosis+statistics", 30},
		{"old-encrypted", "1.5/diagnostics-3/ref-1/30d/hardware-2", "/diagnosis+statistics", 30},
		{"old-seven-days", "1.3/diagnostics-3/ref-1", "", 7},
		{"old-diagnosis-only", "1.4/diagnostics-3/ref-1/30d/hardware-1", "/diagnosis", 30},
		{"old-separate-consent", "1.4/diagnostics-3/ref-1/30d/hardware-1", "/diagnosis+statistics", 30},
	} {
		t.Run(previous.name, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Now().Unix()
			original := &Manager{dir: dir, base: Endpoint, secure: protect}
			oldPolicy := strings.Replace(original.policyScope(), Policy, previous.version, 1)
			oldScope := oldPolicy + previous.suffix + "/v0.0.2"
			original.state = persistent{Policy: oldScope, Items: []entry{
				{State: "pending", Created: now, Body: []byte("synthetic")},
				{State: "received", Created: now - 100, Receipt: "synthetic", Origin: Endpoint, RetentionDays: previous.days, Expires: now - 100 + previous.days*day},
			}}
			decisionBytes, _ := json.Marshal(decision{oldPolicy, "enabled", "v0.0.2"})
			if original.persist() != nil || save(dir, grantFile, []byte(oldScope)) != nil || save(dir, decisionFile, decisionBytes) != nil {
				t.Fatal("fixture")
			}
			for i := 0; i < 3; i++ {
				ctx, stop := context.WithCancel(t.Context())
				m := Open(ctx, dir, "v0.0.2", true, func() {})
				_, on, _, items := m.Status()
				if on != (i == 1) || m.ShouldAsk() != (i == 0) || len(items) != 2 || items[0].Pending || !items[1].Deletable {
					stop()
					<-m.Done()
					t.Fatal("legacy purpose or deletion continuity", i)
				}
				if i < 2 && m.Set(i == 0) != nil {
					stop()
					<-m.Done()
					t.Fatal("fresh grant or withdrawal")
				}
				stop()
				<-m.Done()
			}
		})
	}
}

// Use the real Open/Set/Done paths, DPAPI and loopback TLS. Replace the
// hardware reader before granting, never use the runner's actual hardware.
func TestOptInProtectedWindows(t *testing.T) {
	s := fixture(t)
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/hardware" || r.Method != "POST" {
			t.Error("not a sample")
		}
		calls.Add(1)
		w.WriteHeader(503)
	}))
	defer server.Close()
	origin, notice, client := Endpoint, Disclosure, httpClient
	defer func() { Endpoint, Disclosure, httpClient = origin, notice, client }()
	Endpoint, Disclosure, httpClient = server.URL, "synthetic", server.Client()
	dir := t.TempDir()
	for run := 0; run < 3; run++ {
		func() {
			ctx, stop := context.WithCancel(t.Context())
			m := Open(ctx, dir, s.Release, true, func() {})
			defer func() { stop(); <-m.Done() }()
			m.collect = func() object { return probe(s) }
			if _, on, _, items := m.Status(); on != (run == 1) || len(items) > 0 {
				t.Fatal("choice on restart", run)
			}
			switch run {
			case 0:
				if !m.BeginOffer() || calls.Load() != 0 || m.Set(true) != nil {
					t.Fatal("separate opt-in")
				}
				deadline := time.Now().Add(4 * time.Second)
				for calls.Load() == 0 && time.Now().Before(deadline) {
					time.Sleep(5 * time.Millisecond)
				}
			case 1:
				if m.sampleDone != nil || m.Set(false) != nil {
					t.Fatal("unexpected replay on restart")
				}
			case 2:
				if m.Set(true) != nil || m.sampleDone != nil {
					t.Fatal("second submission after re-enable")
				}
			}
		}()
		if calls.Load() != 1 {
			t.Fatal("wrong count", calls.Load())
		}
	}
}
