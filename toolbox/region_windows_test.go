package toolbox

import (
	"encoding/binary"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Set STELLA_JP_LIVE_INSTALL to an installed game directory for this read-only integration check.
func TestLiveJPLauncher(t *testing.T) {
	directory := os.Getenv("STELLA_JP_LIVE_INSTALL")
	if directory == "" {
		t.Skip("requires official JP services and a local JP installation")
	}
	profile := jpProfile
	if !slices.Contains(profile.detectInstallations(), directory) {
		t.Fatal("installation not detected", directory)
	}
	if path := profile.officialInstallPath(); path != "" {
		t.Log("official launcher downloadPath", path)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	m, err := profile.localManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("detected %s version %s, validated %d manifest records", directory, m.Version, len(m.Files))
	for _, path := range []string{"base/config", "operations/resource"} {
		var d map[string]any
		if err := profile.catalogRequest(t.Context(), "/api/launcher/"+path, &d); err != nil || len(d) == 0 {
			t.Fatal(path, err)
		}
		t.Log(path, "200")
	}
	r, err := profile.latestRelease(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("game/config, cdn, game/config/json and manifest succeeded, %s (%d files)", r.Version, len(r.Files))
	served := false
	for _, cdn := range r.cdns {
		u, err := url.Parse(cdn)
		if err != nil {
			t.Fatal(err)
		}
		f := r.Files[0]
		u.Path = "/" + r.source + "/" + strings.TrimPrefix(f.Path, "/")
		response, err := getFrom(t.Context(), u.String(), "", f.Size-1)
		if err != nil {
			t.Log(cdn, err)
			continue
		}
		response.Body.Close()
		t.Log(cdn, response.Status, response.Header.Get("Content-Range"))
		served = true
	}
	if !served {
		t.Fatal("no CDN served a file")
	}
}

func TestOfficialCustomInstallPath(t *testing.T) {
	base := t.TempDir()
	t.Setenv("AppData", base)
	dir := filepath.Join(base, "custom", "game")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	writeRegionFixture(t, root, jpProfile)
	db := filepath.Join(base, jpProfile.tag+"_Gamelauncher", "Local Storage", "leveldb")
	if err := os.MkdirAll(db, 0700); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(dir)
	value := append([]byte{1}, encoded...)
	record := binary.AppendUvarint([]byte("_file://\x00\x01downloadPath"), uint64(len(value)))
	if err := os.WriteFile(filepath.Join(db, "000003.log"), append(record, value...), 0600); err != nil {
		t.Fatal(err)
	}
	if got := jpProfile.officialInstallPath(); got != dir {
		t.Fatalf("custom install %q, want %q", got, dir)
	}
}
