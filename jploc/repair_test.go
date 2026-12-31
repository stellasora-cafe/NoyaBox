package jploc

import (
	"crypto/md5"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPersistentCDNRepair(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprint("corrupt=", corrupt), func(t *testing.T) {
			m, req, manifest := fixture(t)
			full := "Persistent_Store/AssetBundles/ui.jp.unity3d"
			diff := "Persistent_Store/Tables/data.arcx"
			manifest.Files = []File{{"ui_art_persistent", full, hash("base"), hash("patched"), 7}, {"tables", diff, hash("diff"), hash("patched"), 7}}
			must(t, (Release{ID: "cached", Manifest: manifest}).cacheManifest(m.DataDir))
			for _, f := range manifest.Files {
				put(t, req.GameDir, f.Path, "patched")
			}
			baseHash := fmt.Sprintf("%x", md5.Sum([]byte("base")))
			put(t, req.GameDir, "Persistent_Store/ss_win.mani", fmt.Sprintf("$RES_VER:1234\nui.jp.unity3d|%s|4|42|\ndata.arcx|%x|4|@TAB|", strings.ToUpper(baseHash), md5.Sum([]byte("diff"))))
			var index []byte
			for _, f := range manifest.Files {
				index = append(index, val(1, join(val(1, []byte(path.Base(f.Path))), val(2, []byte(baseHash)), num(3, 123), val(4, []byte("abcdef"))))...)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/meta/win.html":
					w.Write(encrypted(index))
				case "/res/win/123/abcdef/ui.jp.unity3d":
					if corrupt {
						fmt.Fprint(w, "xxxx")
					} else {
						fmt.Fprint(w, "base")
					}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			m.ProbeClient.UpstreamURL = server.URL
			result, err := m.RepairPersistentFromOfficialCDN(t.Context(), req.GameDir, RepairPersistentOptions{})
			checkFile(t, req.GameDir, manifest.Files[1], hash("patched"))
			if result.BytesDownloaded != 4 {
				t.Fatal(result)
			}
			if corrupt {
				if err == nil || len(result.RepairedFiles) != 0 {
					t.Fatal(result, err)
				}
				checkFile(t, req.GameDir, manifest.Files[0], hash("patched"))
				return
			}
			must(t, err)
			if !slices.Equal(result.RepairedFiles, []string{full}) || !slices.Equal(result.DiffOnlyRemaining, []string{diff}) {
				t.Fatal(result)
			}
			status, err := m.Inspect(req.GameDir)
			must(t, err)
			if status.Files[full] != "original" {
				t.Fatal(status.Files)
			}
		})
	}
}
func TestExternalBackupImport(t *testing.T) {
	for _, format := range []string{"python", "powershell", "manager"} {
		t.Run(format, func(t *testing.T) {
			m, req, manifest := fixture(t)
			parent := t.TempDir()
			tx := filepath.Join(parent, "20261126T100000123456Z-abcd")
			mapped := map[string]any{}
			var rows []externalRow
			for _, f := range manifest.Files {
				put(t, req.GameDir, f.Path, "patched "+f.Layer)
				put(t, tx, "files/"+f.Path, "original "+f.Layer)
				mapped[f.Path] = map[string]string{"original": f.OriginalSHA256, "target": f.PatchedSHA256}
				if format == "manager" {
					mapped[f.Path] = f.OriginalSHA256
				}
				rows = append(rows, externalRow{f.Path, f.OriginalSHA256, f.PatchedSHA256})
			}
			name := "manifest.json"
			var files any = mapped
			if format != "python" {
				name = "backup_manifest.json"
			}
			if format == "powershell" {
				files = rows
			}
			must(t, writeJSON(filepath.Join(tx, name), map[string]any{"files": files}))
			last := manifest.Files[len(manifest.Files)-1]
			put(t, tx, "files/"+last.Path, "bad")
			_, err := m.RestoreFromExternalBackup(t.Context(), req.GameDir, parent)
			if err == nil {
				t.Fatal("accepted corrupt backup")
			}
			for _, f := range manifest.Files {
				checkFile(t, req.GameDir, f, f.PatchedSHA256)
			}
			put(t, tx, "files/"+last.Path, "original "+last.Layer)
			result, err := m.RestoreFromExternalBackup(t.Context(), req.GameDir, parent)
			must(t, err)
			if result.Changed != len(manifest.Files) {
				t.Fatal(result)
			}
			for _, f := range manifest.Files {
				checkFile(t, req.GameDir, f, f.OriginalSHA256)
			}
			result, err = m.RestoreFromExternalBackup(t.Context(), req.GameDir, tx)
			must(t, err)
			if result.Changed != 0 {
				t.Fatal(result)
			}
		})
	}
}

func TestUpdateWithMissingBackupLeavesWholePatchIntact(t *testing.T) {
	m, req, manifest := fixture(t)
	_, err := m.Apply(t.Context(), req)
	must(t, err)
	external := manifest.Files[2]
	put(t, req.GameDir, external.Path, "patched "+external.Layer)
	update := upstream{rev: 153}
	m.ProbeClient.UpstreamURL = update.server(t)
	d, err := m.PrepareProtectedLaunch(t.Context(), ProtectedLaunchRequest{GameDir: req.GameDir})
	must(t, err)
	if d.Restored || d.AllowLaunch || d.Probe.Status != ProbeUpdate || !strings.Contains(d.Message, "1 个") {
		t.Fatal(d)
	}
	checkFile(t, req.GameDir, manifest.Files[0], manifest.Files[0].PatchedSHA256)
	checkFile(t, req.GameDir, manifest.Files[1], manifest.Files[1].PatchedSHA256)
	checkFile(t, req.GameDir, external, external.PatchedSHA256)
}
