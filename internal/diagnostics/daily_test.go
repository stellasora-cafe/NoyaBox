// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func TestDailyConsentRollover(t *testing.T) {
	m := referenceManager(t, "https://test.invalid", fixture(t))
	m.journal = &journal{session: evidence.ID(), dir: m.dir}
	now := time.Now().Unix()
	start := now / day * day
	add := func(at int64, op string) {
		m.journal.push(logRow{Trace: evidence.ID(), Action: op, Step: evidence.Step{Seq: 1, At: at * 1000, Module: "game", Level: "INFO", Phase: "operation", Result: "ok", Detail: "NEVER_SEND Secret text", Metrics: map[string]int64{"bytes": 100}, File: &evidence.File{Path: "private"}}})
	}
	add(start, "launch")
	m.flush(now, true)
	if len(m.state.Items) > 0 || len(m.state.Current.Rows) > 0 {
		t.Fatal("off")
	}
	m.on = true
	m.dailyConsent(true, (start+1)*1000)
	add(start, "launch")
	add(start+1, "sync")
	add(start+2, "launch")
	m.rotateDaily(start+2, true)
	if len(m.state.Current.Rows) != 1 || len(m.state.Items) != 0 {
		t.Fatal("retroactive, wrong purpose or premature")
	}
	// Simulate a restart before the next UTC day without any fault.
	m.journal = &journal{session: evidence.ID(), dir: m.dir}
	m.dailyConsent(true, 0)
	add(start+day, "startup")
	m.rotateDaily(start+day, true)
	if len(m.state.Items) != 1 || m.state.Items[0].Kind != DailyLog || len(m.state.Sent) != 0 {
		t.Fatal("missing independent daily batch")
	}
	b := m.state.Items[0].Body
	if len(b) < 512 || !bytes.Contains(b, []byte("launch")) {
		t.Fatal("missing day")
	}
	for _, k := range []string{"startup", "sync", "private", "NEVER_SEND", "bytes", "Secret", "session", "fault.json"} {
		if bytes.Contains(b, []byte(k)) {
			t.Fatal("leak", k)
		}
	}
	m.rotateDaily(start+day+1, true)
	if len(m.state.Items) != 1 || len(m.state.Current.Rows) != 1 {
		t.Fatal("replayed day")
	}
	m.state.Items[0].Body = nil
	for i := range 110 {
		add(start+day+int64(i), "install")
	}
	m.rotateDaily(start+day*2, true)
	if len(m.state.Items) != 2 || !bytes.Contains(m.state.Items[1].Body, []byte(`"dropped":15`)) {
		t.Fatal("no truncation marker")
	}
	m.drop()
	add(start+2*day+10, "startup")
	if m.journal.dailyOn || m.state.Items[1].Body != nil || len(m.state.Current.Rows) != 0 || len(m.journal.current.Rows) != 0 {
		t.Fatal("consent withdrawal lost")
	}
}

func TestOnlyLiveReceiptPublishesID(t *testing.T) {
	s := fixture(t)
	s.Identify()
	m := referenceManager(t, "https://test.invalid", s)
	now := time.Now().Unix()
	p := entry{Origin: m.base, Local: s.Event.Local, ID: strings.Repeat("b", 32), Receipt: strings.Repeat("a", 64), Created: now, Expires: now + day, Kind: s.Event.Kind}
	for _, state := range []string{"pending", "cancelled", "uncertain", "rejected", "failed", "deleting", "deleted", "expired", "received"} {
		p.State = state
		m.state.Items = []entry{p}
		if m.Received(p.ID) != (state == "received") {
			t.Fatal(state)
		}
		b, err := m.Export(s, "", false)
		if err != nil {
			t.Fatal(err)
		}
		var manifest map[string]any
		if json.Unmarshal(b[0].Content, &manifest) != nil || (manifest["issue_id"] == p.ID) != (state == "received") {
			t.Fatal(state)
		}
	}
	for _, change := range []func(*entry){func(q *entry) { q.Expires = now - 1 }, func(q *entry) { q.Origin = "https://other.invalid" }, func(q *entry) { q.Receipt = "" }, func(q *entry) { q.Kind = DailyLog }} {
		q := p
		change(&q)
		m.state.Items = []entry{q}
		if m.Received(q.ID) || m.Delivery(s.Event).ID != "" {
			t.Fatal("invalid or unrelated receipt")
		}
	}
}

func TestSyntheticDaily(t *testing.T) {
	m := referenceManager(t, "https://test.invalid", fixture(t))
	m.journal = &journal{session: evidence.ID(), dir: m.dir}
	m.on = true
	m.dailyConsent(true, 0)
	m.Note("startup", "ok", "LEAK_CANARY")
	m.rotateDaily((time.Now().Unix()/day+1)*day, true)
	if len(m.state.Items) != 1 || bytes.Contains(m.state.Items[0].Body, []byte("LEAK_CANARY")) {
		t.Fatal("invalid daily body")
	}
	if dst := os.Getenv("NOYABOX_DAILY_ZIP"); dst != "" {
		if err := os.WriteFile(dst, m.state.Items[0].Body, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
func TestSameSecondIndependentDelivery(t *testing.T) {
	s := fixture(t)
	m := referenceManager(t, "https://test.invalid", s)
	m.on = true
	now := time.Now().Unix()
	for _, op := range []string{"install", "repair"} {
		_, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
		r := tr.Finish("failed", evidence.Capture(errors.New("broken")))
		s.Event.Record = &r
		s.Event.Op = op
		m.process(job{s, 0}, now)
	}
	if len(m.state.Items) != 2 {
		t.Fatal("lost simultaneous fault")
	}
	a, b := m.state.Items[0], m.state.Items[1]
	if a.Local == b.Local || m.Act(now, false, b.Local) != nil || m.Preview(now, b.Local) != nil || !bytes.Equal(m.Preview(now, a.Local), a.Body) {
		t.Fatal("reports mixed")
	}
}
