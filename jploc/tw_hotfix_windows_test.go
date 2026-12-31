// SPDX-License-Identifier: MIT

package jploc

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func twSimulateHotfix(t *testing.T, s *twSession, lua string) string {
	t.Helper()
	put(t, s.dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:153\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.1.0\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:10")
	data := "order2"
	catalog := fmt.Sprintf("$RES_VER:1235\n$CLIENT_VER:2.0.0\n$GAME_VER:2.1.0\n$BIN_DIFF_PATCH_INFO:10|1235|1|1\n$BIN_DIFF_PATCH_VER:10\ndata.arcx|%x|%d|@TAB|\nlua.arcx|%x|%d|@SCR|\n", md5.Sum([]byte(data)), len(data), md5.Sum([]byte(lua)), len(lua))
	put(t, s.dir, twTestManifest, catalog)
	put(t, s.dir, s.lock.Review.Files[0].Path, data)
	return catalog
}

func TestTWNewerHotfixPreservesUpdatedFiles(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	_, err := s.run(ctx, "apply", pack)
	must(t, err)
	twSimulateHotfix(t, s, "old1")
	f := s.lock.Review.Files
	for _, action := range []string{"check", "apply", "verify", "guard"} {
		if _, e := s.run(ctx, action, pack); e == nil {
			t.Fatal("stale pack accepted", action)
		}
	}
	checkFile(t, s.dir, f[0].File, hash("order2"))
	checkFile(t, s.dir, f[1].File, f[1].PatchedSHA256)
	m, e := s.run(ctx, "restore", "")
	must(t, e)
	if m.Changed != 2 || m.Resource != "1235" || m.Managed || m.Patched != 0 {
		t.Fatal(m)
	}
	checkFile(t, s.dir, f[0].File, hash("order2"))
	checkFile(t, s.dir, f[1].File, f[1].OriginalSHA256)
	checkFile(t, s.dir, f[2].File, f[2].OriginalSHA256)
	if _, e = s.run(ctx, "apply", pack); e == nil {
		t.Fatal("new resource accepted an old pack")
	}
}

func TestTWNextGameVersionPreservesNewStock(t *testing.T) {
	s, pack := twFixture(t)
	_, err := s.run(t.Context(), "apply", pack)
	must(t, err)
	catalog := twSimulateHotfix(t, s, "old1")
	put(t, s.dir, twTestManifest, strings.Replace(catalog, "2.1.0", "2.1.1", 1))
	put(t, s.dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:153\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.1.1\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:10")
	got, err := s.run(t.Context(), "restore", "")
	must(t, err)
	if got.Changed != 2 || got.Patched != 0 {
		t.Fatal(got)
	}
	checkFile(t, s.dir, s.lock.Review.Files[0].File, hash("order2"))
}

func TestTWNewerHotfixRejectsIncompatibleBackup(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	_, e := s.run(ctx, "apply", pack)
	must(t, e)
	catalog := twSimulateHotfix(t, s, "next-lua")
	f := s.lock.Review.Files
	for _, bad := range []string{catalog, strings.Replace(catalog, "@TAB", "@VID", 1), strings.Replace(catalog, "10|1235", "10|1234", 1), catalog + "lua.arcx|duplicate|1|@SCR|\n"} {
		put(t, s.dir, twTestManifest, bad)
		if _, e = s.run(ctx, "restore", ""); e == nil {
			t.Fatal("stale restoration allowed")
		}
		checkFile(t, s.dir, f[0].File, hash("order2"))
		checkFile(t, s.dir, f[1].File, f[1].PatchedSHA256)
		checkFile(t, s.dir, f[2].File, f[2].PatchedSHA256)
	}
	// The official update finishes the script. The installer must now
	// restore only the untouched installation-layer subtitle.
	put(t, s.dir, twTestManifest, catalog)
	put(t, s.dir, f[1].Path, "next-lua")
	r, e := s.run(ctx, "restore", "")
	must(t, e)
	if r.Changed != 1 {
		t.Fatal(r)
	}
	checkFile(t, s.dir, f[1].File, hash("next-lua"))
}

func TestTWCleanFilesDoNotBlockLaunch(t *testing.T) {
	s, pack := twFixture(t)
	_, e := s.run(t.Context(), "apply", pack)
	must(t, e)
	st, e := s.m.state()
	must(t, e)
	for i, f := range s.lock.Review.Files {
		put(t, s.dir, f.Path, fmt.Sprintf("old%d", i))
		must(t, os.Remove(s.m.backup(st.Files[f.Path])))
	}
	r, e := s.run(t.Context(), "guard", "")
	must(t, e)
	if r.Installed() || r.Patched != 0 {
		t.Fatal(r)
	}
	r, e = s.run(t.Context(), "restore", "")
	must(t, e)
	if r.Changed != 0 || r.Managed {
		t.Fatal(r)
	}
}

func TestTWResumeHotfixRemoval(t *testing.T) {
	s, pack := twFixture(t)
	_, e := s.run(t.Context(), "apply", pack)
	must(t, e)
	twSimulateHotfix(t, s, "old1")
	f := s.lock.Review.Files[1]
	item := pendingFile{Path: f.Path, Before: f.PatchedSHA256, After: f.OriginalSHA256, Stage: ".twtext-stage", Undo: ".twtext-undo"}
	tx := pendingTransaction{ID: "interrupted", GameDir: s.dir, ClearsState: true, Files: []pendingFile{item}}
	put(t, s.dir, f.Path, "old1")
	put(t, s.dir, filepath.Join(filepath.Dir(f.Path), item.Undo), "new1")
	must(t, writeJSON(s.m.path("pending_tx.json"), tx))
	r, e := s.run(t.Context(), "restore", "")
	must(t, e)
	if r.Changed != 1 || r.Managed {
		t.Fatal(r)
	}
	checkFile(t, s.dir, f.File, f.OriginalSHA256)
	checkFile(t, s.dir, s.lock.Review.Files[0].File, hash("order2"))
	if _, e := os.Lstat(s.m.path("pending_tx.json")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
