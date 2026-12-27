// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellasora-cafe/noyabox/internal/publisher"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPublisherKey(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	path, err := publisher.KeyPath(publisher.Toolbox)
	if err != nil || path != filepath.Join(root, "StellaSoraCafe", "Publisher", "noyabox-ed25519.dpapi") {
		t.Fatalf("unexpected temporary key path %q (%v)", path, err)
	}
	var stdout bytes.Buffer
	if err := run(true, "", &stdout); err != nil {
		t.Fatal(err)
	}
	key, err := publisher.LoadKey(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	want := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) + "\n"
	if stdout.String() != want {
		t.Fatal("init must print just the base64 public key")
	}
	blob := readFile(t, path)
	if bytes.Contains(blob, key.Seed()) {
		t.Fatal("stored plaintext signing seed")
	}
	stdout.Reset()
	if err := run(true, "", &stdout); err != nil || stdout.String() != want {
		t.Fatalf("idempotent init: %v", err)
	}
	tmp := filepath.Join(root, "second.dpapi")
	writeFile(t, tmp, []byte("replacement"))
	if err := publisher.MoveNew(tmp, path); err == nil || !bytes.Equal(blob, readFile(t, path)) {
		t.Fatal("initialization replaced an existing key")
	}
	broken := []byte("broken")
	writeFile(t, path, broken)
	if _, err := publisher.InitKey(path); err == nil || !bytes.Equal(broken, readFile(t, path)) {
		t.Fatal("damaged key must be preserved")
	}
}

func TestPrepareSignedRelease(t *testing.T) {
	build := t.TempDir()
	path := filepath.Join(build, "fixture.dpapi")
	pub, err := publisher.InitKey(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"v1.0.0", "v1.0.1"} {
		t.Run(tag, func(t *testing.T) {
			portable := "NoyaBox-" + tag + ".exe"
			setup := "NoyaBox-Setup-" + tag + ".exe"
			body := []byte("temporary test game launcher " + tag)
			installer := []byte("temporary test installer " + tag)
			writeFile(t, filepath.Join(build, portable), body)
			writeFile(t, filepath.Join(build, setup), installer)
			dir, err := prepare(build, tag, path, pub)
			if err != nil {
				t.Fatal(err)
			}
			if dir != filepath.Join(build, "updatefeed-"+tag) {
				t.Fatalf("unexpected output %q", dir)
			}
			index := filepath.Join(dir, "toolbox", "latest.json")
			data := readFile(t, index)
			var feed manifest
			if err := json.Unmarshal(data, &feed); err != nil {
				t.Fatal(err)
			}
			r := feed.NoyaBox
			if feed.Tag != "v2.3.2" || r.Tag != tag ||
				r.Size != int64(len(body)) || r.SHA256 != fmt.Sprintf("%x", sha256.Sum256(body)) ||
				r.DownloadURL != "https://assets-nova-cn.stellasora.cafe/packages/"+portable ||
				r.InstallerURL != "https://assets-nova-cn.stellasora.cafe/packages/"+setup {
				t.Fatal("release fields do not match the staged build")
			}
			if err := r.Verify(pub); err != nil {
				t.Fatal(err)
			}
			r.Size++
			if err := r.Verify(pub); err == nil {
				t.Fatal("accepted changed release fields")
			}
			files := map[string][]byte{portable: body, setup: installer}
			if tag == "v1.0.0" {
				files["ss-cafe-tool-v2.3.2.exe"] = body
			}
			packages := filepath.Join(dir, "packages")
			entries, err := os.ReadDir(packages)
			if err != nil || len(entries) != len(files) {
				t.Fatalf("wrong files staged: %v %v", entries, err)
			}
			sums := string(readFile(t, filepath.Join(dir, "SHA256SUMS")))
			if strings.Count(sums, "\n") != len(files) {
				t.Fatal("unexpected checksum count")
			}
			for name, contents := range files {
				line := fmt.Sprintf("%x  packages/%s\n", sha256.Sum256(contents), name)
				if !bytes.Equal(readFile(t, filepath.Join(packages, name)), contents) || !strings.Contains(sums, line) {
					t.Errorf("wrong bytes or checksum for %s", name)
				}
			}
			writeFile(t, filepath.Join(build, portable), []byte("rebuilt"))
			if _, err := prepare(build, tag, path, pub); err == nil ||
				!bytes.Equal(readFile(t, index), data) ||
				!bytes.Equal(readFile(t, filepath.Join(packages, portable)), body) {
				t.Fatal("replaced previous release")
			}
		})
	}
}

func TestPrepareRejectsIncompleteRelease(t *testing.T) {
	build := t.TempDir()
	path := filepath.Join(build, "fixture.dpapi")
	pub, err := publisher.InitKey(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"v1.0.00", "../v1.0.0", "1.0.0", "v1.0.0-beta.1"} {
		if _, err := prepare(build, tag, path, pub); err == nil || !strings.Contains(err.Error(), "vX.Y.Z") {
			t.Fatalf("did not reject %q as a bad version", tag)
		}
	}
	writeFile(t, filepath.Join(build, "NoyaBox-v1.0.0.exe"), []byte("portable"))
	if _, err := prepare(build, firstTag, path, pub); err == nil {
		t.Fatal("accepted missing installer")
	}
	setup := filepath.Join(build, "NoyaBox-Setup-v1.0.0.exe")
	writeFile(t, setup, nil)
	if _, err := prepare(build, firstTag, path, pub); err == nil {
		t.Fatal("accepted empty installer")
	}
	writeFile(t, setup, []byte("setup"))
	other := bytes.Clone(pub)
	other[0] ^= 1
	if _, err := prepare(build, firstTag, path, other); err == nil {
		t.Fatal("accepted mismatched key")
	}
	if _, err := os.Stat(filepath.Join(build, "updatefeed-"+firstTag)); !os.IsNotExist(err) {
		t.Fatal("exposed incomplete release")
	}
	if pending, err := filepath.Glob(filepath.Join(build, ".updatefeed-*")); err != nil || len(pending) > 0 {
		t.Fatalf("temporary output left behind: %v (%v)", pending, err)
	}
}
