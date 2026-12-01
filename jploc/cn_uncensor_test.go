package jploc

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCNPaths(t *testing.T) {
	p := CNUncensorProfile()
	for _, path := range []string{"xtlr_Data/resources/test.unity3d", "Persistent_Store/AssetBundles/test.UNITY3D"} {
		must(t, p.ValidateRelativeTargetPath(path))
	}
	for _, path := range []string{"StellaSora_Data/test.unity3d", "xtlr_Data/test.arcx", "xtlr_Data/test.dll", "xtlr_Data/AntiCheatExpert/test.unity3d", "xtlr_Data/../test.unity3d", "xtlr_Data/driver.sys/test.unity3d"} {
		if p.ValidateRelativeTargetPath(path) == nil {
			t.Errorf("accepted %s", path)
		}
	}
}
func cnGame(t *testing.T) string {
	dir := game(t)
	must(t, os.Rename(filepath.Join(dir, "StellaSora.exe"), filepath.Join(dir, "xtlr.exe")))
	put(t, dir, "game-launcher-config.json", `{"version":"2.0.0","tag":"StellaSora_CN"}`)
	return dir
}
func cnServer(t *testing.T, revision uint64) string {
	manifest := "$RES_VER:1234\n$GAME_VER:2.1.0\n$CLIENT_VER:2.0.0\n$BIN_DIFF_PATCH_VER:9\n$BIN_DIFF_PATCH_INFO:9|1234|0|0\n$CLIENT_VER_COMP_MODE:TARGET"
	folder := strings.Repeat("a", 32)
	entry := func(name, data string) []byte {
		return val(1, join(val(1, []byte(name)), val(2, []byte(fmt.Sprintf("%x", md5.Sum([]byte(data))))), num(3, 152), val(4, []byte(folder))))
	}
	encrypt := func(data []byte) []byte {
		block, err := aes.NewCipher([]byte("Xf&FRcsYm48cJ2A@"))
		must(t, err)
		iv := bytes.Repeat([]byte{2}, 16)
		n := 16 - len(data)%16
		data = append(data, bytes.Repeat([]byte{byte(n)}, n)...)
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
		return append(iv, data...)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta/serverlist.html":
			rule := func(platform uint64, channel, minVersion string) []byte {
				return val(7, join(num(1, platform), val(2, []byte(channel)), val(3, []byte(minVersion)), num(4, 1), num(7, 1)))
			}
			w.Write(encrypt(join(num(1, revision), val(2, num(3, 1)), rule(2, "Bilibili", "9.0.0"), rule(3, "ALL", "2.0.0"))))
		case "/meta/win.html":
			w.Write(encrypt(join(entry("ss_win.mani", manifest), entry("disc.unity3d", "original disc"))))
		case "/res/win/152/" + folder + "/ss_win.mani":
			io.WriteString(w, manifest)
		case "/res/win/152/" + folder + "/disc.unity3d":
			io.WriteString(w, "original disc")
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}
func cnPackage(t *testing.T, dir string) (LocalSource, []string) {
	pkg := t.TempDir()
	var rows []map[string]any
	var modules []string
	for _, layer := range []string{"disc", "standing", "avg", "gacha", "icons", "live2d"} {
		path := "xtlr_Data/" + layer + ".unity3d"
		if layer == "disc" {
			path = "Persistent_Store/AssetBundles/disc.unity3d"
		}
		original, patched := "original "+layer, "patched "+layer
		rows = append(rows, map[string]any{"layer": layer, "path": path, "original_sha256": hash(original), "patch_sha256": hash(patched), "size": len(patched)})
		put(t, dir, path, original)
		put(t, pkg, "payload/"+path, patched)
		modules = append(modules, layer)
	}
	must(t, writeJSON(filepath.Join(pkg, "manifest.json"), map[string]any{"schema": 1, "res_ver": "1234", "game_version": "2.1.0", "files": rows}))
	return LocalSource{Path: pkg}, modules
}

func TestCNCloudDefaultAndOfflineLaunch(t *testing.T) {
	profile := CNUncensorProfile()
	cn := NewManagerWithProfile(t.TempDir(), profile)
	if profile.DefaultBaseURL != DefaultCNBaseURL || cn.RemoteClient.BaseURL != DefaultCNBaseURL ||
		cn.ProbeClient.CloudURL != DefaultCNBaseURL || !cn.HasRemoteURL() ||
		!cn.RemoteClient.UseBestCF || !cn.ProbeClient.UseBestCF ||
		cn.RemoteClient.BestCF != cn.ProbeClient.BestCF {
		t.Fatal("CN manager did not enable its default cloud release and shared preferred IP selector")
	}
	cn.RemoteClient.BaseURL = ""
	resolved, err := cn.RemoteClient.resolve("/v1/latest.json")
	must(t, err)
	if resolved != DefaultCNBaseURL+"/v1/latest.json" {
		t.Fatalf("unexpected CN release URL %s", resolved)
	}
	transport, ok := cn.RemoteClient.client(0).Transport.(*bestCFTransport)
	if !ok || transport.host != bestCFCNAssets {
		t.Fatalf("unexpected CN preferred transport %v", transport)
	}

	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/latest.json" {
			t.Errorf("unexpected cloud request %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unavailable.Close()
	cn.RemoteClient.BaseURL = unavailable.URL
	dir := cnGame(t)
	req := ProtectedLaunchRequest{GameDir: dir, CheckCloudLatest: true}
	check, err := cn.PrepareProtectedLaunch(t.Context(), req)
	must(t, err)
	if !check.AllowLaunch || check.Message != "" || check.Warning != "" {
		t.Fatalf("unpatched CN launch blocked while catalog is offline: %+v", check)
	}

	jp := NewManager(t.TempDir())
	jp.RemoteClient.BaseURL = unavailable.URL
	check, err = jp.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: game(t)})
	must(t, err)
	if check.AllowLaunch || check.Message == "" {
		t.Fatalf("JP launch should require a manifest: %+v", check)
	}

	cn.ProbeClient.UpstreamURL = cnServer(t, 152)
	must(t, writeJSON(cn.path("state.json"), State{GameDir: dir, ReleaseID: "cn", ResVer: "1234"}))
	check, err = cn.PrepareProtectedLaunch(t.Context(), req)
	must(t, err)
	if !check.AllowLaunch || check.Probe.Status != ProbeMatch {
		t.Fatalf("CN launch did not probe upstream with tracked state: %+v", check)
	}

	must(t, cn.clear())
	src, _ := cnPackage(t, dir)
	src.Profile = &profile
	release, err := src.Load(t.Context())
	must(t, err)
	must(t, src.Cache(t.Context(), cn.DataDir, release, nil))
	check, err = cn.PrepareProtectedLaunch(t.Context(), req)
	must(t, err)
	if !check.AllowLaunch || check.Probe.Status != ProbeMatch {
		t.Fatalf("CN launch did not probe upstream with a cached manifest: %+v", check)
	}
}

func TestCNOfflineLifecycle(t *testing.T) {
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer unavailable.Close()
	for _, kind := range []string{"directory", "zip"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			dir := cnGame(t)
			src, modules := cnPackage(t, dir)
			if kind == "zip" {
				name := filepath.Join(t.TempDir(), "pack.zip")
				f, err := os.Create(name)
				must(t, err)
				z := zip.NewWriter(f)
				must(t, z.AddFS(os.DirFS(src.Path)))
				must(t, z.Close())
				must(t, f.Close())
				src.Path = name
			}
			p := CNUncensorProfile()
			m := NewManagerWithProfile(t.TempDir(), p)
			m.RemoteClient.BaseURL = unavailable.URL
			jp := NewManager(m.DataDir)
			put(t, jp.path(""), "pending_tx.json", "unrelated")
			launch := ProtectedLaunchRequest{GameDir: dir, CheckCloudLatest: true}
			d, err := m.PrepareProtectedLaunch(ctx, launch)
			must(t, err)
			if !d.AllowLaunch || d.Warning != "" || d.Message != "" {
				t.Fatal(d)
			}
			req := ApplyRequest{GameDir: dir, Source: &src, Modules: modules}
			installed, err := m.Apply(ctx, req)
			must(t, err)
			if installed.Changed != 6 {
				t.Fatal(installed)
			}
			status, err := m.InspectCatalog(ctx, dir)
			must(t, err)
			catalog, ok := m.CachedCatalog()
			if !ok || catalog.ReleaseID != "2.1.0_1234" || catalog.ResVer != "1234" || catalog.GameVersion != "2.1.0" || !status.BackupComplete {
				t.Fatal(catalog, status)
			}
			if _, ok = jp.CachedCatalog(); ok {
				t.Fatal("JP catalog contains CN release")
			}
			for _, mod := range modules {
				if !status.Modules[mod] || catalog.ModuleSizes[mod] != (ModuleSize{1, int64(len("patched " + mod))}) {
					t.Fatal(mod, catalog, status)
				}
				must(t, verifyHash(m.path("cache", "blobs", hash("patched "+mod)), hash("patched "+mod)))
			}
			for _, path := range []string{jp.path("cache", "blobs", hash("patched disc")), jp.BackupRoot(), jp.path("state.json")} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal(path, err)
				}
			}
			m.ProbeClient.UpstreamURL = cnServer(t, 152)
			d, err = m.PrepareProtectedLaunch(ctx, launch)
			must(t, err)
			if !d.AllowLaunch || d.Probe.Status != ProbeMatch || d.PatchedCount != 6 {
				t.Fatal(d)
			}
			restored, err := m.Restore(ctx, dir)
			must(t, err)
			if restored.Changed != 6 {
				t.Fatal(restored)
			}
			req.Source = src
			installed, err = m.Reapply(ctx, req)
			must(t, err)
			if installed.Changed != 6 {
				t.Fatal(installed)
			}
			m.ProbeClient.UpstreamURL = cnServer(t, 153)
			d, err = m.PrepareProtectedLaunch(ctx, launch)
			must(t, err)
			if d.AllowLaunch || !d.Restored || !d.HasCompleteBackup || d.MissingBackupCount != 0 || d.CloudMatchedRemote || d.Probe.Status != ProbeUpdate {
				t.Fatal(d)
			}
			if b, err := os.ReadFile(jp.path("pending_tx.json")); err != nil || string(b) != "unrelated" {
				t.Fatal(string(b), err)
			}
		})
	}
}
func TestCNBackupAndCDN(t *testing.T) {
	dir := cnGame(t)
	src, modules := cnPackage(t, dir)
	p := CNUncensorProfile()
	m := NewManagerWithProfile(t.TempDir(), p)
	result, err := m.Apply(t.Context(), ApplyRequest{dir, src, modules})
	must(t, err)
	journal := filepath.Join(m.BackupRoot(), "1234", result.State.TransactionID)
	restored, err := m.RestoreFromExternalBackup(t.Context(), dir, journal)
	must(t, err)
	if restored.Changed != 6 {
		t.Fatal(restored)
	}
	path := "Persistent_Store/AssetBundles/disc.unity3d"
	put(t, dir, path, "patched disc")
	put(t, dir, "Persistent_Store/ss_win.mani", fmt.Sprintf("$RES_VER:1234\n$GAME_VER:2.1.0\ndisc.unity3d|%x|13|42|", md5.Sum([]byte("original disc"))))
	m.ProbeClient.UpstreamURL = cnServer(t, 152)
	repair, err := m.RepairPersistentFromOfficialCDN(t.Context(), dir, RepairPersistentOptions{})
	must(t, err)
	if !slices.Equal(repair.RepairedFiles, []string{path}) || repair.BytesDownloaded != 13 {
		t.Fatal(repair)
	}
	must(t, verifyHash(filepath.Join(dir, path), hash("original disc")))
}
func TestCNWindowsAllChannelRule(t *testing.T) {
	dir := cnGame(t)
	put(t, dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:152\nLOCAL_CLIENT_VERSION:1.9.0")
	m := NewManagerWithProfile(t.TempDir(), CNUncensorProfile())
	m.ProbeClient.UpstreamURL = cnServer(t, 152)
	m.ProbeClient.CloudURL = ""
	r := m.ProbeClient.Probe(t.Context(), dir)
	if r.Status != ProbeUnknown || !strings.Contains(r.Detail, "客户端版本需要更新") {
		t.Fatal(r)
	}
}

func TestCNRemoteSource(t *testing.T) {
	dir := cnGame(t)
	src, modules := cnPackage(t, dir)
	manifest, err := os.ReadFile(filepath.Join(src.Path, "manifest.json"))
	must(t, err)
	payload := "patched " + modules[0]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/latest.json":
			json.NewEncoder(w).Encode(Latest{ReleaseID: "cn", SchemaVersion: 1, ResVer: "1234"})
		case "/v1/releases/cn/manifest.json":
			w.Write(manifest)
		case "/blobs/" + hash(payload):
			io.WriteString(w, payload)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m := NewManagerWithProfile(t.TempDir(), CNUncensorProfile())
	m.RemoteClient.BaseURL = srv.URL
	status, err := m.InspectCatalog(t.Context(), dir)
	must(t, err)
	if !status.HasKnownManifests || !m.HasRemoteURL() {
		t.Fatal(status)
	}
	result, err := m.Apply(t.Context(), ApplyRequest{dir, &RemoteClient{BaseURL: srv.URL}, modules[:1]})
	must(t, err)
	if result.Changed != 1 {
		t.Fatal(result)
	}
	must(t, verifyHash(m.path("cache", "blobs", hash(payload)), hash(payload)))
}
func TestCNRunningGame(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows process guard")
	}
	root := t.TempDir()
	exe, err := os.Executable()
	must(t, err)
	image, err := os.ReadFile(exe)
	must(t, err)
	game := filepath.Join(root, CNUncensorProfile().Executable)
	must(t, os.WriteFile(game, image, 0700))
	cmd := exec.Command(game, "-test.run=^TestProcessImageChild$")
	cmd.Env = append(os.Environ(), "JPLOC_PROCESS_FIXTURE=1")
	pipe, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() {
		pipe.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	must(t, checkStoppedFor(root, JPProfile().Executable))
	if err := checkStoppedFor(root, CNUncensorProfile().Executable); err == nil {
		t.Fatal("running xtlr.exe passed the process guard")
	}
}
