//go:build diagnostic_fixture

// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Exercise the unmodified grant/receipt client against a temporary local
// Worker. This code is never linked in either distributed build.
func Loopback(ctx context.Context, s Snapshot, stateDir, out, endpoint string) error {
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`).MatchString(endpoint) {
		return ErrInvalid
	}
	old := probe
	defer func() { probe = old }()
	probe = func(s Snapshot) object { return blank(s.Event.Kind) }
	s.Release = "v0.0.2"
	s.Identify()
	now := time.Now().Unix()
	m := Manager{ctx: ctx, base: endpoint, dir: stateDir, release: s.Release, on: true, generation: 1, secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }}
	// Crash values stay local in real sessions. Exercise the same projected
	// format here only with an explicitly injected, synthetic panic.
	if filepath.Base(out) == "21" {
		m.on = false
		sub, err := m.Prepare(ctx, s)
		if err != nil {
			return err
		}
		if err = m.ConfirmOnce(sub); err != nil {
			return err
		}
		if m.on || m.Delivery(s.Event).ID != "" {
			return ErrInvalid
		}
	} else if s.Event.Kind == Crash {
		b, err := s.detailed(true, true, 1)
		if err != nil {
			return err
		}
		data, err := b.ZIP()
		if err != nil {
			return err
		}
		m.state.Items = []entry{{Local: s.Event.Local, Origin: endpoint, Release: s.Release, Created: now, Body: data, Schema: 4, Kind: Crash, State: "pending", RetentionDays: 30}}
	} else {
		m.process(job{s, 1}, now)
	}
	if len(m.state.Items) != 1 {
		return fmt.Errorf("no synthetic queued report: %v", s.Event.Kind)
	}
	raw := m.state.Items[0].Body
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "report.zip"), raw, 0600); err != nil {
		return err
	}
	local, err := s.Manual("", false)
	if err != nil {
		return err
	}
	data, err := local.ZIP()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "manual.zip"), data, 0600); err != nil {
		return err
	}
	m.send(now + 65)
	m.send(now + 67)
	if state := m.state.Items[0].State; state != "received" {
		return fmt.Errorf("worker response: %s", state)
	}
	s.Event.IssueID = m.Delivery(s.Event).ID
	if !m.Received(s.Event.IssueID) {
		return ErrInvalid
	}
	return os.WriteFile(filepath.Join(out, "client.txt"), []byte(s.Event.IssueID+"\n"+s.Event.Advice+"\n"+s.Event.Failure()), 0600)
}

// Advance only the scheduler clock after recording a real successful operation.
func LoopbackDay(ctx context.Context, dir, out, endpoint string) error {
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[1-9][0-9]{0,4}$`).MatchString(endpoint) {
		return ErrInvalid
	}
	m := Manager{ctx: ctx, base: endpoint, dir: dir, release: "v0.0.2", on: true, generation: 1, secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }, journal: &journal{dir: dir, session: evidence.ID()}}
	m.dailyConsent(true, time.Now().UnixMilli())
	m.startSession()
	op, tr := m.Begin(ctx, "check", "", evidence.Patch{})
	evidence.Phase(op, "app", "config")
	_, err := os.Stat(dir)
	if err != nil {
		return err
	}
	evidence.Note(op, evidence.Step{Result: "ok", Detail: "CANARY_DAILY_secret"})
	tr.Finish("ok", nil)
	now := (time.Now().Unix()/day + 1) * day
	m.rotateDaily(now, false)
	if len(m.state.Items) != 1 {
		return ErrInvalid
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "report.zip"), m.state.Items[0].Body, 0600); err != nil {
		return err
	}
	m.send(now)
	m.send(now + 2)
	_, _, _, items := m.Status()
	if items[0].State != "received" || items[0].ID != "" || len(m.state.Sent) != 0 {
		return fmt.Errorf("daily %s", items[0].State)
	}
	return os.WriteFile(filepath.Join(out, "receipt.txt"), []byte(m.state.Items[0].ID), 0600)
}
