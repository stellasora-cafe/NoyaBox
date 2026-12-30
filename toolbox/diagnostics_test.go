// SPDX-License-Identifier: MIT
package toolbox

import (
	"errors"
	"github.com/egoist/mygo/ui"
	d "github.com/stellasora-cafe/noyabox/internal/diagnostics"
	"image/png"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Intersection arithmetic on fractional DIP edges can round by a few ULPs.
func clippedDiagnostic(a ui.AccessInfo) bool {
	b, full := a.Bounds, a.UnclippedBounds
	return b.W <= 0 || b.H <= 0 || b.W+0.01 < full.W || b.H+0.01 < full.H
}

func TestDiagnosticSettingsAndFault(t *testing.T) {
	p := dashboardPanel(t)
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "本地诊断")
	if item, ok := v.AccessNamed("帮助改进尘沙工具箱"); !ok || !item.Disabled {
		t.Fatal("unconfigured service must stay disabled", v.Texts())
	}
	captureDiagnostic(t, v, "-local")
	clickDashboard(t, v, "导出诊断包")
	if !v.HasText("预览诊断包") {
		t.Fatal(v.Texts())
	}
	clickDashboard(t, v, "关闭")
	p.selected = p.beginReport(repairGame).snap
	p.selected.Event.Kind = d.ReplaceBusy
	p.selected.Identify()
	p.prompt = "fault"
	p.reportChange()
	v.Advance(time.Second)
	var body string
	for _, text := range v.Texts() {
		if strings.Contains(text, "Windows 32") {
			body = text
		}
	}
	for _, want := range []string{"仅本机", "Issue 或 QQ 群"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in fault dialog", want)
		}
	}
	for _, scale := range []float32{1, 1.5, 2} {
		v.SetScale(scale)
		for _, label := range []string{body, "提交 Issue", "导出诊断包"} {
			a, ok := v.AccessNamed(label)
			if !ok || a.Disabled || clippedDiagnostic(a) {
				t.Fatalf("missing or clipped at scale %g: %q", scale, label)
			}
		}
	}
	if path := os.Getenv("NOYABOX_TEST_SCREEN"); path != "" {
		f, e := os.Create(path)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if err := png.Encode(f, v.Image()); err != nil {
			t.Fatal(err)
		}
	}
	if v.HasText("复制问题 ID") || strings.Contains(body, p.selected.Event.Local) || strings.Contains(body, "问题 ID") {
		t.Fatal("unconfirmed ID exposed")
	}
	orig := openIssuePage
	defer func() { openIssuePage = orig }()
	var link string
	openIssuePage = func(url string) error { link = url; return nil }
	clickDashboard(t, v, "提交 Issue")
	if strings.Contains(link, p.selected.Event.Local) || !strings.Contains(link, "sharing_violation") {
		t.Fatal("wrong Issue")
	}
	clickDashboard(t, v, "导出诊断包")
	if !v.HasText("预览诊断包") || strings.Contains(strings.Join(v.Texts(), ""), "QQ 群") {
		t.Fatal("unexpected export prompt")
	}
	clickDashboard(t, v, "关闭")
	if p.prompt != "" {
		t.Fatal("did not close")
	}
	checkBindings(t, v)
}
func TestDiagnosticTypedError(t *testing.T) {
	for _, update := range []bool{false, true} {
		err := replaceFailure(&os.PathError{Op: "rename", Path: "LEAK_CANARY", Err: syscall.Errno(32)}, update)
		var f diagnosed
		if !errors.As(err, &f) || f.kind.Rule().Win32 != 32 || strings.Contains(f.kind.Rule().Tip, "CANARY") {
			t.Fatal("unsafe mapping")
		}
	}
}

func TestDiagnosticPlainLanguage(t *testing.T) {
	for _, bad := range []string{"问题 ID", "ChatGPT", "OpenAI", "硬件组合", "Worker", "Cloudflare", "R2", "D1", "SQL", "JWE", "密钥", "签名", "协议号", "阈值", "重试", "配额", ".json", "ZIP"} {
		if strings.Contains(offerSummary+reportDetails(reviewedNotice)+hardwareNotice, bad) {
			t.Errorf("unexpected detail %q", bad)
		}
	}
	if strings.Count(offerSummary, "。") != 2 || len([]rune(offerSummary)) > 55 || strings.Count(privacyDetail, "•") != 3 || strings.Count(privacyDetail, "。") != 2 || len([]rune(privacyDetail)) > 144 {
		t.Fatal("keep offer compact")
	}
	for _, word := range []string{"授权维护者", "第三方服务排障", "30 天", "匿名硬件统计长期保留", "关闭或申请删除", "本地诊断", "系统", "硬件及驱动", "处理器系列", "显卡型号", "内存和显存分档", "区服", "补丁摘要"} {
		if !strings.Contains(privacyDetail, word) {
			t.Errorf("missing %q", word)
		}
	}
	if strings.Contains(singleReportNotice(reviewedNotice), "首次开启") || !strings.Contains(singleReportNotice(reviewedNotice), shortNotice) || singleReportNotice("其他发行告知") != "其他发行告知" || !strings.Contains(reportDetails(reviewedNotice), "崩溃报告下次启动时发送") {
		t.Fatal("incorrect recovery or single-upload notice")
	}
	if !strings.Contains(reportDetails("其他发行告知"), "其他发行告知") || strings.Contains(reportDetails(reviewedNotice), reviewedNotice) {
		t.Fatal("incorrect release notice mapping")
	}
	for state, want := range map[string]string{"pending": "待发送", "received": "已接收", "deleting": "处理中", "deleted": "已删除", "expired": "已过期", "uncertain": "待确认", "cancelled": "已取消", "failed": "未接收", "rejected": "未接收", "other": "待确认"} {
		if !strings.Contains(deliveryLabel(state), want) {
			t.Errorf("wrong state %q", state)
		}
	}
	snap := d.Snapshot{Release: "v0.0.2", Event: d.Event{Kind: d.Account, Op: "sync", Region: "cn", Elapsed: d.Unknown}}
	for _, uid := range []string{"", "100001"} {
		bundle, err := snap.Manual(uid, false)
		if err != nil {
			t.Fatal(err)
		}
		text := reportPreview(bundle)
		if strings.Contains(text, ".json") || strings.Contains(text, "schema") || strings.Contains(text, "policy") || !strings.Contains(text, "v0.0.2") || strings.Contains(text, "UID") != (uid != "") || strings.Contains(text, "100001") != (uid != "") {
			t.Fatal("incorrect identity preview")
		}
	}
}

func captureDiagnostic(t *testing.T, view *ui.Tester, suffix string) {
	t.Helper()
	if path := os.Getenv("NOYABOX_CONSENT_SCREEN"); path != "" {
		view.Advance(time.Second)
		f, e := os.Create(strings.TrimSuffix(path, ".png") + suffix + ".png")
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if e := png.Encode(f, view.Image()); e != nil {
			t.Fatal(e)
		}
	}
}

func TestDiagnosticIdentityPreview(t *testing.T) {
	for _, uid := range []string{"", "100001"} {
		p := dashboardPanel(t)
		v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
		defer v.Close()
		p.selected = d.Snapshot{Release: "v0.0.2", Event: d.Event{Kind: d.Account, Op: "sync", Region: "cn", Elapsed: d.Unknown}}
		p.campState.MismatchUID, p.campState.MismatchRegion = "100001", "cn"

		var err error
		p.preview, err = p.selected.Manual(uid, false)
		if err != nil {
			t.Fatal(err)
		}
		p.attached = uid != ""
		p.prompt = "preview"
		p.reportChange()
		v.Advance(time.Second)
		if !v.HasText("仅本次附上区服和 UID，与问题关联") || strings.Contains(strings.Join(v.Texts(), ""), "100001") != p.attached {
			t.Fatalf("identity preview mismatch: want=%v checkbox=%v value=%v attached=%v", uid != "", v.HasText("仅本次附上区服和 UID，与问题关联"), strings.Contains(strings.Join(v.Texts(), ""), "100001"), p.attached)
		}
		if p.attached {
			captureDiagnostic(t, v, "-identity-attached")
		} else {
			captureDiagnostic(t, v, "-identity")
		}
		clickDashboard(t, v, "关闭")
	}
}
