// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

func TestDiagnosticConsent(t *testing.T) {
	p := dashboardPanel(t)
	ctx, cancel := context.WithCancel(t.Context())
	endpoint, disclosure := d.Endpoint, d.Disclosure
	defer func() { d.Endpoint, d.Disclosure = endpoint, disclosure }()
	d.Endpoint, d.Disclosure = "https://example.invalid", "合成测试告知。此测试不会发送任何报告。"
	p.reports = d.Open(ctx, p.dataDirectory, "v0.0.2", true, func() {})
	defer func() { cancel(); <-p.reports.Done() }()
	view := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, view, "设置")
	clickDashboard(t, view, "本地诊断")
	clickDashboard(t, view, "了解并开启")
	if !strings.Contains(strings.Join(view.Texts(), ""), d.Disclosure) {
		t.Fatal("missing disclosure")
	}
	if path := os.Getenv("NOYABOX_CONSENT_SCREEN"); path != "" {
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if e := png.Encode(f, view.Image()); e != nil {
			t.Fatal(e)
		}
	}
	clickDashboard(t, view, "关闭")
	assertOn := func(want bool) {
		t.Helper()
		if ready, on, _, items := p.reports.Status(); !ready || on != want || len(items) != 0 {
			t.Fatal("wrong decision or a report was unexpectedly created")
		}
	}
	assertOn(false)
	clickDashboard(t, view, "了解并开启")
	clickDashboard(t, view, "同意并开启")
	assertOn(true)
	clickDashboard(t, view, "关闭并清空待发")
	assertOn(false)
	checkBindings(t, view)
}
