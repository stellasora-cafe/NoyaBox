// SPDX-License-Identifier: MIT
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPatchInsideCheckout(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	t.Setenv("GIT_WORK_TREE", root)
	dir := filepath.Join(root, "scratch")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{root, dir} {
		if err := os.WriteFile(filepath.Join(d, "sample"), []byte("before\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const patch = "--- a/sample\r\n+++ b/sample\r\n@@ -1 +1 @@\r\n-before\r\n+after\r\n"
	if err := applyInModule(dir, "test", []byte(patch)); err != nil {
		t.Fatal(err)
	}
	for d, want := range map[string]string{root: "before\n", dir: "after\n"} {
		if data, err := os.ReadFile(filepath.Join(d, "sample")); err != nil || string(data) != want {
			t.Fatalf("patch applied at wrong level: %s = %q, %v", d, data, err)
		}
	}
	if err := applyInModule(dir, "test", []byte(patch)); err == nil {
		t.Fatal("stale patch succeeded")
	}
}
