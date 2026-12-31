// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"github.com/stellasora-cafe/noyabox/jploc"
)

func TestTWLaunchDecisions(t *testing.T) {
	for _, tc := range []struct {
		status  jploc.ProbeStatus
		missing int
		kind    launchDecisionKind
		text    string
	}{
		{jploc.ProbeUpdate, 0, decisionHotfixAskRestore, "还原台服原版"},
		{jploc.ProbeUpdate, 2, decisionHotfixMissingBackup, "2 个原版备份"},
		{jploc.ProbeMaintenance, 0, decisionProbeMaintenance, "维护"},
		{jploc.ProbeUnknown, 0, decisionProbeUnknown, "检查网络"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			p := twTestPanel(t)
			d := &jploc.ProtectedLaunchDecision{Probe: jploc.ProbeResult{Status: tc.status, Remote: jploc.RemoteInfo{ResVer: "2612300000"}}, PatchedCount: 29, HasCompleteBackup: tc.missing == 0, MissingBackupCount: tc.missing, RestoreTransactionID: "checked", Message: "transport failure"}
			_, err := locLaunchDecision(t.Context(), regionTW, d, nil)
			if !errors.As(err, &p.launchDecision) || p.launchDecision.kind != tc.kind || !strings.Contains(p.launchDecision.detail, tc.text) || strings.Contains(p.launchDecision.detail, d.Message) {
				t.Fatal(err)
			}
			v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
			for _, label := range []string{"仍要启动游戏", launchUpdateAction} {
				if _, ok := v.Find(label); ok {
					t.Fatalf("unexpected bypass %q", label)
				}
			}
			_, restore := v.Find(locRestoreForUpdate)
			if tc.missing == 0 {
				if !restore || p.launchDecision.restoreID != "checked" || tc.status == jploc.ProbeUpdate && !strings.Contains(p.launchDecision.detail, "2612300000") {
					t.Fatal(v.Texts())
				}
				clickDashboard(t, v, "暂不启动")
			} else {
				if restore || !v.HasText("选择备份并还原") {
					t.Fatal("unsafe or unreachable restore")
				}
				clickDashboard(t, v, "前往台服简体化")
				if !p.locPage {
					t.Fatal("missing local recovery path")
				}
			}
			if p.launchDecision != nil || p.action != "" {
				t.Fatal("unexpected action after dismissal")
			}
			checkBindings(t, v)
		})
	}
}

// No executable is run. An interrupted TW transaction must block even an
// executable-only launch and a stale confirmation after restoration.
func TestTWLaunchEntryPoints(t *testing.T) {
	dir, _ := writeTestGameInstall(t, twProfile, "2.0.0", map[string][]byte{twProfile.executable: []byte("fixture")})
	data := t.TempDir()
	ctx := t.Context()
	launched := false
	deps := headlessLaunchDeps{
		resolveDir:  func(string, regionProfile) string { return dir },
		gameRunning: func(regionProfile, string) bool { return false },
		latestGame:  func(context.Context, regionProfile) (gameVersion, error) { return gameVersion{Version: "2.0.0"}, nil },
		launchAndWait: func(context.Context, regionProfile, string, []string) (bool, error) {
			launched = true
			return true, nil
		},
	}
	if !tryHeadlessSteamLaunch(ctx, data, "tw", false, deps) || !launched {
		t.Fatal("stock launch blocked")
	}
	launched = false
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(base)))))[:32]
	state := filepath.Join(data, "twtext", id)
	if err = os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(state, "pending_tx.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if tryHeadlessSteamLaunch(ctx, data, "tw", false, deps) || launched {
		t.Fatal("headless bypass")
	}
	p := twTestPanel(t)
	run, cancel := context.WithCancel(ctx)
	p.reports = d.Open(run, data, "v1.0.2", false, nil)
	defer func() { cancel(); <-p.reports.Done() }()
	for _, mode := range []string{"direct", "protected", "confirmed-update", "steam"} {
		op := p.beginReport(launchGameAction)
		current, trace := p.reports.Begin(ctx, "launch", "tw", evidence.Patch{})
		op.trace = trace
		_, err := twProfile.runGameAction(current, nil, dir, launchGameAction, executableCheck, mode, data, nil, func(string, int, int) {}, locSettings{}, "")
		var decision *launchDecision
		if !errors.As(err, &decision) || decision.kind != decisionCheckTW {
			t.Fatalf("%s: %v", mode, err)
		}
		snap := op.finish(p, err, &downloadRate{})
		if snap == nil || snap.Event.Kind != d.Launch || snap.Event.Record == nil || snap.Event.Record.Fault == nil || len(snap.Event.Record.Fault.Causes) < 2 || p.prompt != "" || !errors.Is(err, decision.cause) {
			t.Fatalf("lost guard evidence or overlapping prompts: %s %v %+v", mode, err, snap)
		}
		steps := snap.Event.Record.Steps
		guard := false
		for _, step := range steps {
			if step.Module == "game" && step.Phase == "guard" && step.Result == "start" {
				guard = true
			}
		}
		failed := steps[len(steps)-2]
		if !guard || failed.Module != "patch" || failed.Phase != "hotfix" || failed.Result != "failed" || steps[len(steps)-1].Result != "failed" {
			t.Fatalf("%+v", steps)
		}
	}
	if _, err := runTWTextAction(ctx, data, dir, locRestoreForUpdate, "", nil, nil); err == nil {
		t.Fatal("unconfirmed restore")
	}
}
