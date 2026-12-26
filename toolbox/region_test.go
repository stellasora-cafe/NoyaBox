package toolbox

import (
	"bytes"
	"context"
	"fmt"
	"hash/crc64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeRegionFixture(t *testing.T, root *os.Root, p regionProfile) manifest {
	t.Helper()
	f := gameFile{Path: "/" + p.executable, Hash: "0", Size: 0}
	f.VC = validationCode(f.Path, f.Hash, "0")
	m := manifest{Name: p.tag, Version: "2", Basis: "test", Files: []gameFile{f}}
	m.VC = validationCode(m.Name, m.Version, m.Basis)
	cfg := gameConfig{Tag: p.tag, Name: p.gameName, Version: m.Version, VC: validationCode(p.tag, p.gameName, m.Version)}
	if err := writeMetadata(root, configName, cfg); err != nil {
		t.Fatal(err)
	}
	if err := writeMetadata(root, manifestName, m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRegionIsolation(t *testing.T) {
	p := &panel{dataDirectory: t.TempDir(), parent: t.Context()}
	for _, profile := range []regionProfile{cnProfile, jpProfile} {
		path := t.TempDir()
		root, err := os.OpenRoot(path)
		if err != nil {
			t.Fatal(err)
		}
		m := writeRegionFixture(t, root, profile)
		other := cnProfile
		if profile.id == regionCN {
			other = jpProfile
		}
		if _, err := other.localManifest(root); err == nil {
			t.Fatal("accepted foreign manifest")
		}
		m.Files[0].Path = "/" + other.executable
		if m.validate(profile) == nil {
			t.Fatal("accepted foreign executable")
		}
		if err := writeMetadata(root, configName, gameConfig{Tag: other.tag, Name: other.gameName, Version: m.Version, VC: validationCode(other.tag, other.gameName, m.Version)}); err != nil {
			t.Fatal(err)
		}
		if _, err := profile.localManifest(root); err == nil {
			t.Fatal("accepted foreign config")
		}
		writeRegionFixture(t, root, profile)
		root.Close()
		if err := os.WriteFile(filepath.Join(p.dataDirectory, profile.pathFile), []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if initialRegion(p.dataDirectory, "") != regionCN {
		t.Fatal("missing legacy preference should open CN")
	}
	p.selectRegion(regionCN)
	cnPath, first := p.directory, p.regionCtx
	p.cancel = func() {}
	if p.canSwitchRegion() || p.selectRegion(regionJP) {
		t.Fatal("switched during operation")
	}
	p.cancel = nil
	p.latest, p.status, p.modified = "cn", "cn status", true
	if !p.selectRegion(regionJP) || first.Err() != context.Canceled || p.regionCtx.Err() != nil {
		t.Fatal("previous callbacks remain active")
	}
	if p.directory == cnPath || p.latest != "" || p.status != "" || p.modified || p.version != "2" {
		t.Fatal("region state leaked")
	}
	data, err := os.ReadFile(filepath.Join(p.dataDirectory, "stella-launcher-region"))
	if err != nil || string(data) != "jp" {
		t.Fatal("saved selection", string(data), err)
	}
	if initialRegion(p.dataDirectory, "") != regionJP || initialRegion(p.dataDirectory, "cn") != regionCN {
		t.Fatal("startup preference or explicit override lost")
	}
	p.selectRegion(regionCN)
	if p.directory != cnPath || first.Err() != context.Canceled {
		t.Fatal("legacy path or generation was lost")
	}
}

func TestJapanesePresentation(t *testing.T) {
	if !bannerActive(100, 0, 0) || !bannerActive(100, 10, 0) || bannerActive(100, 0, 99) || bannerActive(100, 101, 0) {
		t.Fatal("invalid open date interval")
	}
	for _, host := range jpProfile.images {
		if !allowedURL("https://"+host+"/banner", jpProfile.images) {
			t.Fatal(host)
		}
	}
	if !allowedURL("https://x.com/StellaSoraJP", jpProfile.pages) || allowedURL("https://x.com.example.org/", jpProfile.pages) || allowedURL("https://x.com/", cnProfile.pages) {
		t.Fatal("page domain isolation")
	}
	a := announcement{PublishedAt: time.Date(2026, 11, 19, 15, 0, 0, 0, time.UTC).UnixMilli()}
	if a.publishDate(jpProfile.zone) != "2026/11/20" || a.publishDate(cnProfile.zone) != "2026/11/19" {
		t.Fatal("regional publication date")
	}
}

type testCatalogTransport func(*http.Request) (*http.Response, error)

func (f testCatalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRegionCacheLoadsRestoresAndRefreshes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &panel{dataDirectory: t.TempDir(), parent: ctx}
	p.diagnosticsPath = filepath.Join(p.dataDirectory, "diagnostics.json")
	dirs := make(map[launcherRegion]string)
	artwork := make(map[launcherRegion][]byte)
	for _, region := range []launcherRegion{regionCN, regionJP} {
		dirs[region] = t.TempDir()
		root, err := os.OpenRoot(dirs[region])
		if err != nil {
			t.Fatal(err)
		}
		writeRegionFixture(t, root, region.profile())
		root.Close()
		if err := os.WriteFile(filepath.Join(p.dataDirectory, region.profile().pathFile), []byte(dirs[region]), 0600); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, color.RGBA{R: byte(region[0]), A: 255})
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		artwork[region] = data.Bytes()
	}

	var mu sync.Mutex
	calls := make(map[string]int)
	cnGate := make(chan struct{})
	var gate <-chan struct{} = cnGate
	cnVersion, failCN := "3", false
	client := httpClient
	t.Cleanup(func() { httpClient = client })
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		profile := cnProfile
		version, fail := "4", false
		var wait <-chan struct{}
		mu.Lock()
		if "https://"+req.URL.Host == jpProfile.api || req.URL.Host == jpProfile.images[0] {
			profile = jpProfile
		} else {
			version, wait, fail = cnVersion, gate, failCN
		}
		calls[string(profile.id)+req.URL.Path]++
		mu.Unlock()
		if wait != nil {
			select {
			case <-wait:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		if fail {
			return nil, fmt.Errorf("offline")
		}
		img := artwork[profile.id]
		art := "https://" + profile.images[0]
		page := "https://" + profile.pages[0]
		var body string
		switch req.URL.Path {
		case "/api/launcher/base/config":
			body = fmt.Sprintf(`{"launcher_background_img":%q,"launcher_background_img_crc64":"%d","notice_pop_open":true,"notice_content":%q}`,
				art+"/wallpaper", crc64.Checksum(img, checksumTable), profile.label+" notice "+version)
		case "/api/launcher/operations/resource":
			body = fmt.Sprintf(`{"operations_resource_open":true,"banner_loop":true,"time_interval":8,
				"operations_banner_list":[{"banner_img":%q,"jump_url":%q},{"banner_img":%q,"jump_url":%q}],
				"news_list":{"code":0,"data":{"news":[{"typeLabel":"news","rows":[{"title":%q,"link":%q}]},{"typeLabel":"events","rows":[{"title":%q,"link":%q}]}]}}}`,
				art+"/banner-1", page+"/1", art+"/banner-2", page+"/2", profile.label+" news "+version, page+"/news", profile.label+" events", page+"/events")
		case "/api/launcher/game/config":
			body = fmt.Sprintf(`{"game_start_exe_name":%q,"game_latest_version":%q,"game_latest_file_path":"basis","game_start_params":[%q]}`, profile.gameName, version, string(profile.id))
		case "/wallpaper", "/banner-1", "/banner-2":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(img))}, nil
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
		body = `{"code":200,"data":` + body + "}"
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	requests := func(region launcherRegion, path string) int {
		mu.Lock()
		defer mu.Unlock()
		return calls[string(region)+path]
	}
	setCN := func(version string, block <-chan struct{}, fail bool) {
		mu.Lock()
		defer mu.Unlock()
		cnVersion, gate, failCN = version, block, fail
	}
	callbacks := make(chan func(), 16)
	publish := func(apply func()) {
		select {
		case callbacks <- apply:
		case <-ctx.Done():
		}
	}
	switchTo := func(region launcherRegion) *regionCacheEntry {
		t.Helper()
		if !p.selectRegion(region) {
			t.Fatalf("failed to select %s", region)
		}
		p.refreshRegion(time.Now(), publish)
		return p.regionCache[region]
	}
	drain := func(entry *regionCacheEntry) {
		t.Helper()
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for entry.wallpaperLoading || entry.operationsLoading || entry.versionLoading {
			select {
			case apply := <-callbacks:
				apply()
			case <-timeout.C:
				t.Fatal("waiting for region refresh")
			}
		}
	}
	assertAssets := func(region launcherRegion, version string, entry *regionCacheEntry) {
		t.Helper()
		label := region.profile().label
		if p.region != region || p.background == nil || p.background != entry.wallpaper.bitmap ||
			len(p.banners) != 2 || p.banners[0].Image == nil || p.banners[0].Image != entry.banners[0].Image ||
			len(p.news) != 2 || p.news[0].Rows[0].Title != label+" news "+version ||
			p.noticeHTML != label+" notice "+version || p.latest != version || len(p.params) != 1 || p.params[0] != string(region) ||
			p.directory != dirs[region] || p.version != "2" || !p.installed || !p.folderExists {
			t.Fatalf("incorrect restored assets or install state for %s, latest=%q, directory=%q", region, p.latest, p.directory)
		}
	}

	cn := switchTo(regionCN)
	jp := switchTo(regionJP)
	drain(jp)
	close(cnGate)
	drain(cn)
	assertAssets(regionJP, "4", jp)
	p.newsAt, p.carousel.index = 1, 1
	for _, region := range []launcherRegion{regionCN, regionJP, regionCN, regionJP, regionCN} {
		entry := switchTo(region)
		version, index := "3", 0
		if region == regionJP {
			version, index = "4", 1
		}
		assertAssets(region, version, entry)
		if p.newsAt != index || p.carousel.index != index || p.carousel.interval != 8*time.Second ||
			entry.wallpaperLoading || entry.operationsLoading || entry.versionLoading {
			t.Fatalf("cache hit changed view state or started a fetch in %s", region)
		}
		for _, path := range []string{"/api/launcher/base/config", "/api/launcher/operations/resource", "/api/launcher/game/config", "/wallpaper", "/banner-1", "/banner-2"} {
			if got := requests(region, path); got != 1 {
				t.Fatalf("%s %s requested %d times", region, path, got)
			}
		}
	}

	switchTo(regionJP)
	expired := time.Now().Add(-time.Hour)
	cn.wallpaperAt, cn.operationsAt, cn.versionCheckedAt = expired, expired, expired
	setCN("5", nil, true)
	switchTo(regionCN)
	wallpaper, banner := p.background, p.banners[0].Image
	drain(cn)
	assertAssets(regionCN, "3", cn)
	if p.background != wallpaper || p.banners[0].Image != banner ||
		cn.wallpaperAt != expired || cn.operationsAt != expired || cn.versionCheckedAt != expired {
		t.Fatal("failed refresh replaced good cached data or marked it fresh")
	}

	switchTo(regionJP)
	refreshGate := make(chan struct{})
	setCN("5", refreshGate, false)
	switchTo(regionCN)
	assertAssets(regionCN, "3", cn)
	if !cn.wallpaperLoading || !cn.operationsLoading || !cn.versionLoading || p.startupChecking {
		t.Fatal("stale data did not refresh in the background")
	}
	close(refreshGate)
	drain(cn)
	assertAssets(regionCN, "5", cn)
	if p.background != wallpaper || requests(regionCN, "/wallpaper") != 1 {
		t.Fatal("unchanged wallpaper was fetched or decoded again during refresh")
	}

	// Two simulated responses can arrive in the same Windows clock tick.
	// Keep the cached entry fresh but give the manual refresh a distinct time.
	cn.versionCheckedAt = cn.versionCheckedAt.Add(-time.Second)
	previousCheck := cn.versionCheckedAt
	marker := filepath.Join(p.directory, pendingName)
	if err := os.WriteFile(marker, []byte(verifyGame), 0600); err != nil {
		t.Fatal(err)
	}
	setCN("6", nil, false)
	p.checkRegionVersion(true, publish)
	drain(cn)
	if p.latest != "6" || p.gameUpdate != "国服游戏：可更新至 6" ||
		!cn.versionCheckedAt.After(previousCheck) || requests(regionCN, "/api/launcher/game/config") != 4 ||
		p.pending != repairGame || cn.local.pending != repairGame {
		t.Fatalf("manual check: latest=%s update=%s pending=%s cached=%s elapsed=%s requests=%d", p.latest, p.gameUpdate, p.pending, cn.local.pending, cn.versionCheckedAt.Sub(previousCheck), requests(regionCN, "/api/launcher/game/config"))
	}
	switchTo(regionJP)
	switchTo(regionCN)
	if p.latest != "6" || p.gameUpdate != cn.gameUpdate || p.pending != repairGame || cn.versionLoading {
		t.Fatal("manual check and local refresh did not survive switching away")
	}
}

func TestJPManifestFallsBackAfterForbidden(t *testing.T) {
	var hosts []string
	client := httpClient
	t.Cleanup(func() { httpClient = client })
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Host)
		code, body := 200, ""
		switch req.URL.Host {
		case "api-launcher-jp.yo-star.com":
			body = `{"code":200,"data":{"url":"https://launcher-pkg-ss-jp.yo-star.com/manifest.json"}}`
		case jpPackageHost:
			code = http.StatusForbidden
		case jpBackupHost:
			body = `{"source":"/game","file":[{"path":"/StellaSora.exe","size":"1","hash":"123"}]}`
		default:
			return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
		}
		if req.URL.Path == "/manifest.json" && (req.Header.Get("Cache-Control") != "no-cache" || req.URL.Query().Get("nocache") == "" || req.Header.Get("Authorization") != "") {
			t.Error("incorrect manifest request")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	m, source, err := jpProfile.officialManifest(t.Context(), "2", "basis")
	if err != nil || source != "game" || m.Name != jpProfile.tag || len(hosts) != 3 || hosts[1] != jpPackageHost || hosts[2] != jpBackupHost {
		t.Fatal(source, hosts, err)
	}
}

func TestJPDirectoryAndPatchPolicy(t *testing.T) {
	parent := t.TempDir()
	directory := filepath.Join(parent, jpProfile.tag)
	if got, err := jpProfile.selectedDirectory(parent); got != directory || err != nil {
		t.Fatal(got, err)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writeRegionFixture(t, root, cnProfile)
	if _, err := jpProfile.selectedDirectory(parent); err == nil {
		t.Fatal("accepted CN installation inside JP destination")
	}
	if _, err := jpProfile.uninstall(t.Context(), root, func() bool { return false }, func(string, int, int) {}); err == nil {
		t.Fatal("accepted CN manifest for JP uninstall")
	}
	writeRegionFixture(t, root, jpProfile)
	if got, err := jpProfile.selectedDirectory(parent); got != directory || err != nil {
		t.Fatal(got, err)
	}
	if _, err := cnProfile.selectedDirectory(directory); err == nil {
		t.Fatal("accepted JP directory for CN")
	}
	patch := gameFile{Path: "/StellaSora_Data/StreamingAssets/test"}
	if err := root.MkdirAll(filepath.Dir(filepath.FromSlash(patch.name())), 0700); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(filepath.FromSlash(patch.name()), []byte("patch"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := jpProfile.checkModifiedAssets(root, []gameFile{patch}, true); err != nil {
		t.Fatal(err)
	}
	if err := cnProfile.checkModifiedAssets(root, []gameFile{patch}, true); err == nil {
		t.Fatal("accepted JP patch under CN")
	}
}

func TestSelectedDirectoryAcceptsSameRegionInstallForRepair(t *testing.T) {
	for _, profile := range []regionProfile{cnProfile, jpProfile} {
		t.Run(string(profile.id), func(t *testing.T) {
			directory := t.TempDir()
			root, err := os.OpenRoot(directory)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			writeRegionFixture(t, root, profile)
			other := cnProfile
			if profile.id == regionCN {
				other = jpProfile
			}
			assertRepairTarget := func() {
				t.Helper()
				selected, err := profile.selectedDirectory(directory)
				if err != nil || selected != directory {
					t.Fatalf("select repair directory: %q, %v", selected, err)
				}
				p := &panel{region: profile.id, directory: selected}
				p.refresh()
				if _, action := p.nextAction(); action != repairGame {
					t.Fatalf("expected repair for selection, got %q", action)
				}
				if err := profile.verifyInstallTarget(root); err != nil {
					t.Fatalf("repair would reject selection: %v", err)
				}
				if _, err := other.selectedDirectory(directory); err == nil || !strings.Contains(err.Error(), "区服") {
					t.Fatalf("expected an opposite-region selection error, got %v", err)
				}
			}
			if err := root.Remove(manifestName); err != nil {
				t.Fatal(err)
			}
			assertRepairTarget()
			for _, damaged := range []string{"{malformed", "{}", `{"name":"damaged"}`, `{"name":"` + profile.tag + `","files":true}`} {
				if err := root.WriteFile(manifestName, []byte(damaged), 0600); err != nil {
					t.Fatal(err)
				}
				assertRepairTarget()
			}
			writeRegionFixture(t, root, profile)
			if err := root.Remove(configName); err != nil {
				t.Fatal(err)
			}
			assertRepairTarget()

			writeRegionFixture(t, root, profile)
			if err := writeMetadata(root, manifestName, manifest{Name: other.tag}); err != nil {
				t.Fatal(err)
			}
			if _, err := profile.selectedDirectory(directory); err == nil || !strings.Contains(err.Error(), "区服") {
				t.Fatalf("expected conflicting manifest to be rejected, got %v", err)
			}
		})
	}
}
