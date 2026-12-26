// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBiliStandaloneMaintenance(t *testing.T) {
	const version = "2.0.0.0"
	const basis = "games/PcGames/11731/2.0.0.0/11731_2.0.0.0_123"
	base := biliCDNs[0] + "/" + basis
	files := map[string]string{
		"xtlr.exe":            "game",
		"xtlr_Data/app.info":  "RoamingStar\nxtlr_bilibili",
		"pc_package_info.txt": `{"game_version":"2.0.0.0"}`,
	}
	var entries []map[string]any
	for path, body := range files {
		entries = append(entries, map[string]any{"file": path, "size": len(body), "md5": fmt.Sprintf("%X", md5.Sum([]byte(body)))})
	}
	catalog, _ := json.Marshal(map[string]any{"game_version": version, "version_files": entries})
	saved := httpClient
	t.Cleanup(func() { httpClient = saved })
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		var data string
		switch req.URL.Host {
		case "wpg-api.biligame.com":
			if req.Method != "POST" || req.URL.Path != "/api/pcg/config/pkgVerCheck/v2" || req.FormValue("game_id") != "11731" {
				return nil, fmt.Errorf("wrong request %s", req.URL)
			}
			data = fmt.Sprintf(`{"code":0,"data":{"game_version":"%s","game_package":{"game_exe":"xtlr.exe"},"game_repair_config":{"game_file_url":"%s","config_url":"%s/version_files.json"}}}`, version, base, base)
		case "pkg.biligame.com":
			return nil, fmt.Errorf("primary offline")
		case "pkgdl.biligame.net":
			if !strings.HasPrefix(req.UserAgent(), "NoyaBox") {
				return nil, fmt.Errorf("missing client name")
			}
			path := strings.TrimPrefix(req.URL.Path, "/"+basis+"/")
			if path == "version_files.json" {
				data = string(catalog)
			} else if content, ok := files[path]; ok {
				data = content
			} else {
				return nil, fmt.Errorf("unexpected path %s", path)
			}
		default:
			return nil, fmt.Errorf("unexpected service %s", req.URL.Host)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	parent := t.TempDir()
	dir, err := biliProfile.selectedDirectory(parent)
	if err != nil || dir != filepath.Join(parent, biliProfile.tag) {
		t.Fatal(dir, err)
	}
	progress := func(string, int, int) {}
	dataDir := t.TempDir()
	run := func(action string) {
		t.Helper()
		if _, err := biliProfile.runGameAction(t.Context(), nil, dir, action, "", "", dataDir, &downloadRate{}, progress, locSettings{JPLocBaseURL: "http://127.0.0.1:0"}, "", nil); err != nil {
			t.Fatal(action, err)
		}
	}
	run(installGame)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := root.Stat(configName); !os.IsNotExist(err) {
		t.Fatal("wrote Yostar configuration")
	}
	local, err := biliProfile.localManifest(root)
	if err != nil || len(local.Files) != len(files) {
		t.Fatal(local, err)
	}
	if err := cnProfile.verifyInstallTarget(root); err == nil {
		t.Fatal("accepted B client as CN")
	}
	if err := root.WriteFile("xtlr.exe", []byte("bad!"), 0600); err != nil {
		t.Fatal(err)
	}
	rel, err := biliProfile.latestRelease(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	stats, err := rel.installWithStats(t.Context(), root, rel.Files, &downloadRate{}, progress)
	if err != nil || stats.DownloadedFiles != 1 {
		t.Fatal(stats, err)
	}
	if body, _ := root.ReadFile("xtlr.exe"); string(body) != "game" {
		t.Fatal("did not repair wrong digest")
	}
	run(verifyGame)
	if err := root.Remove("xtlr.exe"); err != nil {
		t.Fatal(err)
	}
	run(repairGame)
	if err := root.WriteFile("pc_package_info.txt", []byte(`{"game_version":"1.0.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	run(updateGame)
	if current, err := biliProfile.localManifest(root); err != nil || current.Version != version {
		t.Fatal(current, err)
	}
	if err := root.Remove(manifestName); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("keep.txt", []byte("personal"), 0600); err != nil {
		t.Fatal(err)
	}
	run(uninstallGame)
	for path := range files {
		if _, err := root.Stat(path); !os.IsNotExist(err) {
			t.Fatal("left game file", path)
		}
	}
	if body, _ := root.ReadFile("keep.txt"); string(body) != "personal" {
		t.Fatal("lost personal file")
	}
}

func TestBiliManifestIsolation(t *testing.T) {
	dir, _ := writeTestGameInstall(t, cnProfile, "2.0.0", map[string][]byte{"xtlr.exe": []byte("cn")})
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := biliProfile.verifyInstallTarget(root); err == nil {
		t.Fatal("accepted CN client as Bilibili")
	}
	for _, basis := range []string{"../other", "games/PcGames/9999/2.0.0.0/11731_2.0.0.0_123", "games/PcGames/11731/2.0.0.0/11731_2.0.0.0_../x"} {
		if validBiliBasis("2.0.0.0", basis) {
			t.Fatal(basis)
		}
	}
}
