//go:build mygo_automation && (devbuild || profile_test) && synthetic_offer

package toolbox

import (
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func init() {
	d.Endpoint = "https://test.invalid"
	d.Disclosure = reviewedNotice
	availabilityStub = func() bool { return true }
	useFixtureTransport = os.Getenv("NOYABOX_RETRY_OFFER") == "1"
	openIssuePage = func(string) error { return nil }
	if os.Getenv("NOYABOX_NATIVE_CRASH") == "1" {
		syntheticCrash = func(p *panel) {
			ctx, trace := p.reports.Begin(p.parent, "install", "cn", evidence.Patch{})
			go func() {
				defer p.reports.Guard(trace, "install", "cn")
				// Let the automation button release finish before exiting the process.
				time.Sleep(time.Second)
				evidence.Phase(ctx, "game", "manifest")
				evidence.Note(ctx, evidence.Step{Detail: "DO_NOT_SEND", Metrics: map[string]int64{"files": 0}})
				syntheticCrashManifest(nil)
			}()
		}
	}
	// Second press exercises the local-only mismatch branch.
	syntheticPatch = func(p *panel) {
		if p.region != regionCN {
			return
		}
		dir, err := os.MkdirTemp(p.dataDirectory, "synthetic-")
		if err != nil {
			panic(err)
		}
		source := filepath.Join(dir, "offline.zip")
		if err = os.WriteFile(source, []byte("broken"), 0600); err != nil {
			panic(err)
		}
		p.directory = dir
		p.shown = false
		p.patchSettingsSlot(regionCN).JPLocEnabledModules = []string{"disc"}
		p.runWithSource(locImport, source)
	}
	transferShown := false
	syntheticFailure = func(p *panel) {
		if transferShown {
			p.campState.MismatchUID, p.campState.MismatchRegion = "100001", "cn"
			p.accountFailure("cn")
			p.exportDiagnostics()
			return
		}
		transferShown = true
		p.shown = false
		op := p.beginReport(repairGame)
		ctx, trace := p.reports.Begin(p.parent, "repair", "cn", evidence.Patch{})
		op.trace = trace
		evidence.Phase(ctx, "game", "replace")
		op.finish(p, replaceFailure(evidence.WithFile(syscall.Errno(32), evidence.File{Path: "assets/scene.bundle"}), false), &downloadRate{})
		p.reportChange()
	}
}

//go:noinline
func syntheticCrashManifest(rows []int) int { return rows[1] }
