// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"github.com/egoist/mygo/ui"
	"testing"
)

func TestFeatureNavigationAndModalInteraction(t *testing.T) {
	p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionJP, version: "1"}
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	click := func(label string) {
		t.Helper()
		r, ok := v.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > launcherWidth || r.Y+r.H > launcherHeight {
			t.Fatalf("%s outside viewport: %+v", label, r)
		}
		if err := v.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("设置")
	for _, label := range []string{"尘沙工具箱设置", "NoyaBox · セイナの道具箱"} {
		if !v.HasText(label) {
			t.Errorf("missing settings brand %q", label)
		}
	}
	click(uninstallGame)
	if !p.confirmingWrite || !p.settingsOpen {
		t.Fatal("missing stacked confirmation")
	}
	v.ClickAt(ui.Point{X: 2, Y: 2})
	v.Key(0, ui.KeyEscape)
	if !p.confirmingWrite || !p.settingsOpen {
		t.Fatal("background dismissed during confirmation")
	}
	click("取消")
	if p.confirmingWrite || !p.settingsOpen {
		t.Fatal("cancel lost settings")
	}
	ran := false
	p.promptGameWrite(uninstallGame, func(action string) { ran = action == uninstallGame })
	p.publish()
	v.Frame()
	click("确认卸载")
	if !ran || p.confirmingWrite || !p.settingsOpen {
		t.Fatal("confirmation lost its action or underlying settings")
	}
	click("本地诊断")
	if !v.HasText("尘沙工具箱 · 本地诊断 · 日服") {
		t.Error("diagnostics missing product name or region")
	}
	if _, found := v.Find("关闭诊断"); found {
		t.Fatal("diagnostics still has a second close button")
	}
	click("返回设置")
	if _, found := v.Find("返回游戏"); found {
		t.Fatal("settings still has a second close button")
	}
	click("关闭设置")
	click("游戏工具")
	if _, found := v.Find("关闭游戏工具"); found {
		t.Fatal("game tools still has a second close button")
	}
	click("返回启动器")
	if p.tools || p.diagnostics || p.settingsOpen {
		t.Fatal("feature still open")
	}
	p.tools, p.locPage = true, true
	p.alertTitle, p.alertMessage = "无法从快捷方式启动", "数据目录不匹配"
	p.publish()
	v.Frame()
	click("知道了")
	if p.alertTitle != "" || !p.locPage || !p.tools {
		t.Fatal("alert lost localization page")
	}
	v.Key(0, ui.KeyEscape)
	if p.tools || p.locPage {
		t.Fatal("escape left localization open")
	}
	click("设置")
	v.ClickAt(ui.Point{X: 2, Y: 2})
	if !p.settingsOpen {
		t.Fatal("title bar click dismissed a full-window page")
	}
	v.Key(0, ui.KeyEscape)
	if p.settingsOpen {
		t.Fatal("escape did not return to the launcher")
	}
	checkBindings(t, v)
}

func TestProtectedLaunchChoices(t *testing.T) {
	t.Run("restored-ready", func(t *testing.T) {
		p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionJP, launchDecision: &launchDecision{kind: decisionRestoredReady, title: "日服原版已还原就绪", detail: "更新资源", restored: true}}
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		if _, ok := v.Find(launchUpdateAction); !ok {
			t.Fatal(launchUpdateAction)
		}
		if err := v.Click("稍后再启"); err != nil || p.launchDecision != nil {
			t.Fatal(err)
		}
	})
	t.Run("ask-restore", func(t *testing.T) {
		p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionJP, launchDecision: &launchDecision{kind: decisionHotfixAskRestore, title: "检测到日服热更新", detail: "是否立即还原", canRestore: true}}
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		if _, ok := v.Find(locRestoreForUpdate); !ok {
			t.Fatal(locRestoreForUpdate)
		}
		if err := v.Click("暂不启动"); err != nil || p.launchDecision != nil {
			t.Fatal(err)
		}
	})
	t.Run("missing-backup", func(t *testing.T) {
		p := &panel{theme: func(bool) *ui.Theme { return ui.DarkTheme() }, region: regionJP, launchDecision: &launchDecision{kind: decisionHotfixMissingBackup, title: "检测到日服热更新", detail: "缺少备份"}}
		v := ui.NewTester(p.view, launcherWidth, launcherHeight)
		for _, label := range []string{"前往日服汉化", "选择备份并还原", "取消"} {
			if _, ok := v.Find(label); !ok {
				t.Fatal(label)
			}
		}
		if err := v.Click("取消"); err != nil || p.launchDecision != nil {
			t.Fatal(err)
		}
	})
}

func checkBindings(t *testing.T, view *ui.Tester) {
	t.Helper()
	if reads := view.Untracked(); len(reads) != 0 {
		t.Errorf("untracked reads: %v", reads)
	}
	if effects := view.StaticEffects(); len(effects) != 0 {
		t.Errorf("static effects: %v", effects)
	}
}
func TestReactiveLauncherTask(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := &panel{theme: func(bool) *ui.Theme {
			if dark {
				return ui.DarkTheme()
			}
			return ui.LightTheme()
		}, region: regionJP, version: "1", regionCache: map[launcherRegion]*regionCacheEntry{regionJP: {}}}
		view := ui.NewTester(p.view, launcherWidth, launcherHeight)
		for range 2 {
			if err := view.Click("设置"); err != nil {
				t.Fatal(err)
			}
			if err := view.Click("关闭设置"); err != nil {
				t.Fatal(err)
			}
		}
		canceled := false
		job := p.beginTransfer(updateGame, func() { canceled = true })
		p.publish()
		view.Frame()
		if item, ok := view.AccessNamed("下载游戏"); !ok || item.Disabled {
			t.Fatal("catalogue disabled during transfer")
		}
		job.fraction = .5
		job.status = "已下载一半"
		p.publish()
		view.Frame()
		if !view.HasText("正在更新   50%") || view.HasText(job.status) {
			t.Fatal("expected a compact percentage without a diagnostic line")
		}
		if err := view.Click("暂停"); err != nil || !canceled {
			t.Fatal("pause failed", err)
		}
		p.finishTransfer(job, "", nil)
		p.publish()
		view.Frame()
		if item, ok := view.AccessNamed("下载游戏"); !ok || item.Disabled {
			t.Fatal("region still locked")
		}
		checkBindings(t, view)
	}
}
