// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package jploc

import (
	"os"
	"path/filepath"
	"testing"
)

func TestJPSharedExecutableRejectsOtherRegions(t *testing.T) {
	m, req, rel := fixture(t)
	r, err := m.Apply(t.Context(), req)
	must(t, err)
	tx := filepath.Join(m.BackupRoot(), r.State.ResVer, r.State.TransactionID)
	dir := req.GameDir
	for _, tag := range []string{"StellaSora_TW", "StellaSora_EN", "StellaSora_KR", "StellaSora_CN"} {
		for _, item := range []struct{ path, field string }{{"game-launcher-config.json", "tag"}, {"manifest.json", "name"}} {
			put(t, dir, "game-launcher-config.json", `{"tag":"StellaSora_JP"}`)
			put(t, dir, item.path, "\ufeff"+`{"version":"2.0.0","files":[],"`+item.field+`":"`+tag+`"}`)
			if _, err := m.PrepareForRepair(t.Context(), dir); err == nil {
				t.Fatalf("repair accepted %s in %s", tag, item.path)
			}
			if _, err := m.Restore(t.Context(), dir); err == nil {
				t.Fatalf("restore accepted %s in %s", tag, item.path)
			}
			if _, err := m.RestoreFromExternalBackup(t.Context(), dir, tx); err == nil {
				t.Fatalf("external restore accepted %s in %s", tag, item.path)
			}
			checkFile(t, dir, rel.Files[0], rel.Files[0].PatchedSHA256)
			must(t, os.Remove(filepath.Join(dir, item.path)))
		}
	}
	must(t, os.Remove(filepath.Join(dir, "game-launcher-config.json")))
	put(t, dir, "manifest.json", "{malformed")
	if _, err := m.Profile().repairRoot(dir); err != nil {
		t.Fatal(err)
	}
	must(t, os.Remove(filepath.Join(dir, "manifest.json")))
	_, err = m.Restore(t.Context(), dir)
	must(t, err)
	checkFile(t, dir, rel.Files[0], rel.Files[0].OriginalSHA256)
}

func TestExternalBackupChannelAndMigration(t *testing.T) {
	for _, profile := range []Profile{CNUncensorProfile(), BiliUncensorProfile()} {
		t.Run(profile.channelTag(), func(t *testing.T) {
			gameFor, otherGame, other := cnGame, biliGame, BiliUncensorProfile()
			if profile.bili {
				gameFor, otherGame, other = biliGame, cnGame, CNUncensorProfile()
			}
			dir := gameFor(t)
			m := NewManagerWithProfile(t.TempDir(), profile)
			src, modules := cnPackage(t, dir)
			r, err := m.Apply(t.Context(), ApplyRequest{dir, src, modules})
			must(t, err)
			tx := filepath.Join(m.BackupRoot(), r.State.ResVer, r.State.TransactionID)
			file := filepath.Join(tx, "backup_manifest.json")
			j, _, err := readJournal(file)
			must(t, err)
			if j.GameTag != profile.channelTag() {
				t.Fatalf("backup channel %q", j.GameTag)
			}
			const path = "Persistent_Store/AssetBundles/disc.unity3d"
			foreign, migrated := otherGame(t), gameFor(t)
			bad := NewManagerWithProfile(t.TempDir(), other)
			for _, legacy := range []bool{false, true} {
				if legacy {
					j.GameTag = ""
					must(t, writeJSON(file, j))
				}
				put(t, foreign, path, "patched disc")
				if _, err = bad.RestoreFromExternalBackup(t.Context(), foreign, tx); err == nil {
					t.Fatalf("accepted another channel's backup, legacy=%v", legacy)
				}
				must(t, verifyHash(filepath.Join(foreign, path), hash("patched disc")))
				put(t, migrated, path, "patched disc")
				result, err := m.RestoreFromExternalBackup(t.Context(), migrated, tx)
				must(t, err)
				if result.Changed != 1 {
					t.Fatalf("migrated restore changed %d files", result.Changed)
				}
				must(t, verifyHash(filepath.Join(migrated, path), hash("original disc")))
			}
			j.GameDir = filepath.Join(t.TempDir(), "relocated")
			must(t, writeJSON(file, j))
			put(t, migrated, path, "patched disc")
			_, err = m.RestoreFromExternalBackup(t.Context(), migrated, tx)
			must(t, err)
			must(t, verifyHash(filepath.Join(migrated, path), hash("original disc")))
		})
	}
}

func TestBiliApplyRejectsStaleVersionButAllowsRestore(t *testing.T) {
	dir := biliGame(t)
	src, modules := cnPackage(t, dir)
	m := NewManagerWithProfile(t.TempDir(), BiliUncensorProfile())
	req := ApplyRequest{dir, src, modules}
	path := filepath.Join(dir, "Persistent_Store/AssetBundles/disc.unity3d")
	put(t, dir, biliPackage, `{"game_version":"9.0.0.0"}`)
	if _, err := m.Apply(t.Context(), req); err == nil {
		t.Fatal("applied to a mismatched client version")
	}
	must(t, verifyHash(path, hash("original disc")))
	put(t, dir, biliPackage, `{"game_version":"2.0.0.0"}`)
	_, err := m.Apply(t.Context(), req)
	must(t, err)
	put(t, dir, biliPackage, `{"game_version":"9.0.0.0"}`)
	put(t, dir, "manifest.json", `{"name":"StellaSora_CN"}`)
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	if _, err := BiliVersion(root); err == nil {
		t.Fatal("accepted an official manifest during Bilibili detection")
	}
	if _, err := m.Restore(t.Context(), dir); err == nil {
		t.Fatal("accepted an official manifest in a Bilibili install")
	}
	must(t, verifyHash(path, hash("patched disc")))
	must(t, os.Remove(filepath.Join(dir, "manifest.json")))
	_, err = m.Restore(t.Context(), dir)
	must(t, err)
	must(t, verifyHash(path, hash("original disc")))
}
