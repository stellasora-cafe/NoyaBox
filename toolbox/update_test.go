// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"fmt"
	"hash/crc64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDownloadResumesAfterInterruptedResponse(t *testing.T) {
	const payload = "star-tower-content"
	const prefix = 5
	f := gameFile{Path: "/xtlr.exe", Size: int64(len(payload)), Hash: strconv.FormatUint(crc64.Checksum([]byte(payload), checksumTable), 10)}
	ranges := make(chan string, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset := r.Header.Get("Range")
		ranges <- offset
		if offset == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = io.WriteString(w, payload[:prefix])
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", prefix, len(payload)-1, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, payload[prefix:])
	}))
	defer server.Close()
	previous := httpClient
	httpClient = server.Client()
	t.Cleanup(func() { httpClient = previous })
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile(cnProfile.executable, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadFile(t.Context(), root, server.URL, f, &downloadRate{}); err == nil {
		t.Fatal("an interrupted response should fail")
	}
	if body, _ := root.ReadFile(cnProfile.executable); string(body) != "original" {
		t.Fatalf("partial download modified the game file: %q", body)
	}
	if _, err := downloadFile(t.Context(), root, server.URL, f, &downloadRate{}); err != nil {
		t.Fatal(err)
	}
	if first, second := <-ranges, <-ranges; first != "" || second != "bytes=5-" {
		t.Fatalf("unexpected ranges: %q, %q", first, second)
	}
	if body, _ := root.ReadFile(cnProfile.executable); string(body) != payload {
		t.Fatalf("resumed download did not install correctly: %q", body)
	}
}

func TestUpdatePreservesUnchangedPatchAndPlansChangedOrMissingFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	patched := gameFile{Path: "/xtlr_Data/StreamingAssets/patched", Hash: "1", Size: 32}
	changed := gameFile{Path: "/updated", Hash: "2", Size: 1}
	missing := gameFile{Path: "/missing", Hash: "3", Size: 1}
	if err := root.MkdirAll(filepath.Dir(patched.name()), 0755); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(patched.name(), []byte("local patch"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(changed.name(), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := manifest{Files: []gameFile{patched, changed, missing}}
	changed.Hash = "4"
	next := manifest{Files: []gameFile{patched, changed, missing}}
	files, err := updateFiles(root, previous, next)
	if err != nil || len(files) != 2 || files[0] != changed || files[1] != missing {
		t.Fatalf("expected only changed and missing files, got %+v (%v)", files, err)
	}
	if !newerVersion("2.10.0", "2.9.1") || newerVersion("2.9", "2.9.0") || newerVersion("2.9.1", "2.10.0") {
		t.Fatal("version comparison must use numeric segments")
	}
}

func TestToolboxReleaseStatus(t *testing.T) {
	for _, tc := range []struct {
		local, tag, message string
		link                bool
	}{
		{"v1.9.0", "v1.10.0", "可从", true},
		{"1.2.0", "v1.2.0", "暂无更新", false},
		{"v2.0.0", "v1.2.0", "暂无更新", false},
		{"(devel)", "v1.2.0", "开发构建", true},
		{"v1.0.0", "invalid", "格式无效", false},
	} {
		message, link := toolboxReleaseStatus(tc.local, tc.tag)
		wantLink := ""
		if tc.link {
			wantLink = "https://" + toolboxModule + "/releases/tag/" + tc.tag
		}
		if !strings.Contains(message, tc.message) || link != wantLink {
			t.Errorf("%s vs %s: %q, %q", tc.local, tc.tag, message, link)
		}
	}
}
