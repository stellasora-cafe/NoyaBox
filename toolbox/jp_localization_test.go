// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"github.com/stellasora-cafe/noyabox/jploc"
)

func TestLocSettingsPersistence(t *testing.T) {
	dir := t.TempDir()
	s := loadLocSettings(dir)
	if !s.JPLocProtectedLaunch || !slices.Equal(s.JPLocEnabledModules, []string{"core_text", "fonts_builtin", "ui_art"}) || s.JPLocBaseURL != jploc.DefaultBaseURL {
		t.Fatal(s)
	}
	s.JPLocEnabledModules = []string{}
	s.JPLocProtectedLaunch = false
	s.JPLocBaseURL = "https://example.org/loc"
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	got := loadLocSettings(dir)
	if got.JPLocProtectedLaunch || len(got.JPLocEnabledModules) != 0 || got.JPLocBaseURL != s.JPLocBaseURL {
		t.Fatal(got)
	}
	legacy := `{"JPLocBaseURL":"https://loc.stellasora.cafe","JPLocBestCF":true,"JPLocProtectedLaunch":false,"JPLocEnabledModules":["ui_art"]}`
	path := filepath.Join(dir, locConfigName)
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	migrated := loadLocSettings(dir)
	if migrated.JPLocBaseURL != jploc.DefaultBaseURL || migrated.JPLocProtectedLaunch || !slices.Equal(migrated.JPLocEnabledModules, []string{"ui_art"}) {
		t.Fatalf("unexpected migrated settings: %+v", migrated)
	}
	migrated.JPLocBaseURL = ""
	if err := migrated.save(dir); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "JPLocBestCF") {
		t.Fatalf("unexpected saved settings: %s, %v", data, err)
	}
	restored := loadLocSettings(dir)
	if restored.JPLocBaseURL != jploc.DefaultBaseURL {
		t.Fatal("missing fallback")
	}

	cn := loadPatchSettings(dir, regionCN)
	if !cn.JPLocProtectedLaunch || cn.JPLocBaseURL != jploc.DefaultCNBaseURL || len(cn.JPLocEnabledModules) != 6 {
		t.Fatalf("unexpected CN defaults: %+v", cn)
	}
	cn.JPLocEnabledModules = []string{"disc", "live2d"}
	cn.JPLocProtectedLaunch = false
	if err := cn.saveForRegion(dir, regionCN); err != nil {
		t.Fatal(err)
	}
	cnLoaded := loadPatchSettings(dir, regionCN)
	if cnLoaded.JPLocProtectedLaunch || !slices.Equal(cnLoaded.JPLocEnabledModules, []string{"disc", "live2d"}) {
		t.Fatalf("CN settings not persisted: %+v", cnLoaded)
	}
}

type guardResult struct {
	decision jploc.ProtectedLaunchDecision
	request  *jploc.ProtectedLaunchRequest
	repair   jploc.RepairPrepResult
	err      error
}

func (g *guardResult) PrepareProtectedLaunch(_ context.Context, r jploc.ProtectedLaunchRequest) (*jploc.ProtectedLaunchDecision, error) {
	g.request = &r
	return &g.decision, g.err
}
func (g *guardResult) PrepareForRepair(context.Context, string) (*jploc.RepairPrepResult, error) {
	return &g.repair, g.err
}

type canceledProbe struct {
	guardResult
	cancel context.CancelFunc
}

func (g *canceledProbe) PrepareProtectedLaunch(ctx context.Context, r jploc.ProtectedLaunchRequest) (*jploc.ProtectedLaunchDecision, error) {
	g.cancel()
	return g.guardResult.PrepareProtectedLaunch(ctx, r)
}

func TestLocProtectedLaunchCanceledProbe(t *testing.T) {
	for _, region := range launcherRegions {
		if !region.supportsPatch() {
			g := &guardResult{}
			if msg, err := protectLocLaunch(t.Context(), g, region, true, "game"); err != nil || msg != "" || g.request != nil {
				t.Fatalf("unexpected patch check for %s", region)
			}
			continue
		}
		ctx, cancel := context.WithCancel(t.Context())
		g := &canceledProbe{cancel: cancel}
		g.decision = jploc.ProtectedLaunchDecision{
			Probe:   jploc.ProbeResult{Status: jploc.ProbeUnknown},
			Message: "Get serverlist.html: context canceled",
		}
		msg, err := protectLocLaunch(ctx, g, region, true, "game")
		var decision *launchDecision
		if g.request == nil || msg != "" || !errors.Is(err, context.Canceled) || errors.As(err, &decision) {
			t.Fatalf("%s canceled during probe: %q %v", region, msg, err)
		}
		p := &panel{}
		p.actionOutcome(launchGameAction, err)
		if p.outcome != (actionNotice{}) {
			t.Fatalf("unexpected cancellation notice: %+v", p.outcome)
		}
		g.request = nil
		if _, err := protectLocLaunch(ctx, g, region, true, "game"); !errors.Is(err, context.Canceled) || g.request != nil {
			t.Fatalf("%s started a canceled probe", region)
		}
		// Do not suppress an actual probe failure based on its message.
		if _, err := protectLocLaunch(t.Context(), &g.guardResult, region, true, "game"); !errors.As(err, &decision) || decision.kind != decisionProbeUnknown {
			t.Fatalf("%s missing real probe failure: %v", region, err)
		}
		if strings.Contains(decision.detail, g.decision.Message) || !strings.Contains(decision.Error(), g.decision.Message) {
			t.Fatal("probe details should stay in the local operation record")
		}
	}
}

func TestLocProtectedLaunch(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		region                 launcherRegion
		enabled, called, allow bool
		decision               jploc.ProtectedLaunchDecision
		text                   string
		wantKind               launchDecisionKind
	}{
		{"cn-match", regionCN, true, true, true, jploc.ProtectedLaunchDecision{AllowLaunch: true, Probe: jploc.ProbeResult{Status: jploc.ProbeMatch}}, "", 0},
		{"cn-update-ask-restore-synced", regionCN, true, true, false, jploc.ProtectedLaunchDecision{HasCompleteBackup: true, PatchedCount: 135, CloudMatchedRemote: true, CloudLatestResVer: "2611262000", Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate, Remote: jploc.RemoteInfo{ResVer: "2611262000"}}}, "最新版反和谐也已同步上线", decisionHotfixAskRestore},
		{"cn-disabled", regionCN, false, false, true, jploc.ProtectedLaunchDecision{}, "", 0},
		{"bili-update", regionBili, true, true, false, jploc.ProtectedLaunchDecision{HasCompleteBackup: true, PatchedCount: 6, Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate}}, "是否先一键还原为B服原版", decisionHotfixAskRestore},
		{"bili-missing-backup", regionBili, true, true, false, jploc.ProtectedLaunchDecision{PatchedCount: 1, MissingBackupCount: 1, Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate}}, "使用修复功能", decisionHotfixMissingBackup},
		{"disabled", regionJP, false, false, true, jploc.ProtectedLaunchDecision{}, "", 0},
		{"match", regionJP, true, true, true, jploc.ProtectedLaunchDecision{AllowLaunch: true, Warning: "备份缺失", Probe: jploc.ProbeResult{Status: jploc.ProbeMatch}}, "备份缺失", 0},
		{"update-without-known-patched-files", regionJP, true, true, false, jploc.ProtectedLaunchDecision{Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate, Remote: jploc.RemoteInfo{ResVer: "2612041400"}}}, "您可以启动游戏，在游戏内完成资源更新", decisionHotfix},
		{"update-ask-restore-adapting", regionJP, true, true, false, jploc.ProtectedLaunchDecision{HasCompleteBackup: true, PatchedCount: 10, Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate, Remote: jploc.RemoteInfo{ResVer: "2611251758"}}}, "是否先一键还原为日服原版", decisionHotfixAskRestore},
		{"update-ask-restore-synced", regionJP, true, true, false, jploc.ProtectedLaunchDecision{HasCompleteBackup: true, PatchedCount: 10, CloudMatchedRemote: true, CloudLatestResVer: "2611251758", Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate, Remote: jploc.RemoteInfo{ResVer: "2611251758"}}}, "最新版汉化也已同步上线", decisionHotfixAskRestore},
		{"update-missing-backup", regionJP, true, true, false, jploc.ProtectedLaunchDecision{HasCompleteBackup: false, MissingBackupCount: 106, PatchedCount: 106, Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate}}, "106 个汉化文件缺少本工具箱备份", decisionHotfixMissingBackup},
		{"restored-ready", regionJP, true, true, false, jploc.ProtectedLaunchDecision{Restored: true, Probe: jploc.ProbeResult{Status: jploc.ProbeUpdate}}, "已为您无损还原日服原版文件", decisionRestoredReady},
		{"unknown", regionJP, true, true, false, jploc.ProtectedLaunchDecision{Probe: jploc.ProbeResult{Status: jploc.ProbeUnknown}}, "检查网络", decisionProbeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &guardResult{decision: tc.decision}
			msg, err := protectLocLaunch(t.Context(), g, tc.region, tc.enabled, "game")
			if (err == nil) != tc.allow || (g.request != nil) != tc.called {
				t.Fatalf("request=%v err=%v", g.request, err)
			}
			if r := g.request; r != nil && (r.GameDir != "game" || r.AllowOnUnknown || r.AutoRestoreOnUpdate == nil || *r.AutoRestoreOnUpdate || !r.CheckCloudLatest) {
				t.Fatal(r)
			}
			if err != nil {
				msg = err.Error()
				var dec *launchDecision
				if !errors.As(err, &dec) || dec.kind != tc.wantKind {
					t.Fatalf("decision=%+v wantKind=%v", dec, tc.wantKind)
				}
			}
			if !strings.Contains(msg, tc.text) {
				t.Fatal(msg)
			}
		})
	}
	t.Run("clean JP installation", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "StellaSora.exe"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		manager := jploc.NewManager(t.TempDir())
		original := []byte("original tables")
		path := "Persistent_Store/data.arcx"
		steamFixtureFile(t, filepath.Join(dir, path), original)
		manifest := jploc.Manifest{ManifestVersion: 1, GameVersion: "2", ResVer: "1", Files: []jploc.File{{
			Path: path, Layer: "tables", OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256(original)),
			PatchedSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("localized"))), PatchedSize: 9,
		}}}
		data, err := json.Marshal(manifest)
		if err != nil {
			t.Fatal(err)
		}
		steamFixtureFile(t, filepath.Join(manager.DataDir, "jploc/cache/releases/test/manifest.json"), data)
		msg, err := protectLocLaunch(t.Context(), manager, regionJP, true, dir)
		if err != nil || msg != "" {
			t.Fatal(msg, err)
		}
	})
}
func TestLocMaintenanceLaunchAndStatus(t *testing.T) {
	for _, tc := range []struct {
		region                  launcherRegion
		title, patchPage, files string
		notice                  string
	}{
		{regionCN, "国服服务器维护中", "国服反和谐", "反和谐文件", "服务器维护中，预计结束时间： 2026-12-04 17:00:00"},
		{regionBili, "B服服务器维护中", "国服反和谐", "反和谐文件", "服务器维护中，预计结束时间： 2026-12-04 17:00:00"},
		{regionJP, "日服服务器维护中", "日服汉化", "汉化文件", "メンテナンス中です。終了予定は17:00です。"},
	} {
		t.Run(string(tc.region), func(t *testing.T) {
			dir := t.TempDir()
			probe := jploc.ProbeResult{
				Status: jploc.ProbeMaintenance,
				Detail: "官方服务器维护中：" + tc.notice,
				Remote: jploc.RemoteInfo{ServerStatus: 1, ServerMessage: tc.notice},
			}
			guard := &guardResult{decision: jploc.ProtectedLaunchDecision{Probe: probe, Message: probe.Detail}}
			message, err := protectLocLaunch(t.Context(), guard, tc.region, true, dir)
			var decision *launchDecision
			if message != "" || !errors.As(err, &decision) || guard.request == nil || guard.request.AllowOnUnknown {
				t.Fatalf("protected launch: message=%q, error=%v, request=%+v", message, err, guard.request)
			}
			if decision.kind != decisionProbeMaintenance || decision.title != tc.title {
				t.Fatalf("maintenance dialog: %+v", decision)
			}
			for _, text := range []string{"维护期间可能推送热更新", tc.files, "本次启动已暂停", "官方维护公告：" + tc.notice} {
				if !strings.Contains(decision.detail, text) {
					t.Fatalf("maintenance dialog missing %q: %s", text, decision.detail)
				}
			}
			p := &panel{
				region: tc.region, directory: dir, dataDirectory: dir,
				theme: func(bool) *ui.Theme { return ui.DarkTheme() }, launchDecision: decision,
			}
			v := ui.NewTester(p.view, launcherWidth, launcherHeight)
			for _, label := range []string{tc.title, "取消", "前往" + tc.patchPage, "仍要启动游戏"} {
				if _, ok := v.Find(label); !ok {
					t.Fatalf("maintenance dialog missing %q", label)
				}
			}
			if err := v.Click("取消"); err != nil || p.launchDecision != nil {
				t.Fatalf("cancel maintenance dialog: %v", err)
			}

			p.locPage, p.tools = true, true
			p.locStatus = locSnapshot{region: tc.region, dir: dir, probe: probe}
			p.publish()
			v.Frame()
			for _, label := range []string{"服务器维护中", probe.Detail} {
				if _, ok := v.Find(label); !ok {
					t.Fatalf("status panel missing %q", label)
				}
			}
		})
	}
}

func TestJPLocCatalogBadge(t *testing.T) {
	for _, tc := range []struct {
		name, latest, want string
	}{
		{name: "cloud is lagging", latest: "2611251758", want: "待适配当前版本"},
		{name: "cloud is unavailable", want: "等待核对清单"},
		{name: "matching manifest is unavailable", latest: "2612041353", want: "等待核对清单"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			p := &panel{
				region: regionJP, directory: dir, dataDirectory: dir, locPage: true, tools: true,
				theme: func(bool) *ui.Theme { return ui.DarkTheme() },
				locStatus: locSnapshot{
					region: regionJP, dir: dir,
					local:  jploc.InstallStatus{Local: jploc.LocalInfo{ResVer: "2612041353"}},
					latest: jploc.Latest{ResVer: tc.latest},
				},
			}
			view := ui.NewTester(p.view, launcherWidth, launcherHeight)
			if _, ok := view.Find(tc.want); !ok {
				t.Fatalf("missing status badge %q", tc.want)
			}
		})
	}
}

func TestLocRepairCoordination(t *testing.T) {
	for _, tc := range []struct {
		restored bool
		err      error
	}{{true, nil}, {false, nil}, {false, errors.New("missing backup")}} {
		notified := false
		g := &guardResult{repair: jploc.RepairPrepResult{RestoredBeforeRepair: tc.restored}, err: tc.err}
		prep, err := prepareLocRepair(t.Context(), g, "game", func(string, int, int) { notified = true })
		if !errors.Is(err, tc.err) || notified != tc.restored || (prep != nil && prep.RestoredBeforeRepair) != tc.restored {
			t.Fatal(prep, notified, err)
		}
	}
}
func TestLocModifiedAssetsFilter(t *testing.T) {
	files := []gameFile{{Path: "/Data/A"}, {Path: "/Data/B"}}
	remaining := excludeLocalized(files, jploc.InstallStatus{Files: map[string]string{"data/a": "patched", "Data/B": "modified_unknown"}})
	if len(remaining) != 1 || remaining[0].Path != "/Data/B" {
		t.Fatal(remaining)
	}
}

func TestLocViewPersistsCheckboxChanges(t *testing.T) {
	dir := t.TempDir()
	p := &panel{region: regionJP, locPage: true, tools: true, dataDirectory: dir, locSettings: loadLocSettings(dir), window: &mygo.Window{}, theme: func(bool) *ui.Theme { return ui.LightTheme() }}
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	if !view.HasText("启动守护") || view.HasText("重新测速") || view.HasText("切换节点") {
		t.Fatalf("unexpected launch settings: %v", view.Texts())
	}
	for _, label := range []string{"核心文本与剧情字幕", "启动日服前自动检测热更新（推荐）"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	s := loadLocSettings(dir)
	if slices.Contains(s.JPLocEnabledModules, "core_text") || s.JPLocProtectedLaunch {
		t.Fatal(s)
	}
	checkBindings(t, view)
}

func TestCNUncensorViewPersistsCheckboxChanges(t *testing.T) {
	dir := t.TempDir()
	p := &panel{region: regionCN, locPage: true, tools: true, dataDirectory: dir, cnLocSettings: loadPatchSettings(dir, regionCN), window: &mygo.Window{}, theme: func(bool) *ui.Theme { return ui.LightTheme() }}
	view := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"静态秘纹插画", "启动国服前自动检测热更新（推荐）"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	s := loadPatchSettings(dir, regionCN)
	if slices.Contains(s.JPLocEnabledModules, "disc") || s.JPLocProtectedLaunch {
		t.Fatal(s)
	}
}

func TestBiliPatchSettingsAndVerification(t *testing.T) {
	dir := t.TempDir()
	p := &panel{region: regionBili, locPage: true, tools: true, dataDirectory: dir, window: &mygo.Window{}, theme: func(bool) *ui.Theme { return ui.LightTheme() }}
	v := ui.NewTester(p.view, launcherWidth, launcherHeight)
	for _, label := range []string{"静态秘纹插画", "启动B服前自动检测热更新（推荐）"} {
		clickDashboard(t, v, label)
	}
	checkBindings(t, v)
	bili := loadPatchSettings(dir, regionBili)
	cn := loadPatchSettings(dir, regionCN)
	if bili.JPLocBaseURL != cn.JPLocBaseURL || slices.Contains(bili.JPLocEnabledModules, "disc") || bili.JPLocProtectedLaunch ||
		!slices.Contains(cn.JPLocEnabledModules, "disc") || !cn.JPLocProtectedLaunch {
		t.Fatalf("Bilibili settings leaked: %+v, %+v", bili, cn)
	}
	if launcherPatchBackupDir(dir, regionBili) == launcherPatchBackupDir(dir, regionCN) {
		t.Fatal("Bilibili backup directory must be separate")
	}
	for _, r := range []launcherRegion{regionTW, regionKR, regionEN} {
		wantTitle := ""
		if r == regionTW {
			wantTitle = "台服简体化"
		}
		if patchMetaFor(r).pageTitle != wantTitle || p.patchSettingsFor(r).JPLocBaseURL != "" {
			t.Fatalf("%s inherited patch settings", r)
		}
		if _, err := reportVerification(r, nil, []gameFile{{Path: "game.exe"}}, jploc.InstallStatus{Files: map[string]string{"game.exe": "patched"}}); err == nil {
			t.Fatalf("%s accepted damaged executable as patched", r)
		}
	}
}

func TestBiliPatchImportAndRestore(t *testing.T) {
	dir, data, pkg := writeTestBiliInstall(t), t.TempDir(), t.TempDir()
	path := "Persistent_Store/AssetBundles/disc.unity3d"
	original, patched := []byte("original"), []byte("patched")
	steamFixtureFile(t, filepath.Join(dir, "prefs.dat"), []byte("LOCAL_SERVER_RESOURCE_VERSION:158\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.3.0\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:18"))
	steamFixtureFile(t, filepath.Join(dir, "Persistent_Store/ss_win.mani"), []byte("$RES_VER:2612241439\n$GAME_VER:2.3.0"))
	steamFixtureFile(t, filepath.Join(dir, path), original)
	manifest, err := json.Marshal(jploc.Manifest{
		ManifestVersion: 1, ResVer: "2612241439", GameVersion: "2.3.0",
		Files: []jploc.File{{Path: path, Layer: "disc", PatchedSize: int64(len(patched)),
			OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256(original)), PatchedSHA256: fmt.Sprintf("%x", sha256.Sum256(patched))}},
	})
	if err != nil {
		t.Fatal(err)
	}
	steamFixtureFile(t, filepath.Join(pkg, "manifest.json"), manifest)
	steamFixtureFile(t, filepath.Join(pkg, "payload", path), patched)
	settings := defaultPatchSettings(regionBili)
	manager := newPatchManager(data, regionBili, settings)
	manager.BackupDir = t.TempDir()
	run := func(action string, want []byte) {
		t.Helper()
		ctx, trace := evidence.Track(t.Context(), evidence.NewPatch("bili", settings.JPLocEnabledModules))
		if _, err := runLocAction(ctx, manager, regionBili, settings, dir, action, pkg, &downloadRate{}, func(string, int, int) {}); err != nil {
			t.Fatal(err)
		}
		p := trace.Snapshot()
		if !p.Valid("bili") || action == locImport && (p.Modules[0][3] != 1 || p.Counts.Written != 1) || action == locRestore && (p.Modules[0][4] != 1 || p.Counts.Restored != 1) {
			t.Fatal(action, p)
		}
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: got %q, %v", action, got, err)
		}
	}
	run(locImport, patched)
	run(locRestore, original)
	ctx, _ := evidence.Track(t.Context(), evidence.NewPatch("bili", settings.JPLocEnabledModules))
	_, err = runLocAction(ctx, manager, regionBili, settings, dir, locImport, filepath.Join(t.TempDir(), "LEAK_CANARY.zip"), &downloadRate{}, func(string, int, int) {})
	var failure *evidence.PatchError
	if !errors.As(err, &failure) || failure.Evidence.Stage != "import" || failure.Evidence.Reason != "bad_import" || failure.Evidence.Failed() {
		t.Fatal("wrong import failure")
	}
	raw, err := json.Marshal(failure)
	if err != nil || strings.Contains(string(raw), "CANARY") {
		t.Fatal("path leaked")
	}
}

func TestVerifyLeavesCNUncensorResourceInPlace(t *testing.T) {
	dir, data := t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writeRegionFixture(t, root, cnProfile)
	path := "Persistent_Store/AssetBundles/disc_3003.unity3d"
	body := []byte("uncensored")
	steamFixtureFile(t, filepath.Join(dir, path), body)
	manifest := jploc.Manifest{ManifestVersion: 1, ResVer: "2611262000", GameVersion: "2.1.1", Files: []jploc.File{{Path: path, Layer: "disc", OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("original"))), PatchedSHA256: fmt.Sprintf("%x", sha256.Sum256(body)), PatchedSize: int64(len(body))}}}
	b, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	steamFixtureFile(t, filepath.Join(data, "cnuncensor/cache/releases/test/manifest.json"), b)
	steamFixtureFile(t, filepath.Join(dir, cnProfile.executable), nil)
	msg, err := cnProfile.runGameAction(t.Context(), nil, dir, verifyGame, "", "", data, &downloadRate{}, func(string, int, int) {}, loadPatchSettings(data, regionCN), "")
	if err != nil || !strings.Contains(msg, "官方原件 1 个，已反和谐 1 个，缺失或异常 0 个") {
		t.Fatal(msg, err)
	}
	got, err := root.ReadFile(path)
	if err != nil || string(got) != string(body) {
		t.Fatal(string(got), err)
	}
}

func TestVerifyLeavesLocalizedResourceInPlace(t *testing.T) {
	dir, data := t.TempDir(), t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writeRegionFixture(t, root, jpProfile)
	path := "Persistent_Store/data.arcx"
	body := []byte("localized")
	steamFixtureFile(t, filepath.Join(dir, path), body)
	manifest := jploc.Manifest{ManifestVersion: 1, ResVer: "1", GameVersion: "2", Files: []jploc.File{{Path: path, Layer: "tables", OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("original"))), PatchedSHA256: fmt.Sprintf("%x", sha256.Sum256(body)), PatchedSize: int64(len(body))}}}
	b, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	steamFixtureFile(t, filepath.Join(data, "jploc/cache/releases/test/manifest.json"), b)
	verify := func() (string, error) {
		return jpProfile.runGameAction(t.Context(), nil, dir, verifyGame, "", "", data, &downloadRate{}, func(string, int, int) {}, loadLocSettings(data), "")
	}
	_, err = verify()
	if err == nil || !strings.Contains(err.Error(), "已汉化 1 个，缺失或异常 1 个") {
		t.Fatal(err)
	}
	steamFixtureFile(t, filepath.Join(dir, jpProfile.executable), nil)
	msg, err := verify()
	if err != nil || !strings.Contains(msg, "官方原件 1 个，已汉化 1 个，缺失或异常 0 个") {
		t.Fatal(msg, err)
	}
	got, err := root.ReadFile(path)
	if err != nil || string(got) != string(body) {
		t.Fatal(string(got), err)
	}
}

func TestFailedJPUninstallPreservesActiveState(t *testing.T) {
	dir, data := t.TempDir(), t.TempDir()
	raw, err := json.Marshal(jploc.State{GameDir: dir, ReleaseID: "test", ResVer: "1"})
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(data, "jploc", "state.json")
	steamFixtureFile(t, statePath, raw)
	_, err = jpProfile.runGameAction(t.Context(), nil, dir, uninstallGame, "", "", data, &downloadRate{}, func(string, int, int) {}, loadLocSettings(data), "")
	if err == nil {
		t.Fatal("uninstall accepted missing official manifest")
	}
	got, err := os.ReadFile(statePath)
	if err != nil || string(got) != string(raw) {
		t.Fatal(string(got), err)
	}
}
