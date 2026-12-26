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
	"slices"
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
	worker := downloadWorker{batch: &downloadBatch{root: root}}
	if _, err := worker.downloadFile(t.Context(), server.URL, f, &downloadRate{}); err == nil {
		t.Fatal("an interrupted response should fail")
	}
	if body, _ := root.ReadFile(cnProfile.executable); string(body) != "original" {
		t.Fatalf("partial download modified the game file: %q", body)
	}
	if _, err := worker.downloadFile(t.Context(), server.URL, f, &downloadRate{}); err != nil {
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
	files, err := cnProfile.updateFiles(t.Context(), root, previous, next)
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
			wantLink = "https://github.com/stellasora-cafe/ss-cafe-tool/releases/tag/" + tc.tag
		}
		if !strings.Contains(message, tc.message) || link != wantLink {
			t.Errorf("%s vs %s: %q, %q", tc.local, tc.tag, message, link)
		}
	}
}

func TestToolboxUpdateMirrorFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantTag string
	}{
		{"mirror", 200, `{"tag_name":"v1.2.3"}`, "v1.2.3"},
		{"missing", 404, "", "v2.0.0"},
		{"malformed", 200, "<html>", "v2.0.0"},
		{"invalid tag", 200, `{"tag_name":"latest"}`, "v2.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				if r.URL.Path == "/toolbox/latest.json" {
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
					return
				}
				_, _ = io.WriteString(w, `{"tag_name":"v2.0.0"}`)
			}))
			defer server.Close()
			message, link := checkToolboxUpdate(t.Context(), "v1.0.0", server.Client(), server.URL+"/toolbox/latest.json", server.URL+"/github")
			wantPaths := []string{"/toolbox/latest.json"}
			if tc.wantTag == "v2.0.0" {
				wantPaths = append(wantPaths, "/github")
			}
			if !slices.Equal(paths, wantPaths) || !strings.Contains(message, tc.wantTag) || !strings.HasSuffix(link, "/"+tc.wantTag) {
				t.Fatalf("%v, %q, %q", paths, message, link)
			}
		})
	}
}

func TestToolboxUpdateMirrorRejectsBlockedRedirect(t *testing.T) {
	var paths []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/toolbox/latest.json" {
			http.Redirect(w, r, "https://stella.ennead.cc/latest.json", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, `{"tag_name":"v2.1.0"}`)
	}))
	defer server.Close()
	message, link := checkToolboxUpdate(t.Context(), "v1.0.0", server.Client(), server.URL+"/toolbox/latest.json", server.URL+"/github")
	if !slices.Equal(paths, []string{"/toolbox/latest.json", "/github"}) || !strings.Contains(message, "v2.1.0") || !strings.HasSuffix(link, "/v2.1.0") {
		t.Fatalf("%v, %q, %q", paths, message, link)
	}
}
