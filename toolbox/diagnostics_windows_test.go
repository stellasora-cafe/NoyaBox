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
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
)

func TestDiagnosticConsent(t *testing.T) {
	availabilityStub = func() bool { return true }
	defer func() { availabilityStub = nil }()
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
	if !view.HasText("查看收集内容") || strings.Contains(strings.Join(view.Texts(), ""), d.Disclosure) {
		t.Fatal("missing summary")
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
	if view.Focused("开启诊断遥测（推荐）") {
		t.Fatal("default acceptance focus")
	}
	view.Key(0, ui.KeyEnter)
	view.Advance(time.Second)
	if p.prompt == "disclosure" {
		clickDashboard(t, view, "返回摘要")
	}
	if p.prompt != "consent" || p.statistics || p.reports.Statistics() {
		t.Fatal("unexpected keyboard choice", p.prompt, p.statistics, p.reports.Statistics())
	}
	clickDashboard(t, view, statisticsLabel)
	clickDashboard(t, view, "查看收集内容")
	if !strings.Contains(strings.Join(view.Texts(), ""), d.Disclosure) || !view.HasText("返回摘要") {
		t.Fatal("missing disclosure")
	}
	clickDashboard(t, view, "返回摘要")
	if !p.statistics {
		t.Fatal("lost choice on disclosure")
	}
	clickDashboard(t, view, "暂不开启")
	assertOn := func(want bool) {
		t.Helper()
		if ready, on, _, items := p.reports.Status(); !ready || on != want || len(items) != 0 {
			t.Fatal("wrong decision or a report was unexpectedly created")
		}
	}
	assertOn(false)
	clickDashboard(t, view, "了解并开启")
	clickDashboard(t, view, "开启诊断遥测（推荐）")
	assertOn(true)
	if p.reports.Statistics() {
		t.Fatal("refused statistics carried over")
	}
	clickDashboard(t, view, "关闭并清空待发")
	clickDashboard(t, view, "了解并开启")
	clickDashboard(t, view, statisticsLabel)
	clickDashboard(t, view, "开启诊断遥测（推荐）")
	if !p.reports.Statistics() {
		t.Fatal("separate choice missing")
	}
	clickDashboard(t, view, "停止统计并清空待发")
	assertOn(true)
	if p.reports.Statistics() {
		t.Fatal("stats not revoked")
	}
	clickDashboard(t, view, "关闭并清空待发")
	assertOn(false)
	checkBindings(t, view)
}

func TestDiagnosticUpgradeDecision(t *testing.T) {
	for _, choice := range []string{"decline", "exit", "accept", "offline"} {
		t.Run(choice, func(t *testing.T) {
			oldEndpoint, oldDisclosure := d.Endpoint, d.Disclosure
			d.Endpoint = "https://test.invalid"
			d.Disclosure = "合成提示"
			availabilityStub = func() bool { return choice != "offline" }
			defer func() { availabilityStub = nil; d.Endpoint = oldEndpoint; d.Disclosure = oldDisclosure }()
			p := dashboardPanel(t)
			if err := os.WriteFile(p.dataDirectory+"/noyabox-consent.txt", []byte("1.1"), 0600); err != nil {
				t.Fatal(err)
			}
			if HasToolboxConsent(p.dataDirectory) {
				t.Fatal("old agreement")
			}
			ctx, stop := context.WithCancel(t.Context())
			p.parent = ctx
			defer func() {
				stop()
				if p.reports != nil {
					<-p.reports.Done()
				}
			}()
			v := ui.NewTester(func() { p.launcherConsent(false, p.initReports, func() {}, p.view) }, launcherMinWidth, launcherMinHeight)
			if p.reports != nil {
				t.Fatal("before agreement")
			}
			clickDashboard(t, v, "同意并继续")
			if p.reports == nil || !HasToolboxConsent(p.dataDirectory) {
				t.Fatal("agreement")
			}
			p.installingUpdate = true
			p.tryOffer()
			p.installingUpdate = false
			if p.prompt != "" {
				t.Fatal("prompt collided with update")
			}
			p.tryOffer()
			v.Advance(time.Second)
			if choice == "offline" {
				if p.prompt != "" || !p.reports.ShouldAsk() {
					t.Fatal("asked offline")
				}
			} else {
				if p.prompt != "consent" || !p.updateBlocked() {
					t.Fatal("offer missing or update not deferred", p.prompt)
				}
				if choice == "decline" {
					clickDashboard(t, v, "暂不开启")
				}
				if choice == "accept" {
					clickDashboard(t, v, "开启诊断遥测（推荐）")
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
			for _, label := range []string{statisticsLabel, "开启诊断遥测（推荐）", "暂不开启", "查看收集内容"} {
				a, ok := v.AccessNamed(label)
				if !ok || a.Disabled || a.Checked || a.Bounds.W <= 0 || a.Bounds.H <= 0 || a.Bounds != a.UnclippedBounds || label == "开启诊断遥测（推荐）" && a.Focused {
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
			if _, on, _, _ := p.reports.Status(); on || p.prompt != "" || p.reports.Statistics() {
				t.Fatal("keyboard refusal failed")
			}
		})
	}
}
