//go:build windows

// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestShellExecuteInfoStructSize(t *testing.T) {
	got := unsafe.Sizeof(shellExecuteInfo{})
	var want uintptr = 112
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 60
	}
	if got != want {
		t.Fatalf("sizeof(shellExecuteInfo) = %d, want %d", got, want)
	}
}

func TestHeadlessBiliRejectsUnsignedProgram(t *testing.T) {
	dir := writeTestBiliInstall(t)
	launched, err := biliProfile.launchGameAndWait(t.Context(), dir, nil)
	if launched || err == nil || !strings.Contains(err.Error(), "数字签名") {
		t.Fatalf("unsigned Bilibili executable result = (%v, %v)", launched, err)
	}
}

// TestHeadlessHelperChild acts as a fake game binary when invoked by
// TestLaunchGameAndWaitBlocksUntilExit.
func TestHeadlessHelperChild(t *testing.T) {
	marker := os.Getenv("SS_CAFE_HEADLESS_HELPER_MARKER")
	if marker == "" {
		return
	}
	time.Sleep(60 * time.Millisecond)
	cwd, _ := os.Getwd()
	_ = os.WriteFile(marker, []byte(cwd), 0600)
	// Exit with non-zero code to ensure a non-zero game exit after playing
	// does NOT trigger a GUI fallback relaunch.
	os.Exit(7)
}

func TestLaunchGameAndWaitBlocksUntilExit(t *testing.T) {
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), cnProfile.tag)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	fakeGame := filepath.Join(dir, cnProfile.executable)
	src, err := os.Open(selfExe)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := os.OpenFile(fakeGame, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		src.Close()
		t.Fatal(err)
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	src.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatalf("copy test binary: %v %v", copyErr, closeErr)
	}

	marker := filepath.Join(t.TempDir(), "done.txt")
	t.Setenv("SS_CAFE_HEADLESS_HELPER_MARKER", marker)

	start := time.Now()
	launched, err := cnProfile.launchGameAndWait(context.Background(), dir, []string{"-test.run=^TestHeadlessHelperChild$"})
	elapsed := time.Since(start)
	if !launched || err != nil {
		t.Fatalf("launchGameAndWait() = (%v, %v), want (true, nil)", launched, err)
	}
	if elapsed < 40*time.Millisecond {
		t.Fatalf("launchGameAndWait returned too quickly (%v); expected to wait for child exit", elapsed)
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("marker not written before launchGameAndWait returned: %v", err)
	}
	if !strings.EqualFold(filepath.Clean(string(raw)), filepath.Clean(dir)) {
		t.Fatalf("child working dir = %q, want %q", string(raw), dir)
	}
}
