package jploc

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRemote(t *testing.T) {
	for _, mode := range []string{"resume", "restart", "range416", "badHash"} {
		t.Run(mode, func(t *testing.T) {
			_, req, m := fixture(t)
			f := m.Files[0]
			body := "patched " + f.Layer
			var hits atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/latest.json":
					json.NewEncoder(w).Encode(Latest{SchemaVersion: 1, ReleaseID: "release", ResVer: m.ResVer, BlobsBaseURL: "/content"})
				case "/v1/releases/release/manifest.json":
					json.NewEncoder(w).Encode(m)
				case "/content/" + f.PatchedSHA256:
					n := hits.Add(1)
					if n == 1 && (r.Header.Get("Range") != "bytes=3-" || r.Header.Get("If-Range") != "\"v1\"") {
						t.Error("missing range / validator")
					}
					switch {
					case mode == "resume":
						w.Header().Set("Content-Range", fmt.Sprintf("bytes 3-%d/%d", len(body)-1, len(body)))
						w.WriteHeader(206)
						fmt.Fprint(w, body[3:])
					case mode == "range416" && n == 1:
						w.WriteHeader(416)
					case mode == "badHash":
						fmt.Fprint(w, strings.Repeat("?", len(body)))
					default:
						fmt.Fprint(w, body)
					}
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			var progress ProgressEvent
			c := RemoteClient{BaseURL: server.URL, Progress: func(e ProgressEvent) { progress = e }}
			rel, e := c.Load(t.Context())
			must(t, e)
			if rel.ID != "release" || len(rel.Manifest.Files) != 4 {
				t.Fatal(rel)
			}
			data := t.TempDir()
			dest := blobPath(data, f.PatchedSHA256)
			put(t, filepath.Dir(dest), filepath.Base(dest)+".part", body[:3])
			put(t, filepath.Dir(dest), filepath.Base(dest)+".part.etag", "\"v1\"")
			e = c.Cache(t.Context(), data, rel, []File{f})
			if mode == "badHash" {
				if e == nil {
					t.Fatal("accepted corrupt blob")
				}
				if _, e = os.Stat(dest); !os.IsNotExist(e) {
					t.Fatal(e)
				}
				return
			}
			must(t, e)
			if progress.BytesDone != f.PatchedSize || progress.Current != 1 {
				t.Fatal(progress)
			}
			before := hits.Load()
			must(t, c.Cache(t.Context(), data, rel, []File{f}))
			if before != hits.Load() {
				t.Fatal("cache miss")
			}
			checkFile(t, req.Source.(LocalSource).Path, File{Path: "payload/" + f.Path}, f.PatchedSHA256)
		})
	}
}
func TestLocalSources(t *testing.T) {
	_, req, m := fixture(t)
	src := req.Source.(LocalSource)
	for _, kind := range []string{"directory", "zip", "zip-slip"} {
		t.Run(kind, func(t *testing.T) {
			s := src
			if kind != "directory" {
				s.Path = filepath.Join(t.TempDir(), "package.zip")
				out, e := os.Create(s.Path)
				must(t, e)
				z := zip.NewWriter(out)
				add := func(p string) {
					w, e := z.Create("release/" + p)
					must(t, e)
					in, e := os.Open(filepath.Join(src.Path, p))
					must(t, e)
					_, e = io.Copy(w, in)
					in.Close()
					must(t, e)
				}
				add("manifest.json")
				for _, f := range m.Files {
					add("payload/" + f.Path)
				}
				if kind == "zip-slip" {
					_, e = z.Create("../unsafe")
					must(t, e)
				}
				must(t, z.Close())
				must(t, out.Close())
			}
			r, e := s.Load(t.Context())
			if kind == "zip-slip" {
				if e == nil {
					t.Fatal("unsafe archive")
				}
				return
			}
			must(t, e)
			data := t.TempDir()
			must(t, s.Cache(t.Context(), data, r, r.Manifest.Files))
			for _, f := range m.Files {
				h, e := fileHash(blobPath(data, f.PatchedSHA256))
				must(t, e)
				if h != f.PatchedSHA256 {
					t.Fatal(f.Path)
				}
			}
		})
	}
}
func TestOfflineSchema(t *testing.T) {
	b := fmt.Sprintf(`{"schema":1,"res_ver":"123","server_res_ver":152,"game_version":"2.1.0","files":[{"path":"Persistent_Store/a.srt","layer":"subtitles","original_sha256":"%s","patch_sha256":"%s","size":9}]}`, hash("a"), hash("b"))
	m, e := decodeManifest(strings.NewReader(b))
	must(t, e)
	if m.ServerRevision != 152 || m.Files[0].PatchedSize != 9 {
		t.Fatal(m)
	}
}

func TestRemoteOrigin(t *testing.T) {
	foreign := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("foreign origin reached") }))
	defer foreign.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, foreign.URL, 302) }))
	defer local.Close()
	c := RemoteClient{BaseURL: local.URL}
	if _, err := c.Latest(t.Context()); err == nil {
		t.Fatal("metadata redirect followed")
	}
	_, _, m := fixture(t)
	if err := c.download(t.Context(), t.TempDir(), local.URL, m.Files[0]); err == nil {
		t.Fatal("blob redirect followed")
	}
	c.BaseURL = "https://example.org"
	for _, ref := range []string{"http://example.org/a", "https://other.org/b", "//example.org:81/download"} {
		if _, err := c.resolve(ref); err == nil {
			t.Error(ref)
		}
	}
}
