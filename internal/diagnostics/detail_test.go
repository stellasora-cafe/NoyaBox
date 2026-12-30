// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestSyntheticDetail(t *testing.T) {
	s := fixture(t)
	ctx, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
	evidence.Phase(ctx, "game", "replace")
	file := evidence.SHA("assets/中文 1.bundle", strings.Repeat("e", 64), strings.Repeat("a", 64))
	file.ActualBytes = evidence.Size(0)
	for i := range 120 {
		evidence.Note(ctx, evidence.Step{Detail: "正在检查资源", Metrics: map[string]int64{"files": int64(i)}, File: &file})
	}
	cause := evidence.WithFile(&os.PathError{Op: "write", Path: "LEAK_CANARY", Err: syscall.Errno(32)}, file)
	err := fmt.Errorf("写入失败 %w", errors.Join(cause, errors.New("backend unavailable Authorization: Bearer LEAK_CANARY")))
	record := tr.Finish("failed", err)
	s.Event.Record = &record
	if !record.Valid() || record.Dropped == 0 || !errors.Is(err, syscall.Errno(32)) {
		t.Fatalf("%+v", record.Fault)
	}
	auto, err := s.make(true, "", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := auto.ZIP()
	if err != nil || len(raw) < 16384 || bytes.Contains(raw, []byte("LEAK_CANARY")) || !bytes.Contains(raw, []byte("中文")) {
		t.Fatal(err, len(raw))
	}
	if name := os.Getenv("NOYABOX_DETAIL_ZIP"); name != "" {
		if err = os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	local, err := s.Manual("", false)
	if err != nil || !strings.Contains(local.Preview(), "not_authorized") {
		t.Fatal(err)
	}
}

func TestSummaryNearestCause(t *testing.T) {
	r := evidence.Record{Fault: &evidence.Fault{Causes: []evidence.Cause{
		{Stack: []string{"outer"}},
		{Parent: 1, Stack: []string{"openFile"}},
		{Parent: 2, Message: "sharing violation", Errno: 32},
		{Parent: 1, Stack: []string{"nextAttempt"}},
	}}}
	if got := detailSummary(Event{Record: &r}, "v0.0.2"); !strings.Contains(got, "位置  openFile") {
		t.Fatal(got)
	}
}

func TestSyntheticCrash(t *testing.T) {
	s := fixture(t)
	ctx, trace := evidence.Begin(t.Context(), evidence.Patch{}, nil)
	evidence.Phase(ctx, "tracker", "parse")
	file := evidence.File{Path: "archive/private.json"}
	evidence.Note(ctx, evidence.Step{Detail: "PRIVATE_CONTENT", File: &file})
	err := evidence.WithFile(errors.Join(errors.New("PRIVATE_PANIC"), syscall.Errno(5)), file)
	record := trace.Finish("panic", err)
	s.Event = Event{Kind: Crash, Op: "sync", Region: "cn", Record: &record, Elapsed: Unknown}
	s.Identify()
	auto, err := s.make(true, "", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := auto.ZIP()
	if err != nil || bytes.Contains(raw, []byte("PRIVATE")) || bytes.Contains(raw, []byte("private.json")) || !bytes.Contains(raw, []byte("detail_test.go")) || !bytes.Contains(raw, []byte(`"errno":5`)) {
		t.Fatal("unsafe or incomplete crash", err)
	}
	if !strings.Contains(s.Event.Failure(), "PRIVATE_PANIC") || !strings.Contains(s.Event.Failure(), "private.json") {
		t.Fatal("projection mutated local record")
	}
	if name := os.Getenv("NOYABOX_CRASH_ZIP"); name != "" {
		if err = os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
