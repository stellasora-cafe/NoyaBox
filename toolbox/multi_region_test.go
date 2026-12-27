// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func writeTestBiliInstall(t *testing.T) string {
	t.Helper()
	return writeBiliAt(t, t.TempDir())
}

func writeBiliAt(t *testing.T, volume string) string {
	t.Helper()
	dir := filepath.Join(volume, "bilibili Game", "StellaSora", "StellaSora Game")
	if err := os.MkdirAll(filepath.Join(dir, "xtlr_Data"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"xtlr.exe":              "",
		"xtlr_Data/app.info":    "RoamingStar\nxtlr_bilibili",
		"pc_package_info.txt":   `{"game_version":"2.0.0.0"}`,
		"StellaSora_config.ini": "[GAME]\r\ngameversion=2.0.0.0\r\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func makeInstallVolume(t *testing.T) string {
	t.Helper()
	volume := t.TempDir()
	writeBiliAt(t, volume)
	for _, r := range launcherRegions {
		if r == regionBili {
			continue
		}
		profile := r.profile()
		dir := profile.defaultInstallDir(volume)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		writeRegionFixture(t, root, profile)
		if err := root.WriteFile(profile.executable, nil, 0600); err != nil {
			t.Fatal(err)
		}
		root.Close()
	}
	return volume
}

func TestDiscoveryOnlyOnFirstOpenOrManualRequest(t *testing.T) {
	oldRoot := isolatedInstallRoot
	t.Cleanup(func() { isolatedInstallRoot = oldRoot })
	volume := t.TempDir()
	isolatedInstallRoot = volume
	open := func(dataDir string) *panel {
		p := &panel{parent: t.Context(), dataDirectory: dataDir}
		p.switchRegion(initialRegion(dataDir, ""))
		t.Cleanup(func() { p.cancelRegion() })
		return p
	}
	load := func(p *panel, manual bool) {
		t.Helper()
		done := make(chan func(), 1)
		p.loadGames(!manual, manual, func(apply func()) { done <- apply })
		select {
		case apply := <-done:
			apply()
		case <-time.After(5 * time.Second):
			t.Fatal("timed out loading games")
		}
	}
	// Even an empty first run must consume the one automatic search.
	manualDir := t.TempDir()
	load(open(manualDir), false)
	bili := writeBiliAt(t, volume)
	p := open(manualDir)
	load(p, false)
	p.switchRegion(regionBili)
	if p.games().current.local() || defaultHeadlessLaunchDeps().resolveDir(manualDir, biliProfile) != "" {
		t.Fatal("restart, region switch or Steam launch discovered a new game")
	}
	load(p, true)
	if p.directory != bili || !p.games().current.local() {
		t.Fatal("manual search did not associate the new game")
	}
	// A fresh data directory can discover the same game on its first run.
	autoDir := t.TempDir()
	first := open(autoDir)
	load(first, false)
	if first.region != regionBili || first.directory != bili {
		t.Fatal("first run did not select the only installed game")
	}
	isolatedInstallRoot = makeInstallVolume(t)
	for _, dataDir := range []string{manualDir, autoDir} {
		reopened := open(dataDir)
		load(reopened, false)
		if reopened.games().multiple() || !reopened.games().current.local() || reopened.directory != bili {
			t.Fatal("reopening must restore the saved game without searching the new volume")
		}
		load(reopened, true)
		if !reopened.games().multiple() || reopened.directory != bili {
			t.Fatal("manual search should add other regions and keep the current game")
		}
		reopened = open(dataDir)
		load(reopened, false)
		if !reopened.games().client(regionJP).local() || reopened.directory != bili {
			t.Fatal("inactive games were lost on restart")
		}
	}
}

func TestShortcutWaitingForDiscovery(t *testing.T) {
	search := installSearch{volumes: []string{makeInstallVolume(t)}}
	for _, cancel := range []bool{false, true} {
		p := dashboardPanel(t)
		p.switchRegion(regionTW)
		v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
		p.scanning, p.startupChecking = true, true
		before := p.games()
		p.requestLaunch(true)
		v.Advance(420 * time.Millisecond)
		if !p.launchRequested || !p.protectedRequested || p.cancel != nil {
			t.Fatal("shortcut did not wait for discovery")
		}
		if cancel {
			clickDashboard(t, v, "取消启动")
		}
		p.applyInstallScan(before, search.scan(t.Context(), p.dataDirectory, before), false, false)
		if p.scanning || !p.games().current.local() || p.region != regionTW || p.cancel != nil ||
			p.launchRequested == cancel || p.protectedRequested == cancel {
			t.Fatalf("wrong launch state after discovery (cancel=%v)", cancel)
		}
		checkBindings(t, v)
	}
}

func TestAllClientsDiscoveryAndSwitching(t *testing.T) {
	vol := makeInstallVolume(t)
	search := installSearch{[]string{vol}, func(profile regionProfile) string {
		// A second reference to the same copy is not another installation.
		return profile.defaultInstallDir(vol) + string(filepath.Separator)
	}}
	p := dashboardPanel(t)
	before := p.games()
	result := search.scan(t.Context(), p.dataDirectory, before)
	p.applyInstallScan(before, result, true, false)
	if p.region != regionCN || len(result.ambiguous) != 0 || !p.games().multiple() {
		t.Fatal("discovery did not prefer the selected client")
	}
	v := ui.NewTester(p.view, launcherMinWidth, launcherMinHeight)
	for _, r := range launcherRegions {
		profile := r.profile()
		dir := profile.defaultInstallDir(vol)
		if c := p.games().client(r); c.directory != dir || !c.ready() {
			t.Fatalf("client %s: %+v", r, c)
		}
		clickDashboard(t, v, "切换游戏")
		clickDashboard(t, v, profile.label)
		if p.region != r || p.directory != dir || initialRegion(p.dataDirectory, "") != r || p.cancel != nil {
			t.Fatalf("selection crossed clients for %s", r)
		}
		if _, ok := v.Find("国服反和谐"); ok != r.isCN() {
			t.Errorf("incorrect CN patch visibility for %s", r)
		}
		if _, ok := v.Find("日服汉化"); ok != (r == regionJP) {
			t.Errorf("incorrect JP patch visibility for %s", r)
		}
		clickDashboard(t, v, "设置")
		clickDashboard(t, v, "启动器首页")
		clickDashboard(t, v, profile.label)
		if readAppearance(p.dataDirectory).Home != r {
			t.Errorf("lost preferred region %s", r)
		}
		clickDashboard(t, v, "关闭设置")
	}
	clickDashboard(t, v, "下载游戏")
	if err := p.importDirectory(filepath.Join(vol, "YostarGames")); err == nil {
		t.Fatal("manual import selected an arbitrary client")
	}
	before = p.games()
	p.applyInstallScan(before, search.scan(t.Context(), p.dataDirectory, before), false, true)
	p.publish()
	v.Advance(420 * time.Millisecond)
	if !v.HasText("已检测到 6 个本机游戏") || p.signals.downloadTab.Peek() != 1 || p.region != regionKR {
		t.Fatal("rescan did not open the local list or changed the selected game")
	}
	checkBindings(t, v)
}

func TestDiscoverySkipsAmbiguousStaleAndMismatchedClients(t *testing.T) {
	p := dashboardPanel(t)
	vol := makeInstallVolume(t)
	duplicate, _ := writeTestGameInstall(t, enProfile, "9", map[string][]byte{enProfile.executable: nil})
	search := installSearch{[]string{vol}, func(profile regionProfile) string {
		if profile.id == regionEN || profile.id == regionKR {
			return duplicate
		}
		return ""
	}}
	if err := os.Remove(filepath.Join(krProfile.defaultInstallDir(vol), krProfile.executable)); err != nil {
		t.Fatal(err)
	}
	before := p.games()
	result := search.scan(t.Context(), p.dataDirectory, before)
	if len(result.ambiguous) != 1 || result.ambiguous[0] != enProfile.label {
		t.Fatalf("unexpected duplicates: %v", result.ambiguous)
	}
	dir, _ := writeTestGameInstall(t, twProfile, "9", map[string][]byte{twProfile.executable: nil})
	if err := p.importDirectory(dir); err != nil {
		t.Fatal(err)
	}
	p.applyInstallScan(before, result, false, false)
	g := p.games()
	if p.region != regionTW || p.directory != dir || g.current.version != "9" || g.client(regionEN).local() || g.client(regionKR).local() {
		t.Fatal("late discovery overwrote user selection or associated an ambiguous or wrong client")
	}
	// The saved TW path wins, even with another valid copy on the volume.
	result = search.scan(t.Context(), p.dataDirectory, gameOverview{})
	p.applyInstallScan(g, result, false, false)
	if p.directory != dir {
		t.Fatal("saved custom directory was replaced")
	}
}

func TestBiliOnlyImportsItsOwnChannel(t *testing.T) {
	p := dashboardPanel(t)
	dir := writeTestBiliInstall(t)
	if _, err := cnProfile.selectedDirectory(dir); err == nil {
		t.Fatal("Bilibili mistaken for official")
	}
	if err := p.importDirectory(filepath.Dir(dir)); err != nil || p.directory != dir || p.region != regionBili || p.version != "2.0.0.0" {
		t.Fatalf("Bilibili launcher parent import: %s %s %v", p.region, p.directory, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "xtlr_Data", "app.info"), []byte("RoamingStar\nxtlr"), 0600); err != nil {
		t.Fatal(err)
	}
	if local := biliProfile.inspectLocal(dir); local.installed || local.version != "" {
		t.Fatal("accepted a foreign app.info")
	}
}

func TestStandardClientMetadataAndMaintenance(t *testing.T) {
	for _, r := range []launcherRegion{regionTW, regionEN, regionKR} {
		t.Run(string(r), func(t *testing.T) {
			profile := r.profile()
			dir, m := writeTestGameInstall(t, profile, "2.0.0", map[string][]byte{profile.executable: []byte("example")})
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			rel := release{profile: profile, manifest: m}
			if err := rel.install(t.Context(), root, func(string, int, int) {}); err != nil {
				t.Fatal(err)
			}
			if _, err := profile.localManifest(root); err != nil {
				t.Fatal(err)
			}
			if r == regionTW {
				data, err := root.ReadFile(configName)
				if err != nil || !strings.Contains(string(data), `"vc":"Zc/4KGcDbsxNXe4OgPMsqw=="`) {
					t.Fatalf("incompatible Taiwan config: %s %v", data, err)
				}
			}
			msg, err := profile.runGameAction(t.Context(), nil, dir, verifyGame, "", "", t.TempDir(), nil, func(string, int, int) {}, locSettings{}, "")
			if err != nil || !strings.Contains(msg, "CRC64") {
				t.Fatalf("ordinary client verification: %s %v", msg, err)
			}
			for _, other := range launcherRegions {
				if other == r {
					continue
				}
				if _, err := other.profile().localManifest(root); err == nil {
					t.Errorf("accepted %s as %s", r, other)
				}
			}
		})
	}
}
