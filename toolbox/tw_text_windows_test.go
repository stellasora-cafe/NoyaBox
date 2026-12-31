// SPDX-License-Identifier: MIT

package toolbox

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/jploc"
)

func twTestPanel(t *testing.T) *panel {
	t.Helper()
	p := dashboardPanel(t)
	profile := regionTW.profile()
	dir, _ := writeTestGameInstall(t, profile, "2.0.0", map[string][]byte{profile.executable: []byte("tw fixture")})
	p.switchRegion(regionTW)
	p.useDirectory(dir)
	return p
}

func TestTWTextPageNavigation(t *testing.T) {
	for _, compact := range []bool{false, true} {
		p := twTestPanel(t)
		width, height := launcherWidth, launcherHeight
		if compact {
			width, height = launcherMinWidth, launcherMinHeight
		}
		v := ui.NewTester(p.view, float32(width), float32(height))
		clickDashboard(t, v, "台服简体化")
		if !p.locPage || !v.HasText("转换范围") || !v.HasText("使用国服官方简中原文，涵盖界面、剧情、选项、气泡和字幕。保留台服配音和美术。") || !v.HasText("使用国服同款正文字体。请将游戏语言设为繁体中文。图片文字、登录和定价保持台服原样。") || v.HasText("启动日服前自动检测热更新（推荐）") {
			t.Fatal(v.Texts())
		}
		expect := func(label string, enabled bool) {
			t.Helper()
			item, ok := v.AccessNamed(label)
			if !ok || item.Disabled == enabled {
				t.Fatalf("button %q wanted enabled=%v, got %+v", label, enabled, item)
			}
		}
		refresh := func() {
			p.publish()
			v.Advance(400 * time.Millisecond)
			checkBindings(t, v)
		}
		expect("下载并安装", false)
		p.locStatus = locSnapshot{region: regionTW, dir: p.directory, tw: jploc.TWTextResult{Game: "2.3.0", Resource: "2612241425", Targets: 29}}
		refresh()
		expect("下载并安装", true)
		expect("导入离线包", true)
		clickDashboard(t, v, "下载并安装")
		if !p.confirmingWrite || !strings.Contains(p.writeDetail, p.directory) || !strings.Contains(p.writeDetail, "备份") {
			t.Fatal(p.writeDetail)
		}
		clickDashboard(t, v, "取消")
		if p.confirmingWrite {
			t.Fatal("install was not cancelled")
		}
		expect("还原台服原版", false)
		expect("校验简体化", false)
		p.locStatus.tw.External = true
		p.locStatus.tw.Patched = 29
		refresh()
		expect("还原台服原版", true)
		expect("下载并安装", false)
		expect("导入离线包", false)
		expect("校验简体化", false)
		p.locStatus.tw.External = false
		p.locStatus.tw.Managed = true
		p.locStatus.tw.Patched = p.locStatus.tw.Targets
		refresh()
		expect("下载并安装", false)
		expect("校验简体化", true)
		expect("还原台服原版", true)
		clickDashboard(t, v, "还原台服原版")
		if !p.confirmingWrite || !strings.Contains(p.writeDetail, p.directory) || !v.HasText("确认还原") {
			t.Fatal("no restore confirmation")
		}
		clickDashboard(t, v, "取消")
		if p.confirmingWrite || p.action != "" {
			t.Fatal("cancelled restore started")
		}
		p.locStatus.localErr = errors.New("测试版本不匹配")
		refresh()
		expect("下载并安装", false)
		expect("校验简体化", false)
		if !v.HasText("测试版本不匹配") {
			t.Fatal(v.Texts())
		}
		p.pending = updateGame
		refresh()
		expect("还原台服原版", false)
		p.pending = ""
		v.Key(0, ui.KeyEscape)
		v.Advance(450 * time.Millisecond)
		if p.tools || p.locPage {
			t.Fatal("not back on dashboard")
		}
		p.switchRegion(regionEN)
		refresh()
		if v.HasText("台服简体化") {
			t.Fatal("TW page survived region switch")
		}
	}
}

func TestTWDisallowsOtherFlows(t *testing.T) {
	p := twTestPanel(t)
	if !regionTW.hasPatchPage() || regionTW.supportsPatch() || p.patchSettingsSlot(regionTW) != nil || regionEN.hasPatchPage() || regionKR.hasPatchPage() {
		t.Fatal("region isolation lost")
	}
	for _, action := range []string{locInstall, locPreload, locReapply, locAdaptive} {
		_, err := p.profile().runGameAction(t.Context(), nil, p.directory, action, "", "", p.dataDirectory, nil, nil, locSettings{}, "")
		if err == nil || !strings.Contains(err.Error(), "不支持补丁") {
			t.Fatalf("accepted %q: %v", action, err)
		}
	}
	for _, r := range launcherRegions {
		if r.allowsPatchAction(locTWInstall) != (r == regionTW) || r.allowsPatchAction(locTWVerify) != (r == regionTW) {
			t.Fatal(r)
		}
	}
	for _, action := range []string{locTWInstall, locImport, locRestore, locRestoreForUpdate, locTWVerify, locExternal} {
		if !regionTW.allowsPatchAction(action) {
			t.Fatal(action)
		}
	}
	for _, path := range []string{"/StellaSora.exe", "/StellaSora_Data/StreamingAssets/InstallResource/unknown_TW.srt"} {
		if _, err := reportTWVerification(t.Context(), p.dataDirectory, p.directory, nil, []gameFile{{Path: path}}); err == nil {
			t.Fatal("unmanaged file exempted", path)
		}
	}
}
