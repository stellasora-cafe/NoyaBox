// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func referenceManager(t *testing.T, origin string, s Snapshot) *Manager {
	return &Manager{dir: t.TempDir(), base: origin, release: s.Release, ctx: t.Context(), secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }}
}

func TestReferenceLocalAndQueue(t *testing.T) {
	s := fixture(t)
	s.Identify()
	first := s.Event.Local
	s.Identify()
	if first != s.Event.Local || !localRef.MatchString(first) || s.Event.IssueID != "" {
		t.Fatal("unstable")
	}
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v2/grants" {
			t.Error("unexpected upload")
		}
		if calls == 1 {
			w.WriteHeader(503)
			return
		}
		// A mismatched server grant must never receive the ZIP.
		json.NewEncoder(w).Encode(reply{ID: first, Upload: strings.Repeat("a", 64), Receipt: strings.Repeat("b", 64)})
	}))
	defer server.Close()
	m := referenceManager(t, server.URL, s)
	now := time.Now().Unix()
	m.process(job{s, 0}, now)
	if m.send(now+65) || calls != 0 || m.Recent()[0].Local != first {
		t.Fatal("disabled")
	}
	if m.Set(true) != nil {
		t.Fatal("grant")
	}
	a, b := fixture(t), fixture(t)
	a.Identify()
	b.Identify()
	if a.Event.Local == b.Event.Local || b.Event.Local == first {
		t.Fatal("reused ID")
	}
	m.process(job{a, 1}, now+1)
	if len(m.state.Items) != 0 {
		t.Fatal("triggered early")
	}
	m.process(job{b, 1}, now+2)
	m.flush(now+3, true)
	_, _, _, items := m.Status()
	if len(items) != 1 || items[0].ID != "" || items[0].Local != b.Event.Local || !items[0].Pending {
		t.Fatal("wrong fault queued")
	}
	logs := read(m.dir, historyFile, 64<<10)
	var entries []Event
	if json.Unmarshal(logs, &entries) != nil || len(entries) != 3 || entries[2].Local != b.Event.Local || bytes.Contains(logs, []byte("issue_id")) {
		t.Fatal("history")
	}
	zip, err := (Snapshot{Event: entries[2]}).Manual("", false)
	raw, zipErr := zip.ZIP()
	if err != nil || zipErr != nil || bytes.Contains(raw, []byte("issue_id")) || bytes.Contains(raw, []byte(b.Event.Local)) || bytes.Contains(m.Preview(now+2), []byte(b.Event.Local)) {
		t.Fatal("manual export privacy")
	}
	m.send(now + 70)
	if m.state.Items[0].ID != "" || m.state.Items[0].Local != b.Event.Local {
		t.Fatal("retry lost binding")
	}
	m.send(now + 380)
	if calls != 2 || m.state.Items[0].State != "rejected" || m.state.Items[0].Body != nil {
		t.Fatal("mismatched grant accepted")
	}
	m.send(now + 500)
	if calls != 2 {
		t.Fatal("unexpected retry")
	}
}

// diagnostics-service/test.mjs supplies a loopback-only bridge to workerd.
// No real endpoints, credentials, player records or hardware probes.
func TestReferenceWorkerBridge(t *testing.T) {
	raw := os.Getenv("NOYABOX_TEST_WORKER_PORT")
	if raw == "" {
		t.Skip("run by the workerd contract suite")
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || port == 0 {
		t.Fatal("invalid port")
	}
	a := fixture(t)
	b := a
	a.Identify()
	b.Identify()
	m := referenceManager(t, "http://127.0.0.1:"+strconv.Itoa(int(port)), b)
	m.collect = func() object { return probe(Snapshot{}) }
	if !m.Available(t.Context()) || m.Set(true) != nil {
		t.Fatal("availability")
	}
	<-m.sampleDone
	now := time.Now().Unix()
	m.process(job{a, 1}, now)
	m.process(job{b, 1}, now+1)
	m.send(now + 65)
	m.send(now + 67)
	_, _, _, items := m.Status()
	if len(items) != 1 || !ValidReference(items[0].ID) || items[0].ID != m.Delivery(b.Event).ID || items[0].State != "received" {
		t.Fatal("receipt mismatch")
	}
	bundle, err := m.Export(b, "", false)
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		ID string `json:"issue_id"`
	}
	if json.Unmarshal(bundle[0].Content, &manifest) != nil || manifest.ID != items[0].ID {
		t.Fatal("manual ID")
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("NOYABOX_TEST_REFERENCE_DIR"), "public-id"), []byte(manifest.ID), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Act(now+1, true); err != nil {
		t.Fatal(err)
	}
	m.send(now + 70)
	if m.state.Items[0].State != "deleted" {
		t.Fatal("deletion")
	}
}
