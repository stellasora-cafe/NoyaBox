// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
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
	dir := t.TempDir()
	now := time.Now().Unix()
	oldScope := "1.3/diagnostics-3/ref-1/legacy/v0.0.2"
	original := &Manager{dir: dir, secure: protect, state: persistent{Policy: oldScope, Items: []entry{
		{State: "pending", Created: now, Body: []byte("synthetic")},
		{State: "received", Created: now - 100, Receipt: "synthetic", Origin: Endpoint, Expires: now - 100 + 7*day},
	}}}
	if original.persist() != nil || save(dir, grantFile, []byte(oldScope)) != nil {
		t.Fatal("fixture")
	}
	for i := 0; i < 3; i++ {
		ctx, stop := context.WithCancel(t.Context())
		m := Open(ctx, dir, "v0.0.2", true, func() {})
		_, on, _, items := m.Status()
		if on != (i > 0) || m.Statistics() != (i == 1) || len(items) != 2 || items[0].Pending || !items[1].Deletable {
			stop()
			<-m.Done()
			t.Fatal("legacy purpose or deletion continuity", i)
		}
		if i == 0 && (!m.ShouldAsk() || m.SetConsent(true, true) != nil) {
			stop()
			<-m.Done()
			t.Fatal("fresh explicit choice")
		}
		if i == 1 && m.Set(true) != nil {
			stop()
			<-m.Done()
			t.Fatal("withdrawal")
		}
		stop()
		<-m.Done()
	}
}
