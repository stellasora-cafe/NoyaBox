// SPDX-License-Identifier: MIT
package diagnostics

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"time"
)

const protectedCrash = "noyabox-crash.bin"

// Only this single, user-protected handoff can trigger automatic submission.
// History and older plaintext crash files are never scanned for uploads.
type crashHandoff struct {
	Event      Event
	Permission string
}

func (m *Manager) saveCrash(e Event, permission string, local bool) {
	if !local {
		e = crashForUpload(e)
	}
	raw, err := json.Marshal(crashHandoff{e, permission})
	if err == nil && m.secure != nil {
		if b, err := m.secure(raw, true); err == nil && save(m.dir, protectedCrash, b) == nil {
			return
		}
	}
	if local {
		b, _ := json.Marshal(e)
		_ = save(m.dir, crashFile, b)
	}
}

// Called once, after checking both the independent marker and protected grant.
// Consume the handoff before showing a prompt. A dismissed prompt is not a
// standing permission, even if the user later turns on automatic reports.
func (m *Manager) restoreCrash(installed bool) {
	var h crashHandoff
	encrypted := read(m.dir, protectedCrash, 128<<10)
	if len(encrypted) != 0 {
		raw, err := m.secure(encrypted, false)
		if err != nil || json.Unmarshal(raw, &h) != nil {
			h = crashHandoff{}
		}
	} else if !m.prefs.NoLog {
		if json.Unmarshal(read(m.dir, crashFile, 64<<10), &h.Event) != nil {
			h = crashHandoff{}
		}
	}
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		return
	}
	defer root.Close()
	defer func() {
		if m.recovering == "" {
			_ = root.Remove(protectedCrash)
		}
	}()
	_ = root.Remove(crashFile)
	e := h.Event
	now := time.Now().Unix()
	if e.Kind != Crash || !e.Valid() || e.Local != e.Record.ID || e.IssueID != "" || e.At <= now-7*day || e.At > now {
		return
	}
	e.Advice = Crash.Rule().Tip
	if !m.prefs.NoLog && !slices.ContainsFunc(m.logs, func(v Event) bool { return v.Local == e.Local }) {
		m.logs = append(m.logs, e)
	}
	if e.IssueRelease != m.release || m.base == "" {
		return
	}
	for _, q := range m.state.Items {
		if q.Local == e.Local {
			return
		}
	}
	s := Snapshot{Event: e, Release: m.release, Installed: installed}
	if m.on {
		if h.Permission == "" || h.Permission != m.scope() {
			return
		}
		// Probe and serialize on the manager goroutine, never in the panic
		// handler or on the UI thread. Revocation invalidates the queued epoch.
		m.recovering = e.Local
		m.events <- job{s, m.generation}
	} else if m.prefs.NoLog {
		return
	}
	m.recovered = &s
}

// Wait for the protected queue before retiring an automatic handoff. A
// shutdown interrupting the system probe must not silently lose the report.
// The trace check also protects a newer panic during this startup.
func (m *Manager) finishRecovery(local string, epoch uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recovering == "" || m.recovering != local {
		return
	}
	if m.ctx.Err() != nil && m.on && m.generation == epoch &&
		!slices.ContainsFunc(m.state.Items, func(v entry) bool { return v.Local == local }) {
		return
	}
	m.recovering = ""
	if root, err := os.OpenRoot(m.dir); err == nil {
		_ = root.Remove(protectedCrash)
		_ = root.Close()
	}
}

// TakeCrash is independent of Recent, which can change during startup.
func (m *Manager) TakeCrash() *Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.recovered
	m.recovered = nil
	return s
}

// Panic values may contain arbitrary user input. Preserve the causal tree,
// stack, runtime diagnostics and system codes, but never send arbitrary text
// from panic(value) or account and tracker data.
func crashForUpload(e Event) Event {
	r := *e.Record
	f := *r.Fault
	r.Fault = &f
	e.Record = &r
	e.Advice = Crash.Rule().Tip
	f.Causes = slices.Clone(f.Causes)
	r.Steps = slices.Clone(r.Steps)
	for i := range f.Causes {
		c := &f.Causes[i]
		if !(strings.HasPrefix(c.Type, "runtime.") && strings.HasPrefix(c.Message, "runtime error: ")) && !(c.Errno != 0 && c.Type == "syscall.Errno") && c.Message != "[redacted]" {
			c.Message = "[redacted]"
			f.Redacted++
		}
		if e.Op == "sync" && c.File != nil {
			c.File = nil
			f.Redacted++
		}
	}
	for i := range r.Steps {
		s := &r.Steps[i]
		if s.Detail != "" || (e.Op == "sync" || s.Module == "tracker") && s.File != nil {
			s.Detail = ""
			f.Redacted++
		}
		if e.Op == "sync" || s.Module == "tracker" {
			s.File = nil
		}
	}
	return e
}
