// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"golang.org/x/sys/windows"
)

func windowsEscapeForTest(s string) string { return windows.EscapeArg(s) }

func TestSteamLifecycle(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "game")
	cachedSteamImage(t, root)
	otherPath := filepath.Join(root, "userdata", "1", "config", "shortcuts.vdf")
	otherData := []byte("other account")
	steamFixtureFile(t, otherPath, otherData)
	steamFixtureFile(t, filepath.Join(root, "config", "loginusers.vdf"), []byte(`"users" { "76561197960265729" { "MostRecent" "1" } }`))
	config := filepath.Join(root, "userdata", "2", "config")
	path := filepath.Join(config, "shortcuts.vdf")
	jpDir := filepath.Join(root, "game-jp")
	before, _, _, err := shortcutData(nil, jpProfile, jpDir, "")
	if err != nil {
		t.Fatal(err)
	}
	before, crcID, _, err := shortcutData(before, cnProfile, dir, "-original")
	if err != nil {
		t.Fatal(err)
	}
	const appID = 1234
	autoID := binary.LittleEndian.AppendUint32([]byte("\x02appid\x00"), crcID)
	customID := binary.LittleEndian.AppendUint32([]byte("\x02appid\x00"), appID)
	before = bytes.Replace(before, autoID, customID, 1)
	steamFixtureFile(t, path, before)
	after, _, _, err := shortcutData(before, jpProfile, jpDir, "-updated")
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	running := true
	exited := func() (bool, error) { return !running, nil }
	invoke := func(exe string, args ...string) error {
		if exe != filepath.Join(root, "steam.exe") {
			t.Fatal(exe)
		}
		calls = append(calls, args...)
		if len(args) > 0 && args[0] == "-shutdown" {
			running = false
			steamFixtureFile(t, path, after)
		}
		return nil
	}
	launch := func(register bool) {
		t.Helper()
		_, err := cnProfile.runSteam(context.Background(), root, root, dir, []string{"two words"}, register, func(string, int, int) {}, 2, exited, invoke)
		if err != nil {
			t.Fatal(err)
		}
	}
	customArtwork, err := os.ReadFile(filepath.Join(root, "stella-background"))
	if err != nil {
		t.Fatal(err)
	}
	customPath := filepath.Join(config, "grid", "1234.png")
	steamFixtureFile(t, customPath, customArtwork)
	launch(false)
	want, _, _, err := shortcutData(after, cnProfile, dir, "--data-dir "+windowsEscapeForTest(root))
	if err != nil {
		t.Fatal(err)
	}
	uri := "steam://rungameid/" + strconv.FormatUint(0x000004d202000000, 10)
	if !slices.Equal(calls, []string{"-shutdown", uri}) {
		t.Fatal(calls)
	}
	for p, expected := range map[string][]byte{path: want, path + ".bak": after, otherPath: otherData, customPath: customArtwork} {
		data, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(data, expected) {
			t.Fatal(p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(config, "grid", "1234p.png")); err != nil {
		t.Fatal("missing artwork was not generated", err)
	}
	calls = nil
	running = true
	launch(false)
	if !slices.Equal(calls, []string{uri}) {
		t.Fatal(calls)
	}
	calls = nil
	launch(true)
	if len(calls) != 0 {
		t.Fatal(calls)
	}
	refreshed, err := os.ReadFile(customPath)
	if err != nil {
		t.Fatal(err)
	}
	artwork, err := png.DecodeConfig(bytes.NewReader(refreshed))
	if err != nil || artwork.Width != 920 || artwork.Height != 430 {
		t.Fatal("explicit registration did not refresh custom artwork", artwork, err)
	}
}

func TestSteamRestoresClientAfterInterruptedShutdown(t *testing.T) {
	pollErr := errors.New("process polling failed")
	for _, wantErr := range []error{context.Canceled, pollErr} {
		t.Run(wantErr.Error(), func(t *testing.T) {
			root := t.TempDir()
			config := filepath.Join(root, "userdata", "1", "config")
			if err := os.MkdirAll(config, 0755); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls [][]string
			var polls int
			exited := func() (bool, error) {
				if len(calls) == 0 {
					return false, nil
				}
				polls++
				if polls == 1 {
					if wantErr == context.Canceled {
						cancel()
						return false, nil
					}
					return false, wantErr
				}
				if polls == 2 && wantErr == pollErr {
					return false, pollErr
				}
				return polls == 3, nil
			}
			invoke := func(exe string, args ...string) error {
				if exe != filepath.Join(root, "steam.exe") || (len(args) == 0 && polls != 3) {
					t.Fatalf("unexpected invocation %q %v after %d polls", exe, args, polls)
				}
				calls = append(calls, args)
				return nil
			}
			_, err := cnProfile.runSteam(ctx, root, root, filepath.Join(root, "game"), nil, false, func(string, int, int) {}, 0, exited, invoke)
			if !errors.Is(err, wantErr) || len(calls) != 2 || !slices.Equal(calls[0], []string{"-shutdown"}) || len(calls[1]) != 0 {
				t.Fatalf("Steam calls = %v, error = %v", calls, err)
			}
			entries, err := os.ReadDir(config)
			if err != nil || len(entries) != 0 {
				t.Fatal("interrupted update modified the Steam library", entries, err)
			}
		})
	}
}
