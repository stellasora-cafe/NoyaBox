// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

func TestTrackerWorkbenchNavigation(t *testing.T) {
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "")
	p := &panel{tools: true, theme: func(bool) *ui.Theme { return ui.LightTheme() }}
	dir := t.TempDir()
	p.cloud = newCloudNetwork(dir)
	s := newTracker(p, dir)
	p.tracker = s
	s.ready = true
	s.source = "Go 原生"
	s.status = "引擎已连接"
	s.app = tracker.AppState{ActiveAccount: "one", ArchivePath: "tracker/records.json", Accounts: []tracker.Account{{Key: "one", Name: "旅行者", UID: "12345"}}, Summary: tracker.Summary{UID: "12345", Categories: []tracker.Category{{Name: "常驻", Limit: 80, Pity: 40}}}}
	s.home.RecentFive = []tracker.RecentFive{{Name: "测试五星"}}
	s.records = tracker.RecordsQueryResult{Pools: []tracker.Pool{{Name: "测试卡池", Entries: []tracker.PoolEntry{{Name: "测试五星", Result: "UP"}}}}, PageInfo: tracker.PageInfo{Total: 1, Page: 1, PageSize: 30}}
	s.roster.Characters = []tracker.Character{{Name: "测试旅人", Level: 60, ID: 11}}
	s.affinity = tracker.AffinityData{UID: "98765", Entries: []tracker.AffinityEntry{{Name: "测试旅人", Ratio: 0.5}}}
	s.calendar.Items = []tracker.CalendarItem{{Name: "测试活动"}}
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for i, label := range trackerTabs {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		if s.tab != i {
			t.Fatalf("点击 %s 后页面为 %d", label, s.tab)
		}
		want := []string{"卡池保底", "测试卡池", "测试旅人", "⚠ 缓存 UID 98765 与当前账号 UID 12345 不一致", "测试活动", "档案文件", "账号管理"}[i]
		if !view.HasText(want) {
			t.Fatalf("%s 缺少 %s: %v", label, want, view.Texts())
		}
		if i == 6 && !view.HasText("Go 原生") {
			t.Fatalf("native engine source missing: %v", view.Texts())
		}
		if i == 6 {
			if !view.HasText("切换节点") || !view.HasText("重新测速") || p.cloud.transportFor(tracker.DefaultDataURL) == http.DefaultTransport {
				t.Fatal("preferred node controls or transport missing")
			}
			if err := view.Click("Cloudflare 优选 IP"); err != nil {
				t.Fatal(err)
			}
			if p.cloud.transportFor(tracker.DefaultDataURL) != http.DefaultTransport || newCloudNetwork(dir).enabled.Load() {
				t.Fatal("tracker toggle did not change live routing and persist")
			}
			if err := view.Click("Cloudflare 优选 IP"); err != nil {
				t.Fatal(err)
			}
			shared := newPatchManager(dir, regionCN, defaultPatchSettings(regionCN), p.cloud.selector)
			expected := p.cloud.transportFor(tracker.DefaultDataURL)
			if expected == http.DefaultTransport || p.cloud.transportFor(toolboxUpdateMirrorURL) != expected ||
				shared.RemoteClient.BestCF != p.cloud.selector || shared.ProbeClient.BestCF != p.cloud.selector ||
				p.cloud.transportFor(toolboxGitHubReleaseURL) != http.DefaultTransport || !newCloudNetwork(dir).enabled.Load() {
				t.Fatal("preferred routing or shared localization selector incorrect")
			}
		}
		if i == 1 {
			checkBindings(t, view)
			if err := view.Click("详细记录"); err != nil {
				t.Fatal(err)
			}
			if err := view.Focus("搜索旅人或卡池"); err != nil {
				t.Fatal(err)
			}
			view.Type("测试")
			s.records.Records = []tracker.Record{{RecentFive: tracker.RecentFive{Name: "测试明细"}}}
			p.publish()
			view.Frame()
			if !view.Focused("搜索旅人或卡池") || s.query.Query != "测试" {
				t.Fatal("record results interrupted query editing")
			}
			if !view.HasText("测试明细") {
				t.Fatal("详细记录表未显示数据")
			}
		}
		if i == 5 {
			for _, item := range []string{"数据管理", "tracker/records.json", "导入 JSON / CSV", "导出 JSON / CSV", "生成分享文件", "备份归档", "打开输出目录"} {
				if !view.HasText(item) {
					t.Errorf("%s 缺少 %s", label, item)
				}
			}
		}
		rendered := strings.ToLower(fmt.Sprint(view.Texts(), view.AccessAll()))
		for _, forbidden := range []string{"hhmx", "rem", "蕾姆", "雷姆", "上传"} {
			if strings.Contains(rendered, forbidden) {
				t.Errorf("%s 出现 %q", label, forbidden)
			}
		}
	}
	if item, ok := view.AccessNamed("删除"); !ok || !item.Disabled {
		t.Fatal("最后一个账号仍可删除")
	}
	if !view.HasText("引擎运行信息") || view.HasText("第三方许可") {
		t.Fatal("引擎运行信息应保留，第三方许可应移至启动器设置")
	}
	if err := view.Click("创建账号"); err != nil {
		t.Fatal(err)
	}
	if err := view.Focus("账号名称"); err != nil {
		t.Fatal(err)
	}
	view.Type("旅行者")
	for _, size := range [][2]float32{{launcherMinWidth, launcherMinHeight}, {1480, 900}} {
		view.Resize(size[0], size[1])
		view.Frame()
		if !view.Focused("账号名称") || s.name != "旅行者" {
			t.Fatal("resizing reset the account form", size)
		}
	}
	if !view.Focused("账号名称") || s.name != "旅行者" {
		t.Fatal("account input lost focus or edits", s.name)
	}
	if next, ok := view.AccessNamed("继续"); !ok || next.Disabled {
		t.Fatal("valid account name did not enable submit")
	}
	checkBindings(t, view)
	if _, ok := view.Find("继续"); !ok {
		t.Fatal("创建账号表单未打开")
	}
}

func TestTrackerCalendarStatus(t *testing.T) {
	for _, tc := range []struct {
		start, end int64
		status     string
	}{{101, 200, "即将开始"}, {100, 200, "进行中"}, {50, 100, "已结束"}, {0, 0, "常驻"}} {
		got, _ := eventStatus(tracker.CalendarItem{StartAt: tc.start, EndAt: tc.end}, 100)
		if got != tc.status {
			t.Errorf("got %s, want %s", got, tc.status)
		}
	}
}
