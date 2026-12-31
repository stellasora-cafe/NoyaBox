package jploc

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func fixture(t *testing.T) (*Manager, ApplyRequest, Manifest) {
	t.Helper()
	dir := game(t)
	pkg := t.TempDir()
	m := Manifest{ManifestVersion: 1, ResVer: "1234", GameVersion: "2.1.0", ServerRevision: 152}
	for _, l := range []string{"tables", "subtitles", "fonts_install", "ui_art_install"} {
		p := "StellaSora_Data/" + l + ".unity3d"
		orig := "original " + l
		patch := "patched " + l
		m.Files = append(m.Files, File{l, p, hash(orig), hash(patch), int64(len(patch))})
		put(t, dir, p, orig)
		put(t, pkg, "payload/"+p, patch)
	}
	must(t, writeJSON(filepath.Join(pkg, "manifest.json"), m))
	return NewManager(t.TempDir()), ApplyRequest{dir, LocalSource{Path: pkg}, []string{"core_text"}}, m
}
func checkFile(t *testing.T, d string, f File, want string) {
	t.Helper()
	h, e := fileHash(filepath.Join(d, f.Path))
	must(t, e)
	if h != want {
		t.Fatal(f.Path, h, want)
	}
}
func TestManagerLifecycle(t *testing.T) {
	m, req, rel := fixture(t)
	ctx := t.Context()
	u := upstream{}
	m.ProbeClient.UpstreamURL = u.server(t)
	m.ProbeClient.CloudURL = m.ProbeClient.UpstreamURL
	apply := func(want int) {
		t.Helper()
		r, e := m.Apply(ctx, req)
		must(t, e)
		if r.Changed != want {
			t.Fatal(r)
		}
	}
	apply(2)
	apply(0)
	req.Modules = append(req.Modules, "fonts_builtin")
	apply(1)
	req.Modules = []string{"fonts_builtin"}
	apply(2)
	checkFile(t, req.GameDir, rel.Files[0], rel.Files[0].OriginalSHA256)
	s, e := m.Inspect(req.GameDir)
	must(t, e)
	if !s.BackupComplete || !s.Modules["fonts_builtin"] || s.Modules["core_text"] {
		t.Fatal(s)
	}
	launch := ProtectedLaunchRequest{GameDir: req.GameDir}
	d, e := m.PrepareProtectedLaunch(ctx, launch)
	must(t, e)
	if !d.AllowLaunch || d.Probe.Status != ProbeMatch {
		t.Fatal(d)
	}
	m.ProbeClient.UpstreamURL += "/unknown"
	d, e = m.PrepareProtectedLaunch(ctx, launch)
	must(t, e)
	if d.AllowLaunch || d.Probe.Status != ProbeUnknown {
		t.Fatal(d)
	}
	launch.AllowOnUnknown = true
	d, e = m.PrepareProtectedLaunch(ctx, launch)
	must(t, e)
	if !d.AllowLaunch {
		t.Fatal(d)
	}
	newer := upstream{rev: 153}
	m.ProbeClient.UpstreamURL = newer.server(t)
	d, e = m.PrepareProtectedLaunch(ctx, launch)
	must(t, e)
	if d.AllowLaunch || !d.Restored || d.Probe.Status != ProbeUpdate {
		t.Fatal(d)
	}
	d, e = m.PrepareProtectedLaunch(ctx, launch)
	must(t, e)
	if !d.AllowLaunch || d.Probe.Status != "" {
		t.Fatal(d)
	}
	m.ProbeClient.UpstreamURL = u.server(t)
	req.Modules = []string{"core_text", "ui_art"}
	r, e := m.Reapply(ctx, req)
	must(t, e)
	if r.Changed != 3 {
		t.Fatal(r)
	}
	prep, e := m.PrepareForRepair(ctx, req.GameDir)
	must(t, e)
	if !prep.RestoredBeforeRepair || !slices.Equal(prep.PreviousModules, req.Modules) {
		t.Fatal(prep)
	}
	for _, f := range rel.Files {
		checkFile(t, req.GameDir, f, f.OriginalSHA256)
	}
	for _, f := range rel.Files[:2] {
		put(t, req.GameDir, f.Path, "changed")
	}
	_, e = m.Reapply(ctx, req)
	if e == nil || !strings.Contains(e.Error(), rel.Files[0].Path) || !strings.Contains(e.Error(), rel.Files[1].Path) {
		t.Fatal(e)
	}
	checkFile(t, req.GameDir, rel.Files[3], rel.Files[3].OriginalSHA256)
}
func TestProtectedLaunchAndReapplyDuringMaintenance(t *testing.T) {
	for _, profile := range []Profile{CNUncensorProfile(), JPProfile()} {
		t.Run(profile.ID, func(t *testing.T) {
			var m *Manager
			var req ApplyRequest
			if profile.ID == CNUncensorProfile().ID {
				dir := cnGame(t)
				source, modules := cnPackage(t, dir)
				m = NewManagerWithProfile(t.TempDir(), profile)
				req = ApplyRequest{GameDir: dir, Source: source, Modules: modules}
			} else {
				m, req, _ = fixture(t)
			}
			_, err := m.Apply(t.Context(), req)
			must(t, err)

			const notice = "预计 17:00 结束"
			const detail = "官方服务器维护中：" + notice
			u := upstream{metaKey: profile.MetaAESKey, rev: 153, serverStatus: 1, serverMessage: notice, noManifest: true}
			m.ProbeClient.UpstreamURL = u.server(t)
			m.ProbeClient.CloudURL = m.ProbeClient.UpstreamURL
			for _, allow := range []bool{false, true} {
				d, err := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir, AllowOnUnknown: allow, CheckCloudLatest: true})
				must(t, err)
				if d.Probe.Status != ProbeMaintenance || d.AllowLaunch != allow || d.Message != detail || d.Restored || d.PatchedCount == 0 {
					t.Fatalf("AllowOnUnknown=%v: %+v", allow, d)
				}
			}
			if _, err := m.Reapply(t.Context(), req); err == nil || !strings.Contains(err.Error(), detail) {
				t.Fatalf("reapply error: %v", err)
			}
		})
	}
}

func TestRollbackAndBackup(t *testing.T) {
	m, req, rel := fixture(t)
	m.beforeReplace = func(n int) error {
		if n == 1 {
			return errors.New("injected")
		}
		return nil
	}
	_, e := m.Apply(t.Context(), req)
	if e == nil || e.Error() != "injected" {
		t.Fatal(e)
	}
	for _, f := range rel.Files {
		checkFile(t, req.GameDir, f, f.OriginalSHA256)
	}
	if _, e = os.Stat(m.path("state.json")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	m.beforeReplace = nil
	r, e := m.Apply(t.Context(), req)
	must(t, e)
	f := r.State.Files[rel.Files[0].Path]
	must(t, os.WriteFile(m.backup(f), []byte("broken"), 0600))
	s, e := m.Inspect(req.GameDir)
	must(t, e)
	if s.BackupComplete {
		t.Fatal(s)
	}
	u := upstream{}
	m.ProbeClient.UpstreamURL = u.server(t)
	d, e := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir})
	must(t, e)
	if !d.AllowLaunch || d.Warning == "" {
		t.Fatal(d)
	}
	_, e = m.Restore(t.Context(), req.GameDir)
	if e == nil {
		t.Fatal("corrupt backup accepted")
	}
	checkFile(t, req.GameDir, rel.Files[1], rel.Files[1].PatchedSHA256)
}

func TestPortableBackup(t *testing.T) {
	m, req, rel := fixture(t)
	m.BackupDir = filepath.Join(t.TempDir(), "jploc-backups")
	if m.BackupRoot() != m.BackupDir {
		t.Fatal(m.BackupRoot())
	}
	r, err := m.Apply(t.Context(), req)
	must(t, err)
	for _, f := range r.State.Files {
		backup := filepath.Join(m.BackupDir, f.BackupResVer, f.BackupTxID, "files", filepath.FromSlash(f.Path))
		must(t, verifyHash(backup, f.OriginalSHA256))
	}
	if _, err := os.Stat(m.path("backups")); !os.IsNotExist(err) {
		t.Fatalf("expected no legacy backup directory, got %v", err)
	}
	status, err := m.Inspect(req.GameDir)
	must(t, err)
	if !status.HasPatchedFiles || !status.BackupComplete {
		t.Fatal(status)
	}
	restored, err := m.Restore(t.Context(), req.GameDir)
	must(t, err)
	if restored.Changed != r.Changed {
		t.Fatal(restored)
	}
	for _, f := range rel.Files {
		checkFile(t, req.GameDir, f, f.OriginalSHA256)
	}
}

func TestPortableBackupReadsLegacy(t *testing.T) {
	m, req, rel := fixture(t)
	if m.BackupRoot() != filepath.Join(m.DataDir, "jploc", "backups") || len(m.backupSearchRoots()) != 1 {
		t.Fatal(m.backupSearchRoots())
	}
	legacy, err := m.Apply(t.Context(), req)
	must(t, err)

	m.BackupDir = filepath.Join(t.TempDir(), "jploc-backups")
	req.Modules = append(req.Modules, "fonts_builtin")
	mixed, err := m.Apply(t.Context(), req)
	must(t, err)
	for path, f := range legacy.State.Files {
		if mixed.State.Files[path].BackupTxID != f.BackupTxID {
			t.Fatal(path, mixed.State.Files[path])
		}
	}
	status, err := m.Inspect(req.GameDir)
	must(t, err)
	if !status.HasPatchedFiles || !status.BackupComplete {
		t.Fatal(status)
	}
	restored, err := m.Restore(t.Context(), req.GameDir)
	must(t, err)
	if restored.Changed != len(mixed.State.Files) {
		t.Fatal(restored)
	}
	for _, f := range rel.Files {
		checkFile(t, req.GameDir, f, f.OriginalSHA256)
	}
}

func TestProtectedLaunchHotfixPrompt(t *testing.T) {
	m, req, rel := fixture(t)
	rel.ResVer = "1233"
	put(t, req.GameDir, "Persistent_Store/ss_win.mani", "$RES_VER:1233\n$GAME_VER:2.1.0")
	must(t, writeJSON(filepath.Join(req.Source.(LocalSource).Path, "manifest.json"), rel))
	applied, err := m.Apply(t.Context(), req)
	must(t, err)
	up := upstream{rev: 153}
	m.ProbeClient.UpstreamURL = up.server(t)
	autoRestore := false
	launch := ProtectedLaunchRequest{GameDir: req.GameDir, AutoRestoreOnUpdate: &autoRestore, CheckCloudLatest: true}

	for _, tc := range []struct {
		name, cloudVersion string
		matched, offline   bool
	}{
		{name: "matched", cloudVersion: "1234", matched: true},
		{name: "lagging", cloudVersion: "1233"},
		{name: "unavailable", offline: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/latest.json" {
					t.Errorf("unexpected cloud request %s", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				if tc.offline {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				json.NewEncoder(w).Encode(Latest{SchemaVersion: 1, ReleaseID: "current", ResVer: tc.cloudVersion})
			}))
			defer server.Close()
			m.RemoteClient.BaseURL = server.URL
			d, err := m.PrepareProtectedLaunch(t.Context(), launch)
			must(t, err)
			if d.AllowLaunch || d.Restored || d.Probe.Status != ProbeUpdate || d.Probe.Remote.ResVer != "1234" {
				t.Fatal(d)
			}
			if !d.HasCompleteBackup || d.PatchedCount != 2 || d.MissingBackupCount != 0 {
				t.Fatal(d)
			}
			if d.CloudLatestResVer != tc.cloudVersion || d.CloudMatchedRemote != tc.matched {
				t.Fatal(d)
			}
			for _, f := range rel.Files[:2] {
				checkFile(t, req.GameDir, f, f.PatchedSHA256)
			}
		})
	}

	must(t, os.Remove(m.backup(applied.State.Files[rel.Files[0].Path])))
	launch.CheckCloudLatest = false
	d, err := m.PrepareProtectedLaunch(t.Context(), launch)
	must(t, err)
	if d.AllowLaunch || d.Restored || d.HasCompleteBackup || d.PatchedCount != 2 || d.MissingBackupCount != 1 || d.CloudLatestResVer != "" || d.CloudMatchedRemote {
		t.Fatal(d)
	}
}

func TestUpgradeRestore(t *testing.T) {
	m, req, rel := fixture(t)
	first, e := m.Apply(t.Context(), req)
	must(t, e)
	f := &rel.Files[0]
	p := "upgraded"
	f.PatchedSHA256 = hash(p)
	f.PatchedSize = int64(len(p))
	src := req.Source.(LocalSource)
	src.ReleaseID = "new"
	req.Source = src
	put(t, src.Path, "payload/"+f.Path, p)
	must(t, writeJSON(filepath.Join(src.Path, "manifest.json"), rel))
	r, e := m.Apply(t.Context(), req)
	must(t, e)
	if r.Changed != 1 || r.State.Files[f.Path].BackupTxID != first.State.Files[f.Path].BackupTxID {
		t.Fatal(r)
	}
	_, e = m.Restore(t.Context(), req.GameDir)
	must(t, e)
	checkFile(t, req.GameDir, *f, f.OriginalSHA256)
}
func TestPaths(t *testing.T) {
	for _, p := range []string{"", "/abs", "C:/a", "C:foo", "../b", "d/../b", "a\\..\\b", "a\nb", "a.exe", "d/r.DLL", "a.sys", "a.drv", "a.scr", "a.bat", "a.cmd", "a.ps1", "AntiCheatExpert/a", "foo-ace-BETA/a", "a.exe.", "a.exe:stream", "con.bin"} {
		if ValidateRelativeTargetPath(p) == nil {
			t.Error(p)
		}
	}
	must(t, ValidateRelativeTargetPath("StellaSora_Data/data.unity3d"))
}

func TestExternalPatchDiagnostics(t *testing.T) {
	m, req, rel := fixture(t)
	r, err := req.Source.Load(t.Context())
	must(t, err)
	must(t, r.cacheManifest(m.DataDir))
	for _, f := range rel.Files {
		put(t, req.GameDir, f.Path, "patched "+f.Layer)
	}
	_, err = m.Restore(t.Context(), req.GameDir)
	if err == nil {
		t.Fatal("restore accepted unbacked files")
	}
	summary, details, _ := strings.Cut(err.Error(), "\n")
	if !strings.Contains(summary, "4 个外部汉化文件缺少备份") {
		t.Fatal(summary)
	}
	for _, f := range rel.Files {
		if !strings.Contains(details, f.Path+" 缺少备份") {
			t.Fatal(details)
		}
	}
}

func TestInspectImportedManifest(t *testing.T) {
	m, req, rel := fixture(t)
	r, e := req.Source.Load(t.Context())
	must(t, e)
	must(t, req.Source.Cache(t.Context(), m.DataDir, r, nil))
	f := rel.Files[0]
	put(t, req.GameDir, f.Path, "patched "+f.Layer)
	s, e := m.Inspect(req.GameDir)
	must(t, e)
	if !s.HasPatchedFiles || s.BackupComplete {
		t.Fatal(s)
	}
	prep, e := m.PrepareForRepair(t.Context(), req.GameDir)
	must(t, e)
	if prep.RestoredBeforeRepair || prep.PendingOfficialRepair != 1 {
		t.Fatalf("expected one external file deferred to official repair: %+v", prep)
	}
	checkFile(t, req.GameDir, f, f.PatchedSHA256)
}

func TestCleanLaunchDuringRepair(t *testing.T) {
	m, req, _ := fixture(t)
	rel, e := req.Source.Load(t.Context())
	must(t, e)
	must(t, rel.cacheManifest(m.DataDir))
	must(t, os.Remove(filepath.Join(req.GameDir, "prefs.dat")))
	d, e := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir})
	must(t, e)
	if !d.AllowLaunch || d.Probe.Status != "" {
		t.Fatal(d)
	}
}

func TestReadOnlyResource(t *testing.T) {
	m, req, rel := fixture(t)
	p := filepath.Join(req.GameDir, rel.Files[0].Path)
	must(t, os.Chmod(p, 0444))
	t.Cleanup(func() { os.Chmod(p, 0600) })
	s, e := os.Stat(p)
	must(t, e)
	_, e = m.Apply(t.Context(), req)
	must(t, e)
	_, e = m.Restore(t.Context(), req.GameDir)
	must(t, e)
	got, e := os.Stat(p)
	must(t, e)
	if got.Mode().Perm() != s.Mode().Perm() || !got.ModTime().Equal(s.ModTime()) {
		t.Fatal("resource attributes changed")
	}
}

func TestRepairDamagedInstallation(t *testing.T) {
	m, req, rel := fixture(t)
	unavailable := httptest.NewServer(http.NotFoundHandler())
	defer unavailable.Close()
	m.RemoteClient.BaseURL = unavailable.URL
	_, err := m.PrepareForRepair(t.Context(), t.TempDir())
	must(t, err)
	result, err := m.Apply(t.Context(), req)
	must(t, err)
	must(t, os.Remove(filepath.Join(req.GameDir, "StellaSora.exe")))
	must(t, os.Remove(filepath.Join(req.GameDir, rel.Files[1].Path)))
	prep, err := m.PrepareForRepair(t.Context(), req.GameDir)
	must(t, err)
	if !prep.RestoredBeforeRepair {
		t.Fatal("missing restore")
	}
	checkFile(t, req.GameDir, rel.Files[0], rel.Files[0].OriginalSHA256)
	must(t, m.ClearActiveStateForDir(t.TempDir()))
	state, err := m.state()
	must(t, err)
	if state.GameDir == "" {
		t.Fatal("lost active install")
	}
	must(t, m.ClearActiveStateForDir(req.GameDir))
	state, err = m.state()
	must(t, err)
	if state.GameDir != "" {
		t.Fatal(state)
	}
	_, err = m.verifiedBackup(req.GameDir, result.State.Files[rel.Files[0].Path])
	must(t, err)
}
func TestJPUntrackedCoreWhileCatalogOffline(t *testing.T) {
	m, req, _ := fixture(t)
	m.RemoteClient.BaseURL = "http://127.0.0.1:1"
	put(t, req.GameDir, "Persistent_Store/ss_win.mani", fmt.Sprintf("$RES_VER:1234\n$GAME_VER:2.1.0\ndata.arcx|%x|4|@TAB|\nlua.arcx|%x|3|@SCR|\n", md5.Sum([]byte("data")), md5.Sum([]byte("lua"))))
	put(t, req.GameDir, "Persistent_Store/Tables/data.arcx", "data")
	for _, body := range []string{"lua", "mod"} {
		put(t, req.GameDir, "Persistent_Store/Scripts/lua.arcx", body)
		d, err := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir})
		must(t, err)
		if d.AllowLaunch != (body == "lua") || d.Restored || d.ExternalPatch != (body == "mod") {
			t.Fatal(body, d)
		}
	}
}

func TestFirstLaunchCatalog(t *testing.T) {
	m, req, rel := fixture(t)
	put(t, req.GameDir, rel.Files[0].Path, "patched tables")
	m.RemoteClient.BaseURL = "http://127.0.0.1:1"
	d, err := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir})
	must(t, err)
	if d.AllowLaunch || !strings.Contains(d.Message, "清单") {
		t.Fatal(d)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/latest.json":
			json.NewEncoder(w).Encode(Latest{SchemaVersion: 1, ReleaseID: "current"})
		case "/v1/releases/current/manifest.json":
			json.NewEncoder(w).Encode(rel)
		default:
			t.Errorf("unexpected payload request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m.RemoteClient.BaseURL = server.URL
	up := upstream{}
	m.ProbeClient.UpstreamURL = up.server(t)
	d, err = m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir})
	must(t, err)
	if !d.AllowLaunch || d.Probe.Status != ProbeMatch || d.Warning == "" {
		t.Fatal(d)
	}
	server.Close()
	put(t, m.DataDir, "jploc/cache/releases/obsolete/manifest.json", "invalid")
	s, err := m.InspectCatalog(t.Context(), req.GameDir)
	must(t, err)
	if !s.HasKnownManifests || !s.HasPatchedFiles || len(s.Warnings) == 0 {
		t.Fatal(s)
	}
}

func TestProtectedLaunchWithLaggingCatalog(t *testing.T) {
	for _, tc := range []struct {
		name        string
		upstream    upstream
		catalogDown bool
	}{
		{name: "matches official"},
		{name: "official hotfix", upstream: upstream{rev: 153}},
		{name: "official maintenance", upstream: upstream{serverStatus: 1}},
		{name: "official probe unknown", upstream: upstream{offline: true}},
		{name: "cloud manifest unavailable", catalogDown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, req, rel := fixture(t)
			rel.ResVer = "1233" // The unmodified game fixture is already on 1234.
			cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/latest.json":
					json.NewEncoder(w).Encode(Latest{SchemaVersion: 1, ReleaseID: "current", ResVer: rel.ResVer})
				case "/v1/releases/current/manifest.json":
					if tc.catalogDown {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					json.NewEncoder(w).Encode(rel)
				default:
					t.Errorf("unexpected cloud request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer cloud.Close()
			m.RemoteClient.BaseURL = cloud.URL
			m.ProbeClient.CloudURL = ""
			m.ProbeClient.UpstreamURL = tc.upstream.server(t)

			d, err := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir, CheckCloudLatest: true})
			must(t, err)
			if d.AllowLaunch == tc.catalogDown || d.Probe.Source != "" || d.PatchedCount != 0 || d.Restored {
				t.Fatalf("unexpected launch decision: %+v", d)
			}
			if d.AllowLaunch && (d.Message != "" || d.Warning != "") {
				t.Fatalf("unexpected launch notice: %+v", d)
			}
		})
	}
}

func TestInterruptedTransaction(t *testing.T) {
	for _, action := range []string{"inspect", "restore", "apply"} {
		t.Run(action, func(t *testing.T) {
			m, req, rel := fixture(t)
			m.beforeReplace = func(i int) error {
				if i == 1 {
					panic("interrupted")
				}
				return nil
			}
			func() {
				defer func() {
					if recover() != "interrupted" {
						t.Fatal("transaction did not interrupt")
					}
				}()
				m.Apply(t.Context(), req)
			}()
			m = NewManager(m.DataDir)
			var err error
			switch action {
			case "inspect":
				_, err = m.Inspect(req.GameDir)
			case "restore":
				_, err = m.Restore(t.Context(), req.GameDir)
			case "apply":
				_, err = m.Apply(t.Context(), req)
			}
			must(t, err)
			for _, f := range rel.Files[:2] {
				want := f.OriginalSHA256
				if action == "apply" {
					want = f.PatchedSHA256
				}
				checkFile(t, req.GameDir, f, want)
			}
			if _, err = os.Stat(m.path("pending_tx.json")); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}

func TestInterruptedApplyRecoversFromPersistentBackup(t *testing.T) {
	for _, name := range []string{"portable", "legacy"} {
		t.Run(name, func(t *testing.T) {
			m, req, rel := fixture(t)
			portable := filepath.Join(t.TempDir(), "jploc-backups")
			if name == "portable" {
				m.BackupDir = portable
			}
			m.beforeReplace = func(i int) error {
				if i == 1 {
					panic("interrupted")
				}
				return nil
			}
			func() {
				defer func() {
					if recover() != "interrupted" {
						t.Fatal("transaction did not interrupt")
					}
				}()
				m.Apply(t.Context(), req)
			}()
			journal := m.path("pending_tx.json")
			data, err := os.ReadFile(journal)
			must(t, err)
			var tx pendingTransaction
			must(t, json.Unmarshal(data, &tx))
			first := tx.Files[0]
			must(t, os.Remove(filepath.Join(tx.GameDir, filepath.Dir(first.Path), first.Undo)))

			restarted := NewManager(m.DataDir)
			restarted.BackupDir = portable
			status, err := restarted.Inspect(req.GameDir)
			must(t, err)
			if status.HasPatchedFiles {
				t.Fatal(status)
			}
			for _, f := range rel.Files {
				checkFile(t, req.GameDir, f, f.OriginalSHA256)
			}
			if _, err := os.Stat(journal); !os.IsNotExist(err) {
				t.Fatalf("expected journal removal, got %v", err)
			}
		})
	}
}

func TestCommitPreservesConcurrentWrites(t *testing.T) {
	m, req, rel := fixture(t)
	m.beforeReplace = func(i int) error {
		if i == 1 {
			for _, f := range rel.Files[:2] {
				put(t, req.GameDir, f.Path, "external")
			}
		}
		return nil
	}
	if _, err := m.Apply(t.Context(), req); err == nil {
		t.Fatal("concurrent modification accepted")
	}
	for _, f := range rel.Files[:2] {
		checkFile(t, req.GameDir, f, hash("external"))
	}
}
func TestResourceAllowlist(t *testing.T) {
	for _, ext := range []string{"ARCX", "unity3d", "srt", "assets", "ress", "resource"} {
		must(t, ValidateRelativeTargetPath("persistent_STORE/a."+ext))
	}
	for _, p := range []string{"unknown/a.srt", "Persistent_Store/a.cfg", "StellaSora_Data/ACE-driver/a.assets", "Persistent_Store/fooAntiCheatExpert/a.srt", "Persistent_Store/nul.srt", "Persistent_Store/COM9/a.srt", "Persistent_Store/lpt1.resource"} {
		if ValidateRelativeTargetPath(p) == nil {
			t.Error(p)
		}
	}
	_, _, m := fixture(t)
	dup := m.Files[0]
	dup.Path = strings.ToUpper(dup.Path)
	m.Files = append(m.Files, dup)
	if m.validate() == nil {
		t.Fatal("case duplicate accepted")
	}
}

func TestRepairReconcilesLeftoverPatch(t *testing.T) {
	m, req, rel := fixture(t)
	r, err := m.Apply(t.Context(), req)
	must(t, err)
	f := rel.Files[0]
	must(t, os.Remove(m.backup(r.State.Files[f.Path])))
	_, err = m.PrepareForRepair(t.Context(), req.GameDir)
	must(t, err)
	must(t, m.FinishRepair(req.GameDir))
	state, err := m.state()
	must(t, err)
	if len(state.Files) != 1 || state.Files[f.Path].Path != f.Path {
		t.Fatal(state)
	}
	put(t, req.GameDir, f.Path, "official replacement")
	must(t, m.FinishRepair(req.GameDir))
	state, err = m.state()
	must(t, err)
	if state.GameDir != "" {
		t.Fatal(state)
	}
}
