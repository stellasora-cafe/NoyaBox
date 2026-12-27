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
	checkLiveInstallation(t, profile, directory)
}

// Opt-in. Read existing installations and public catalogue responses only.
func TestLiveMultiRegionLauncher(t *testing.T) {
	volume := os.Getenv("STELLA_LIVE_VOLUME")
	if volume == "" {
		t.Skip("requires six installed clients and official services")
	}
	result := systemInstallSearch().scan(t.Context(), t.TempDir(), gameOverview{})
	for i, r := range launcherRegions {
		t.Run(string(r), func(t *testing.T) {
			profile := r.profile()
			dir := profile.defaultInstallDir(volume)
			if local := result.found[i]; !sameDirectory(local.directory, dir) || local.version == "" {
				t.Fatalf("unexpected discovery: %+v", local)
			}
			checkLiveInstallation(t, profile, dir)
		})
	}
}

func checkLiveInstallation(t *testing.T, profile regionProfile, directory string) {
	t.Helper()
	if !slices.ContainsFunc(systemInstallSearch().candidates(profile), func(c regionLocalState) bool { return sameDirectory(c.directory, directory) }) {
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
	if profile.id == regionBili {
		if err := verifyBiliProgram(filepath.Join(directory, profile.executable)); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := profile.verifyLaunchManifest(t.Context(), root, m, executableCheck, directory, false, nil, nil); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"base/config", "operations/resource"} {
			var d map[string]any
			if err := profile.catalogRequest(t.Context(), "/api/launcher/"+path, &d); err != nil || len(d) == 0 {
				t.Fatal(path, err)
			}
			t.Log(path, "200")
		}
	}
	r, err := profile.latestRelease(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("version service and manifest succeeded, %s (%d files)", r.Version, len(r.Files))
	if profile.id == regionBili && r.Version == m.Version {
		if err := profile.verifyLaunchManifest(t.Context(), root, r.manifest, remoteCheck, directory, false, nil, nil); err != nil {
			t.Fatal(err)
		}
		t.Log("verified Bilibili channel, signature, executable MD5 and package file sizes")
	}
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

func TestSameNamedProcessDoesNotBlockAnotherClient(t *testing.T) {
	for _, pair := range [][2]regionProfile{{jpProfile, krProfile}, {biliProfile, cnProfile}} {
		exe := filepath.Join(t.TempDir(), pair[0].executable)
		if err := os.WriteFile(exe, nil, 0600); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), pair[1].tag)
		other := filepath.Join(dir, pair[1].executable)
		if !matchesGameFile(exe, exe, true) || matchesGameFile(exe, other, true) {
			t.Fatal("wrong running status for new installation")
		}
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if matchesGameFile(exe, other, true) {
			t.Fatal("repair blocked by different client")
		}
	}
}
