// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJournalRotateAndClear(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	m := Open(ctx, dir, "v0.0.2", false, nil)
	slot := int(time.Now().Unix() / day % 7)
	old := filepath.Join(dir, logName((slot+1)%7, "log"))
	if err := os.WriteFile(old, []byte("STALE"), 0600); err != nil {
		t.Fatal(err)
	}
	then := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(old, then, then); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		for range 200 {
			m.Note("update", "ok", strings.Repeat("更新", 80))
		}
		m.journal.flush()
		if i == 0 {
			if _, err := os.Stat(old); !os.IsNotExist(err) {
				t.Fatal("expired logs")
			}
		}
	}
	ctx, tr := m.Begin(ctx, "install", "cn", evidence.Patch{})
	evidence.Phase(ctx, "game", "replace")
	err := evidence.Capture(errors.New("replace failed Cookie: LEAK_CANARY"))
	r := tr.Finish("failed", err)
	m.Record(Snapshot{Event: Event{Op: "install", Region: "cn", Kind: Other, Elapsed: Unknown, Record: &r}}, 1)
	cancel()
	<-m.Done()
	for _, ext := range []string{"log", "jsonl"} {
		data, err := os.ReadFile(filepath.Join(dir, logName(slot, ext)))
		if err != nil || len(data) > journalLimit || !bytes.Contains(data, []byte(r.ID)) || !bytes.Contains(data, []byte("replace failed")) || bytes.Contains(data, []byte("LEAK_CANARY")) {
			t.Fatal(ext, len(data), err)
		}
	}
	if len(m.Recent()) == 0 {
		t.Fatal("lost shutdown event")
	}
	if err = m.Configure(Preferences{NoLog: true}); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "noyabox-?.*")); len(files) != 0 {
		t.Fatal(files)
	}
}
func TestJournalFaultAndProbeDegradation(t *testing.T) {
	j := journal{dir: filepath.Join(t.TempDir(), "missing"), session: evidence.ID()}
	j.push(logRow{})
	j.flush()
	if j.lost != 1 {
		t.Fatal("missing log failure")
	}
	s := fixture(t)
	probe = func(Snapshot) object { return nil }
	_, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
	r := tr.Finish("failed", errors.New("test"))
	s.Event.Record = &r
	b, err := s.make(true, "", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	var sys object
	if json.Unmarshal(b[3].Content, &sys) != nil || sys["probe"] != "failed" {
		t.Fatal(sys)
	}
	probe = func(Snapshot) object { return object{"windows": "11", "cpu": object{"model": Unknown}} }
	b, err = s.make(true, "", true, 1)
	if err != nil || json.Unmarshal(b[3].Content, &sys) != nil || sys["gpu_scan"] != "unavailable" || sys["cpu"].(map[string]any)["threads"] != Unknown {
		t.Fatal(err, sys)
	}
}
func TestOffDoesNotSubmitDetailedReports(t *testing.T) {
	s := fixture(t)
	_, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
	r := tr.Finish("failed", errors.New("test"))
	s.Event.Record = &r
	m := referenceManager(t, "https://test.invalid", s)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	m.process(job{s, m.generation}, time.Now().Unix())
	if len(m.state.Items) != 1 || m.state.Items[0].Schema != 4 {
		t.Fatal("expected queue")
	}
	if err := m.Set(false); err != nil {
		t.Fatal(err)
	}
	m.process(job{s, m.generation}, time.Now().Unix())
	if len(m.state.Items) != 1 || m.state.Items[0].Body != nil || m.send(time.Now().Unix()+300) {
		t.Fatal("sent after withdrawal")
	}
}

func TestInterruptedDelivery(t *testing.T) {
	for _, status := range []int{0, 503, 422} {
		t.Run(Number(status), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/grants" {
					var in struct {
						Nonce  string
						Schema int
					}
					if json.NewDecoder(r.Body).Decode(&in) != nil || in.Schema != 4 {
						t.Error("wrong grant")
					}
					_ = json.NewEncoder(w).Encode(reply{ID: strings.Repeat("f", 32), Upload: strings.Repeat("1", 64), Receipt: strings.Repeat("2", 64)})
					return
				}
				if r.URL.Path != "/v2/reports" {
					t.Error("unexpected endpoint")
				}
				data, _ := io.ReadAll(r.Body)
				if !bytes.Contains(data, []byte("summary.txt")) {
					t.Error("wrong payload")
				}
				close(started)
				if status == 0 {
					select {
					case <-r.Context().Done():
					case <-time.After(3 * time.Second):
						t.Error("request did not cancel")
					}
					return
				}
				w.WriteHeader(status)
			}))
			defer srv.Close()
			s := fixture(t)
			_, tr := evidence.Begin(ctx, evidence.Patch{}, nil)
			fault := tr.Finish("failed", evidence.Capture(errors.New("aborted write")))
			s.Event.Record = &fault
			m := referenceManager(t, srv.URL, s)
			m.ctx = ctx
			if err := m.Set(true); err != nil {
				t.Fatal(err)
			}
			now := time.Now().Unix()
			m.process(job{s, m.generation}, now)
			if !m.send(now + 70) {
				t.Fatal("grant failed")
			}
			done := make(chan struct{})
			go func() { defer close(done); m.send(now + 72) }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("missing upload")
			}
			if status == 0 {
				cancel()
			}
			<-done
			var persisted persistent
			if json.Unmarshal(read(m.dir, stateFile, 384<<10), &persisted) != nil || len(persisted.Items) != 1 {
				t.Fatal("no durable receipt")
			}
			q := persisted.Items[0]
			if status == 422 {
				if q.State != "rejected" || q.Body != nil {
					t.Fatal("wrong rejection")
				}
			} else if q.State != "pending" || !q.Checking || q.Receipt == "" {
				t.Fatal("unsafe retry")
			}
		})
	}
}
