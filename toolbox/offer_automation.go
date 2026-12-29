//go:build mygo_automation && (devbuild || profile_test) && synthetic_offer

package toolbox

import (
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"syscall"
)

func init() {
	d.Endpoint = "https://test.invalid"
	d.Disclosure = "星塔咖啡厅玩家团队 · hello@stellasora.cafe · 存于亚太地区，可能跨境处理。"
	availabilityStub = func() bool { return true }
	openIssuePage = func(string) error { return nil }
	// Second press exercises the local-only mismatch branch.
	transferShown := false
	syntheticFailure = func(p *panel) {
		if transferShown {
			p.campState.MismatchUID, p.campState.MismatchRegion = "100001", "cn"
			p.accountFailure("cn")
			p.exportDiagnostics()
			return
		}
		transferShown = true
		op := p.beginReport(repairGame)
		op.finish(p, replaceFailure(syscall.Errno(32), false), &downloadRate{})
		p.reportChange()
	}
}
