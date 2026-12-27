package tracker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func storageOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func storageBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	storageOK(t, err)
	return b
}
func storageOpen(t *testing.T, root string) *store {
	t.Helper()
	s, err := openStore(t.Context(), root)
	storageOK(t, err)
	return s
}
func storageDo(t *testing.T, s *store, fn func(*storageTx)) {
	t.Helper()
	storageOK(t, s.transaction(t.Context(), func(tx *storageTx) error { fn(tx); return nil }))
}
func storageHistory(timestamps ...int64) history {
	groups := []historyGroup{}
	for i, t := range timestamps {
		groups = append(groups, historyGroup{Gid: 10000 + i, Time: t, Ids: []int{i + 1, 125}})
	}
	return history{1: groups}
}
func storageGolden(t *testing.T) *store {
	t.Helper()
	root := t.TempDir()
	storageOK(t, os.CopyFS(root, os.DirFS("testdata/baseline/input")))
	return storageOpen(t, root)
}

func TestCachedTravelerNamesFollowCatalogWithoutRewritingSave(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "cn")
	root := t.TempDir()
	affinityPath := gameCachePath(root, "", "affinity")
	rosterPath := gameCachePath(root, "", "roster")
	affinity := []byte(`{"entries":[
		{"id":166,"name":"旅人 #166","level":8,"exp":1,"need":4,"favorite":true},
		{"id":121,"level":6,"exp":0},
		{"id":114,"name":"原有名称","level":2,"exp":0},
		{"id":199,"name":"旅人 #199","level":1,"exp":0}
	]}`)
	roster := []byte(`{"characters":[{"id":121,"name":"旅人 #121","level":60},{"id":166,"name":""}]}`)
	storageOK(t, writeDiskFile(affinityPath, affinity))
	storageOK(t, writeDiskFile(rosterPath, roster))
	c, err := Start(t.Context(), Options{OutputDir: root, Offline: true}, nil)
	storageOK(t, err)
	defer c.Close(t.Context())
	for _, tc := range []struct{ server, maple, nazuna string }{
		{"cn", "枫", "小禾（圣夜）"}, {"jp", "カエデ", "ナズナ（聖夜）"},
	} {
		_, err = c.ServerSave(t.Context(), tc.server, new(true))
		storageOK(t, err)
		a, err := c.AffinityLoad(t.Context())
		storageOK(t, err)
		if len(a.Entries) != 4 || a.Entries[0].Name != tc.nazuna || !a.Entries[0].Favorite || a.Entries[0].Ratio != .25 ||
			a.Entries[1].Name != tc.maple || a.Entries[2].Name != "原有名称" || a.Entries[3].Name != "旅人 #199" {
			t.Fatalf("%s affinity: %+v", tc.server, a.Entries)
		}
		r, err := c.RosterLoad(t.Context())
		storageOK(t, err)
		if len(r.Characters) != 2 || r.Characters[0].Name != tc.maple || r.Characters[1].Name != tc.nazuna {
			t.Fatalf("%s roster: %+v", tc.server, r.Characters)
		}
		home, err := c.HomeSummary(t.Context())
		storageOK(t, err)
		if len(home.Affinity.Portraits) != 3 || home.Affinity.Portraits[0].Name != tc.nazuna ||
			len(home.Roster.Portraits) != 2 || home.Roster.Portraits[0].Name != tc.maple {
			t.Fatalf("%s home: %+v", tc.server, home)
		}
	}
	if !bytes.Equal(storageBytes(t, affinityPath), affinity) || !bytes.Equal(storageBytes(t, rosterPath), roster) {
		t.Fatal("reading cached names modified the saved files")
	}
}

func TestStorageFrozenExportAndCaches(t *testing.T) {
	s := storageGolden(t)
	cat, err := loadCatalog(s.root, serverProfiles["cn"])
	storageOK(t, err)
	var golden struct {
		Cases map[string]struct {
			Response struct{ Result json.RawMessage }
		}
	}
	storageOK(t, readDiskJSON("testdata/baseline/expected/responses.json", &golden))
	storageDo(t, s, func(tx *storageTx) {
		accounts := tx.listAccounts()
		if len(accounts) != 3 || accounts[0].Key != "10000001" || accounts[1].Key != "10000002" {
			t.Fatal(accounts)
		}
		exp, err := tx.exportRecords(t.TempDir())
		storageOK(t, err)
		for i, ext := range []string{"json", "csv"} {
			got := storageBytes(t, exp.Files[i])
			want := storageBytes(t, "testdata/baseline/expected/export/stellasora_gacha."+ext)
			if !bytes.Equal(got, want) {
				t.Fatalf("%s bytes: %x, want %x", ext, sha256.Sum256(got), sha256.Sum256(want))
			}
			if ext == "csv" {
				digest := fmt.Sprintf("%x", sha256.Sum256(got))
				if digest != "9e81157970a43082174cde10ee6c92773aefe07927b602959ae1f242d9fd4ab4" {
					t.Fatal(digest)
				}
				t.Log("CSV SHA-256", digest)
			}
		}
		share, err := tx.exportShare("10000002")
		storageOK(t, err)
		var owned archivePayload
		storageOK(t, readDiskJSON(share.Path, &owned))
		if owned.UID != "10000002" || tx.state.Active != "10000001" {
			t.Fatal(owned.UID)
		}
		share, err = tx.exportShare("")
		storageOK(t, err)
		storageOK(t, readDiskJSON(share.Path, &owned))
		var wantShare archivePayload
		storageOK(t, readDiskJSON("testdata/baseline/expected/share/10000001.json", &wantShare))
		owned.UpdatedAt = wantShare.UpdatedAt
		if !reflect.DeepEqual(owned, wantShare) {
			t.Fatal("primary share differs from the frozen result")
		}
		for _, key := range []string{"primary", "second"} {
			if key == "second" {
				storageOK(t, tx.switchAccount("10000002"))
			}
			r, err := tx.loadRoster(cat)
			storageOK(t, err)
			r.Path = "<OUTPUT_DIR>/" + filepath.Base(r.Path)
			var wantR RosterData
			storageOK(t, json.Unmarshal(golden.Cases[key+".roster"].Response.Result, &wantR))
			if !reflect.DeepEqual(r, wantR) {
				t.Fatalf("roster %s\ngot %#v\nwant %#v", key, r, wantR)
			}
			a, err := tx.loadAffinity(cat)
			storageOK(t, err)
			a.Path = "<OUTPUT_DIR>/" + filepath.Base(a.Path)
			var wantA AffinityData
			storageOK(t, json.Unmarshal(golden.Cases[key+".affinity"].Response.Result, &wantA))
			if !reflect.DeepEqual(a, wantA) {
				t.Fatalf("affinity %s: %#v", key, a)
			}
			var home HomeSummary
			storageOK(t, json.Unmarshal(golden.Cases[key+".home"].Response.Result, &home))
			if got := cachedGameSummary(s.root, home.UID, "roster", cat); !reflect.DeepEqual(got, home.Roster) {
				t.Errorf("roster summary: %#v", got)
			}
			if got := cachedGameSummary(s.root, home.UID, "affinity", cat); !reflect.DeepEqual(got, home.Affinity) {
				t.Errorf("affinity summary: %#v", got)
			}
		}
		storageOK(t, tx.switchAccount("default"))
		snap, err := tx.snapshot()
		storageOK(t, err)
		if snap.UID != "" || len(snap.Groups) != 1 {
			t.Fatal(snap)
		}
		if !bytes.Equal(storageBytes(t, filepath.Join(s.root, "accounts.json")), storageBytes(t, "testdata/baseline/expected/accounts.json")) {
			t.Fatal("account index differs from frozen bytes")
		}
	})
}
func TestStorageMigrationAndLostPrimary(t *testing.T) {
	root := t.TempDir()
	uid := "123456"
	primary := filepath.Join(root, uid+".json")
	index := accountIndex{"default", []diskAccount{{Key: "default"}, {Key: "second", UID: uid}}}
	storageOK(t, writeDiskJSON(filepath.Join(root, "accounts.json"), index))
	h := storageHistory(11, 12)
	h[1][0].Extra = map[string]json.RawMessage{"older": json.RawMessage("true")}
	put := func(path string, h history) {
		storageOK(t, writeDiskJSON(path, archivePayload{Version: 1, UID: uid, Categories: h}))
	}
	put(filepath.Join(root, "accounts", "default", legacyArchive), h)
	put(filepath.Join(root, "accounts", "second", uid+".json"), storageHistory(13))
	h = storageHistory(11)
	h[1][0].NextPackage = json.RawMessage("42")
	put(primary, h)
	original := storageBytes(t, primary)
	// Repair may not assign an already registered UID to another key. Explicitly
	// register both old directories to exercise the legacy shared-UID layout.
	s := storageOpen(t, root)
	storageDo(t, s, func(tx *storageTx) {
		storageOK(t, tx.setUID("default", uid))
		storageOK(t, tx.switchAccount("default"))
		a, _ := tx.account("")
		p, err := tx.readOwned(a, uid)
		storageOK(t, err)
		if len(p.Categories[1]) != 3 || string(p.Categories[1][0].NextPackage) != "42" {
			t.Fatalf("%#v", p)
		}
		for _, key := range []string{"default", "second"} {
			if !hasArchiveReceipt(tx.accountDir(key), uid) {
				t.Fatal("missing receipt", key)
			}
		}
		if !bytes.Equal(original, storageBytes(t, filepath.Join(tx.accountDir("default"), "pre_migration_"+uid+".json"))) {
			t.Fatal("migration backup differs")
		}
		storageOK(t, os.Remove(primary))
		if err = tx.writeArchive(a, uid, h); err == nil {
			t.Fatal("wrote after primary disappeared")
		}
		if _, err = os.Stat(primary); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		snap, err := tx.snapshot()
		storageOK(t, err)
		if len(snap.Groups) != 2 {
			t.Fatal("browse fallback", snap)
		}
	})
}
func TestStorageBootstrapAndAnonymousOwner(t *testing.T) {
	root := t.TempDir()
	uid := "123456"
	storageOK(t, writeDiskJSON(filepath.Join(root, legacyArchive), archivePayload{Version: 1, Categories: storageHistory(11)}))
	storageOK(t, writeDiskJSON(filepath.Join(root, uid+".json"), archivePayload{Version: 1, UID: uid, Categories: storageHistory(22)}))
	s := storageOpen(t, root)
	storageDo(t, s, func(tx *storageTx) {
		if len(tx.state.Accounts) != 2 || tx.state.Active != uid {
			t.Fatal(tx.state)
		}
		storageOK(t, tx.switchAccount("default"))
		a, err := tx.adoptUID("223456")
		storageOK(t, err)
		if a.Key == "default" {
			t.Fatal("claimed populated anonymous history")
		}
		if _, err = tx.exportShareForUID("323456"); err == nil {
			t.Fatal("exported unrelated UID")
		}
	})
	storageOK(t, writeDiskJSON(filepath.Join(root, "accounts.json"), accountIndex{Accounts: []diskAccount{}}))
	index := filepath.Join(root, "accounts.json")
	before := storageBytes(t, index)
	if _, err := openStore(t.Context(), root); err == nil || !bytes.Equal(before, storageBytes(t, index)) {
		t.Fatal("empty index was accepted or overwritten")
	}
}

func TestStorageStableMergeAndRawCategoryValidation(t *testing.T) {
	old := history{1: {
		{Gid: 10900, Time: 7, Ids: []int{4, 5}, NextPackage: json.RawMessage("false")},
		{Gid: 10900, Time: 7, Ids: []int{5, 4}},
	}}
	replacement := old[1][0]
	replacement.NextPackage = json.RawMessage("null")
	replacement.Extra = map[string]json.RawMessage{"x": json.RawMessage("42")}
	incoming := history{1: {replacement, {Gid: 10900, Time: 7, Ids: []int{6}}}}
	merged := mergeGachaCategories(old, incoming)
	if list := merged[1]; len(list) != 3 || string(list[0].NextPackage) != "null" || string(list[0].Extra["x"]) != "42" || !slices.Equal(list[1].Ids, []int{5, 4}) || !slices.Equal(list[2].Ids, []int{6}) {
		t.Fatalf("%#v", list)
	}
	s := storageOpen(t, t.TempDir())
	storageDo(t, s, func(tx *storageTx) {
		a, err := tx.createAccount("111111", "")
		storageOK(t, err)
		sameSecond := storageHistory(11, 11, 11)
		storageOK(t, tx.writeArchive(a, a.UID, sameSecond))
		storageOK(t, tx.checkAccountRecords("222222", sameSecond))
		for _, bad := range []string{`{"uid":"111111","categories":{"5":[]}}`, `{"uid":"111111","categories":{"1":[{"gid":1,"Time":2,"Ids":[3]}]}}`, `{"version":null,"uid":"111111","categories":{}}`} {
			storageOK(t, writeDiskFile(tx.archivePath(a), []byte(bad)))
			if err = tx.writeArchive(a, a.UID, old); err == nil {
				t.Fatal("replaced invalid primary", bad)
			}
			if string(storageBytes(t, tx.archivePath(a))) != bad {
				t.Fatal("modified damaged primary")
			}
		}
	})
}
func TestStorageRemoveRollbackAndMerge(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	storageDo(t, s, func(tx *storageTx) {
		a, err := tx.createAccount("123456", "")
		storageOK(t, err)
		storageOK(t, tx.writeArchive(a, a.UID, storageHistory(12)))
		// A directory occupying the index filename deterministically makes replace fail.
		path := filepath.Join(s.root, "accounts.json")
		storageOK(t, os.Rename(path, path+".saved"))
		storageOK(t, os.Mkdir(path, 0755))
		if err = tx.removeAccount(a.Key); err == nil {
			t.Fatal("index replacement should fail")
		}
		if _, err = os.Stat(tx.accountDir(a.Key)); err != nil {
			t.Fatal("directory not restored", err)
		}
		if _, err = os.Stat(tx.archivePath(a)); err != nil {
			t.Fatal("flat archive not restored", err)
		}
		storageOK(t, os.Remove(path))
		storageOK(t, os.Rename(path+".saved", path))
		b, err := tx.createAccount("223456", "")
		storageOK(t, err)
		storageOK(t, tx.writeArchive(b, b.UID, storageHistory(19)))
		if err = tx.mergeAccounts(a.Key, b.Key); err == nil {
			t.Fatal("merged distinct owners")
		}
		peer, err := tx.createAccount("", "")
		storageOK(t, err)
		storageOK(t, tx.setUID(peer.Key, a.UID))
		storageOK(t, writeDiskJSON(filepath.Join(tx.accountDir(peer.Key), legacyArchive), archivePayload{Version: 1, UID: a.UID, Categories: storageHistory(52)}))
		before, _ := filepath.Glob(filepath.Join(s.root, "backups", "*"))
		storageOK(t, tx.mergeAccounts(peer.Key, a.Key))
		after, _ := filepath.Glob(filepath.Join(s.root, "backups", "*"))
		if len(after)-len(before) != 2 || tx.state.Active != a.Key {
			t.Fatal("merge backups or selection", before, after, tx.state)
		}
		snap, err := tx.snapshot()
		storageOK(t, err)
		if len(snap.Groups) != 2 {
			t.Fatal(snap)
		}
		kept, _ := filepath.Glob(tx.accountDir(peer.Key) + ".deleted_*")
		if len(kept) != 1 {
			t.Fatal("missing retained source", kept)
		}
		storageOK(t, tx.removeAccount(b.Key))
		kept, _ = filepath.Glob(tx.accountDir(b.Key) + ".deleted_*")
		if len(kept) != 1 {
			t.Fatal(kept)
		}
		if _, err = os.Stat(filepath.Join(kept[0], "removed_"+b.UID+".json")); err != nil {
			t.Fatal(err)
		}
	})
}
func TestStorageCrossAccountAndSessionGuards(t *testing.T) {
	root := t.TempDir()
	s := storageOpen(t, root)
	id := identity{UID: "123456", CreationTime: 314}
	original := storageHistory(10, 10, 20)
	storageDo(t, s, func(tx *storageTx) {
		base, _ := tx.sessionPath(82, id.CreationTime)
		storageOK(t, exclusiveDiskFile(base+".blocked", nil))
		storageOK(t, tx.checkSession(82, id))
		if _, err := os.Stat(base + ".blocked"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		r, err := tx.commitCapture(82, id, original)
		storageOK(t, err)
		if r.Pulls != 6 {
			t.Fatal(r)
		}
		data := storageBytes(t, filepath.Join(root, id.UID+".json"))
		for _, h := range []history{storageHistory(10, 10), storageHistory(10, 10, 10)} {
			storageOK(t, tx.checkAccountRecords("222222", h))
		}
		if err = tx.checkAccountRecords("222222", original); err == nil {
			t.Fatal("missed overlap")
		}
		changed := identity{UID: "222222", CreationTime: id.CreationTime}
		if _, err = tx.commitCapture(82, changed, original); err == nil {
			t.Fatal("same launch changed UID")
		}
		if !bytes.Equal(data, storageBytes(t, filepath.Join(root, id.UID+".json"))) {
			t.Fatal("guard changed primary")
		}
		storageOK(t, writeDiskFile(filepath.Join(root, "333333.json"), []byte("{")))
		if err = tx.checkAccountRecords(id.UID, storageHistory(555)); err == nil {
			t.Fatal("corrupt peer accepted")
		}
		storageOK(t, os.Remove(filepath.Join(root, "333333.json")))
		a, _ := tx.account("")
		storageOK(t, writeDiskFile(filepath.Join(tx.accountDir(a.Key), legacyArchive), []byte("{")))
		storageOK(t, writeDiskFile(filepath.Join(root, "accounts", "ignored.deleted_1", legacyArchive), []byte("{")))
		storageOK(t, writeDiskJSON(filepath.Join(root, "accounts", "unclaimed", legacyArchive), archivePayload{Version: 1, Categories: original}))
		storageOK(t, tx.checkAccountRecords(id.UID, original))
	})
	s = storageOpen(t, root)
	storageDo(t, s, func(tx *storageTx) {
		if err := tx.checkSession(82, id); err == nil {
			t.Fatal("restart cleared block")
		}
		if err := tx.checkSession(83, identity{CreationTime: 5}); err == nil {
			t.Fatal("accepted empty UID")
		}
		storageOK(t, tx.checkSession(83, identity{UID: id.UID, CreationTime: 5}))
	})
}
func TestStorageImportEncodingsAndDuplicates(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	in := t.TempDir()
	file := filepath.Join(in, "记录.csv")
	data, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("Gid,Id,Time,group,NextPackage\r\n1,110,33,1,\"中文,引号\"\"示例\"\"\"\r\n1,114,33,1,\r\n"))
	storageOK(t, err)
	storageOK(t, writeDiskFile(file, data))
	storageDo(t, s, func(tx *storageTx) {
		_, err := tx.createAccount("123456", "")
		storageOK(t, err)
		result, err := tx.importFiles([]string{file, filepath.Join(in, "missing.json"), file})
		storageOK(t, err)
		if len(result.Files) != 2 || len(result.Failures) != 1 || result.Files[0].AddedPulls != 2 || result.Files[1].AddedGroups != 0 {
			t.Fatal(result)
		}
		snap, err := tx.snapshot()
		storageOK(t, err)
		g := snap.Categories[2][0]
		if !slices.Equal(g.Ids, []int{110, 114}) || csvPackageValue(g.NextPackage, false) != "中文,引号\"示例\"" {
			t.Fatal(g)
		}
		if files, _ := filepath.Glob(filepath.Join(s.root, "backups", "*.json")); len(files) != 1 {
			t.Fatal(files)
		}
		path := filepath.Join(in, "legacy.json")
		storageOK(t, writeDiskFile(path, []byte(`{"categories":{"Uid":223456,"groups":[{"Gid":20015,"Time":99,"Ids":{"10":214004,"2":214003},"ExtraNote":true}]}}`)))
		f, err := tx.importFile(path)
		storageOK(t, err)
		if f.UID != "223456" {
			t.Fatal(f)
		}
		snap, err = tx.snapshot()
		storageOK(t, err)
		g = snap.Categories[3][0]
		if !slices.Equal(g.Ids, []int{214004, 214003}) || string(g.Extra["ExtraNote"]) != "true" {
			t.Fatal(g)
		}
		storageOK(t, writeDiskFile(path, []byte(`{"categories":{"5":[]}}`)))
		if _, err = tx.importFile(path); err == nil {
			t.Fatal("category 5 accepted")
		}
		if _, err = tx.importFiles(make([]string, 101)); err == nil {
			t.Fatal("file limit not enforced")
		}
	})
}
func TestStoragePreferences(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "ui_settings.json")
	storageOK(t, writeDiskFile(path, []byte(`{"theme":"orbit","pin":{"big":9999999999999999999},"auto_upload":true,"auto_upload_hhmx":true,"auto_upload_hhmx_progress":true}`)))
	s := storageOpen(t, root)
	storageDo(t, s, func(tx *storageTx) {
		p := tx.preferences()
		if p.ColorMode != "dark" || !p.AutoUpdate || p.UpdateChannel != "beta" || p.PoolColumns != nil {
			t.Fatal(p)
		}
		cols := 2
		ptr := &cols
		p, err := tx.savePreferences(PreferencesPatch{PoolColumns: &ptr})
		storageOK(t, err)
		if *p.PoolColumns != 2 {
			t.Fatal(p)
		}
		mode := "light"
		p, err = tx.savePreferences(PreferencesPatch{ColorMode: &mode})
		storageOK(t, err)
		if *p.PoolColumns != 2 {
			t.Fatal(p)
		}
		ptr = nil
		p, err = tx.savePreferences(PreferencesPatch{PoolColumns: &ptr})
		storageOK(t, err)
		if p.PoolColumns != nil {
			t.Fatal(p)
		}
		f, err := tx.preferenceFields()
		storageOK(t, err)
		for _, k := range uploadPrefs {
			if string(f[k]) != "false" {
				t.Fatal(k)
			}
		}
		if !strings.Contains(string(f["pin"]), "9999999999999999999") {
			t.Fatal(f)
		}
		f["auto_upload"] = json.RawMessage("true")
		storageOK(t, writeDiskJSON(path, f))
		_, err = tx.saveAffinity("", nil)
		storageOK(t, err)
		f, err = tx.preferenceFields()
		storageOK(t, err)
		if string(f["auto_upload"]) != "false" {
			t.Fatal("legacy setting survived sensitive operation")
		}
	})
}
func TestStorageProcessLock(t *testing.T) {
	if root := os.Getenv("SS_CAFE_TEST_LOCK_ROOT"); root != "" {
		file, err := os.OpenFile(filepath.Join(root, ".storage.lock"), os.O_RDWR, 0600)
		storageOK(t, err)
		locked, err := tryStorageLock(file)
		storageOK(t, err)
		if !locked {
			t.Fatal("child lock busy")
		}
		fmt.Println("LOCKED")
		_, _ = os.Stdin.Read(make([]byte, 1))
		return
	}
	root := t.TempDir()
	s := storageOpen(t, root)
	cmd := exec.Command(os.Args[0], "-test.run=^TestStorageProcessLock$")
	cmd.Env = append(os.Environ(), "SS_CAFE_TEST_LOCK_ROOT="+root)
	out, err := cmd.StdoutPipe()
	storageOK(t, err)
	in, err := cmd.StdinPipe()
	storageOK(t, err)
	storageOK(t, cmd.Start())
	defer func() { _ = in.Close(); _ = cmd.Wait() }()
	var word string
	_, err = fmt.Fscanln(out, &word)
	storageOK(t, err)
	if word != "LOCKED" {
		t.Fatal(word)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Millisecond)
	defer cancel()
	if err = s.transaction(ctx, func(tx *storageTx) error { t.Fatal("cross-process lock bypass"); return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	storageOK(t, in.Close())
	storageDo(t, s, func(tx *storageTx) {
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		defer cancel()
		if _, err := openStore(ctx, filepath.Join(root, ".")); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("in-process contention", err)
		}
	})
	if got := storageBytes(t, filepath.Join(root, ".storage.lock")); !bytes.Equal(got, []byte{0}) {
		t.Fatal(got)
	}
}

func TestDamagedAccountIndexSurvivesStartup(t *testing.T) {
	for _, document := range []string{
		`{"accounts":[`, `null`, `{}`, `{"active":"missing","accounts":[{"key":"default"}]}`,
		`{"active":"a","accounts":[{"key":"a","uid":42}]}`,
		`{"active":"a","accounts":[{"key":"a","name":null}]}`,
		`{"active":"a","accounts":[{"key":"a"},{"key":"a"}]}`,
		`{"active":"a","accounts":[{"key":"a","uid":"bad"}]}`,
	} {
		root := t.TempDir()
		path := filepath.Join(root, "accounts.json")
		storageOK(t, writeDiskFile(path, []byte(document)))
		if _, err := Start(t.Context(), Options{OutputDir: root, Offline: true}, nil); err == nil || string(storageBytes(t, path)) != document {
			t.Fatalf("accepted or changed %s", document)
		}
	}
}

func TestConflictingManualUIDStopsExport(t *testing.T) {
	for _, indexed := range []bool{true, false} {
		s := storageOpen(t, t.TempDir())
		storageDo(t, s, func(tx *storageTx) {
			a, _ := tx.account("")
			if indexed {
				storageOK(t, tx.setUID(a.Key, "10000001"))
				a, _ = tx.account("")
			}
			storageOK(t, writeDiskJSON(tx.archivePath(a), archivePayload{Version: 1, UID: "10000001", Categories: storageHistory(1)}))
			storageOK(t, writeDiskJSON(filepath.Join(tx.accountDir(a.Key), "uid.json"), map[string]string{"uid": "10000002"}))
			dest := t.TempDir()
			if _, err := tx.exportRecords(dest); err == nil {
				t.Fatal("export accepted different owners")
			}
			files, err := os.ReadDir(dest)
			storageOK(t, err)
			if len(files) != 0 {
				t.Fatal(files)
			}
			if indexed {
				if _, err := tx.exportShare(""); err == nil {
					t.Fatal("share accepted conflicting manual UID")
				}
				_, err := tx.saveUID("10000001")
				storageOK(t, err)
				snap, err := tx.snapshot()
				storageOK(t, err)
				if snap.UID != "10000001" || len(snap.Groups) != 1 {
					t.Fatal(snap)
				}
			}
		})
	}
}

func TestSaveUIDPreservesSettingsOnIndexError(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	storageDo(t, s, func(tx *storageTx) {
		path := filepath.Join(tx.accountDir(tx.state.Active), "uid.json")
		before := []byte(`{"uid":"","field":"learnedField"}`)
		storageOK(t, writeDiskFile(path, before))
		// An unreadable index destination must leave the other half intact.
		index := filepath.Join(s.root, "accounts.json")
		storageOK(t, os.Rename(index, index+".old"))
		storageOK(t, os.Mkdir(index, 0700))
		if _, err := tx.saveUID("10000001"); err == nil {
			t.Fatal("accepted unwritable index")
		}
		a, _ := tx.account("")
		if a.UID != "" || !bytes.Equal(before, storageBytes(t, path)) {
			t.Fatal("failed save changed UID")
		}
	})
}

func TestCSVReimportPreservesGroupMetadata(t *testing.T) {
	s := storageOpen(t, t.TempDir())
	storageDo(t, s, func(tx *storageTx) {
		a, err := tx.createAccount("123456", "")
		storageOK(t, err)
		old := storageHistory(1, 2, 3, 4)
		for i, value := range []string{"false", "9007199254740993", `{"next":1}`, `""`} {
			old[1][i].NextPackage = json.RawMessage(value)
			old[1][i].Extra = map[string]json.RawMessage{"details": json.RawMessage(`{"source":"game"}`)}
		}
		storageOK(t, tx.writeArchive(a, a.UID, old))
		export, err := tx.exportRecords(t.TempDir())
		storageOK(t, err)
		data := storageBytes(t, export.Files[1])
		data = bytes.ReplaceAll(data, []byte("10003,4,4,\r\n"), []byte("10003,4,4,filled\r\n"))
		data = append(data, []byte("1,5,1,10999,5,125,new\r\n")...)
		storageOK(t, writeDiskFile(export.Files[1], data))
		added, err := tx.importFile(export.Files[1])
		storageOK(t, err)
		if added.AddedGroups != 1 || added.AddedPulls != 1 {
			t.Fatal(added)
		}
		p, err := tx.readOwned(a, a.UID)
		storageOK(t, err)
		old[1][3].NextPackage = json.RawMessage(`"filled"`)
		if len(p.Categories[1]) != 5 || string(p.Categories[1][4].NextPackage) != `"new"` {
			t.Fatal(p.Categories)
		}
		for i, want := range old[1] {
			got := p.Categories[1][i]
			if !reflect.DeepEqual(encodeTest(t, got), encodeTest(t, want)) {
				t.Fatalf("group %d: %s, want %s", i, encodeTest(t, got), encodeTest(t, want))
			}
		}
	})
}

func TestExportPairReservesBothNames(t *testing.T) {
	base := filepath.Join(t.TempDir(), "stellasora_gacha_20261201_010101")
	storageOK(t, exclusiveDiskFile(base+".csv", []byte("existing csv")))
	for i := 2; i <= 3; i++ {
		expected := fmt.Sprintf("%s_%d", base, i)
		result, err := writeExportPair(base, []byte{byte(i)}, []byte{byte(i)})
		storageOK(t, err)
		if !slices.Equal(result.Files, []string{expected + ".json", expected + ".csv"}) {
			t.Fatal(result)
		}
	}
	if regularFile(base+".json") || string(storageBytes(t, base+".csv")) != "existing csv" || !bytes.Equal(storageBytes(t, base+"_2.json"), []byte{2}) || !bytes.Equal(storageBytes(t, base+"_2.csv"), []byte{2}) {
		t.Fatal("collision overwrote an existing export")
	}
}

func TestCSVFormulaStringsEscapedOnlyInCSV(t *testing.T) {
	h := history{1: {}}
	want := []string{}
	for _, s := range []string{"=1+1", "+1", "-1", "@a", "\tstart", "\rstart", "normal", ""} {
		h[1] = append(h[1], historyGroup{Gid: 1, Time: 1, Ids: []int{101}, NextPackage: encodeTest(t, s)})
		cell := s
		if len(want) < 6 {
			cell = "'" + s
		}
		want = append(want, cell)
	}
	for _, v := range []string{"-123", "false"} {
		h[1] = append(h[1], historyGroup{Gid: 1, Time: 1, Ids: []int{101}, NextPackage: json.RawMessage(v)})
	}
	want = append(want, "-123", "False")
	result, err := writeArchiveExport(t.TempDir(), "", h)
	storageOK(t, err)
	rows, err := csv.NewReader(bytes.NewReader(storageBytes(t, result.Files[1]))).ReadAll()
	storageOK(t, err)
	var archive archivePayload
	storageOK(t, readDiskJSON(result.Files[0], &archive))
	for i, cell := range want {
		if rows[i+1][6] != cell || !bytes.Equal(h[1][i].NextPackage, archive.Categories[1][i].NextPackage) {
			t.Fatalf("row %d: %+v, %s", i, rows[i+1], archive.Categories[1][i].NextPackage)
		}
	}
}
