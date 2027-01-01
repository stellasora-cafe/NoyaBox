// SPDX-License-Identifier: MIT
// Create a disposable local replacement. Never edit GOMODCACHE or go.mod.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func copyFile(src, dst string) { b, e := os.ReadFile(src); check(e); check(os.WriteFile(dst, b, 0600)) }
func main() {
	v, err := exec.Command("go", "list", "-m", "-f", "{{.Version}} {{.Dir}}", "github.com/egoist/mygo").Output()
	check(err)
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(v)), "v1.0.0-beta.20 ")
	if !ok {
		panic("review renderer adapter before updating MyGo")
	}
	check(os.MkdirAll("build", 0700))
	out, err := os.MkdirTemp("build", "mygo-diag-")
	check(err)
	check(os.CopyFS(out, os.DirFS(dir)))
	copyFile("tools/diagnostic-overlay/mygo.txt", filepath.Join(out, "noyabox_windows.go"))
	copyFile("tools/diagnostic-overlay/device.txt", filepath.Join(out, "internal/gpu/d3d11/noyabox_windows.go"))
	check(installBands(out))
	check(installPathMasks(out))
	check(applyRendererPatch(out, "pathsingle.patch"))
	check(applyRendererPatch(out, "restore.patch"))
	copyFile("tools/diagnostic-overlay/restore_input_test.go.txt", filepath.Join(out, "ui/restore_input_test.go"))
	copyFile("go.mod", "build/renderer.mod")
	copyFile("go.sum", "build/renderer.sum")
	check(exec.Command("go", "mod", "edit", "-modfile=build/renderer.mod", "-replace=github.com/egoist/mygo=./"+filepath.ToSlash(out)).Run())
}
