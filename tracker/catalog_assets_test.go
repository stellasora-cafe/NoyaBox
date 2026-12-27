package tracker

import (
	"bytes"
	"errors"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCatalogEmbeddedServers(t *testing.T) {
	for _, key := range serverOrder {
		t.Run(key, func(t *testing.T) {
			c, err := loadCatalog(t.TempDir(), serverProfiles[key])
			storageOK(t, err)
			if len(c.items) != 160 || len(c.banners) != 84 {
				t.Fatalf("items %d banners %d", len(c.items), len(c.banners))
			}
			for kind, id := range c.portraits {
				if _, _, err := ReadPortrait("", kind, id); err != nil {
					t.Errorf("missing %s portrait for %d: %v", kind, id, err)
				}
			}
			for gid, id := range map[int]int{10121: 121, 10166: 166, 20121: 214070, 20166: 214072} {
				banner, ok := c.PoolInfo(gid)
				if !ok || !c.IsFiveStar(id) || banner.UP != c.ItemName(id) || banner.Start == "" || banner.End <= banner.Start {
					t.Errorf("invalid featured item %d for banner %d: %+v", id, gid, banner)
				}
			}
			if !c.IsActivityPool(1001) || c.IsActivityPool(1) || c.IsActivityPool(2) || c.IsActivityPool(5) {
				t.Fatal("special-pool classification")
			}
			for _, k := range []int{1, 2, 5, 1001} {
				info, ok := c.PoolInfo(k)
				if !ok || info.Name == "" || info.Type == "" {
					t.Fatal(k, info)
				}
			}
			for _, id := range []int{161, 199, 214000, 214999} {
				if !c.IsFiveStar(id) || c.ItemKind(id) == "unknown" {
					t.Fatal(id)
				}
			}
			if c.ItemKind(103) != "unknown" || c.IsFiveStar(103) || c.IsGachaItem(997) || c.IsGachaItem(998) || c.IsGachaItem(999) {
				t.Fatal("rarity or exclusion mismatch")
			}
			info, _ := c.PoolInfo(5)
			switch key {
			case "cn":
				if c.ItemName(103) != "琥珀" || info.Name != "幸运启封" || info.UP != "苍兰" {
					t.Fatal(info, c.ItemName(103))
				}
			case "jp":
				if c.ItemName(103) != "コハク" || info.Name != "スタートダッシュ採用" || info.UP != "フリージア" {
					t.Fatal(info, c.ItemName(103))
				}
			}
			updated, n := c.registerItemNames(map[int]string{199: "新角色", 214999: "新秘纹", 1: "无效", 103: "旧名称"})
			if n != 2 || updated.ItemName(199) != "新角色" || c.ItemName(199) == "新角色" || updated.Version() == c.Version() {
				t.Fatal("live name registration")
			}
		})
	}
}
func TestCatalogEmbeddedPortraits(t *testing.T) {
	for kind, n := range map[string]int{"traveler": 44, "disc": 73, "emblem": 9, "reward": 1} {
		entries, err := portraitAssets.ReadDir("assets/" + kind + "s")
		storageOK(t, err)
		if len(entries) != n {
			t.Fatal(kind, len(entries))
		}
		for _, e := range entries {
			id, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".png"))
			storageOK(t, err)
			key, b, err := ReadPortrait("", kind, id)
			storageOK(t, err)
			if key == "" {
				t.Fatal("empty key")
			}
			im, err := png.Decode(bytes.NewReader(b))
			storageOK(t, err)
			if im.Bounds().Empty() {
				t.Fatal(key)
			}
		}
	}
	root := t.TempDir()
	_, b, err := ReadPortrait("", "traveler", 114)
	storageOK(t, err)
	path := filepath.Join(root, "assets", "travelers", "103.png")
	storageOK(t, writeDiskFile(path, b))
	key, override, err := ReadPortrait(root, "角色", 103)
	storageOK(t, err)
	if key != path || !bytes.Equal(b, override) {
		t.Fatal(key)
	}
	if _, _, err = ReadPortrait(root, "traveler", 999999); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
func TestCatalogRefreshLocalSnapshot(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	p := serverProfiles["jp"]
	c, err := loadCatalog(s.root, p)
	storageOK(t, err)
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "")
	unchanged, result, err := s.refreshCatalog(t.Context(), c, "off", nil)
	storageOK(t, err)
	if unchanged != c || !result.Offline {
		t.Fatal(result)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/snapshots/assets/travelers/199.png", func(w http.ResponseWriter, r *http.Request) {
		_, data, err := ReadPortrait("", "traveler", 103)
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/snapshots/jp/catalog.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":1,"server":"jp","lang":"jp","items":[{"id":199,"kind":"traveler","name":"新しい旅人","rarity":5}]}`))
	})
	mux.HandleFunc("/snapshots/jp/banners.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"banners":[{"gid":10999,"name":"遠い星","start":"2026-12-01","end":"2026-12-31","type":"期間限定","up":"新しい旅人"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", srv.URL+"/snapshots")
	next, result, err := s.refreshCatalog(t.Context(), c, "", nil)
	storageOK(t, err)
	if result.Registered != 1 || next.Version() == c.Version() {
		t.Fatal(result)
	}
	restored, err := loadCatalog(s.root, p)
	storageOK(t, err)
	info, _ := restored.PoolInfo(10999)
	if restored.ItemName(199) != "新しい旅人" || info.UP != restored.ItemName(199) || restored.ItemName(103) != "コハク" {
		t.Fatal(info)
	}
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "")
	storageOK(t, writeDiskJSON(filepath.Join(s.root, "server.json"), serverSettings{Server: "jp", DataURL: srv.URL + "/snapshots"}))
	storageDo(t, s, func(tx *storageTx) { storageOK(t, tx.saveServer("jp", true)) })
	_, configured, err := s.refreshCatalog(t.Context(), restored, "", nil)
	storageOK(t, err)
	if configured.Offline || configured.Failed != 0 {
		t.Fatal("lost configured snapshot source", configured)
	}
	cachePath := filepath.Join(s.root, catalogFileName(p))
	orig := storageBytes(t, cachePath)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "catalog.json") {
			_, _ = w.Write([]byte(`{"items":[{"id":199,"kind":"traveler","name":"rejected","rarity":5}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"server":"cn","banners":[]}`))
	}))
	defer bad.Close()
	failed, status, err := s.refreshCatalog(t.Context(), restored, bad.URL, nil)
	if err == nil || status.Failed != 1 || failed != restored || !bytes.Equal(orig, storageBytes(t, cachePath)) {
		t.Fatal("invalid banner installed a partial catalog")
	}
	srv.Close()
	fallback, result, err := s.refreshCatalog(t.Context(), restored, "", nil)
	storageOK(t, err)
	if fallback != restored || result.Failed != 1 {
		t.Fatal(result)
	}
	cache := filepath.Join(s.root, catalogFileName(p))
	if err = os.WriteFile(cache, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	fallback, err = loadCatalog(s.root, p)
	storageOK(t, err)
	if fallback.ItemName(103) != "コハク" {
		t.Fatal("invalid disk cache poisoned catalog")
	}
}

func TestResolveDataURL(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "")
	if got := ResolveDataURL(root, ""); got != DefaultDataURL {
		t.Fatal(got)
	}
	storageOK(t, writeDiskJSON(filepath.Join(root, "server.json"), serverSettings{DataURL: "https://file.test"}))
	if got := ResolveDataURL(root, ""); got != "https://file.test" {
		t.Fatal(got)
	}
	if got := ResolveDataURL(root, "https://option.test"); got != "https://option.test" {
		t.Fatal(got)
	}
	for _, disabled := range []string{"off", " None ", "DISABLED"} {
		if got := ResolveDataURL(root, disabled); got != "" {
			t.Fatal(got)
		}
	}
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "https://env.test")
	if got := ResolveDataURL(root, "off"); got != "https://env.test" {
		t.Fatal(got)
	}
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "off")
	if got := ResolveDataURL(root, "https://option.test"); got != "" {
		t.Fatal(got)
	}
}

func TestSyncIncrementalPortraitsWithCustomClient(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "")
	t.Setenv("STELLASORA_SERVER", "cn")
	_, image, err := ReadPortrait("", "traveler", 103)
	storageOK(t, err)
	requests := map[string]int{}
	client := &http.Client{Timeout: time.Nanosecond, CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	client.Transport = calendarTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "cloud.test" {
			t.Errorf("forbidden destination %s", req.URL)
			return calendarTestResponse(403, strings.NewReader("")), nil
		}
		path := req.URL.Path
		requests[path]++
		switch path {
		case "/tracker/cn/catalog.json":
			return calendarTestJSON(`{"items":[
				{"id":199,"name":"新旅人","kind":"traveler","rarity":5},
				{"id":198,"name":"四星旅人","kind":"traveler","rarity":4},
				{"id":214999,"name":"新秘纹","kind":"disc","rarity":5},
				{"id":214998,"name":"无效图片","kind":"disc","rarity":5},
				{"id":214997,"name":"超大图片","kind":"disc","rarity":5},
				{"id":214996,"name":"四星秘纹","kind":"disc","rarity":4},
				{"id":214995,"name":"无图片","kind":"disc","rarity":5}
			]}`), nil
		case "/tracker/cn/banners.json":
			return calendarTestJSON(`{"banners":[{"gid":10999,"name":"新卡池","type":"限定","choice_reward":{"id":86099,"name":"自选包"}}]}`), nil
		case "/tracker/assets/travelers/199.png", "/tracker/assets/discs/214999.png", "/tracker/assets/rewards/86099.png":
			return calendarTestResponse(200, bytes.NewReader(image)), nil
		case "/tracker/assets/discs/214998.png":
			return calendarTestResponse(200, strings.NewReader("<html>no image")), nil
		case "/tracker/assets/discs/214997.png":
			return calendarTestResponse(200, bytes.NewReader(append(bytes.Clone(image), make([]byte, 2<<20)...))), nil
		case "/tracker/assets/travelers/198.png":
			res := calendarTestResponse(302, strings.NewReader(""))
			res.Header.Set("Location", "https://stella.ennead.cc/portrait.png")
			return res, nil
		case "/tracker/assets/discs/214995.png":
			return calendarTestResponse(404, strings.NewReader("")), nil
		default:
			t.Errorf("unexpected request for cached or ineligible portrait %s", path)
			return calendarTestResponse(404, strings.NewReader("")), nil
		}
	})
	engine, err := Start(t.Context(), Options{OutputDir: root, DataURL: "https://cloud.test/tracker", DataHTTPClient: client}, nil)
	storageOK(t, err)
	defer engine.Close(t.Context())
	for i := range 2 {
		result, err := engine.ResourcesSync(t.Context(), false)
		storageOK(t, err)
		if result.Downloaded != []int{3, 0}[i] || result.Failed != 4 || result.Registered != []int{7, 0}[i] {
			t.Fatal(result)
		}
	}
	for _, item := range []struct {
		kind string
		id   int
	}{{"traveler", 199}, {"disc", 214999}, {"reward", 86099}} {
		key, data, err := ReadPortrait(root, item.kind, item.id)
		storageOK(t, err)
		name := "assets/" + portraitFolder(item.kind) + "/" + strconv.Itoa(item.id) + ".png"
		if key != filepath.Join(root, name) || !bytes.Equal(data, image) || requests["/tracker/"+name] != 1 {
			t.Fatal(key, requests)
		}
	}
	for _, id := range []int{214998, 214997, 214995} {
		if _, _, err := ReadPortrait(root, "disc", id); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(id, err)
		}
	}
	if client.Timeout != time.Nanosecond || catalogHTTPClient(client).Timeout < 8*time.Second {
		t.Fatal("snapshot timeout or caller client changed")
	}
}

func TestSyncPortraitsRejectsTruncatedAndRepairsCorruptCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SS_CAFE_TRACKER_DATA_URL", "")
	t.Setenv("STELLASORA_SERVER", "cn")
	_, validPNG, err := ReadPortrait("", "traveler", 103)
	storageOK(t, err)
	truncated := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDRtruncated")
	corruptPath := filepath.Join(root, "assets", "travelers", "197.png")
	storageOK(t, writeDiskFile(corruptPath, truncated))

	client := &http.Client{Transport: calendarTestTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/tracker/cn/catalog.json":
			return calendarTestJSON(`{"items":[
				{"id":197,"name":"待修复旅人","kind":"traveler","rarity":5},
				{"id":196,"name":"截断图片旅人","kind":"traveler","rarity":5}
			]}`), nil
		case "/tracker/cn/banners.json":
			return calendarTestJSON(`{"banners":[{"gid":10998,"name":"新卡池","type":"限定"}]}`), nil
		case "/tracker/assets/travelers/197.png":
			return calendarTestResponse(200, bytes.NewReader(validPNG)), nil
		case "/tracker/assets/travelers/196.png":
			return calendarTestResponse(200, bytes.NewReader(truncated)), nil
		default:
			return calendarTestResponse(404, strings.NewReader("")), nil
		}
	})}
	engine, err := Start(t.Context(), Options{OutputDir: root, DataURL: "https://cloud.test/tracker", DataHTTPClient: client}, nil)
	storageOK(t, err)
	defer engine.Close(t.Context())

	result, err := engine.ResourcesSync(t.Context(), false)
	storageOK(t, err)
	if result.Downloaded != 1 || result.Failed != 1 {
		t.Fatalf("expected 1 repaired portrait and 1 rejected truncated portrait, got %+v", result)
	}
	_, repaired, err := ReadPortrait(root, "traveler", 197)
	storageOK(t, err)
	if !bytes.Equal(repaired, validPNG) {
		t.Fatal("corrupt cached portrait was not replaced")
	}
	if _, _, err := ReadPortrait(root, "traveler", 196); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("truncated PNG should not be cached, got err=%v", err)
	}
}
func TestStorageServerAndRosterBounds(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	t.Setenv("STELLASORA_SERVER", "")
	storageDo(t, s, func(tx *storageTx) {
		storageOK(t, tx.saveServer("jp", true))
		p, manual := loadServer(s.root)
		if p.Key != "jp" || !manual {
			t.Fatal(p, manual)
		}
		t.Setenv("STELLASORA_SERVER", "tw")
		p, _ = loadServer(s.root)
		if p.Key != "tw" {
			t.Fatal(p)
		}
		chosen, keys := resolveRunning("jp", []string{"STELLASORA.EXE"})
		if chosen.Key != "jp" || !slices.Equal(keys, []string{"intl", "jp", "tw"}) {
			t.Fatal(chosen, keys)
		}
		if chosen, _ = resolveRunning("cn", []string{"xtlr.exe", "StellaSora.exe"}); chosen != nil {
			t.Fatal("two processes chose a server")
		}
		if k, _ := resolveDetected("jp", "en", true); k != "jp" {
			t.Fatal(k)
		}
		if k, _ := resolveDetected("jp", "en", false); k != "intl" {
			t.Fatal(k)
		}
		path := gameCachePath(s.root, "", "roster")
		rows := make([]Character, 2002)
		for i := range rows {
			rows[i] = Character{ID: i + 1, Name: "test"}
		}
		rows[0].Name = strings.Repeat("星", 10005)
		_, err := tx.saveRoster("", rows)
		storageOK(t, err)
		r, err := tx.loadRoster(nil)
		storageOK(t, err)
		if len(r.Characters) != 2000 || len([]rune(r.Characters[0].Name)) != 10000 {
			t.Fatal(len(r.Characters))
		}
		f, err := os.OpenFile(path, os.O_WRONLY, 0600)
		storageOK(t, err)
		storageOK(t, f.Truncate(gameCacheLimit+1))
		storageOK(t, f.Close())
		if _, err = loadRosterCache(path, nil); err == nil {
			t.Fatal("oversized roster accepted")
		}
		if got := cachedGameSummary(s.root, "", "roster", nil); got.Available || got.Error == "" {
			t.Fatal(got)
		}
	})
}

func TestCatalogInitialAndRedirectSources(t *testing.T) {
	secure, _ := http.NewRequest("GET", "https://snapshots.test/base", nil)
	plain, _ := http.NewRequest("GET", "http://snapshots.test/base", nil)
	for _, address := range []string{
		"https://STELLA.ennead.cc./data", "https://share.fnnas.net",
		"https://hhmx.cn:443/raw", "http://a.b.HHMX.CN./raw",
		"https://raw.githubusercontent.com/beichen24a1/StellaSoraTracker/main",
		"https://gitcode.com/BEICHEN_24/repo/-/raw",
		"https://github.com/%62eichen24a1/repo",
		"https://beichen24a1.github.io/StellaSoraTracker/data",
		"https://name@safe.test/data", "ftp://safe.test/data",
	} {
		u, err := url.Parse(address)
		storageOK(t, err)
		if validCatalogSource(u) || !errors.Is(catalogRedirect(&http.Request{URL: u}, []*http.Request{plain}), errCatalogSource) {
			t.Fatal(address)
		}
	}
	ok, _ := http.NewRequest("GET", "https://hhmx.cn.example/data", nil)
	for _, chain := range [][]*http.Request{{plain}, {plain, secure}} {
		if err := catalogRedirect(ok, chain); err != nil {
			t.Fatal(err)
		}
	}
	if validCatalogSource(plain.URL) || !errors.Is(catalogRedirect(plain, []*http.Request{plain, secure}), errCatalogSource) {
		t.Fatal("HTTPS downgrade accepted or initial HTTP denied")
	}
}
