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

func TestDiagnosticSettingsAndFault(t *testing.T) {
	p := dashboardPanel(t)
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "本地诊断")
	if item, ok := v.AccessNamed("了解并开启"); !ok || !item.Disabled {
		t.Fatal("unconfigured service must stay disabled", v.Texts())
	}
	clickDashboard(t, v, "预览并导出 ZIP")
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
	if !strings.Contains(strings.Join(v.Texts(), ""), "Windows 32") {
		t.Fatal("no recovery instructions", v.Texts())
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
	clickDashboard(t, v, "复制问题 ID")
	if v.Clipboard() != p.selected.Event.IssueID || !d.ValidReference(v.Clipboard()) {
		t.Fatal("clipboard mismatch")
	}
	orig := openIssuePage
	defer func() { openIssuePage = orig }()
	var link string
	openIssuePage = func(url string) error { link = url; return nil }
	clickDashboard(t, v, "提交 Issue")
	if !strings.Contains(link, v.Clipboard()) || !strings.Contains(link, "sharing_violation") {
		t.Fatal("wrong Issue")
	}
	clickDashboard(t, v, "导出诊断包")
	if !v.HasText("预览诊断包") {
		t.Fatal("missing preview")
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
