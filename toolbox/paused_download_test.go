// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

func pausedFixture(t *testing.T, profile regionProfile) (*os.Root, manifest) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), profile.tag)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	file := func(path, data string) gameFile {
		return gameFile{Path: "/" + path, Size: int64(len(data)), Hash: strconv.FormatUint(crc64.Checksum([]byte(data), checksumTable), 10)}
	}
	return root, manifest{Name: profile.tag, Version: "2.0.0", Basis: "current", Files: []gameFile{
		file(profile.executable, "game"), file("Data/pack", "contents"), file("Data/extra", "null"),
	}}
}

func TestPausedInstall(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile regionProfile
		resume  bool
	}{
		{"JP offline removal", jpProfile, false},
		{"CN offline removal", cnProfile, false},
		{"JP resume", jpProfile, true},
		{"TW resume", twProfile, true},
		{"EN resume", enProfile, true},
		{"KR resume", krProfile, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := tc.profile
			root, m := pausedFixture(t, profile)
			files, err := json.Marshal(m.Files)
			if err != nil {
				t.Fatal(err)
			}
			previous := httpClient
			t.Cleanup(func() { httpClient = previous })
			// Interrupt the fake package after writing its first three bytes.
			httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
				var body io.Reader
				switch req.URL.Path {
				case "/api/launcher/game/config":
					body = strings.NewReader(fmt.Sprintf(`{"code":200,"data":{"game_start_exe_name":%q,"game_latest_version":"2.0.0","game_latest_file_path":"current"}}`, profile.gameName))
				case "/api/launcher/advanced/game/download/cdn":
					body = strings.NewReader(`{"code":200,"data":{"primary_cdn":"https://test.invalid"}}`)
				case "/api/launcher/game/config/json":
					body = strings.NewReader(`{"code":200,"data":{"url":"https://test.invalid/list"}}`)
				case "/list":
					body = strings.NewReader(fmt.Sprintf(`{"source":"/game","file":%s}`, files))
				case "/game/Data/pack":
					if req.Header.Get("Range") == "bytes=3-" {
						return &http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {"bytes 3-7/8"}}, Body: io.NopCloser(strings.NewReader("tents"))}, nil
					}
					body = io.MultiReader(strings.NewReader("con"), iotest.ErrReader(context.Canceled))
				case "/game/" + profile.executable:
					body = strings.NewReader("game")
				case "/game/Data/extra":
					body = strings.NewReader("null")
				default:
					return nil, fmt.Errorf("unexpected request %v", req.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(body)}, nil
			})}
			data := t.TempDir()
			run := func(action string) (string, error) {
				return profile.runGameAction(t.Context(), nil, root.Name(), action, "", "", data, &downloadRate{}, func(string, int, int) {}, loadLocSettings(data), "", nil)
			}
			if _, err := run(installGame); !errors.Is(err, context.Canceled) {
				t.Fatalf("pause: %v", err)
			}
			if c := profile.inspectLocal(root.Name()); c.pending != installGame || c.installed || c.version != "" {
				t.Fatalf("unexpected state after pause: %+v", c)
			}
			part := m.Files[1].partialName()
			if got, err := root.ReadFile(part); err != nil || string(got) != "con" {
				t.Fatalf("expected partial file: %q %v", got, err)
			}
			if tc.resume {
				if _, err := run(installGame); err != nil {
					t.Fatal(err)
				}
				if c := profile.inspectLocal(root.Name()); c.pending != "" || c.version != m.Version || !c.installed {
					t.Fatalf("resume did not finish: %+v", c)
				}
				for _, name := range []string{pendingName, downloadManifest, part} {
					if _, err := root.Stat(name); !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("resume left %s: %v", name, err)
					}
				}
				return
			}
			httpClient = &http.Client{Transport: testCatalogTransport(func(*http.Request) (*http.Response, error) {
				t.Error("snapshot removal must work offline")
				return nil, errors.New("offline")
			})}
			// The order in which the other download workers stopped is immaterial.
			if err := root.MkdirAll("Data", 0700); err != nil {
				t.Fatal(err)
			}
			for path, value := range map[string]string{profile.executable: "game", "Data/extra": "mine", "notes.txt": "hello", downloadsDir + "/other.part": "keep"} {
				if err := root.WriteFile(path, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := run(discardDownload); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{pendingName, downloadManifest, profile.executable, part, filepath.Dir(part)} {
				if _, err := root.Stat(name); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("left %s: %v", name, err)
				}
			}
			for name, value := range map[string]string{"notes.txt": "hello", "Data/extra": "mine", downloadsDir + "/other.part": "keep"} {
				if got, err := root.ReadFile(name); err != nil || string(got) != value {
					t.Errorf("changed %s: %v", name, err)
				}
			}
		})
	}
}

func TestPausedInstallRejectsForeignSnapshot(t *testing.T) {
	root, m := pausedFixture(t, krProfile)
	m.Name = enProfile.tag
	if err := m.save(root, downloadManifest); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(pendingName, []byte(installGame), 0600); err != nil {
		t.Fatal(err)
	}
	if local := krProfile.inspectLocal(root.Name()); local.installed || local.pending != "" {
		t.Fatal("treated an EN download as KR")
	}
	if _, err := krProfile.selectedDirectory(root.Name()); err == nil {
		t.Fatal("allowed importing a renamed download")
	}
	if err := krProfile.verifyInstallTarget(root); err == nil || errors.Is(err, errInstallResidue) {
		t.Fatal("foreign download can be overwritten")
	}
}

func TestPausedLegacyDownloadRemoval(t *testing.T) {
	root, m := pausedFixture(t, jpProfile)
	files, _ := json.Marshal(m.Files)
	for name, value := range map[string]string{pendingName: installGame, jpProfile.executable: "game"} {
		if err := root.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	previous := httpClient
	t.Cleanup(func() { httpClient = previous })
	online := false
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		if !online {
			return nil, errors.New("offline")
		}
		var value string
		switch req.URL.Path {
		case "/api/launcher/game/config":
			value = `{"code":200,"data":{"game_start_exe_name":"StellaSora","game_latest_version":"2.0.0","game_latest_file_path":"current"}}`
		case "/api/launcher/game/config/json":
			value = `{"code":200,"data":{"url":"https://test.invalid/list"}}`
		case "/list":
			value = fmt.Sprintf(`{"file":%s}`, files)
		default:
			t.Fatal("unexpected download", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(value))}, nil
	})}
	remove := func() error {
		_, err := jpProfile.removeDownload(t.Context(), root, func() bool { return false }, func(string, int, int) {})
		return err
	}
	if remove() == nil {
		t.Fatal("missing catalog accepted")
	}
	for _, name := range []string{pendingName, jpProfile.executable} {
		if _, err := root.Stat(name); err != nil {
			t.Fatal("offline failure lost files", name, err)
		}
	}
	online = true
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{pendingName, jpProfile.executable} {
		if _, err := root.Stat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("legacy download left %s", name)
		}
	}
}

func TestPausedRemovalGuards(t *testing.T) {
	for _, reason := range []string{"running", "wrong region", "wrong task", "completed", "invalid list", "canceled"} {
		t.Run(reason, func(t *testing.T) {
			root, m := pausedFixture(t, jpProfile)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			marker := installGame
			switch reason {
			case "wrong region":
				m.Name = cnProfile.tag
			case "wrong task":
				marker = repairGame
			case "completed":
				writeRegionFixture(t, root, jpProfile)
			case "invalid list":
				m.Files[1].Path = "/../escape"
			case "canceled":
				cancel()
			}
			if err := m.save(root, downloadManifest); err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]string{pendingName: marker, jpProfile.executable: "game"} {
				if err := root.WriteFile(name, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := jpProfile.removeDownload(ctx, root, func() bool { return reason == "running" }, func(string, int, int) {})
			if err == nil {
				t.Fatal("accepted unsafe cleanup")
			}
			for _, name := range []string{pendingName, jpProfile.executable, downloadManifest} {
				if _, err := root.Stat(name); err != nil {
					t.Fatal(name, err)
				}
			}
		})
	}
}
