// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package jploc

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func biliGame(t *testing.T) string {
	t.Helper()
	dir := cnGame(t)
	must(t, os.Remove(filepath.Join(dir, "game-launcher-config.json")))
	put(t, dir, biliAppInfo, "RoamingStar\r\nxtlr_bilibili\r\n")
	put(t, dir, biliPackage, `{"game_version":"2.0.0.0"}`)
	return dir
}

func TestBiliVersion(t *testing.T) {
	dir := biliGame(t)
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	wantVersion := func(want string) {
		t.Helper()
		got, err := BiliVersion(root)
		if (err != nil) != (want == "") || got != want {
			t.Fatalf("version %q, %v, want %q", got, err, want)
		}
	}
	wantVersion("2.0.0.0")
	put(t, dir, biliPackage, `{"game_version":"2.0.X"}`)
	wantVersion("")
	must(t, root.Remove(biliPackage))
	put(t, dir, biliConfig, "[DLCNUM]\r\ngameversion=0.1.2\r\n[GAME]\r\ngameversion=2.0.0.1\r\n")
	wantVersion("2.0.0.1")
	p := BiliUncensorProfile()
	if !slices.Contains(p.metadataFiles(dir), biliConfig) {
		t.Fatal("INI fallback missing from locked metadata")
	}
	i, err := localInfo(dir, p.bili)
	must(t, err)
	if i.Tag != "StellaSora_CN" || i.LauncherVersion != "2.0.0" || i.LauncherVersion != i.ClientVersion {
		t.Fatal(i)
	}
	put(t, dir, "game-launcher-config.json", `{"tag":"StellaSora_CN"}`)
	wantVersion("")
	must(t, root.Remove("game-launcher-config.json"))
	put(t, dir, biliAppInfo, "RoamingStar\nxtlr")
	wantVersion("")
	put(t, dir, biliAppInfo, "RoamingStar\nxtlr_bilibili")
	must(t, root.Remove("xtlr.exe"))
	wantVersion("")
}

func TestBiliWindowsVersionRules(t *testing.T) {
	bili := NewManagerWithProfile(t.TempDir(), BiliUncensorProfile()).ProbeClient
	cn := NewManagerWithProfile(t.TempDir(), CNUncensorProfile()).ProbeClient
	for _, channel := range []string{"ALL", "Bilibili", "Official"} {
		rule := map[uint64]field{1: {number: 3}, 2: {data: []byte(channel)}, 3: {data: []byte("2.1.0")}, 4: {number: 1}, 7: {number: 1}}
		if (bili.checkRule(rule, "2.0.0") != nil) != (channel != "Official") ||
			(cn.checkRule(rule, "2.0.0") != nil) != (channel != "Bilibili") {
			t.Fatalf("incorrect Windows upgrade rule for %s", channel)
		}
	}
}

func TestBiliAndOfficialCNIndependentPatchLifecycle(t *testing.T) {
	ctx := t.Context()
	data := t.TempDir()
	officialDir, biliDir := cnGame(t), biliGame(t)
	src, modules := cnPackage(t, officialDir)
	cnPackage(t, biliDir)
	official := NewManagerWithProfile(data, CNUncensorProfile())
	bili := NewManagerWithProfile(data, BiliUncensorProfile())
	if official.BackupRoot() == bili.BackupRoot() || official.path("state.json") == bili.path("state.json") ||
		official.adaptiveDir() != bili.adaptiveDir() || official.RemoteClient.BaseURL != bili.RemoteClient.BaseURL {
		t.Fatal("CN package sharing or installation isolation failed")
	}
	for _, metadata := range bili.effectiveProfile().metadataFiles(biliDir) {
		if _, err := unlinkedPath(biliDir, metadata); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := official.Apply(ctx, ApplyRequest{biliDir, src, modules}); err == nil {
		t.Fatal("official profile accepted Bilibili")
	}
	if _, err := bili.Apply(ctx, ApplyRequest{officialDir, src, modules}); err == nil {
		t.Fatal("Bilibili profile accepted official channel")
	}
	for manager, dir := range map[*Manager]string{official: officialDir, bili: biliDir} {
		result, err := manager.Apply(ctx, ApplyRequest{dir, src, modules})
		must(t, err)
		if result.Changed != len(modules) {
			t.Fatal(result.Changed)
		}
	}
	bili.ProbeClient.UpstreamURL = cnServer(t, 152)
	d, err := bili.PrepareProtectedLaunch(ctx, ProtectedLaunchRequest{GameDir: biliDir})
	must(t, err)
	if !d.AllowLaunch || d.Probe.Status != ProbeMatch || d.PatchedCount != len(modules) || !d.HasCompleteBackup {
		t.Fatalf("Bilibili update check failed: %+v", d)
	}
	bili.ProbeClient.UpstreamURL = cnServer(t, 153)
	d, err = bili.PrepareProtectedLaunch(ctx, ProtectedLaunchRequest{GameDir: biliDir})
	must(t, err)
	if d.AllowLaunch || d.Probe.Status != ProbeUpdate || !d.Restored {
		t.Fatalf("Bilibili restore failed: %+v", d)
	}
	path := "Persistent_Store/AssetBundles/disc.unity3d"
	must(t, verifyHash(filepath.Join(biliDir, path), hash("original disc")))
	must(t, verifyHash(filepath.Join(officialDir, path), hash("patched disc")))
	got, err := official.Restore(ctx, officialDir)
	must(t, err)
	if got.Changed != len(modules) {
		t.Fatal(got.Changed)
	}
}
