// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox"
)

func TestAboutWithoutTracker(t *testing.T) {
	if cafeAvatar() == nil {
		t.Fatal("embedded cafe avatar did not decode")
	}
	p := dashboardPanel(t)
	p.animateUI = true
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	v.Advance(600 * time.Millisecond)
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "关于")
	for _, name := range []string{"反馈问题", "尘沙工具箱是玩家制作的非官方项目。" + feedbackRoute, "星塔咖啡厅", "StellaSora Cafe", "旅人营地", "产品文档", "投诉与监管联系", "项目源码", "第三方许可"} {
		if !v.HasText(name) {
			t.Errorf("missing %s", name)
		}
	}
	if p.tracker != nil {
		t.Fatal("opening About started the tracker")
	}
	clickDashboard(t, v, "第三方许可")
	if !v.HasText(noyabox.ThirdPartyNotices) {
		t.Fatal("missing embedded notices")
	}
	v.Resize(launcherMinWidth, launcherMinHeight)
	v.Advance(500 * time.Millisecond)
	closeButton := controlCenter(t, v, "关闭第三方许可")
	if closeButton.X >= launcherMinWidth || closeButton.Y < 0 {
		t.Fatalf("close button clipped: %v", closeButton)
	}
	v.Key(0, ui.KeyEscape)
	v.Advance(500 * time.Millisecond)
	if v.HasText(noyabox.ThirdPartyNotices) || !v.HasText("星塔咖啡厅") || !p.settingsOpen {
		t.Fatal("Escape should return to About")
	}
	if r, ok := v.Find("投诉与监管联系"); !ok || r.X < 0 || r.X+r.W > launcherMinWidth || r.Y+r.H > launcherMinHeight {
		t.Fatalf("contact link missing or clipped in compact About: %v", r)
	}
	v.Hover("投诉与监管联系")
	v.Advance(time.Second)
	if !v.HasText("https://www.stellasora.cafe/contact/") {
		t.Fatal("contact link should point to the public contact page")
	}
	clickDashboard(t, v, "本地诊断")
	clickDashboard(t, v, "返回设置")
	if !v.HasText("StellaSora Cafe") {
		t.Fatal("did not restore About from diagnostics")
	}
	clickDashboard(t, v, "第三方许可")
	clickDashboard(t, v, "关闭第三方许可")
	if v.HasText(noyabox.ThirdPartyNotices) {
		t.Fatal("notices remained open")
	}
	clickDashboard(t, v, "关闭设置")
	if p.settingsOpen || v.HasText("StellaSora Cafe") {
		t.Fatal("settings did not close")
	}
	checkBindings(t, v)
}
