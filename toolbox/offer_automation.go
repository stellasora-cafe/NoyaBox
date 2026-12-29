//go:build mygo_automation && (devbuild || profile_test) && synthetic_offer

package toolbox

import (
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"syscall"
)

func init() {
	d.Endpoint = "https://test.invalid"
	d.Disclosure = "隔离测试，仅模拟可用状态，不连接真实服务。"
	availabilityStub = func() bool { return true }
	openIssuePage = func(string) error { return nil }
	syntheticFailure = func(p *panel) {
		op := p.beginReport(repairGame)
		op.finish(p, replaceFailure(syscall.Errno(32), false), &downloadRate{})
		p.reportChange()
	}
}
