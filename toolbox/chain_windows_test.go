//go:build diagnostic_fixture

// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"github.com/stellasora-cafe/noyabox/jploc"
	"golang.org/x/sys/windows"
)

func syntheticManifestRow(rows []gameFile, index int) gameFile { return rows[index] }
func syntheticManifestRead(ctx context.Context, rows []gameFile) gameFile {
	evidence.Note(ctx, evidence.Step{Metrics: map[string]int64{"files": int64(len(rows))}})
	return syntheticManifestRow(rows, 1)
}
func TestLocalReceiver(t *testing.T) {
	endpoint, out := os.Getenv("NOYABOX_LOOPBACK"), os.Getenv("NOYABOX_OUTPUT")
	if endpoint == "" || out == "" {
		t.Skip("requires isolated Worker")
	}
	if err := d.LoopbackDay(t.Context(), t.TempDir(), filepath.Join(out, "daily"), endpoint); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			dir := t.TempDir()
			p := &panel{region: regionCN, directory: dir, parent: ctx}
			p.reports = d.Open(ctx, dir, "v0.0.2", false, nil)
			defer func() { cancel(); <-p.reports.Done() }()
			action := installGame
			var patch evidence.Patch
			if name == "a" {
				action = locAdaptive
				patch = evidence.NewPatch("cn", []string{"disc"})
			}
			op := p.beginReport(action)
			op.snap.Release = "v0.0.2"
			ctx, op.trace = p.reports.Begin(ctx, op.snap.Event.Op, "cn", patch)
			rate := &downloadRate{}
			var err error
			var snap *d.Snapshot
			switch name {
			case "a":
				err = jploc.CheckSyntheticMerge(ctx, dir)
				if err == nil || !strings.Contains(err.Error(), "合并清单") {
					t.Fatal(err)
				}
			case "e":
				done := make(chan any, 1)
				go func() {
					defer func() { done <- recover() }()
					defer p.reports.Guard(op.trace, op.snap.Event.Op, "cn")
					evidence.Phase(ctx, "game", "manifest")
					_ = syntheticManifestRead(ctx, nil)
				}()
				if <-done == nil {
					t.Fatal("panic suppressed")
				}
				cancel()
				<-p.reports.Done()
				reopened, stop := context.WithCancel(t.Context())
				m := d.Open(reopened, dir, "v0.0.2", false, nil)
				defer func() { stop(); <-m.Done() }()
				logs := m.Recent()
				if len(logs) == 0 || logs[len(logs)-1].Kind != d.Crash {
					t.Fatal("missing crash")
				}
				ev := logs[len(logs)-1]
				ev.IssueID = ""
				ev.Advice = ev.Kind.Rule().Tip
				snap = &d.Snapshot{Event: ev, Release: "v0.0.2"}
			default:
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if name == "c" {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					_, _ = w.Write([]byte("sample"))
				}))
				defer srv.Close()
				old := httpClient
				httpClient = srv.Client()
				defer func() { httpClient = old }()
				file := gameFile{Path: "/assets/scene.bundle", Size: 6, Hash: fmt.Sprintf("%x", md5.Sum([]byte("sample")))}
				rel := release{cdns: []string{srv.URL}, source: "pkg"}
				if name == "b" {
					file.Hash = fmt.Sprintf("%x", md5.Sum([]byte("target")))
				}
				if name == "c" {
					rel.cdns = append(rel.cdns, srv.URL)
				}
				root, e := os.OpenRoot(dir)
				if e != nil {
					t.Fatal(e)
				}
				defer root.Close()
				if name == "d" {
					if e = root.MkdirAll(filepath.Dir(file.partialName()), 0700); e != nil {
						t.Fatal(e)
					}
					path, e := windows.UTF16PtrFromString(filepath.Join(dir, file.partialName()))
					if e != nil {
						t.Fatal(e)
					}
					h, e := windows.CreateFile(path, windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
					if e != nil {
						t.Fatal(e)
					}
					defer windows.CloseHandle(h)
				}
				evidence.Phase(ctx, "game", "download")
				if name == "f" {
					for i := range 130 {
						evidence.Note(ctx, evidence.Step{Phase: "scan", Detail: "缺少资源", File: &evidence.File{Path: fmt.Sprintf("assets/data/scene%d.bundle", i), ExpectedBytes: evidence.Size(file.Size), Algorithm: "md5", Expected: file.Hash}})
					}
					file.Hash = strings.Repeat("1", 32)
				}
				worker := downloadWorker{batch: &downloadBatch{root: root}}
				_, err = worker.download(ctx, rel, file, rate)
				if name == "d" && !errors.Is(err, syscall.Errno(32)) || name == "c" && rate.retries.Load() != 1 {
					t.Fatal(err)
				}
			}
			if snap == nil {
				if err == nil {
					t.Fatal("expected injected error")
				}
				p.actionOutcome(action, err)
				snap = op.finish(p, err, rate)
				if snap == nil || snap.Event.Record == nil || p.outcome.title == "" {
					t.Fatal(err)
				}
			}
			if err = d.Loopback(t.Context(), *snap, t.TempDir(), filepath.Join(out, name), endpoint); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(out, name, "player.txt"), []byte(playerFailure(snap.Event)), 0600); err != nil {
				t.Fatal(err)
			}
		})
	}

	for _, c := range diagnosticCases {
		t.Run(c.id, func(t *testing.T) {
			s := runDiagnosticCase(t, c)
			if s == nil {
				return
			}
			if err := d.Loopback(t.Context(), *s, t.TempDir(), filepath.Join(out, c.id), endpoint); err != nil {
				t.Fatal(err)
			}
		})
	}
}
