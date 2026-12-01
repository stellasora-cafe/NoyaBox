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
	"github.com/stellasora-cafe/ss-cafe-tool/jploc"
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
	s.JPLocBaseURL = "https://loc.stellasora.cafe"
	s.JPLocBestCF = boolPtr(false)
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	migrated := loadLocSettings(dir)
	if migrated.JPLocBaseURL != jploc.DefaultBaseURL || migrated.bestCFEnabled() {
		t.Fatalf("migration/bestCF failed: %+v", migrated)
	}
	s.JPLocBaseURL = ""
	s.JPLocBestCF = nil
	if err := s.save(dir); err != nil {
		t.Fatal(err)
	}
	restored := loadLocSettings(dir)
	if restored.JPLocBaseURL != jploc.DefaultBaseURL || !restored.bestCFEnabled() {
		t.Fatal("missing fallback")
	}

	cn := loadPatchSettings(dir, regionCN)
	if !cn.JPLocProtectedLaunch || cn.JPLocBaseURL != jploc.DefaultCNBaseURL || !cn.bestCFEnabled() || len(cn.JPLocEnabledModules) != 6 {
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
		{"disabled", regionJP, false, false, true, jploc.ProtectedLaunchDecision{}, "", 0},
		{"match", regionJP, true, true, true, jploc.ProtectedLaunchDecision{AllowLaunch: true, Warning: "备份缺失", Probe: jploc.ProbeResult{Status: jploc.ProbeMatch}}, "备份缺失", 0},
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
		msg, err := protectLocLaunch(t.Context(), jploc.NewManager(t.TempDir()), regionJP, true, dir)
		if err != nil || msg != "" {
			t.Fatal(msg, err)
		}
	})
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
	for _, label := range []string{"核心文本与剧情字幕", "启动日服前自动检测热更新（推荐）"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	s := loadLocSettings(dir)
	if slices.Contains(s.JPLocEnabledModules, "core_text") || s.JPLocProtectedLaunch {
		t.Fatal(s)
	}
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
