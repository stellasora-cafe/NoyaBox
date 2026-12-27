// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLauncherConsent(t *testing.T) {
	p := dashboardPanel(t)
	p.animateUI = true
	starts, exits := 0, 0
	view := func() {
		p.launcherConsent(HasToolboxConsent(p.dataDirectory), func() { starts++ }, func() { exits++ }, p.view)
	}
	for _, accept := range []bool{false, true} {
		v := ui.NewTester(view, launcherMinWidth, launcherMinHeight)
		v.Advance(time.Second)
		if !v.HasText("欢迎使用尘沙工具箱") || !v.HasText("服务条款") || !v.HasText("隐私政策") || p.signals != nil {
			t.Fatal("launcher mounted before consent", v.Texts())
		}
		if !accept {
			clickDashboard(t, v, "不同意并退出")
			if starts != 0 || exits != 1 || HasToolboxConsent(p.dataDirectory) {
				t.Fatal("declining should only quit")
			}
		} else {
			clickDashboard(t, v, "同意并继续")
			if starts != 1 || p.signals == nil || !HasToolboxConsent(p.dataDirectory) || campAgreement.accepted(p.dataDirectory) {
				t.Fatal("accepting should mount the launcher without granting Camp consent")
			}
		}
		checkBindings(t, v)
	}
	v := ui.NewTester(view, launcherMinWidth, launcherMinHeight)
	v.Advance(time.Second)
	if v.HasText("欢迎使用尘沙工具箱") || starts != 1 {
		t.Fatal("unexpected prompt on second launch")
	}
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "旅人营地")
	for _, escape := range []bool{false, true} {
		clickDashboard(t, v, "连接旅人营地")
		if !v.HasText("暂不连接") || p.campService != nil {
			t.Fatal("must prompt before browser authorization")
		}
		if escape {
			v.Key(0, ui.KeyEscape)
			v.Advance(time.Second)
		} else {
			clickDashboard(t, v, "暂不连接")
		}
		if v.HasText("暂不连接") || !v.HasText("连接旅人营地") || p.campService != nil || campAgreement.accepted(p.dataDirectory) {
			t.Fatal("declining Camp must keep local tools available and sync disabled")
		}
	}
	checkBindings(t, v)
}

func TestAgreementVersionsAndPersistence(t *testing.T) {
	p := dashboardPanel(t)
	dir := p.dataDirectory
	if err := toolboxAgreement.accept(dir); err != nil {
		t.Fatal(err)
	}
	saved := 0
	v := ui.NewTester(func() {
		p.agreementDialog(campAgreement, func() { saved++ }, func() {})
	}, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "同意并继续")
	if saved != 1 || !campAgreement.accepted(dir) || !HasToolboxConsent(dir) {
		t.Fatal("independent decisions were not saved")
	}
	next := campAgreement
	next.version = "2.0"
	if next.accepted(dir) || campAgreement.accepted(t.TempDir()) {
		t.Fatal("an unrelated directory or a changed version must prompt again")
	}
	if err := toolboxAgreement.withdraw(dir); err != nil || HasToolboxConsent(dir) || !campAgreement.accepted(dir) {
		t.Fatal("withdrawing one decision affected another", err)
	}
	if err := os.Mkdir(filepath.Join(dir, toolboxAgreement.filename), 0700); err != nil {
		t.Fatal(err)
	}
	v = ui.NewTester(func() {
		p.agreementDialog(toolboxAgreement, func() { t.Fatal("continued after failed write") }, func() {})
	}, launcherMinWidth, launcherMinHeight)
	clickDashboard(t, v, "同意并继续")
	if !v.HasText("无法保存选择，请检查工具箱数据目录的写入权限后重试。") || HasToolboxConsent(dir) {
		t.Fatal("failed save must be visible")
	}
	checkBindings(t, v)
}
