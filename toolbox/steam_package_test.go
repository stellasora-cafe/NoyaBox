// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Synthetic KeyValues and non-executable sentinels. No Steam or game data.
const fixtureACF = `"AppState"
{
	"appid" "4813850"
	"LauncherPath" "C:\\Program Files (x86)\\Steam\\steam.exe"
	"StateFlags" "4"
	"installdir" "Stella Sora"
	"buildid" "123"
	"InstalledDepots" { "4813853" { "manifest" "123" } }
}`

func steamGlobalFixture(t *testing.T) (game, acf string) {
	t.Helper()
	apps := filepath.Join(t.TempDir(), "Program Files (x86)", "Steam", "steamapps")
	game = filepath.Join(apps, "common", "Stella Sora")
	acf = filepath.Join(apps, "appmanifest_4813850.acf")
	for _, name := range []string{"StellaSora.exe", "GameAssembly.dll", "UnityPlayer.dll", "StellaSora_Data/Plugins/x86_64/steam_api64.dll"} {
		path := filepath.Join(game, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(acf, []byte(fixtureACF), 0600); err != nil {
		t.Fatal(err)
	}
	return
}

func TestSteamGlobalImport(t *testing.T) {
	game, _ := steamGlobalFixture(t)
	for _, selected := range []string{game, filepath.Dir(game)} {
		t.Run(filepath.Base(selected), func(t *testing.T) {
			p := dashboardPanel(t)
			p.switchRegion(regionEN)
			p.latest = "2.0.0"
			before := p.games()
			view := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
			defer view.Close()
			prev := openGameFolder
			t.Cleanup(func() { openGameFolder = prev })
			openGameFolder = func(o mygo.OpenDialogOptions) ([]string, error) {
				if !o.Directory || o.Title != "导入已有游戏" {
					t.Fatalf("wrong picker: %v", o.Title)
				}
				return []string{selected}, nil
			}
			clickDashboard(t, view, "导入已有游戏")
			if p.alertTitle != "" || !p.steam || p.region != regionEN || p.directory != game || savedInstallDirectory(p.dataDirectory, enProfile) != game {
				t.Fatalf("import failed: %s %s, dir=%s", p.alertTitle, p.alertMessage, p.directory)
			}
			if !view.HasText("Steam 版") || view.HasText("需要修复游戏文件") || p.version != "" || !p.games().current.ready() {
				t.Fatal("Steam install was treated as a launcher package")
			}
			if button, ok := view.AccessNamed(launchGameAction); !ok || button.Disabled {
				t.Fatal("missing launch button")
			}
			if _, action := p.nextAction(); action != launchGameAction {
				t.Fatal(action)
			}
			p.applyInstallScan(before, (installSearch{}).scan(t.Context(), p.dataDirectory, before), false, false)
			p.switchRegion(regionJP)
			if p.steam || !p.games().client(regionEN).ready() {
				t.Fatal("Steam state leaked across regions")
			}
			p.switchRegion(regionEN)
			p.publish()
			view.Frame()
			clickDashboard(t, view, "设置")
			if !view.HasText("游戏由 Steam 更新") {
				t.Fatal("wrong update source")
			}
			for _, label := range []string{verifyGame, repairGame, uninstallGame} {
				if item, ok := view.AccessNamed(label); !ok || !item.Disabled {
					t.Errorf("unsafe %s", label)
				}
			}
			checkBindings(t, view)
			restored := (installSearch{}).scan(t.Context(), p.dataDirectory, gameOverview{})
			for i, local := range restored.found {
				if local.steam != (launcherRegions[i] == regionEN) {
					t.Fatalf("restore failed for %s", launcherRegions[i])
				}
			}
		})
	}
}

func TestSteamGlobalRejectsOtherPackages(t *testing.T) {
	game, acf := steamGlobalFixture(t)
	p := dashboardPanel(t)
	for _, r := range launcherRegions {
		if r != regionEN && p.selectLocation(r, game) == nil {
			t.Fatalf("accepted Steam for %s", r)
		}
	}
	for _, invalid := range []string{
		"", strings.Replace(fixtureACF, "4813850", "123", 1), strings.Replace(fixtureACF, "Stella Sora", "Other", 1),
		strings.Replace(fixtureACF, `"4"`, `"1026"`, 1), strings.Replace(fixtureACF, `"appid"`, `"appid" "123" "appid"`, 1),
		strings.Replace(fixtureACF, `"appid" "4813850"`, `"nested" { "appid" "4813850" }`, 1), fixtureACF[:len(fixtureACF)-1],
	} {
		if err := os.WriteFile(acf, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if p.importDirectory(game) == nil || p.importDirectory(filepath.Dir(game)) == nil {
			t.Fatal("accepted wrong or incomplete Steam manifest")
		}
	}
	if err := os.WriteFile(acf, []byte(fixtureACF), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{configName, manifestName, pendingName, "xtlr.exe"} {
		path := filepath.Join(game, name)
		if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
			t.Fatal(err)
		}
		if p.importDirectory(game) == nil {
			t.Fatalf("accepted mixed install with %s", name)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	other, _ := writeTestGameInstall(t, enProfile, "1.0.0", map[string][]byte{"StellaSora.exe": []byte("other")})
	if err := p.importDirectory(other); err != nil {
		t.Fatal(err)
	}
	if p.importDirectory(game) == nil || p.directory != other || p.steam {
		t.Fatal("replaced existing association")
	}
	if err := p.selectLocation(regionEN, filepath.Dir(game)); err != nil || !p.steam {
		t.Fatal("explicit location change failed", err)
	}
	common := filepath.Dir(game)
	if err := os.Rename(other, filepath.Join(common, enProfile.tag)); err != nil {
		t.Fatal(err)
	}
	if err := dashboardPanel(t).importDirectory(common); !errors.Is(err, errTwoGlobalInstalls) {
		t.Fatal("ambiguous library", err)
	}
}

func TestSteamGlobalHandoff(t *testing.T) {
	game, _ := steamGlobalFixture(t)
	prev := openSteamApp
	t.Cleanup(func() { openSteamApp = prev })
	calls := 0
	openSteamApp = func(uri string) error {
		calls++
		if uri != "steam://rungameid/4813850" {
			t.Fatal(uri)
		}
		return nil
	}
	run := func(ctx context.Context, profile regionProfile, action string) error {
		_, err := profile.runGameAction(ctx, []string{"do-not-pass"}, game, action, remoteCheck, "direct", "", nil, nil, locSettings{}, "")
		return err
	}
	if err := run(t.Context(), enProfile, launchGameAction); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{installGame, updateGame, repairGame, verifyGame, uninstallGame, discardDownload, steamRegister, shortcutGame, confirmPatchAction} {
		if run(t.Context(), enProfile, action) == nil {
			t.Fatalf("allowed %s", action)
		}
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(run(canceled, enProfile, launchGameAction), context.Canceled) {
		t.Fatal("ignored cancellation")
	}
	if run(t.Context(), jpProfile, launchGameAction) == nil {
		t.Fatal("launched other region")
	}
	if err := os.Remove(filepath.Join(game, "StellaSora_Data/Plugins/x86_64/steam_api64.dll")); err != nil {
		t.Fatal(err)
	}
	if run(t.Context(), enProfile, launchGameAction) == nil || calls != 1 || dashboardPanel(t).importDirectory(game) == nil {
		t.Fatal("dispatched without Steam plugin")
	}
	if data, err := os.ReadFile(filepath.Join(game, "StellaSora.exe")); err != nil || string(data) != "fixture" {
		t.Fatal("changed Steam game")
	}
	if local := enProfile.inspectLocal(game); local.directory != "" || local.installed {
		t.Fatal("stale Steam folder became a download target")
	}
}
