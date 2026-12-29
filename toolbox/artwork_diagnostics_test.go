// SPDX-License-Identifier: MIT
package toolbox

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc64"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

// Drive the real refresh and the manual export entry with no external traffic.
func TestArtworkCacheExport(t *testing.T) {
	dir := t.TempDir()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	art := "https://" + cnProfile.images[0]
	old := httpClient
	t.Cleanup(func() { httpClient = old; evidence.Traffic.Reset() })
	var calls atomic.Int32
	httpClient = &http.Client{Transport: testCatalogTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/api/launcher/base/config":
			body = fmt.Sprintf(`{"launcher_background_img":%q,"launcher_background_img_crc64":"%d"}`, art+"/wall", crc64.Checksum(data.Bytes(), checksumTable))
		case "/api/launcher/operations/resource":
			body = fmt.Sprintf(`{"operations_resource_open":true,"operations_banner_list":[{"banner_img":%q},{"banner_img":%q}]}`, art+"/one?LEAK_CANARY", art+"/two")
		case "/wall", "/one", "/two":
			calls.Add(1)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
		default:
			return nil, fmt.Errorf("unexpected request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":200,"data":` + body + "}"))}, nil
	})}
	run := func(name string, want int, cache [3]int) {
		t.Helper()
		evidence.Traffic.Reset()
		calls.Store(0)
		now := time.Now()
		entry := &regionCacheEntry{versionCheckedAt: now}
		p := &panel{parent: t.Context(), dataDirectory: dir, region: regionCN, regionCache: map[launcherRegion]*regionCacheEntry{regionCN: entry}}
		callbacks := make(chan func(), 10)
		post := func(f func()) { callbacks <- f }
		p.refreshRegion(now, post)
		p.refreshRegion(now, post) // in flight, must not count another lookup
		timeout := time.After(10 * time.Second)
		for entry.wallpaperLoading || entry.operationsLoading {
			select {
			case f := <-callbacks:
				f()
			case <-timeout:
				t.Fatal("refresh timeout")
			}
		}
		if p.background == nil || len(p.banners) != 2 {
			t.Fatal("missing artwork")
		}
		p.refreshRegion(now, post) // fresh in memory, no new lookup
		panel := dashboardPanel(t)
		v := ui.NewTester(panel.view, launcherMinWidth, launcherMinHeight)
		defer v.Close()
		clickDashboard(t, v, "设置")
		clickDashboard(t, v, "本地诊断")
		clickDashboard(t, v, "预览网络摘要")
		b, err := panel.selected.Manual("", false)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := b.ZIP()
		if err != nil || bytes.Contains(raw, []byte("LEAK_CANARY")) {
			t.Fatal("unsafe ZIP", err)
		}
		z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		f, err := z.Open("fault.json")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var fault struct{ Network []evidence.Stats }
		if err := json.NewDecoder(f).Decode(&fault); err != nil {
			t.Fatal(err)
		}
		for _, row := range fault.Network {
			if row.Category != "artwork" {
				continue
			}
			t.Logf("%s downloads=%d reported=%d cache=%v", name, calls.Load(), row.Requests, row.Cache)
			if int(calls.Load()) != want || row.Requests != want || row.Cache != cache || row.Abnormal() {
				t.Errorf("%s want %d %v", name, want, cache)
			}
			return
		}
		t.Error("missing artwork row")
	}
	// The standalone launcher without the banner cache has no dataDir
	// argument. Once the two features are combined, require all three slots.
	if _, legacy := any(cnProfile).(interface {
		loadNews(context.Context, func([]announcementGroup)) (newsPresentation, error)
	}); legacy {
		run("wallpaper-only-cold", 3, [3]int{0, 1, 0})
		run("wallpaper-only-warm", 2, [3]int{1, 0, 0})
		return
	}
	run("cold", 3, [3]int{0, 3, 0})
	run("warm", 0, [3]int{3, 0, 0})
	path := filepath.Join(dir, "stella-banner-cn-0")
	if err := os.Truncate(path, 5); err != nil {
		t.Fatal(err)
	}
	run("damaged", 1, [3]int{2, 1, 1})
	when := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	run("expired", 1, [3]int{2, 1, 0})
}
