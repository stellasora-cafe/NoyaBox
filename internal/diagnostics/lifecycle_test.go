// SPDX-License-Identifier: MIT

package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func TestHistoryReleasesEvictedRecords(t *testing.T) {
	now := time.Now().Unix()
	for _, tc := range []struct {
		name          string
		count, detail int
	}{
		{"count", 81, 16},
		{"bytes", 2, 1100 << 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manager{dir: t.TempDir(), dirty: true}
			for i := range tc.count {
				record := &evidence.Record{Steps: []evidence.Step{{Seq: i + 1, Detail: strings.Repeat("x", tc.detail)}}}
				m.logs = append(m.logs, Event{At: now, Record: record})
			}
			// The GC scans the whole array, including any unused prefix or tail.
			backing := m.logs
			first, last := backing[0].Record, backing[len(backing)-1].Record
			m.flush(now, false)
			if len(m.logs) != tc.count-1 || m.logs[len(m.logs)-1].Record != last {
				t.Fatal("wrong retained records")
			}
			for _, e := range backing {
				if e.Record == first {
					t.Fatal("evicted trace still referenced by the backing array")
				}
			}
		})
	}
}

func TestHistoryIdleFlush(t *testing.T) {
	now := time.Now().Unix()
	m := &Manager{dir: t.TempDir(), secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }}
	m.process(job{Snap: fixture(t)}, now)
	m.state.Items = []entry{{Created: now, Body: []byte("fixture"), State: "pending"}}
	m.flush(now, false)
	root, err := os.OpenRoot(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file := func() os.FileInfo {
		t.Helper()
		info, err := root.Lstat(historyFile)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	check := func() {
		t.Helper()
		if b, err := json.Marshal(m.Recent()); err != nil || !bytes.Equal(read(m.dir, historyFile, 2<<20), b) {
			t.Fatal("history disagrees with retained events")
		}
	}
	initial := file()
	m.flush(now+day, true)
	if !os.SameFile(initial, file()) {
		t.Error("unchanged history rewritten on idle tick")
	}
	var state persistent
	if err := json.Unmarshal(read(m.dir, stateFile, maxStateBytes), &state); err != nil || len(state.Items) != 1 || state.Items[0].Body != nil || state.Items[0].State != "expired" {
		t.Fatal("idle tick did not persist pending report expiry")
	}
	if err := root.Remove(historyFile); err != nil {
		t.Fatal(err)
	}
	m.flush(now+day+60, true)
	check()
	// A same-length replacement with a preserved timestamp is still a new file.
	stamp := file()
	if err := save(m.dir, historyFile, bytes.Repeat([]byte{' '}, int(stamp.Size()))); err != nil {
		t.Fatal(err)
	}
	if err := root.Chtimes(historyFile, stamp.ModTime(), stamp.ModTime()); err != nil {
		t.Fatal(err)
	}
	m.flush(now+day+120, true)
	check()
	// An in-place edit keeps the file identity. Explicitly advance its
	// timestamp so this also exercises coarse-resolution filesystems.
	if err := root.WriteFile(historyFile, bytes.Repeat([]byte{' '}, int(stamp.Size())), 0600); err != nil {
		t.Fatal(err)
	}
	later := stamp.ModTime().Add(time.Hour)
	if err := root.Chtimes(historyFile, later, later); err != nil {
		t.Fatal(err)
	}
	m.flush(now+day+180, true)
	check()
	m.flush(now+7*day, true)
	if len(m.logs) != 0 {
		t.Fatal("seven-day history expiry did not run")
	}
	check()
}

func TestHistoryRetriesFailedWrite(t *testing.T) {
	now := time.Now().Unix()
	dir := t.TempDir()
	m := &Manager{dir: dir}
	s := fixture(t)
	m.process(job{Snap: s}, now)
	m.flush(now, false)
	m.dir = filepath.Join(dir, "missing")
	m.process(job{Snap: s}, now+1)
	m.flush(now+1, false)
	m.dir = dir
	m.flush(now+60, true)
	var logs []Event
	if err := json.Unmarshal(read(dir, historyFile, 2<<20), &logs); err != nil || len(logs) != 2 {
		t.Fatal("lost retry after a failed save")
	}
	m.Clear()
	m.dir = filepath.Join(dir, "missing")
	m.flush(now+61, false)
	m.dir = dir
	m.flush(now+120, true)
	if err := json.Unmarshal(read(dir, historyFile, 2<<20), &logs); err != nil || len(logs) != 0 {
		t.Fatal("history survived clear")
	}
	if err := m.Configure(Preferences{NoLog: true}); err != nil {
		t.Fatal(err)
	}
	m.process(job{Snap: s}, now+121)
	m.flush(now+180, true)
	if len(m.Recent()) != 0 || string(read(dir, historyFile, 2<<20)) != "[]" {
		t.Fatal("logging disabled but history changed")
	}
}

func TestHistoryClosingRetriesWithoutForcedFlush(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	now := time.Now().Unix()
	dir := t.TempDir()
	m := &Manager{dir: filepath.Join(dir, "missing"), ctx: ctx}
	m.process(job{Snap: fixture(t)}, now)
	m.flush(now, false)
	m.dir = dir
	m.flush(now+1, false)
	if !m.retryHistory || len(read(dir, historyFile, 2<<20)) != 0 {
		t.Fatal("a failed save should not retry every second")
	}
	cancel()
	m.flush(now+2, false)
	var logs []Event
	if err := json.Unmarshal(read(dir, historyFile, 2<<20), &logs); err != nil || len(logs) != 1 || m.retryHistory {
		t.Fatal("close did not retry the pending history")
	}
}
