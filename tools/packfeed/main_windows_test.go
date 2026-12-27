// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellasora-cafe/noyabox/internal/packfeed"
	"github.com/stellasora-cafe/noyabox/internal/publisher"
)

func testKey(t *testing.T) (string, ed25519.PublicKey) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	var out bytes.Buffer
	if err := run(true, options{}, &out); err != nil {
		t.Fatal(err)
	}
	key, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(out.String()))
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatal("expected a public key only")
	}
	path := filepath.Join(root, "StellaSoraCafe", "Publisher", "adaptive-ed25519.dpapi")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), publisher.Toolbox)); !os.IsNotExist(err) {
		t.Fatal("toolbox key touched")
	}
	return path, key
}

func fixtureZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for name, data := range entries {
		part, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
}

func makeInput(t *testing.T, region string, size int, change func(map[string]any)) options {
	t.Helper()
	root := t.TempDir()
	opt := options{region: region, game: "3.0.0", client: "2.9.0", revision: 1, input: root, out: filepath.Join(root, "release")}
	path, layer := "Persistent_Store/AssetBundles/test.unity3d", "icons"
	if region == "JP" {
		path, layer = "Persistent_Store/data.arcx", "tables"
	}
	data := bytes.Repeat([]byte("A"), size)
	item := map[string]any{"path": path, "layer": layer, "original_sha256": strings.Repeat("a", 64), "patched_sha256": fmt.Sprintf("%x", sha256.Sum256(data)), "patched_size": size}
	plan := map[string]any{"schema": 1, "region": region, "game_version": opt.game, "client": opt.client, "res_ver": "1203", "revision": 37, "diff_no": 0, "catalog_sha256": strings.Repeat("b", 64), "files": []any{item}}
	if change != nil {
		change(plan)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	fixtureZip(t, filepath.Join(root, "resources.pack"), map[string][]byte{"plan.json": raw, "payload/" + path: data})
	fixtureZip(t, filepath.Join(root, "runtime.pack"), map[string][]byte{"python.exe": []byte("test only"), "app/runtime.py": []byte("test only")})
	return opt
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPackfeed(t *testing.T) {
	for _, region := range []string{"CN", "JP"} {
		t.Run(region, func(t *testing.T) {
			key, pub := testKey(t)
			size := 512
			label := "CN_Art"
			if region == "JP" {
				size = int(packfeed.ChunkSize) + 1
				label = "JP_ZH"
			}
			o := makeInput(t, region, size, nil)
			file, err := prepare(o, key, pub)
			if err != nil {
				t.Fatal(err)
			}
			manifest := read(t, file)
			r, err := packfeed.Verify(manifest, pub)
			if err != nil {
				t.Fatal(err)
			}
			if r.Region != region || r.Client != o.client || r.Game != o.game || r.Res != "1203" || r.Revision != 1 || r.ServerRevision != 37 || r.Diff != 0 || r.Catalog != strings.Repeat("b", 64) || filepath.Base(file) != r.Filename() {
				t.Fatal("wrong plan projected")
			}
			dir := filepath.Dir(file)
			archive := filepath.Join(o.out, "StellaSora_"+label+"_v3.0.0_Adaptive.zip")
			z, err := zip.OpenReader(archive)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			if len(z.File) != 3 {
				t.Fatal("wrong offline member count")
			}
			want := map[string][]byte{"adaptive.json": manifest}
			for name, p := range map[string]packfeed.Pack{"resources.pack": r.Resources, "runtime.pack": r.Runtime} {
				b := read(t, filepath.Join(o.input, name))
				want[name] = b
				if p.Size != int64(len(b)) || p.SHA256 != fmt.Sprintf("%x", sha256.Sum256(b)) {
					t.Fatal("wrong pack hash")
				}
				for i, hash := range p.Parts {
					chunk := read(t, filepath.Join(dir, fmt.Sprintf("%s.part%d", p.SHA256, i)))
					n := int64(i) * packfeed.ChunkSize
					if !bytes.Equal(chunk, b[n:min(n+packfeed.ChunkSize, p.Size)]) || fmt.Sprintf("%x", sha256.Sum256(chunk)) != hash {
						t.Fatal("wrong chunk")
					}
				}
			}
			for _, f := range z.File {
				src, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(src)
				src.Close()
				if err != nil || !bytes.Equal(b, want[f.Name]) {
					t.Fatalf("offline bytes differ: %s", f.Name)
				}
				delete(want, f.Name)
			}
			if len(want) != 0 {
				t.Fatal("missing offline files")
			}
			if _, err := prepare(o, key, pub); err == nil {
				t.Fatal("overwrote existing release")
			}
			o.out = filepath.Join(o.input, "dry")
			o.manifestOnly = true
			dry, err := prepare(o, key, pub)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(manifest, read(t, dry)) {
				t.Fatal("manifest-only signature differs")
			}
			if files, err := os.ReadDir(filepath.Dir(dry)); err != nil || len(files) != 1 {
				t.Fatal("unexpected parts")
			}
			if files, err := os.ReadDir(o.out); err != nil || len(files) != 1 {
				t.Fatal("unexpected ZIP")
			}
			o.out = filepath.Join(o.input, "second")
			o.revision, o.previous = 2, file
			second, err := prepare(o, key, pub)
			if err != nil {
				t.Fatal(err)
			}
			if r, err := packfeed.Verify(read(t, second), pub); err != nil || r.Revision != 2 {
				t.Fatal("invalid second release")
			}
			o.out = filepath.Join(o.input, "skip")
			o.revision = 3
			if _, err := prepare(o, key, pub); err == nil {
				t.Fatal("skipped revision")
			}
			o.revision = 2
			o.client = "3.0.0"
			if _, err := o.target(pub); err == nil {
				t.Fatal("mixed clients in chain")
			}
		})
	}
}

func TestPackfeedRejectsInvalidInput(t *testing.T) {
	key, pub := testKey(t)
	for _, kind := range []string{"missing diff", "wrong region", "wrong client", "wrong game", "bad payload", "bad runtime", "wrong key", "invalid previous", "invalid version"} {
		t.Run(kind, func(t *testing.T) {
			o := makeInput(t, "CN", 100, func(plan map[string]any) {
				switch kind {
				case "missing diff":
					delete(plan, "diff_no")
				case "wrong region":
					plan["region"] = "JP"
				case "wrong client":
					plan["client"] = "3.9.0"
				case "wrong game":
					plan["game_version"] = "3.9.0"
				case "bad payload":
					plan["files"].([]any)[0].(map[string]any)["patched_sha256"] = strings.Repeat("c", 64)
				}
			})
			public := bytes.Clone(pub)
			switch kind {
			case "bad runtime":
				fixtureZip(t, filepath.Join(o.input, "runtime.pack"), map[string][]byte{"python.exe": []byte("test")})
			case "wrong key":
				public[0] ^= 1
			case "invalid previous":
				o.revision, o.previous = 2, filepath.Join(o.input, "runtime.pack")
			case "invalid version":
				o.game = "../3.0.0"
			}
			if _, err := prepare(o, key, public); err == nil {
				t.Fatal("rejected input accepted")
			}
			if _, err := os.Stat(o.out); !os.IsNotExist(err) {
				t.Fatal("incomplete output visible")
			}
			if files, err := filepath.Glob(filepath.Join(o.input, ".packfeed-*")); err != nil || len(files) > 0 {
				t.Fatal("leftover staging directory")
			}
		})
	}
}
