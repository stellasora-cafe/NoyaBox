// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/tracker"
)

func TestTrackerWorkbenchNavigation(t *testing.T) {
	p := &panel{tools: true, theme: func(bool) *ui.Theme { return ui.LightTheme() }}
	s := newTracker(p, t.TempDir())
	p.tracker = s
	s.ready = true
	s.source = "Go 原生"
	s.status = "引擎已连接"
	s.app = tracker.AppState{ActiveAccount: "one", ArchivePath: "tracker/records.json", Accounts: []tracker.Account{{Key: "one", Name: "旅行者", UID: "12345"}}, Summary: tracker.Summary{UID: "12345", Categories: []tracker.Category{{Name: "常驻", Limit: 80, Pity: 40}}}}
	s.home.RecentFive = []tracker.RecentFive{{Name: "测试五星"}}
	interval := 60
	s.records = tracker.RecordsQueryResult{
		Pools: []tracker.Pool{{Name: "测试卡池", Well: true, Entries: []tracker.PoolEntry{
			{ItemID: 86023, Kind: "reward", Name: "雪夜限定简历自选包", Result: "井", Reward: true},
			{ItemID: 166, Kind: "traveler", Name: "小禾（圣夜）", Result: "UP"},
			{ItemID: 158, Kind: "traveler", Name: "菈露（圣夜）", Result: "副UP", Interval: &interval},
		}}},
		PageInfo: tracker.PageInfo{Total: 1, Page: 1, PageSize: 30},
	}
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
		if i == 6 && (!view.HasText("Go 原生") || !view.HasText("同步资源")) {
			t.Fatalf("账号与设置缺少引擎来源或同步操作: %v", view.Texts())
		}
		if i == 1 {
			view.Advance(300 * time.Millisecond)
			for _, item := range []string{"雪夜限定简历自选包", "小禾（圣夜）", "菈露（圣夜）", "副UP", "60 抽"} {
				if !view.HasText(item) {
					t.Errorf("卡池分组缺少 %s", item)
				}
			}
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
		for _, forbidden := range []string{"hhmx", "rem", "蕾姆", "雷姆", "上传", "优选 ip", "切换节点", "重新测速"} {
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
