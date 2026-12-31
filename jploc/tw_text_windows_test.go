// SPDX-License-Identifier: MIT

package jploc

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const twTestFont = "Persistent_Store/AssetBundles/font.unity3d"
const twTestManifest = "Persistent_Store/ss_win.mani"
const twTestEffective = "$RES_VER:1234\n$GAME_VER:2.1.0\n$CLIENT_VER:2.0.0\n$CLIENT_VER_COMP_MODE:TARGET\n"
const twTestCatalog = twTestEffective + "$BIN_DIFF_PATCH_VER:9\n$BIN_DIFF_PATCH_INFO:9|1234|0|0\n"

func twOp(op byte, offset, size uint32, literal string) []byte {
	b := make([]byte, 9)
	b[0] = op
	binary.LittleEndian.PutUint32(b[1:], offset)
	binary.LittleEndian.PutUint32(b[5:], size)
	return append(b, literal...)
}

func TestTWReplayBounds(t *testing.T) {
	delta := append([]byte("TWD1"), twOp(0, 1, 2, "")...)
	delta = append(delta, twOp(1, 0, 1, "X")...)
	rec := twRecord{File: File{PatchedSize: 3}, OriginalSize: 3, CopyBytes: 2}
	original := strings.NewReader("abc")
	out, err := twReplay(original, delta, rec)
	must(t, err)
	data, err := io.ReadAll(out)
	must(t, err)
	if string(data) != "bcX" {
		t.Fatal(string(data))
	}
	for _, d := range [][]byte{nil, delta[:2], delta[:8], delta[:len(delta)-1], append(bytes.Clone(delta), 0),
		append([]byte("TWD1"), twOp(0, 2, 3, "")...),
		append([]byte("TWD1"), twOp(7, 0, 3, "")...),
		append([]byte("TWD1"), twOp(0, 0, 0, "")...),
		append([]byte("TWD1"), twOp(1, 1, 3, "abc")...),
		append([]byte("TWD1"), twOp(1, 0, 3, "abc")...),
		append([]byte("TWD1"), twOp(0, ^uint32(0), 3, "")...),
		append([]byte("TWD1"), twOp(0, 0, ^uint32(0), "")...),
	} {
		if _, err := twReplay(original, d, rec); err == nil {
			t.Fatalf("accepted damaged delta %x", d)
		}
	}
}

func TestTWReviewedScope(t *testing.T) {
	lock, err := reviewedTW()
	must(t, err)
	p, err := lock.profile()
	must(t, err)
	if len(lock.Review.Files) != 29 || len(lock.ReadOnly) != 2 || p.GameTag != twGameTag || len(p.Modules) != 1 ||
		p.DefaultBaseURL != "" || p.UpstreamURL != "" || TWTextPackageName() != lock.Review.ID+".twp" {
		t.Fatal("review scope changed")
	}
	counts := map[string]int{}
	for _, r := range lock.Review.Files {
		counts[r.Layer]++
		if r.CopyBytes > r.PatchedSize || !p.textTargets[r.Path] {
			t.Fatal(r)
		}
	}
	if counts["lua"] != 1 || counts["tables"] != 1 || counts["subtitles"] != 14 || counts["boot_text"] != 1 || counts["map_text"] != 2 || counts["font_style"] != 2 || counts["text_style"] != 8 {
		t.Fatal(counts)
	}
	for _, path := range []string{twAssets + "font2.unity3d", "Persistent_Store/Tables/data-JP.arcx", "Persistent_Store/Videos/extra_TW.srt", twInstall + "clip_JP.srt", "../StellaSora.exe", "StellaSora_Data/data2.unity3d", twInstall + "ui_avg.tw.unity3d", twInstall + "other-font.unity3d"} {
		if p.ValidateRelativeTargetPath(path) == nil {
			t.Fatal(path)
		}
	}
	for _, path := range []string{twTestFont, "Persistent_Store/Videos/clip_JP.srt", "Persistent_Store/Videos/../clip_TW.srt"} {
		lock.Review.Files[0].Layer = "subtitles"
		lock.Review.Files[0].Path = path
		if _, err = lock.profile(); err == nil {
			t.Fatal(path)
		}
	}
}

func TestTWTextBindingsStayPinned(t *testing.T) {
	lock, err := reviewedTW()
	must(t, err)
	count, install := 0, 0
	for i, f := range lock.Review.Files {
		if f.installationFile() {
			install++
		}
		if f.Layer != "map_text" && f.Layer != "boot_text" && f.Layer != "font_style" && f.Layer != "text_style" {
			continue
		}
		count++
		if !reviewedTWContainer(f) || f.DeltaSize >= f.PatchedSize || ((f.Layer == "boot_text" || f.Path == twAssets+twTowerText) && f.CopyBytes*10 < f.PatchedSize*9) {
			t.Fatal(f)
		}
		for _, mutate := range []func(*twRecord){
			func(q *twRecord) { q.Path = twAssets + "font2.unity3d" },
			func(q *twRecord) { q.Path = twInstall + "ui_avg.tw.unity3d" },
			func(q *twRecord) { q.Path = "StellaSora_Data/globalgamemanagers" },
			func(q *twRecord) { q.Layer = "subtitles" },
			func(q *twRecord) { q.OriginalSize++ },
			func(q *twRecord) { q.PatchedSize++ },
			func(q *twRecord) { q.DeltaSHA = hash("different literal bytes") },
			func(q *twRecord) { q.OriginalSHA256 = hash("another installation") },
			func(q *twRecord) { q.PatchedSHA256 = hash("unreviewed") },
		} {
			bad := f
			mutate(&bad)
			lock.Review.Files[i] = bad
			if _, err = lock.profile(); err == nil {
				t.Fatalf("accepted altered text binding: %v", bad)
			}
			lock.Review.Files[i] = f
		}
		incomplete := lock
		incomplete.Review.Files = append(append([]twRecord{}, lock.Review.Files[:i]...), lock.Review.Files[i+1:]...)
		if _, err = incomplete.profile(); err == nil {
			t.Fatal("incomplete UI pair")
		}
	}
	if count != 13 || install != 11 {
		t.Fatal(count, install)
	}
}

func TestTWPreviousReviewRemainsRestorable(t *testing.T) {
	current, err := reviewedTW()
	must(t, err)
	older, err := previousTW()
	must(t, err)
	if older.Review.ID != previousTWID || current.Review.ID != currentTWID {
		t.Fatal("review order")
	}
	dir := game(t)
	put(t, dir, "game-launcher-config.json", `{"tag":"StellaSora_TW","version":"2.0.0"}`)
	put(t, dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:165\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.3.0\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:16")
	s, err := newTWSession(current, t.TempDir(), dir)
	must(t, err)
	if s.lock.Review.ID != previousTWID {
		t.Fatal("lost r4 recovery")
	}
	put(t, dir, "prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:167\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.3.1\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:17")
	latest, err := newTWSession(current, s.m.DataDir, dir)
	must(t, err)
	if latest.lock.Review.ID != currentTWID {
		t.Fatal("stale r4 review after update")
	}
	must(t, writeJSON(s.m.path("state.json"), State{GameDir: dir, ResVer: older.Review.Res, ReleaseID: previousTWID}))
	recovering, err := newTWSession(current, s.m.DataDir, dir)
	must(t, err)
	if recovering.lock.Review.ID != previousTWID {
		t.Fatal("lost previous transaction during update")
	}
}

func TestTWOfficialCNSubtitleLengths(t *testing.T) {
	lock, err := reviewedTW()
	must(t, err)
	if lock.Review.ID != currentTWID {
		t.Fatal(lock.Review.ID)
	}
	pairs, changed := 0, 0
	for i, rec := range lock.Review.Files {
		if rec.Layer != "subtitles" || !strings.HasPrefix(rec.Path, twInstall) {
			continue
		}
		pairs++
		if !lock.Review.hasHotSubtitle(rec, filepath.Base(rec.Path)) {
			t.Fatalf("unpaired %s", rec.Path)
		}
		if rec.OriginalSize == rec.PatchedSize {
			continue
		}
		changed++
		for _, wrong := range []string{"bytes", "target", "original", "source size"} {
			bad := rec
			switch wrong {
			case "bytes":
				bad.PatchedSize++
			case "target":
				bad.PatchedSHA256 = hash("wrong target")
			case "original":
				bad.OriginalSHA256 = hash("wrong original")
			case "source size":
				bad.OriginalSize++
			}
			lock.Review.Files[i] = bad
			if _, err = lock.profile(); err == nil {
				t.Fatalf("accepted mismatched %s: %s", wrong, rec.Path)
			}
			lock.Review.Files[i] = rec
		}
	}
	if pairs != 4 || changed != 2 {
		t.Fatalf("installation subtitles %d, changed sizes %d", pairs, changed)
	}
}

func twFixture(t *testing.T) (*twSession, string) {
	t.Helper()
	dir, data := game(t), t.TempDir()
	put(t, dir, "game-launcher-config.json", `{"tag":"StellaSora_TW","version":"2.0.0"}`)
	put(t, dir, "manifest.json", `{"name":"StellaSora_TW","version":"2.0.0"}`)
	put(t, dir, twInstall+"install_resource_manifest.mani", "install")
	put(t, dir, twTestFont, "immutable")
	put(t, dir, twTestManifest, twTestCatalog)
	r := twReview{Schema: 1, Tag: twGameTag, ID: "tw-unit", Client: "2.0.0", Game: "2.1.0", Res: "1234", Revision: 152, Diff: "9",
		Catalog: hash(twTestCatalog), InstallCatalog: hash("install")}
	var deltas [][]byte
	for i, path := range []string{"Persistent_Store/Tables/data.arcx", "Persistent_Store/Scripts/lua.arcx", twInstall + "sample_TW.srt"} {
		original, patched := fmt.Sprintf("old%d", i), fmt.Sprintf("new%d", i)
		put(t, dir, path, original)
		d := append([]byte("TWD1"), twOp(1, 0, 3, "new")...)
		d = append(d, twOp(0, 3, 1, "")...)
		deltas = append(deltas, d)
		r.Files = append(r.Files, twRecord{File: File{Layer: []string{"tables", "lua", "subtitles"}[i], Path: path, OriginalSHA256: hash(original), PatchedSHA256: hash(patched), PatchedSize: 4}, OriginalSize: 4, CopyBytes: 1, DeltaSize: int64(len(d)), DeltaSHA: hash(string(d))})
	}
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	entry := func(name string, b []byte) {
		f, e := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		must(t, e)
		_, e = f.Write(b)
		must(t, e)
	}
	review, err := json.Marshal(r)
	must(t, err)
	entry("review.json", review)
	for i, d := range deltas {
		entry(fmt.Sprintf("delta/%02d.bin", i), d)
	}
	must(t, w.Close())
	put(t, data, "test.twp", z.String())
	lock := twLock{Size: int64(z.Len()), SHA256: hash(z.String()), ReviewSHA: hash(string(review)), Review: r, ReadOnly: map[string]string{twTestFont: hash("immutable")}}
	s, err := newTWSession(lock, data, dir)
	must(t, err)
	return s, filepath.Join(data, "test.twp")
}

func twAssert(t *testing.T, s *twSession, installed bool) {
	t.Helper()
	for _, row := range s.lock.Review.Files {
		want := row.OriginalSHA256
		if installed {
			want = row.PatchedSHA256
		}
		checkFile(t, s.dir, row.File, want)
	}
	_, err := os.Lstat(s.m.path("pending_tx.json"))
	if !os.IsNotExist(err) {
		t.Fatalf("pending file: %v", err)
	}
	must(t, filepath.WalkDir(s.dir, func(path string, e os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(e.Name(), ".twtext-") {
			t.Errorf("stage leaked %s", path)
		}
		return err
	}))
}

func TestTWOfflineLifecycle(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	if _, err := newTWSession(s.lock, filepath.Join(s.dir, "data"), s.dir); err == nil {
		t.Fatal("state inside game")
	}
	if _, err := s.run(ctx, "verify", ""); err == nil {
		t.Fatal("uninstalled")
	}
	for _, tc := range []struct {
		action           string
		patched, changed int
	}{
		{"check", 0, 0}, {"restore", 0, 0}, {"apply", 3, 3}, {"apply", 3, 0}, {"verify", 3, 0}, {"restore", 0, 3}, {"restore", 0, 0},
	} {
		m, err := s.run(ctx, tc.action, pack)
		must(t, err)
		if m.Patched != tc.patched || m.Changed != tc.changed || (m.Installed() != (tc.patched == 3)) {
			t.Fatal(tc, m)
		}
		twAssert(t, s, m.Installed())
	}
}

func TestTWStrictInputs(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"manifest.json", `{"name":"StellaSora_JP","version":"2.0.0"}`},
		{"game-launcher-config.json", `{"tag":"StellaSora_CN","version":"2.0.0"}`},
		{"prefs.dat", "LOCAL_SERVER_RESOURCE_VERSION:153\nLOCAL_CLIENT_VERSION:2.0.0\nLOCAL_GAME_VERSION:2.1.0\nLOCAL_BIN_DIFF_PATCH_RESOURCE_VERSION:9"},
		{twTestManifest, "$RES_VER:1235\n$GAME_VER:2.1.0"},
		{twInstall + "install_resource_manifest.mani", "changed"},
		{twTestFont, "changed"}, {".camp-stella-install", "busy"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s, pack := twFixture(t)
			put(t, s.dir, tc.path, tc.body)
			if _, err := s.run(t.Context(), "apply", pack); err == nil {
				t.Fatal("accepted", tc.path)
			}
			twAssert(t, s, false)
		})
	}
	s, pack := twFixture(t)
	b, err := os.ReadFile(pack)
	must(t, err)
	b[len(b)/2] ^= 1
	must(t, os.WriteFile(pack, b, 0600))
	if _, err = s.run(t.Context(), "apply", pack); err == nil {
		t.Fatal("modified pack")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.run(ctx, "apply", pack); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	twAssert(t, s, false)
}

func TestTWRollbackOnWriteFailure(t *testing.T) {
	for _, action := range []string{"apply", "restore"} {
		t.Run(action, func(t *testing.T) {
			s, pack := twFixture(t)
			restore := action == "restore"
			if restore {
				_, err := s.run(t.Context(), "apply", pack)
				must(t, err)
			}
			stop := errors.New("injected second replace failure")
			s.m.beforeReplace = func(i int) error {
				if i == 1 {
					return stop
				}
				return nil
			}
			_, err := s.run(t.Context(), action, pack)
			if !errors.Is(err, stop) {
				t.Fatal(err)
			}
			twAssert(t, s, restore)
			s.m.beforeReplace = nil
			_, err = s.run(t.Context(), action, pack)
			must(t, err)
			twAssert(t, s, !restore)
		})
	}
}

func TestTWBackupAndUpdateConflict(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	_, err := s.run(ctx, "apply", pack)
	must(t, err)
	if tracked, e := GuardTWText(ctx, s.m.DataDir, s.dir, true); !tracked.Managed || e == nil {
		t.Fatal("maintenance allowed")
	}
	unknown := t.TempDir()
	if tracked, e := GuardTWText(ctx, unknown, s.dir, false); tracked.Managed || e != nil {
		t.Fatal(tracked, e)
	}
	other, e := newTWSession(s.lock, unknown, s.dir)
	must(t, e)
	if _, err = other.run(ctx, "apply", pack); err == nil {
		t.Fatal("adopted foreign files")
	}
	state, e := s.m.state()
	must(t, e)
	f := s.lock.Review.Files[0]
	bak := s.m.backup(state.Files[f.Path])
	must(t, os.WriteFile(bak, []byte("changed"), 0600))
	if _, err = s.run(ctx, "restore", ""); err == nil {
		t.Fatal("used bad backup")
	}
	twAssert(t, s, true)
	must(t, os.WriteFile(bak, []byte("old0"), 0600))
	put(t, s.dir, twTestManifest, "$RES_VER:1235\n$GAME_VER:2.1.0")
	if _, err = s.run(ctx, "restore", ""); err == nil {
		t.Fatal("downgraded after update")
	}
	twAssert(t, s, true)
	put(t, s.dir, twTestManifest, twTestCatalog)
	put(t, s.dir, f.Path, "external")
	if _, err = s.run(ctx, "restore", ""); err == nil {
		t.Fatal("overrode external change")
	}
	checkFile(t, s.dir, f.File, hash("external"))
	put(t, s.dir, f.Path, "old0")
	if _, err = s.run(ctx, "apply", pack); err == nil {
		t.Fatal("mixed state")
	}
	put(t, s.dir, twTestFont, "changed") // restoring text must not require a specific font
	m, err := s.run(ctx, "restore", "")
	must(t, err)
	if m.Changed != 2 {
		t.Fatal(m)
	}
	twAssert(t, s, false)
}

func TestTWLaunchWarnsAboutBackupOnlyAfterCompleteFileCheck(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	_, err := s.run(ctx, "apply", pack)
	must(t, err)
	state, err := s.m.state()
	must(t, err)
	files := s.lock.Review.Files
	must(t, os.Remove(s.m.backup(state.Files[files[0].Path])))
	guard, err := s.run(ctx, "guard", "")
	must(t, err)
	if !guard.Installed() || guard.BackupWarning == "" {
		t.Fatal(guard)
	}
	for _, action := range []string{"verify", "apply", "restore"} {
		if _, err = s.run(ctx, action, pack); err == nil {
			t.Fatal("missing backup accepted", action)
		}
	}
	twAssert(t, s, true)
	put(t, s.dir, files[len(files)-1].Path, "modified")
	if _, err = s.run(ctx, "guard", ""); err == nil {
		t.Fatal("missed changed target after missing backup")
	}
	put(t, s.dir, files[len(files)-1].Path, "new2")
	twSimulateHotfix(t, s, "old1")
	if _, err = s.run(ctx, "guard", ""); err == nil {
		t.Fatal("allowed a stale patch after update")
	}
}

func TestTWInterruptedTransaction(t *testing.T) {
	s, _ := twFixture(t)
	f := s.lock.Review.Files[0]
	file := pendingFile{Path: f.Path, Before: f.OriginalSHA256, After: f.PatchedSHA256, Stage: ".twtext-stage", Undo: ".twtext-undo"}
	tx := pendingTransaction{ID: "interrupted", GameDir: s.dir, Files: []pendingFile{file}}
	put(t, s.dir, f.Path, "new0")
	put(t, s.dir, filepath.Join(filepath.Dir(f.Path), file.Undo), "old0")
	journal := s.m.path("pending_tx.json")
	tx.Files[0].Path = twTestFont
	must(t, writeJSON(journal, tx))
	if _, err := s.run(t.Context(), "restore", ""); err == nil {
		t.Fatal("replayed foreign path")
	}
	tx.Files[0] = file
	must(t, writeJSON(journal, tx))
	if _, err := s.run(t.Context(), "check", ""); err == nil {
		t.Fatal("read-only operation recovered pending")
	}
	checkFile(t, s.dir, f.File, f.PatchedSHA256)
	_, err := s.run(t.Context(), "restore", "")
	must(t, err)
	twAssert(t, s, false)
}
