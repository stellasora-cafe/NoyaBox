// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func TestCrashRecoveryConsent(t *testing.T) {
	s := fixture(t)
	endpoint, disclosure := Endpoint, Disclosure
	t.Cleanup(func() { Endpoint, Disclosure = endpoint, disclosure })
	Endpoint, Disclosure = "https://test.invalid", "synthetic"
	for _, mode := range []string{"off", "on", "no-history", "revoked", "withdraw", "interrupted", "changed", "old", "tampered", "expired", "new-version", "not-retroactive"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			Disclosure = "synthetic"
			ctx, stop := context.WithCancel(t.Context())
			m := Open(ctx, dir, s.Release, true, nil)
			defer func() { stop(); <-m.Done() }()
			if mode != "off" && mode != "not-retroactive" {
				if err := m.Set(true); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "no-history" {
				if err := m.Configure(Preferences{NoLog: true}); err != nil {
					t.Fatal(err)
				}
			}
			op, trace := m.Begin(ctx, "sync", "cn", evidence.Patch{})
			evidence.Phase(op, "tracker", "parse")
			evidence.Note(op, evidence.Step{Detail: "PRIVATE_CONTENT", File: &evidence.File{Path: "cards/private.json"}})
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("swallowed panic")
					}
				}()
				defer m.Guard(trace, "sync", "cn")
				panic(errors.New("PRIVATE_PANIC"))
			}()
			if mode == "not-retroactive" {
				if err := m.Set(true); err != nil {
					t.Fatal(err)
				}
			}
			stop()
			<-m.Done()
			sealed := read(dir, protectedCrash, 128<<10)
			if len(sealed) == 0 || bytes.Contains(sealed, []byte("PRIVATE")) {
				t.Fatal("unprotected handoff")
			}
			raw, err := protect(sealed, false)
			var handoff crashHandoff
			if err != nil || json.Unmarshal(raw, &handoff) != nil {
				t.Fatal("invalid protected handoff")
			}
			event := handoff.Event
			version := s.Release
			switch mode {
			case "interrupted":
				quick, quit := context.WithCancel(t.Context())
				quit()
				reopened := Open(quick, dir, s.Release, true, nil)
				<-reopened.Done()
				if reopened.Delivery(event).Pending || len(read(dir, protectedCrash, 128<<10)) == 0 {
					t.Fatal("lost handoff during shutdown")
				}
			case "revoked":
				if err = os.Remove(filepath.Join(dir, grantFile)); err != nil {
					t.Fatal(err)
				}
			case "changed":
				Disclosure = "other notice"
			case "new-version":
				version = "v0.0.3"
			case "old":
				if err = os.Remove(filepath.Join(dir, protectedCrash)); err != nil {
					t.Fatal(err)
				}
				plain, _ := json.Marshal(event)
				if save(dir, crashFile, plain) != nil {
					t.Fatal("legacy fixture")
				}
			case "expired":
				event.At = time.Now().Unix() - 8*day
				m.saveCrash(event, handoff.Permission, true)
			case "tampered":
				sealed[len(sealed)-1] ^= 1
				if save(dir, protectedCrash, sealed) != nil {
					t.Fatal("tamper fixture")
				}
			}
			restart, cancel := context.WithCancel(t.Context())
			resumed := OpenApplication(restart, dir, version, true, true, nil)
			defer func() { cancel(); <-resumed.Done() }()
			recovery := resumed.TakeCrash()
			if resumed.TakeCrash() != nil {
				t.Fatal("repeated recovery")
			}
			automatic := mode == "on" || mode == "no-history" || mode == "withdraw" || mode == "interrupted"
			ask := mode == "off" || mode == "revoked" || mode == "changed"
			if (recovery != nil) != (automatic || ask) {
				t.Fatal("wrong recovery")
			}
			if ask {
				if !resumed.CanSubmit(*recovery) || resumed.Delivery(event).ID != "" {
					t.Fatal("single upload unavailable")
				}
			}
			if automatic {
				until := time.Now().Add(800 * time.Millisecond)
				for !resumed.Delivery(event).Pending && time.Now().Before(until) {
					time.Sleep(time.Millisecond)
				}
				item := resumed.Delivery(event)
				if !item.Pending || item.ID != "" || item.Kind != Crash || item.Local != event.Local {
					t.Fatal("missing protected upload or premature reference")
				}
				b := resumed.Preview(item.Created, item.Local)
				if bytes.Contains(b, []byte("PRIVATE")) || bytes.Contains(b, []byte("cards/")) || !bytes.Contains(b, []byte("crash_windows_test.go")) || !bytes.Contains(b, []byte("installed")) {
					t.Fatal("unsafe or incomplete upload")
				}
				if mode == "withdraw" {
					if resumed.Set(false) != nil || resumed.Delivery(event).Pending {
						t.Fatal("withdrawal did not clear queue")
					}
				}
			}
			cancel()
			<-resumed.Done()
			if !automatic && resumed.Delivery(event).State != "" {
				t.Fatal("unapproved automatic upload")
			}
			logs := resumed.Recent()
			if mode == "no-history" || mode == "expired" || mode == "tampered" {
				if len(logs) != 0 {
					t.Fatal("unexpected retention")
				}
			} else if len(logs) != 1 || logs[0].At != event.At || !strings.Contains(logs[0].Failure(), "PRIVATE_PANIC") {
				t.Fatal("lost or duplicated local crash")
			}
			if len(read(dir, protectedCrash, 128<<10)) > 0 {
				t.Fatal("stale handoff")
			}
		})
	}
}
