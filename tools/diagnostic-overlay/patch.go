// SPDX-License-Identifier: MIT
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Apply reviewed, version-specific unified diffs only to the disposable
// module copy. No repository, index, network access or shell is required.
func applyRendererPatch(dir, name string) error {
	patch, err := os.ReadFile(filepath.Join("tools", "diagnostic-overlay", name))
	if err != nil {
		return err
	}
	return applyInModule(dir, name, patch)
}

func applyInModule(dir, name string, patch []byte) error {
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	// When git discovers a parent checkout it silently skips paths that
	// don't start with this subdirectory's prefix and reports success.
	// Treat the scratch module itself as the patch root, including on CI.
	cmd := exec.Command("git", "-c", "core.autocrlf=false", "apply", "--whitespace=nowarn", "-")
	cmd.Dir = root
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		switch strings.ToUpper(key) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_CEILING_DIRECTORIES":
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	cmd.Env = append(cmd.Env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(root))
	cmd.Stdin = bytes.NewReader(bytes.ReplaceAll(patch, []byte("\r\n"), []byte("\n")))
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("review MyGo adapter %s: %w: %s", name, err, output)
	}
	return nil
}

func installBands(dir string) error {
	// Only the comparison test imports the reference rasterizer. Neither
	// its code nor its test data are linked into any application binary.
	ref := filepath.Join(dir, "internal", "vecbase")
	if err := os.Mkdir(ref, 0700); err != nil {
		return err
	}
	src := filepath.Join(dir, "internal", "vec")
	copyFile(filepath.Join(src, "vec.go"), filepath.Join(ref, "vec.go"))
	if err := applyRendererPatch(dir, "bands.patch"); err != nil {
		return err
	}
	copyFile("tools/diagnostic-overlay/band_test.go.txt", filepath.Join(src, "noyabox_bands_test.go"))
	return nil
}
