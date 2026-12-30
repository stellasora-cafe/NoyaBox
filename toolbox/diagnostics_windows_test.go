// SPDX-License-Identifier: MIT
package toolbox

import (
	"context"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

func TestDiagnosticConsent(t *testing.T) {
	availabilityStub = func() bool { return true }
	defer func() { availabilityStub = nil }()
	p := dashboardPanel(t)
	ctx, cancel := context.WithCancel(t.Context())
	endpoint, disclosure := d.Endpoint, d.Disclosure
	defer func() { d.Endpoint, d.Disclosure = endpoint, disclosure }()
	d.Endpoint, d.Disclosure = "https://example.invalid", reviewedNotice
	p.reports = d.Open(ctx, p.dataDirectory, "v0.0.2", true, func() {})
	defer func() { cancel(); <-p.reports.Done() }()
	view := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, view, "设置")
	clickDashboard(t, view, "本地诊断")
	clickDashboard(t, view, "帮助改进尘沙工具箱")
	if !view.HasText("了解详情") || !view.HasText("隐私政策") || view.HasText("第三方服务") || strings.Contains(strings.Join(view.Texts(), ""), d.Disclosure) || !view.HasText(offerSummary) || !strings.Contains(offerSummary, "每日发送新增日志，出错时自动上报") || !strings.Contains(offerSummary, "首次开启即发送一次硬件摘要，用于匿名统计") || !strings.Contains(offerSummary, "随时在设置中关闭") {
		t.Fatal("missing summary")
	}
	checkReportLanguage(t, view)
	captureDiagnostic(t, view, "")
	if view.Focused("开启诊断（推荐）") {
		t.Fatal("default acceptance focus")
	}
	view.Key(0, ui.KeyEnter)
	view.Advance(time.Second)
	if p.prompt == "disclosure" {
		clickDashboard(t, view, "返回摘要")
	}
	if _, on, _, _ := p.reports.Status(); p.prompt != "consent" || on {
		t.Fatal("unexpected keyboard choice", p.prompt)
	}
	clickDashboard(t, view, "了解详情")
	checkReportLanguage(t, view)
	captureDiagnostic(t, view, "-details")
	for _, scale := range []float32{1, 1.5, 2} {
		view.SetScale(scale)
		for _, name := range []string{"返回摘要", "隐私政策", "第三方服务", "暂不开启", "开启诊断（推荐）"} {
			a, ok := view.AccessNamed(name)
			if !ok || a.Disabled || clippedDiagnostic(a) {
				t.Fatalf("details action %q clipped at %g", name, scale)
			}
		}
	}
	view.SetScale(1)
	details := strings.Join(view.Texts(), "")
	if !strings.Contains(details, shortNotice) || strings.Contains(details, d.Disclosure) || !strings.Contains(details, "匿名硬件统计长期保留") || !strings.Contains(details, "第三方服务排障") || !view.HasText("返回摘要") {
		t.Fatal("missing disclosure")
	}
	clickDashboard(t, view, "返回摘要")
	clickDashboard(t, view, "暂不开启")
	assertOn := func(want bool) {
		t.Helper()
		if ready, on, _, items := p.reports.Status(); !ready || on != want || len(items) != 0 {
			t.Fatal("wrong decision or a report was unexpectedly created")
		}
	}
	assertOn(false)
	captureDiagnostic(t, view, "-off")
	clickDashboard(t, view, "帮助改进尘沙工具箱")
	clickDashboard(t, view, "开启诊断（推荐）")
	assertOn(true)
	checkReportLanguage(t, view)
	captureDiagnostic(t, view, "-on")
	if view.HasText("删除已上传数据") || view.HasText("停止统计并清空待发") || !strings.Contains(strings.Join(view.Texts(), ""), "匿名硬件统计长期保留") {
		t.Fatal("unexpected separate statistics control or missing notice")
	}
	clickDashboard(t, view, "帮助改进尘沙工具箱")
	assertOn(false)
	checkBindings(t, view)
}

func TestDiagnosticUpgradeDecision(t *testing.T) {
	for _, tc := range []struct{ previous, choice string }{
		{"1.0", "decline"}, {"1.0", "accept"}, {"1.0", "exit"}, {"1.0", "offline"},
		{"1.4", "decline"}, {"1.5", "decline"}, {"1.5", "accept"}, {"1.6", "decline"}, {"1.6", "accept"}, {"1.6", "offline"}, {"1.6", "retry"}, {"1.7", "decline"}, {"", "decline"},
	} {
		choice := tc.choice
		t.Run(tc.previous+"/"+choice, func(t *testing.T) {
			oldEndpoint, oldDisclosure, oldVersion := d.Endpoint, d.Disclosure, buildVersion
			defer func() {
				availabilityStub = nil
				d.Endpoint, d.Disclosure, buildVersion = oldEndpoint, oldDisclosure, oldVersion
			}()
			// Exercise releaseBuild on ordinary Windows builds. Only the dev build
			// needs the test.invalid override. Neither makes a network request.
			buildVersion, d.Endpoint, d.Disclosure = "v0.0.2", "https://fixture.invalid", "合成提示"
			if noyabox.DevBuild {
				d.Endpoint = "https://test.invalid"
			}
			calls := 0
			availabilityStub = func() bool {
				calls++
				return choice != "offline" && (choice != "retry" || calls > 1)
			}
			p := dashboardPanel(t)
			if tc.previous != "" {
				if err := os.WriteFile(p.dataDirectory+"/noyabox-consent.txt", []byte(tc.previous), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, stop := context.WithCancel(t.Context())
			p.parent = ctx
			defer func() {
				stop()
				if p.reports != nil {
					<-p.reports.Done()
				}
			}()
			ready := HasToolboxConsent(p.dataDirectory)
			if ready {
				p.initReports()
			}
			v := ui.NewTester(func() { p.launcherConsent(ready, p.initReports, func() {}, p.view) }, launcherMinWidth, launcherMinHeight)
			defer v.Close()
			if ready != (tc.previous == "1.7") || v.HasText("欢迎使用尘沙工具箱") != (tc.previous == "") ||
				v.HasText("工具箱协议更新") != (!ready && tc.previous != "") {
				t.Fatal("wrong startup dialog", v.Texts())
			}
			if !ready {
				if p.reports != nil {
					t.Fatal("diagnostics started before agreement")
				}
				checkReportLanguage(t, v)
				clickDashboard(t, v, "同意并继续")
			}
			if eligible, on, _, _ := p.reports.Status(); !eligible || on || !HasToolboxConsent(p.dataDirectory) {
				t.Fatal("expected a separate, undecided diagnostic choice")
			}
			p.installingUpdate = true
			p.tryOffer()
			p.installingUpdate = false
			if p.prompt != "" {
				t.Fatal("prompt collided with update")
			}
			p.tryOffer()
			v.Advance(time.Second)
			if choice == "retry" || choice == "offline" {
				p.tryOffer()
				if calls != 1 || p.prompt != "" || !p.reports.ShouldAsk() {
					t.Fatal("early recheck")
				}
				for i, delay := range []time.Duration{6 * time.Second, 30 * time.Second, 2 * time.Minute} {
					if wait := time.Until(p.offerRetryAt); wait > delay || wait < delay-3*time.Second {
						t.Fatal("backoff", wait)
					}
					p.offerRetryAt = time.Now().Add(-time.Second)
					p.settingsOpen = true
					p.tryOffer()
					p.settingsOpen = false
					if calls != i+1 {
						t.Fatal("rechecked during settings")
					}
					p.tryOffer()
					if calls != i+2 {
						t.Fatal("missing retry")
					}
					if choice == "retry" {
						break
					}
				}
				p.tryOffer()
				if calls > 4 || !p.offerRetryAt.IsZero() {
					t.Fatal("unbounded retries")
				}
			}
			v.Advance(time.Second)
			if choice == "offline" {
				p.tryOffer()
				if !p.checkedPrompt {
					t.Fatal("probe did not run")
				}
				if p.prompt != "" || !p.reports.ShouldAsk() {
					t.Fatal("asked offline")
				}
			} else {
				if p.prompt != "consent" || !p.updateBlocked() || !v.HasText("帮助改进尘沙工具箱") {
					t.Fatal("offer missing or update not deferred", p.prompt)
				}
				if choice == "decline" || choice == "retry" {
					clickDashboard(t, v, "暂不开启")
				}
				if choice == "accept" {
					clickDashboard(t, v, "开启诊断（推荐）")
				}
			}
			stop()
			<-p.reports.Done()
			ctx2, cancel := context.WithCancel(t.Context())
			m := d.Open(ctx2, p.dataDirectory, "v0.0.2", true, func() {})
			defer func() { cancel(); <-m.Done() }()
			if _, on, _, _ := m.Status(); on != (choice == "accept") || m.ShouldAsk() != (choice == "offline") {
				t.Fatal("wrong decision after restart", choice, on)
			}
		})
	}
}

func TestDiagnosticConsentThemes(t *testing.T) {
	old, notice := d.Endpoint, d.Disclosure
	d.Endpoint, d.Disclosure = "https://example.invalid", "合成测试"
	defer func() { d.Endpoint, d.Disclosure = old, notice }()
	for _, tt := range []struct {
		name     string
		dark, hc bool
	}{{"light", false, false}, {"dark", true, false}, {"contrast", false, true}, {"contrast-dark", true, true}} {
		t.Run(tt.name, func(t *testing.T) {
			p := dashboardPanel(t)
			// The launcher overrides the desktop with its own saved appearance.
			p.appearance.Dark = tt.dark
			ctx, cancel := context.WithCancel(t.Context())
			p.reports = d.Open(ctx, p.dataDirectory, "v0.0.2", true, func() {})
			defer func() { cancel(); <-p.reports.Done() }()
			var contextUI *ui.Context
			v := ui.NewTesterWith(func() { contextUI = ui.Current(); p.view() }, launcherMinWidth, launcherMinHeight, ui.TesterOptions{Dark: tt.dark, Preferences: ui.Preferences{HighContrast: tt.hc}})
			defer v.Close()
			p.prompt = "consent"
			p.reportChange()
			v.Advance(time.Second)
			if contextUI.Theme().Dark != tt.dark || contextUI.Preferences().HighContrast != tt.hc {
				t.Fatal("incorrect test theme")
			}
			for _, label := range []string{offerSummary, "开启诊断（推荐）", "暂不开启", "了解详情"} {
				a, ok := v.AccessNamed(label)
				if !ok || a.Disabled || a.Checked || clippedDiagnostic(a) || label == "开启诊断（推荐）" && a.Focused {
					t.Fatalf("%s unavailable or preselected: %+v", label, a)
				}
			}
			if path := os.Getenv("NOYABOX_CONSENT_SCREEN"); path != "" {
				f, err := os.Create(strings.TrimSuffix(path, ".png") + "-" + tt.name + ".png")
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err = png.Encode(f, v.Image()); err != nil {
					t.Fatal(err)
				}
			}
			if err := v.Focus("暂不开启"); err != nil {
				t.Fatal(err)
			}
			v.Key(0, ui.KeyEnter)
			v.Advance(time.Second)
			if _, on, _, _ := p.reports.Status(); on || p.prompt != "" {
				t.Fatal("keyboard refusal failed")
			}
		})
	}
}

func TestDiagnosticRenewalWindow(t *testing.T) {
	p := dashboardPanel(t)
	if err := os.WriteFile(p.dataDirectory+"/noyabox-consent.txt", []byte("1.5"), 0600); err != nil {
		t.Fatal(err)
	}
	v := ui.NewTester(func() { p.launcherConsent(HasToolboxConsent(p.dataDirectory), func() {}, func() {}, p.view) }, launcherMinWidth, launcherMinHeight)
	defer v.Close()
	v.Advance(time.Second)
	if !v.HasText("工具箱协议更新") || !v.HasText("v1.7") || v.HasText("欢迎使用尘沙工具箱") || v.HasText("开启诊断（推荐）") {
		t.Fatal("expected updated terms only")
	}
	checkReportLanguage(t, v)
	captureDiagnostic(t, v, "-renewal")
	clickDashboard(t, v, "不同意并退出")
	if HasToolboxConsent(p.dataDirectory) {
		t.Fatal("decline saved consent")
	}
}

func checkReportLanguage(t *testing.T, v *ui.Tester) {
	t.Helper()
	content := strings.ToLower(strings.Join(v.Texts(), " "))
	for _, brand := range []string{"chatgpt", "openai", "cloudflare"} {
		if strings.Contains(content, brand) {
			t.Fatal("use the service category in product copy")
		}
	}
}
