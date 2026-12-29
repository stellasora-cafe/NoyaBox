//go:build mygo_automation && devbuild && synthetic_offer

package toolbox

import d "github.com/stellasora-cafe/noyabox/internal/diagnostics"

func init() {
	d.Endpoint = "https://test.invalid"
	d.Disclosure = "隔离测试，仅模拟可用状态，不连接真实服务。"
	availabilityStub = func() bool { return true }
}
