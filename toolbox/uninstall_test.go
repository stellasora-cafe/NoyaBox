// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"errors"
	"hash/crc64"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestUninstallRemovesListedFilesAndPreservesUnlistedFiles(t *testing.T) {
	directory := filepath.Join(t.TempDir(), cnProfile.tag)
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	official := []byte("built game file")
	hash := strconv.FormatUint(crc64.Checksum(official, checksumTable), 10)
	game := release{profile: cnProfile, manifest: manifest{Name: cnProfile.tag, Version: "1.0.0", Basis: "full.zip", Files: []gameFile{
		{Path: "/" + cnProfile.executable, Hash: hash, Size: int64(len(official))},
		{Path: "/patched", Hash: hash, Size: int64(len(official))},
	}}}
	for name, data := range map[string][]byte{cnProfile.executable: official, "patched": []byte("local patch"), "notes.txt": []byte("notes")} {
		if err := root.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := game.installFiles(t.Context(), root, nil, &downloadRate{}, func(string, int, int) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := cnProfile.uninstall(t.Context(), root, func() bool { return true }, func(string, int, int) {}); err == nil {
		t.Fatal("uninstall accepted a running game")
	}
	for _, file := range []string{cnProfile.executable, "patched", "notes.txt", manifestName, configName} {
		if _, err := root.Stat(file); err != nil {
			t.Fatalf("running game: expected %s preserved: %v", file, err)
		}
	}
	if _, err := root.Stat(pendingName); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("running game: unexpected uninstall checkpoint: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	notRunning := func() bool { return false }
	_, err = cnProfile.uninstall(ctx, root, notRunning, func(string, int, int) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("wanted cancellation, got %v", err)
	}
	marker, err := root.ReadFile(pendingName)
	if err != nil || string(marker) != uninstallGame {
		t.Fatalf("missing uninstall checkpoint: %q %v", marker, err)
	}
	message, err := cnProfile.uninstall(t.Context(), root, notRunning, func(string, int, int) {})
	if err != nil || message != "已卸载游戏。" {
		t.Fatalf("resumed uninstall: %q %v", message, err)
	}
	for _, file := range []string{cnProfile.executable, "patched", manifestName, configName, pendingName} {
		if _, err := root.Stat(file); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("expected %s removed: %v", file, err)
		}
	}
	if note, err := root.ReadFile("notes.txt"); err != nil || string(note) != "notes" {
		t.Fatalf("unlisted file was changed: %q %v", note, err)
	}
	if err := verifyInstallResidue(root, game.Files); err != nil {
		t.Fatalf("reinstall should accept the remaining unlisted file: %v", err)
	}
	if err := root.WriteFile("patched", []byte("existing file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyInstallResidue(root, game.Files); err == nil {
		t.Fatal("reinstall could overwrite an existing file without valid game metadata")
	}
}

func TestUninstallCustomJPDirectory(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(*testing.T, *os.Root)
		allowed bool
	}{
		{name: "valid JP install", allowed: true, setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
		}},
		{name: "arbitrary directory"},
		{name: "arbitrary directory with only a checkpoint", setup: func(t *testing.T, root *os.Root) {
			if err := root.WriteFile(pendingName, []byte(uninstallGame), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "CN install", setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, cnProfile)
		}},
		{name: "missing config", setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
			if err := root.Remove(configName); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "invalid manifest", setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
			if err := root.WriteFile(manifestName, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing manifest", setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
			if err := root.Remove(manifestName); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "mismatched config with checkpoint", setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
			if err := writeMetadata(root, configName, gameConfig{Tag: cnProfile.tag, Name: cnProfile.gameName, Version: "2"}); err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile(pendingName, []byte(uninstallGame), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing config with files still present after checkpoint", setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
			if err := root.Remove(configName); err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile(pendingName, []byte(uninstallGame), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "resume metadata cleanup after game files were removed", allowed: true, setup: func(t *testing.T, root *os.Root) {
			writeRegionFixture(t, root, jpProfile)
			for _, name := range []string{jpProfile.executable, configName} {
				if err := root.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			if err := root.WriteFile(pendingName, []byte(uninstallGame), 0600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "My JP Game")
			if err := os.Mkdir(directory, 0700); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(directory)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			for _, name := range []string{jpProfile.executable, "notes.txt"} {
				if err := root.WriteFile(name, []byte("keep if not uninstalled"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.setup != nil {
				tc.setup(t, root)
			}
			_, err = jpProfile.uninstall(t.Context(), root, func() bool { return false }, func(string, int, int) {})
			if (err == nil) != tc.allowed {
				t.Fatalf("uninstall returned %v, allowed=%v", err, tc.allowed)
			}
			_, err = root.Stat(jpProfile.executable)
			if tc.allowed && !errors.Is(err, fs.ErrNotExist) || !tc.allowed && err != nil {
				t.Fatalf("unexpected game executable state: %v", err)
			}
			if tc.allowed {
				for _, name := range []string{configName, manifestName, pendingName} {
					if _, err := root.Stat(name); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("uninstall left %s behind: %v", name, err)
					}
				}
			}
			if _, err := root.Stat("notes.txt"); err != nil {
				t.Fatalf("unlisted file was removed: %v", err)
			}
		})
	}
}

func TestUninstallRejectsDriveRootAndRelativePath(t *testing.T) {
	driveRoot := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	for _, path := range []string{driveRoot, "."} {
		t.Run(path, func(t *testing.T) {
			root, err := os.OpenRoot(path)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			_, err = jpProfile.uninstall(t.Context(), root, func() bool {
				t.Fatal("unsafe path passed uninstall's directory check")
				return false
			}, func(string, int, int) {})
			if err == nil {
				t.Fatal("uninstall accepted an unsafe path")
			}
		})
	}
}
