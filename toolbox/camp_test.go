// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/camp"
	"github.com/stellasora-cafe/noyabox/tracker"
)

func TestCampInstallIdentity(t *testing.T) {
	p := dashboardPanel(t)
	for _, region := range launcherRegions {
		profile := region.profile()
		proc := tracker.Process{Name: profile.executable, Path: filepath.Join(savedInstallDirectory(p.dataDirectory, profile), profile.executable)}
		if got := campRegion(p.dataDirectory, proc); got != string(region) {
			t.Errorf("wanted %s, got %s", region, got)
		}
		proc.Path = filepath.Join(t.TempDir(), proc.Name)
		if campRegion(p.dataDirectory, proc) != "" {
			t.Fatal("trusted unknown path")
		}
	}
	dir := savedInstallDirectory(p.dataDirectory, regionCN.profile())
	if err := os.WriteFile(filepath.Join(p.dataDirectory, regionBili.profile().pathFile), []byte(dir), 0600); err != nil {
		t.Fatal(err)
	}
	if campRegion(p.dataDirectory, tracker.Process{Name: "xtlr.exe", Path: filepath.Join(dir, "xtlr.exe")}) != "" {
		t.Fatal("ambiguous cn/bili path")
	}
}

func TestCampSettings(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := dashboardPanel(t)
		p.appearance.Dark = dark
		p.tracker = newTracker(p, p.dataDirectory)
		v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
		clickDashboard(t, v, "设置")
		clickDashboard(t, v, "旅人营地")
		if !v.HasText("连接旅人营地") {
			t.Fatal(v.Texts())
		}
		clickDashboard(t, v, "查看指引")
		checkHistoryGuide(t, v, true)
		clickDashboard(t, v, "关闭指引")
		if v.HasText("保底详情") || !v.HasText("查看指引") {
			t.Fatal("manual guide did not close")
		}
		clickDashboard(t, v, "查看指引")
		clickDashboard(t, v, "收起指引")
		if v.HasText("保底详情") {
			t.Fatal("guide remained open")
		}
		p.campState = camp.State{Authorizing: true, Busy: true}
		p.publish()
		v.Advance(time.Second)
		if !v.HasText("取消授权") {
			t.Fatal("cancel not available")
		}
		p.campState = camp.State{OwnerID: "owner", Username: "demo", Discoveries: []camp.Candidate{{Region: "bili", Nickname: "小禾", UID: "123456", Level: 51}}}
		p.publish()
		v.Advance(time.Second)
		clickDashboard(t, v, "绑定")
		if !v.HasText("确认绑定") || p.campPrompt.OwnerID != "owner" {
			t.Fatal("missing binding confirmation")
		}
		clickDashboard(t, v, "取消")
		p.campState.Discoveries = nil
		p.campState.Cards = []camp.Card{{Summary: camp.Summary{ID: "one", Region: "bili", UID: "123456", Active: true, Revision: 1, Nickname: "小禾"}, Legacy: 50, Level: 51, Pulls: 310, Pending: true}}
		p.publish()
		v.Advance(time.Second)
		if !v.HasText("等待补传") || v.HasText("确认绑定") {
			t.Fatal(v.Texts())
		}
		// Existing cloud pulls do not imply this game session has loaded its history.
		row := p.campState.Cards[0]
		row.WaitingHistory = true
		p.campState.Cards = []camp.Card{row}
		p.publish()
		v.Advance(time.Second)
		checkHistoryGuide(t, v, true)
		if v.HasText("查看指引") {
			t.Fatal("redundant help while waiting")
		}
		clickDashboard(t, v, "关闭指引")
		row.Pulls++
		p.campState.Cards = []camp.Card{row}
		p.publish()
		v.Advance(time.Second)
		if v.HasText("保底详情") || !v.HasText("查看指引") {
			t.Fatal("sync reopened the closed guide")
		}
		clickDashboard(t, v, "查看指引")
		checkHistoryGuide(t, v, true)
		row.WaitingHistory = false
		p.campState.Cards = []camp.Card{row}
		p.publish()
		v.Advance(time.Second)
		if v.HasText("保底详情") || !v.HasText("查看指引") {
			t.Fatal("guide did not collapse after loading")
		}
		clickDashboard(t, v, "解绑")
		if !v.HasText("解除绑定") {
			t.Fatal("missing unbind confirmation")
		}
		clickDashboard(t, v, "取消")
		clickDashboard(t, v, "合并本机旧档（50 抽）")
		if !v.HasText("确认旧档案所属区服") {
			t.Fatal("unsafe migration")
		}
		clickDashboard(t, v, "取消")
		checkBindings(t, v)
	}
}

func checkHistoryGuide(t *testing.T, v *ui.Tester, automatic bool) {
	t.Helper()
	if _, ok := v.Find("关闭指引"); !ok || v.HasText("无需抽卡") {
		t.Fatal("guide needs a close button instead of a badge")
	}
	for _, label := range []string{"招募", "保底详情", "招募记录", "切换卡池", "弹窗左下角", "左上角下拉菜单"} {
		if !v.HasText(label) {
			t.Fatalf("missing %s in %v", label, v.Texts())
		}
	}
	text := strings.Join(v.Texts(), " ")
	if !strings.Contains(text, "旅人常驻、秘纹常驻、秘纹限时、旅人限时") ||
		strings.Contains(text, "「抓取记录」") == automatic ||
		strings.Contains(text, "「立即同步」") != automatic {
		t.Fatal(text)
	}
	checkBindings(t, v)
}

func TestTrackerHistoryGuide(t *testing.T) {
	p := dashboardPanel(t)
	p.tools = true
	s := newTracker(p, t.TempDir())
	p.tracker = s
	s.ready = true
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	checkHistoryGuide(t, v, false)
	clickDashboard(t, v, "关闭指引")
	clickDashboard(t, v, "招募记录")
	if v.HasText("保底详情") || !v.HasText("查看指引") {
		t.Fatal("switching tabs reopened the guide")
	}
	s.app.ActiveAccount = "another"
	p.publish()
	v.Advance(time.Second)
	checkHistoryGuide(t, v, false)
	s.app.ActiveAccount = ""
	p.publish()
	v.Advance(time.Second)
	clickDashboard(t, v, "查看指引")
	checkHistoryGuide(t, v, false)
	if v.HasText("没有符合条件的招募记录") {
		t.Fatal("empty account shown as filtered results")
	}
	s.app.Summary.Pulls = 10
	p.publish()
	v.Advance(time.Second)
	if v.HasText("保底详情") || !v.HasText("没有符合条件的招募记录") {
		t.Fatal("filter without matches should not suggest a new capture")
	}
	checkBindings(t, v)
}

func guideAnchor(t *testing.T, v *ui.Tester, label string) float32 {
	t.Helper()
	r, ok := v.Find(label)
	if !ok {
		t.Fatalf("missing guide anchor %q", label)
	}
	return r.Y
}

// Sample the content below the guide, not just the guide's opacity. A
// disappearing card must give back its space over the whole transition.
func checkGuideFold(t *testing.T, v *ui.Tester, label string, toggle func()) (float32, float32) {
	t.Helper()
	before := guideAnchor(t, v, label)
	toggle()
	v.Advance(32 * time.Millisecond)
	middle := guideAnchor(t, v, label)
	v.Advance(pageMotion)
	after := guideAnchor(t, v, label)
	if !(min(before, after)+1 < middle && middle < max(before, after)-1) {
		t.Fatalf("%s jumped instead of moving with the guide: %v -> %v -> %v", label, before, middle, after)
	}
	return before, after
}

func TestTrackerHistoryGuideMotion(t *testing.T) {
	for tab, anchor := range []string{"总抽数", "搜索旅人或卡池"} {
		t.Run(trackerTabs[tab], func(t *testing.T) {
			p := dashboardPanel(t)
			p.tools, p.animateUI = true, true
			p.tracker = newTracker(p, t.TempDir())
			p.tracker.ready, p.tracker.tab = true, tab
			v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
			v.Advance(time.Second)
			click := func(label string) {
				t.Helper()
				if err := v.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			open, shut := checkGuideFold(t, v, anchor, func() { click("关闭指引") })
			start, end := checkGuideFold(t, v, anchor, func() { click("查看指引") })
			if shut >= open || start != shut || end != open {
				t.Fatalf("layout did not round-trip: %v, %v, %v, %v", open, shut, start, end)
			}
			// A quick reversal should never allocate room for two guides.
			click("关闭指引")
			v.Frame()
			click("查看指引")
			for range 14 {
				if y := guideAnchor(t, v, anchor); y <= shut || y > open+0.5 {
					t.Fatalf("interrupted fold went outside the guide's bounds: %v, want (%v, %v]", y, shut, open)
				}
				v.Frame()
			}
			if y := guideAnchor(t, v, anchor); y != open {
				t.Fatalf("reopened guide left %v extra space", y-open)
			}
			v.SetReduceMotion(true)
			click("关闭指引")
			if y := guideAnchor(t, v, anchor); y != shut {
				t.Fatalf("reduced motion still moving: %v, want %v", y, shut)
			}
			checkBindings(t, v)
		})
	}
}

func TestCampHistoryGuideMotion(t *testing.T) {
	p := dashboardPanel(t)
	p.animateUI = true
	p.tracker = newTracker(p, p.dataDirectory)
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	v.Advance(time.Second)
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "旅人营地")
	checkGuideFold(t, v, "首次绑定需确认", func() {
		if err := v.Click("查看指引"); err != nil {
			t.Fatal(err)
		}
	})
	checkGuideFold(t, v, "首次绑定需确认", func() {
		if err := v.Click("关闭指引"); err != nil {
			t.Fatal(err)
		}
	})
	row := camp.Card{Summary: camp.Summary{ID: "demo", Region: "cn"}, WaitingHistory: true}
	p.campState = camp.State{OwnerID: "owner", Cards: []camp.Card{row}}
	p.publish()
	v.Advance(time.Second)
	checkGuideFold(t, v, "查看档案", func() {
		row.WaitingHistory, row.Pulls = false, 310
		p.campState.Cards = []camp.Card{row}
		p.publish()
	})
	if v.HasText("保底详情") || !v.HasText("查看指引") {
		t.Fatal("automatic collapse did not switch back to manual help")
	}
	checkBindings(t, v)
}

func TestCampArchiveReadOnly(t *testing.T) {
	p := dashboardPanel(t)
	p.tools = true
	s := newTracker(p, t.TempDir())
	p.tracker = s
	s.campLabel = "B服 · 123456"
	s.ready, s.tab = true, 1
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	checkHistoryGuide(t, v, true)
	s.app.Summary.Pulls = 310
	p.campState.Cards = []camp.Card{{Mirror: "other", WaitingHistory: true}}
	p.publish()
	v.Advance(time.Second)
	if v.HasText("保底详情") {
		t.Fatal("another account's game session opened this guide")
	}
	p.campState.Cards = []camp.Card{{Mirror: s.output, WaitingHistory: true}}
	p.publish()
	v.Advance(time.Second)
	checkHistoryGuide(t, v, true)
	clickDashboard(t, v, "关闭指引")
	if v.HasText("保底详情") {
		t.Fatal("archive guide remained open")
	}
	clickDashboard(t, v, "查看指引")
	checkHistoryGuide(t, v, true)
	if v.HasText("数据管理") || v.HasText("账号与设置") {
		t.Fatal("archive exposed edit actions")
	}
	clickDashboard(t, v, "旅人好感度")
	if s.tab != 3 || v.HasText("读取好感度") || v.HasText("保底详情") {
		t.Fatal("mirror not read-only")
	}
	checkBindings(t, v)
	clickDashboard(t, v, "招募记录")
	p.closeTools()
	v.Advance(time.Second)
	if !v.HasText("连接旅人营地") || p.tracker.campLabel != "" || p.tracker.output != filepath.Join(p.dataDirectory, "tracker") {
		t.Fatal("did not restore native tracker", v.Texts())
	}
	checkBindings(t, v)
}
