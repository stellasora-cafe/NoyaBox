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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func verificationFile(path, data string) gameFile {
	return gameFile{Path: "/" + path, Hash: strconv.FormatUint(crc64.Checksum([]byte(data), checksumTable), 10), Size: int64(len(data))}
}

type stagedResponse struct {
	io.Reader
	onClose func()
}

func (r stagedResponse) Close() error {
	r.onClose()
	return nil
}

func TestDownloadRechecksDiskAndRecoversDirectories(t *testing.T) {
	root, m := pausedFixture(t, cnProfile)
	f := m.Files[1]
	if err := root.MkdirAll("Data", 0755); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(f.name(), []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	saved := httpClient
	t.Cleanup(func() { httpClient = saved })
	corrupt := true
	httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
		body := stagedResponse{strings.NewReader("contents"), func() {
			if !corrupt {
				return
			}
			// Simulate corruption after the last network byte, before promotion.
			if err := root.WriteFile(f.partialName(), []byte("!ontents"), 0600); err != nil {
				t.Fatal(err)
			}
		}}
		return &http.Response{StatusCode: 200, Body: body}, nil
	})}
	w := downloadWorker{batch: &downloadBatch{root: root}}
	download := func() error {
		_, err := w.downloadFile(t.Context(), "https://mock.invalid/data", f, &downloadRate{})
		return err
	}
	if err := download(); err == nil || !strings.Contains(err.Error(), "CRC64") {
		t.Fatalf("corrupt write accepted: %v", err)
	}
	if data, err := root.ReadFile(f.name()); err != nil || string(data) != "old" {
		t.Fatalf("old target changed %q %v", data, err)
	}
	if _, err := root.Stat(f.partialName()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt partial retained: %v", err)
	}
	corrupt = false
	if err := download(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{f.name(), filepath.Dir(f.name()), filepath.Dir(f.partialName())} {
		if err := root.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := download(); err != nil {
		t.Fatal(err)
	}
	if data, err := root.ReadFile(f.name()); err != nil || string(data) != "contents" {
		t.Fatalf("recreated target %q %v", data, err)
	}
}

func TestParallelVerification(t *testing.T) {
	root, m := pausedFixture(t, cnProfile)
	if err := root.WriteFile(m.Files[0].name(), []byte("xxxx"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.MkdirAll("Data/extra", 0755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 35; i++ {
		name := fmt.Sprintf("Data/%d", i)
		m.Files = append(m.Files, verificationFile(name, "ok"))
		if err := root.WriteFile(name, []byte("ok"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, hashes := range []bool{false, true} {
		calls := 0
		bad, err := findDamaged(t.Context(), root, m.Files, hashes, func(done, total int) {
			calls++
			if done != calls || total != len(m.Files) {
				t.Errorf("progress %d/%d at %d", done, total, calls)
			}
		})
		want := m.Files[:3]
		if !hashes {
			want = want[1:]
		}
		if err != nil || !slices.Equal(bad, want) || calls != len(m.Files) {
			t.Fatalf("hashes=%t: %v, %d callbacks, %v", hashes, bad, calls, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	bad, err := findDamaged(ctx, root, m.Files, true, func(int, int) { calls++; cancel() })
	if !errors.Is(err, context.Canceled) || bad != nil || calls != 1 {
		t.Fatalf("canceled scan returned %v, %d callbacks, %v", bad, calls, err)
	}
}

func TestVerifierResetsBetweenFiles(t *testing.T) {
	root, _ := pausedFixture(t, cnProfile)
	var v fileVerifier
	for _, size := range []int{256<<10 + 1, 0, 1, 256 << 10, 512<<10 + 7} {
		data := strings.Repeat("x", size)
		f := verificationFile("sample", data)
		if err := root.WriteFile(f.name(), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if ok, err := v.check(t.Context(), root, f, true); err != nil || !ok {
			t.Fatalf("size %d: match=%v, err=%v", size, ok, err)
		}
		if size > 0 {
			f.Hash = verificationFile(f.name(), data[:size-1]+"y").Hash
			if ok, err := v.check(t.Context(), root, f, true); err != nil || ok {
				t.Fatalf("last byte mismatch at size %d: match=%v, err=%v", size, ok, err)
			}
		}
	}
}

func TestParallelVerificationErrorOrder(t *testing.T) {
	second := make(chan struct{})
	files := []gameFile{{Path: "/first"}, {Path: "/second"}}
	bad, err := uncheckedFiles(t.Context(), files, nil, func(_ *fileVerifier, f gameFile) (bool, error) {
		if f == files[1] {
			close(second)
			return false, io.ErrUnexpectedEOF
		}
		select {
		case <-second:
			return false, os.ErrPermission
		case <-time.After(3 * time.Second):
			return false, errors.New("workers did not overlap")
		}
	})
	if bad != nil || !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "/first") {
		t.Fatalf("wrong first error %v, files %v", err, bad)
	}
}

func TestUpdateAssetProtection(t *testing.T) {
	for _, p := range []regionProfile{cnProfile, jpProfile} {
		t.Run(p.tag, func(t *testing.T) {
			root, m := pausedFixture(t, p)
			prefix := p.dataPrefix + "/StreamingAssets/"
			items := []struct {
				name, disk string
				keepCN     bool
			}{
				{p.executable, "xxxx", false},
				{"GameAssembly.dll", "x", false},
				{"Data/plain", "xxxx", false},
				{prefix + "manual.unity3d", "longer patch", true},
				{prefix + "manual", "xxxx", true},
				{prefix + "missing.unity3d", "", false},
				{prefix + "plugin.DLL", "xxxx", false},
				{prefix + "changed.unity3d", "patch", false},
				{prefix + "new.unity3d", "patch", false},
			}
			m.Files = nil
			for _, item := range items {
				m.Files = append(m.Files, verificationFile(item.name, "game"))
				if item.disk != "" {
					if err := root.MkdirAll(filepath.Dir(item.name), 0755); err != nil {
						t.Fatal(err)
					}
					if err := root.WriteFile(item.name, []byte(item.disk), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			previous := m
			previous.Version = "1.0.0"
			previous.Files = slices.Clone(m.Files[:len(items)-1])
			previous.Files[len(previous.Files)-1].Hash = "42"
			r := release{profile: p, manifest: previous}
			// Persist only the old metadata over the deliberately modified tree.
			if err := r.installFiles(t.Context(), root, nil, &downloadRate{}, func(string, int, int) {}); err != nil {
				t.Fatal(err)
			}
			list, err := json.Marshal(m.Files)
			if err != nil {
				t.Fatal(err)
			}
			saved := httpClient
			t.Cleanup(func() { httpClient = saved })
			httpClient = &http.Client{Transport: testCatalogTransport(func(req *http.Request) (*http.Response, error) {
				var body string
				switch req.URL.Path {
				case "/api/launcher/game/config":
					body = fmt.Sprintf(`{"code":200,"data":{"game_start_exe_name":%q,"game_latest_version":"2.0.0","game_latest_file_path":"current"}}`, p.gameName)
				case "/api/launcher/advanced/game/download/cdn":
					body = `{"code":200,"data":{"primary_cdn":"https://mock.invalid"}}`
				case "/api/launcher/game/config/json":
					body = `{"code":200,"data":{"url":"https://mock.invalid/list"}}`
				case "/list":
					body = fmt.Sprintf(`{"source":"game","file":%s}`, list)
				default:
					if !strings.HasPrefix(req.URL.Path, "/game/") {
						return nil, fmt.Errorf("unknown request %s", req.URL.Path)
					}
					body = "game"
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			// Simulate an unavailable patch catalog. Never contact a real CDN.
			offline := httptest.NewServer(http.NotFoundHandler())
			defer offline.Close()
			disabled := false
			settings := locSettings{JPLocBaseURL: offline.URL, JPLocBestCF: &disabled}
			if _, err := p.runGameAction(t.Context(), nil, root.Name(), updateGame, "", "", t.TempDir(), &downloadRate{}, func(string, int, int) {}, settings, "", nil); err != nil {
				t.Fatal(err)
			}
			for _, item := range items {
				want := "game"
				if p.id == regionCN && item.keepCN {
					want = item.disk
				}
				if got, err := root.ReadFile(item.name); err != nil || string(got) != want {
					t.Errorf("%s got %q want %q (%v)", item.name, got, want, err)
				}
			}
			savedManifest, err := p.localManifest(root)
			if err != nil || savedManifest.Version != m.Version || len(savedManifest.Files) != len(items) {
				t.Fatalf("bad updated manifest: %+v, %v", savedManifest, err)
			}
			// Explicit base-package repair still restores manual changes.
			r = release{profile: p, manifest: m, source: "game", cdns: []string{"https://mock.invalid"}}
			if err := r.install(t.Context(), root, func(string, int, int) {}); err != nil {
				t.Fatal(err)
			}
			if bad, err := findDamaged(t.Context(), root, m.Files, true, nil); err != nil || len(bad) > 0 {
				t.Fatalf("post-repair differences %v, %v", bad, err)
			}
		})
	}
}
