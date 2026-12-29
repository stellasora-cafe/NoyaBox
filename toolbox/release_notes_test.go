// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

func notesResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestReleaseNotesSource(t *testing.T) {
	const tag = "v1.10.0"
	const published = `"tag_name":"v1.10.0","published_at":"2026-01-01T00:00:00Z"`
	for _, tc := range []struct{ name, body, want string }{
		{"stable", `{` + published + `,"body":"## 改进\r\n- **支持**暂停\n* 修复崩溃","download_url":"https://example.org/file"}`, "改进\n• 支持暂停\n• 修复崩溃"},
		{"other tag", `{"tag_name":"v1.11.0","published_at":"2026-01-01T00:00:00Z","body":"other"}`, ""},
		{"draft", `{` + published + `,"draft":true,"body":"draft"}`, ""},
		{"prerelease", `{` + published + `,"prerelease":true,"body":"preview"}`, ""},
		{"unpublished", `{"tag_name":"v1.10.0","body":"not public"}`, ""},
		{"missing", `{` + published + `}`, ""},
		{"malformed", `{` + published + `,"body":123}`, ""},
		{"too large", `{` + published + `,"body":"` + strings.Repeat("x", 1<<20) + `"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != "https://api.github.com/repos/stellasora-cafe/NoyaBox/releases/tags/"+tag {
					t.Fatal(req.URL)
				}
				if _, ok := req.Context().Deadline(); !ok {
					t.Fatal("notes must time out")
				}
				return notesResponse(tc.body), nil
			})}
			if got := fetchReleaseNotes(t.Context(), client, tag); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	calls := 0
	client := &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.org/notes"}}, Body: http.NoBody}, nil
	})}
	for _, version := range []string{"", "v1.2.3-rc.1", "../latest", tag} {
		if fetchReleaseNotes(t.Context(), client, version) != "" {
			t.Fatal(version)
		}
	}
	if calls != 1 {
		t.Fatal("invalid tag or redirect requested", calls)
	}
	got := releaseNotesText("- \u202e\x00" + strings.Repeat("星", maxReleaseNotes))
	if !strings.HasPrefix(got, "• 星") || !strings.HasSuffix(got, "…") || utf8.RuneCountInString(got) != maxReleaseNotes {
		t.Fatal("unsafe or incorrectly truncated text")
	}
}

func waitForNotes(t *testing.T, v *ui.Tester, text string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !v.HasText(text) {
		if time.Now().After(deadline) {
			t.Fatalf("missing %q in %q", text, v.Texts())
		}
		v.Frame()
	}
	v.Advance(500 * time.Millisecond)
}

func TestReleaseNotesDialog(t *testing.T) {
	saved := httpClient
	t.Cleanup(func() { httpClient = saved })
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		tag := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		return notesResponse(fmt.Sprintf(`{"tag_name":%q,"published_at":"2026-01-01T00:00:00Z","body":%q}`, tag, "- "+tag+" 修复已知问题\n"+strings.Repeat("- 改进下载体验\n", 100))), nil
	})}
	p := dashboardPanel(t)
	p.animateUI = true
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	defer v.Close()
	v.Advance(time.Second)
	v.SetWindowActive(false)
	p.pendingUpdate.Tag = "v1.10.0"
	p.toolboxUpdate, p.releaseURL = toolboxReleaseStatus("v1.0.0", p.pendingUpdate.Tag)
	p.publish()
	v.Advance(time.Second)
	if v.HasText("关闭更新日志") {
		t.Fatal("dialog opened in the background")
	}
	v.SetWindowActive(true)
	waitForNotes(t, v, "• v1.10.0 修复已知问题")
	for _, label := range []string{"尘沙工具箱 v1.10.0 已就绪", "关闭更新日志", "稍后再说", "重启更新", "历史版本"} {
		if r, ok := v.Find(label); !ok || r.X < 0 || r.Y < 0 || r.X+r.W > launcherMinWidth || r.Y+r.H > launcherMinHeight {
			t.Fatal("clipped", label, r)
		}
	}
	clickDashboard(t, v, "稍后再说")
	if v.HasText("关闭更新日志") || !v.HasText("重启更新") || readAppearance(p.dataDirectory).SeenUpdate != "v1.10.0" || p.installingUpdate {
		t.Fatal("dismiss lost the ready update or did not persist")
	}
	p.pendingUpdate.Tag = ""
	p.publish()
	p.pendingUpdate.Tag = "v1.10.0"
	p.publish()
	v.Advance(time.Second)
	if v.HasText("关闭更新日志") {
		t.Fatal("repeated the same version")
	}
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "关于")
	if !v.HasText("查看新版") {
		t.Fatal("missing original release link")
	}
	clickDashboard(t, v, "更新日志")
	waitForNotes(t, v, "• v1.10.0 修复已知问题")
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if v.HasText("关闭更新日志") || !v.HasText("第三方许可") || !p.settingsOpen {
		t.Fatal("Escape left About")
	}
	clickDashboard(t, v, "关闭设置")
	clickDashboard(t, v, "下载游戏")
	p.pendingUpdate.Tag = "v2.0.0"
	p.publish()
	v.Advance(time.Second)
	if v.HasText("关闭更新日志") {
		t.Fatal("interrupted the download page")
	}
	clickDashboard(t, v, "重启更新")
	waitForNotes(t, v, "• v2.0.0 修复已知问题")
	clickDashboard(t, v, "关闭更新日志")
	if p.appearance.SeenUpdate != "v2.0.0" || p.installingUpdate {
		t.Fatal("failed to dismiss the next version")
	}
	checkBindings(t, v)
}

func TestReleaseNotesDoNotBlockRestart(t *testing.T) {
	saved := httpClient
	t.Cleanup(func() { httpClient = saved })
	canceled := make(chan struct{})
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/v1.2.0") {
			<-req.Context().Done()
			close(canceled)
			return nil, req.Context().Err()
		}
		return nil, fmt.Errorf("offline")
	})}
	p := dashboardPanel(t)
	p.appearance.Dark = true
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	defer v.Close()
	p.pendingUpdate.Tag = "v1.2.0"
	p.transfers = map[launcherRegion]*gameTransfer{regionJP: {region: regionJP}}
	p.publish()
	v.Frame()
	if v.HasText("关闭更新日志") {
		t.Fatal("interrupted game transfer")
	}
	p.transfers = nil
	p.publish()
	v.Frame()
	if !v.HasText("正在读取更新日志") || !v.HasText("重启更新") {
		t.Fatal(v.Texts())
	}
	p.pendingUpdate.Tag = ""
	p.publish()
	v.Advance(time.Second)
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("withdrawn offer did not cancel notes")
	}
	if v.HasText("重启更新") || v.HasText("关闭更新日志") || p.appearance.SeenUpdate != "" {
		t.Fatal("withdrawn update still available")
	}
	p.pendingUpdate.Tag = "v1.3.0"
	p.publish()
	waitForNotes(t, v, "暂时无法获取更新日志")
	p.transfers = map[launcherRegion]*gameTransfer{regionJP: {region: regionJP}}
	p.publish()
	clickDashboard(t, v, "重启更新")
	if !v.HasText("暂时无法重启") || p.installingUpdate || p.pendingUpdate.Tag != "v1.3.0" {
		t.Fatal("did not use the existing restart guard")
	}
	checkBindings(t, v)
}
