package noyabox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultDataDir(t *testing.T) {
	base, bin := t.TempDir(), t.TempDir()
	t.Setenv("APPDATA", base)
	current := filepath.Join(base, "noyabox")
	legacy := filepath.Join(base, "ss-cafe-tool")
	check := func(want string) {
		t.Helper()
		if DevBuild {
			want = bin
		}
		got, err := DefaultDataDir(filepath.Join(bin, "noyabox.exe"))
		if err != nil || got != want {
			t.Fatalf("DefaultDataDir = %q, %v, want %q", got, err, want)
		}
	}
	check(current)
	if err := os.MkdirAll(filepath.Join(legacy, "tracker"), 0700); err != nil {
		t.Fatal(err)
	}
	check(current)
	if err := os.Mkdir(current, 0700); err != nil {
		t.Fatal(err)
	}
	check(current)
	if _, err := os.Stat(filepath.Join(legacy, "tracker")); err != nil {
		t.Fatal("legacy tracker moved or removed", err)
	}
}
