// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/internal/updatefeed"
)

const updatePayload = "fixture: NoyaBox portable"

func fixtureUpdate(t *testing.T) (updateClient, updatefeed.Release) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := updatefeed.Release{Tag: "v1.1.0", DownloadURL: toolboxMirrorOrigin + "/packages/NoyaBox-v1.1.0.exe", InstallerURL: toolboxMirrorOrigin + "/packages/NoyaBox-Setup-v1.1.0.exe", Size: int64(len(updatePayload)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(updatePayload)))}
	r.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, r.Message()))
	c := updateClient{key: pub, local: "v1.0.0", dir: t.TempDir()}
	return c, r
}

func mockFeed(t *testing.T, r updatefeed.Release, payload string, count *int) *http.Client {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"tag_name": "v2.3.2", "noyabox": r})
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		body := string(raw)
		switch req.URL.String() {
		case toolboxUpdateMirrorURL:
		case r.DownloadURL:
			*count++
			body = payload
			if payload == "redirect" {
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://other.example/file"}}, Body: http.NoBody}, nil
			}
		default:
			t.Fatalf("unexpected address %q", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}, nil
	})}
}

func TestSignedToolboxUpdate(t *testing.T) {
	for _, name := range []string{"NoyaBox.exe", "我改过名的工具箱 v1.0.0.exe"} {
		t.Run(name, func(t *testing.T) {
			c, r := fixtureUpdate(t)
			target := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			count := 0
			c.client = mockFeed(t, r, updatePayload, &count)
			for range 2 {
				got, status, _ := c.check(t.Context(), false, func(tag string) {
					if tag != r.Tag {
						t.Fatalf("offered %q", tag)
					}
				})
				if r != got || !strings.Contains(status, "已就绪") || count != 1 {
					t.Fatal(status, count)
				}
			}
			assertFile := func(path, want string) {
				t.Helper()
				b, err := os.ReadFile(path)
				if string(b) != want || err != nil {
					t.Fatalf("%q = %q, %v", path, b, err)
				}
			}
			assertFile(target, "original")
			if err := os.WriteFile(c.cache(), []byte(strings.Repeat("x", len(updatePayload))), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := c.prepare(target, r); err == nil {
				t.Fatal("tampered download was trusted")
			}
			assertFile(target, "original")
			if got, _, _ := c.check(t.Context(), true, func(string) {}); got != r || count != 2 {
				t.Fatal("failed to replace corrupt cache")
			}
			swap, err := c.prepare(target, r)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Remove(swap.staged); err != nil {
				t.Fatal(err)
			}
			if swap.commit() == nil {
				t.Fatal("missing staged file succeeded")
			}
			assertFile(target, "original")
			swap, err = c.prepare(target, r)
			if err != nil {
				t.Fatal(err)
			}
			if err = swap.commit(); err != nil {
				t.Fatal(err)
			}
			assertFile(target, updatePayload)
			assertFile(target+backupSuffix, "original")
			c.finish(target)
			assertFile(target+backupSuffix, "original")
			c.local = r.Tag
			c.finish(target)
			for _, path := range []string{target + backupSuffix, c.cache(), filepath.Join(c.dir, receiptName)} {
				if _, err = os.Stat(path); !os.IsNotExist(err) {
					t.Errorf("leftover %s", path)
				}
			}
			assertFile(target, updatePayload)
		})
	}
}

func TestToolboxUpdateRejectsInvalidFiles(t *testing.T) {
	for _, problem := range []string{"bad signature", "substituted URL", "bad size", "invalid digest", "same version", "downgrade", "short", "oversize", "corrupt", "redirect", "cancelled"} {
		t.Run(problem, func(t *testing.T) {
			c, r := fixtureUpdate(t)
			payload := updatePayload
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			wantGets := 0
			switch problem {
			case "bad signature":
				r.Signature = ""
			case "substituted URL":
				r.DownloadURL = "https://other.example/NoyaBox-v1.1.0.exe"
			case "bad size":
				r.Size++
			case "invalid digest":
				r.SHA256 = strings.Repeat("0", 64)
			case "same version":
				c.local = "1.1.0"
			case "downgrade":
				c.local = "v1.2.0"
			case "short":
				payload = payload[:3]
				wantGets = 1
			case "oversize":
				payload += "!"
				wantGets = 1
			case "corrupt":
				payload = "z" + payload[1:]
				wantGets = 1
			case "redirect":
				payload = problem
				wantGets = 1
			case "cancelled":
				cancel()
			}
			count := 0
			c.client = mockFeed(t, r, payload, &count)
			got, _, _ := c.check(ctx, false, func(string) {})
			if got.Tag != "" || count != wantGets {
				t.Fatalf("accepted %s, gets=%d", got.Tag, count)
			}
			if items, err := os.ReadDir(c.dir); err != nil || len(items) != 0 {
				t.Fatal("unexpected files", items, err)
			}
		})
	}
}

func TestToolboxUpdateIgnoresStellaVersion(t *testing.T) {
	for _, hasNoyaBox := range []bool{false, true} {
		c, _ := fixtureUpdate(t)
		github := 0
		c.client = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
			body := `{"tag_name":"v2.3.2"}`
			switch req.URL.String() {
			case toolboxUpdateMirrorURL:
			case toolboxGitHubReleaseURL:
				github++
				body = `{"tag_name":"v2.3.1","assets":[{"name":"ss-cafe-tool-v2.3.1.exe"}]}`
				if hasNoyaBox {
					body = `{"tag_name":"v1.0.1","assets":[{"name":"NoyaBox-v1.0.1.exe"}]}`
				}
			default:
				t.Fatalf("unexpected download %s", req.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		if got, _, link := c.check(t.Context(), false, func(string) {}); github != 0 || got.Tag != "" || link != "" {
			t.Fatal("background used legacy feed or GitHub")
		}
		for _, manual := range []bool{false, true} {
			var status, link string
			if manual {
				status, link = checkToolboxUpdate(t.Context(), c.local, c.client, toolboxUpdateMirrorURL, toolboxGitHubReleaseURL)
			} else {
				_, status, link = c.check(t.Context(), true, func(string) {})
			}
			if strings.Contains(status, "2.3.") || (link != "") != hasNoyaBox || (link != "" && !strings.HasSuffix(link, "/tag/v1.0.1")) {
				t.Fatal(status, link)
			}
		}
	}
}

func TestToolboxUpdateReadyControl(t *testing.T) {
	p := dashboardPanel(t)
	p.animateUI = true
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	v.Advance(time.Second)
	if v.HasText("重启更新") {
		t.Fatal("offered before verified download")
	}
	p.pendingUpdate.Tag = "v1.1.0"
	p.transfers = map[launcherRegion]*gameTransfer{regionJP: {region: regionJP}}
	p.publish()
	v.Advance(time.Second)
	btn, ok := v.Find("重启更新")
	if !ok || btn.X < 0 || btn.X+btn.W > launcherMinWidth {
		t.Fatal("update button clipped", btn)
	}
	clickDashboard(t, v, "重启更新")
	if !v.HasText("暂时无法重启") || p.installingUpdate || len(p.transfers) != 1 {
		t.Fatal("busy download not protected")
	}
	clickDashboard(t, v, "知道了")
	clickDashboard(t, v, "设置")
	clickDashboard(t, v, "关于")
	if !v.HasText("工具箱更新") || !v.HasText("检查更新") {
		t.Fatal(v.Texts())
	}
	checkBindings(t, v)
}
