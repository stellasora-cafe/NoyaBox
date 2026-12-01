// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"hash/crc64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestRepairUsesVerifiedFilesAndKeepsExistingData(t *testing.T) {
	data := "game binary"
	f := gameFile{Path: "/xtlr.exe", Size: int64(len(data)), Hash: strconv.FormatUint(crc64.Checksum([]byte(data), checksumTable), 10)}
	bad := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("?", len(data)))
	}))
	defer bad.Close()
	good := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/current/xtlr.exe" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, data)
	}))
	defer good.Close()
	previousClient := httpClient
	httpClient = good.Client()
	t.Cleanup(func() { httpClient = previousClient })
	r := release{profile: cnProfile, manifest: manifest{Name: cnProfile.tag, Version: "2.0.0", Basis: "current.zip", Files: []gameFile{f}}, source: "current", cdns: []string{bad.URL}}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile(cnProfile.executable, []byte(strings.Repeat("!", len(data))), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("prefs.dat", []byte("user preferences"), 0600); err != nil {
		t.Fatal(err)
	}
	progress := func(string, int, int) {}
	if err := r.install(t.Context(), root, progress); err == nil {
		t.Fatal("accepted a same-size corrupt download")
	}
	if result, _ := root.ReadFile(cnProfile.executable); string(result) != strings.Repeat("!", len(data)) {
		t.Fatalf("failed download replaced the existing file: %q", result)
	}
	r.cdns = append(r.cdns, good.URL)
	stats, err := r.installWithStats(t.Context(), root, r.Files, &downloadRate{}, progress)
	if err != nil || stats.CheckedFiles != 1 || stats.DownloadedFiles != 1 || stats.DownloadedBytes != 2*f.Size {
		t.Fatal(stats, err)
	}
	stats, err = r.installWithStats(t.Context(), root, r.Files, &downloadRate{}, progress)
	if err != nil || stats != (repairStats{CheckedFiles: 1}) {
		t.Fatal(stats, err)
	}
	m, err := cnProfile.localManifest(root)
	if err != nil || m.Version != r.Version {
		t.Fatalf("repaired installation metadata: %+v, %v", m, err)
	}
	if damaged, err := findDamaged(context.Background(), root, m.Files, true, func(int, int) {}); err != nil || len(damaged) != 0 {
		t.Fatalf("repaired files: %+v, %v", damaged, err)
	}
	if prefs, _ := root.ReadFile("prefs.dat"); string(prefs) != "user preferences" {
		t.Fatalf("user preferences changed: %q", prefs)
	}
}

func TestManifestRejectsPathsOutsideInstall(t *testing.T) {
	m := manifest{Name: cnProfile.tag, Version: "2.0.0", Basis: "current.zip", Files: []gameFile{
		{Path: "/xtlr.exe", Hash: "1", Size: 1},
		{Path: "/../other.exe", Hash: "1", Size: 1},
	}}
	if err := m.validate(cnProfile); err == nil {
		t.Fatal("accepted a path outside the game directory")
	}
}

func TestModifiedAssetsRequireOneTimeConfirmation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const folder = "xtlr_Data/StreamingAssets"
	if err := root.MkdirAll(folder, 0755); err != nil {
		t.Fatal(err)
	}
	patched := gameFile{Path: "/" + folder + "/patched.unity3d"}
	if err := root.WriteFile(patched.name(), []byte("patch"), 0600); err != nil {
		t.Fatal(err)
	}
	var confirmation modifiedAssetsError
	if err := cnProfile.checkModifiedAssets(root, []gameFile{patched}, false); !errors.As(err, &confirmation) {
		t.Fatalf("expected confirmation, got %v", err)
	}
	if err := cnProfile.checkModifiedAssets(root, []gameFile{patched}, true); err != nil {
		t.Fatal(err)
	}
	for _, file := range []gameFile{{Path: "/" + folder + "/missing.unity3d"}, {Path: "/GameAssembly.dll"}} {
		if err := cnProfile.checkModifiedAssets(root, []gameFile{patched, file}, true); err == nil || errors.As(err, &confirmation) {
			t.Fatalf("allowed a missing or executable file: %v", err)
		}
	}
}
