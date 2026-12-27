package jploc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestJPSignedUpdateLab(t *testing.T) {
	if os.Getenv("JP_HOTFIX_LAB") == "" {
		t.Skip("requires isolated release fixture")
	}
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	root, err := filepath.Abs("../build/jp231-lab")
	check(err)
	work := t.TempDir()
	dir := filepath.Join(work, "StellaSora_JP")
	check(os.CopyFS(dir, os.DirFS(filepath.Join(root, "StellaSora_JP"))))
	read := func(p string) []byte { b, e := os.ReadFile(p); check(e); return b }
	if string(read(filepath.Join(dir, "StellaSora.exe"))) != "Inert layout marker. This directory contains only data." {
		t.Fatal("not a fixture")
	}
	var originals map[string]string
	check(json.Unmarshal(read(filepath.Join(root, "baseline.json")), &originals))
	verify := func() {
		for p, h := range originals {
			check(verifyPath(filepath.Join(dir, p), h))
		}
	}
	verify()
	raw := read("../build/jp231-release/jp-r1.json.signed")
	u, e := verifyUpdate(raw)
	check(e)
	var altered signedUpdate
	check(json.Unmarshal(raw, &altered))
	altered.Payload[13] ^= 1
	tampered, _ := json.Marshal(altered)
	if _, e = verifyUpdate(tampered); e == nil {
		t.Fatal("invalid signature accepted")
	}
	data := read("../build/jp231-release/jp-r1.pack")
	var active atomic.Bool
	var broken atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if active.Load() {
			if r.URL.Path == "/packages/jp-2.3.0-r1.json" {
				if broken.Load() {
					w.Write(tampered)
				} else {
					w.Write(raw)
				}
				return
			}
			for i := range u.Parts {
				if r.URL.Path == fmt.Sprintf("/packages/%s.part%d", u.SHA256, i) {
					lo := int64(i) * adaptiveChunk
					w.Header().Set("Content-Length", fmt.Sprint(min(adaptiveChunk, u.Size-lo)))
					w.Write(data[lo:min(lo+adaptiveChunk, u.Size)])
					return
				}
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ctx := context.Background()
	m := NewManagerWithProfile(filepath.Join(work, "data"), JPProfile())
	m.RemoteClient.BaseURL = srv.URL
	progress := func(s string, i, n int) {
		if i == 0 {
			t.Log(s)
		}
	}
	ok, e := m.ImportAdaptive(ctx, "../build/adaptive-230/toolbox/cloud/JP/v1/adaptive/2.3.0", progress)
	check(e)
	if !ok {
		t.Fatal("import")
	}
	snap, e := m.adaptiveProbe(ctx, dir)
	check(e)
	probe := func(context.Context, string) (AdaptiveSnapshot, error) { return snap, nil }
	full := []string{"core_text", "fonts_builtin", "ui_art"}
	apply := func(ids []string) *ApplyResult {
		r, e := m.applyAdaptive(ctx, dir, ids, progress, probe)
		check(e)
		if r == nil {
			t.Fatal("preload only")
		}
		t.Log(r.State.ReleaseID, r.Changed)
		return r
	}
	if apply(full).State.HotfixRevision() != 0 {
		t.Fatal("wrong base")
	}
	active.Store(true)
	broken.Store(true)
	if _, e = m.applyAdaptive(ctx, dir, full, progress, probe); e == nil {
		t.Fatal("tampered update installed")
	}
	broken.Store(false)
	for i, ids := range [][]string{full, full, {"ui_art"}, {"fonts_builtin"}, full} {
		r := apply(ids)
		if r.State.HotfixRevision() != 1 || i == 1 && r.Changed != 0 {
			t.Fatal("revision/idempotence")
		}
		if i == 3 {
			continue
		}
		count := 0
		for _, f := range u.Files {
			if f.Fonts == "on" && i == 2 || f.Fonts == "off" && i != 2 {
				continue
			}
			check(verifyPath(filepath.Join(dir, f.Path), f.PatchedSHA256))
			count++
		}
		if count != 45 {
			t.Fatal(count)
		}
	}
	_, e = m.Restore(ctx, dir)
	check(e)
	verify()
}

func TestJPHotfixPublic(t *testing.T) {
	if os.Getenv("JP_HOTFIX_PUBLIC") == "" {
		t.Skip("online verification")
	}
	m := NewManagerWithProfile(t.TempDir(), JPProfile())
	ctx := context.Background()
	u, e := m.latestUpdate(ctx)
	if e != nil || u.Revision < 1 {
		t.Fatal(u.Revision, e)
	}
	t.Log("revision", u.Revision, u.SHA256)
	path, e := m.updateArchive(ctx, u, func(string, int, int) {})
	if e != nil {
		t.Fatal(e)
	}
	if e = verifyPath(path, u.SHA256); e != nil {
		t.Fatal(e)
	}
}

func TestHotfixChannel(t *testing.T) {
	for _, b := range []string{"", "{}", `{"payload":"e30=","signature":"AQ=="}`} {
		if _, err := verifyUpdate([]byte(b)); err == nil {
			t.Fatal("accepted unsigned update")
		}
	}
	if updateNumber("adaptive-JP-123-hotfix2") != 2 || updateNumber("adaptive-JP-123") != 0 {
		t.Fatal("bad revision")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/packages/jp-"+AdaptiveVersion+"-r2.json" {
			t.Error(r.URL.Path)
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	m := NewManagerWithProfile(t.TempDir(), JPProfile())
	m.RemoteClient.BaseURL = srv.URL
	if b, err := m.nextUpdate(context.Background(), 2); err != nil || b != nil {
		t.Fatal(b, err)
	}
}
