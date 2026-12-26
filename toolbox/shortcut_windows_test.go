// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestGameShortcutTargetsLauncherAndNotifiesAfterSave(t *testing.T) {
	for _, region := range launcherRegions {
		profile := region.profile()
		t.Run(string(profile.id), func(t *testing.T) {
			root := t.TempDir()
			game := filepath.Join(root, "星塔旅人", profile.executable)
			launcher := filepath.Join(root, "尘沙工具箱", "noyabox.exe")
			for _, exe := range []string{game, launcher} {
				if err := os.Mkdir(filepath.Dir(exe), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(exe, []byte("MZ"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, profile.tag+".lnk")
			for _, tc := range []struct {
				name     string
				dataDir  string
				icon     string
				replaced bool
				wantArgs []string
			}{
				{"create", "", game, false, []string{"--launch-game", "--region=" + string(profile.id)}},
				{"replace", filepath.Join(root, "自定义 数据"), launcher, true,
					[]string{"--launch-game", "--region=" + string(profile.id), "--data-dir", filepath.Join(root, "自定义 数据")}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					if tc.replaced {
						if err := os.Remove(game); err != nil {
							t.Fatal(err)
						}
					}
					calls := 0
					err := profile.saveGameShortcut(filepath.Dir(game), path, launcher, tc.dataDir, func(saved string, replaced bool) {
						calls++
						if saved != path || replaced != tc.replaced {
							t.Fatalf("notification = (%q, %v), want (%q, %v)", saved, replaced, path, tc.replaced)
						}
						checkSavedShortcut(t, saved, launcher, tc.icon, tc.wantArgs)
					})
					if err != nil {
						t.Fatal(err)
					}
					if calls != 1 {
						t.Fatalf("notification calls = %d, want 1", calls)
					}
				})
			}
		})
	}
}

func checkSavedShortcut(t *testing.T, path, launcher, icon string, wantArgs []string) {
	t.Helper()
	err := withShellLink(func(link, persist unsafe.Pointer) error {
		file, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		if err := shortcutHRESULT("IPersistFile::Load", shortcutCall(persist, 5, uintptr(unsafe.Pointer(file)), 0)); err != nil {
			return err
		}
		buffer := make([]uint16, 1024)
		iconIndex := int32(-1)
		for _, field := range []struct {
			name   string
			method int
			want   string
		}{
			{"target", 3, launcher},
			{"working directory", 8, filepath.Dir(launcher)},
			{"arguments", 10, ""},
			{"icon", 16, icon},
		} {
			clear(buffer)
			var hr uintptr
			switch field.method {
			case 3:
				hr = shortcutCall(link, field.method, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0, 4) // SLGP_RAWPATH
			case 16:
				hr = shortcutCall(link, field.method, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), uintptr(unsafe.Pointer(&iconIndex)))
			default:
				hr = shortcutCall(link, field.method, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
			}
			if err := shortcutHRESULT(field.name, hr); err != nil {
				return err
			}
			got := windows.UTF16ToString(buffer)
			if field.method == 10 {
				// CommandLineToArgvW gives special treatment to argv[0].
				parsed, err := windows.DecomposeCommandLine("launcher.exe " + got)
				if err != nil || !slices.Equal(parsed[1:], wantArgs) {
					t.Errorf("arguments = %q (%v), want %q", got, err, wantArgs)
				}
			} else if got != field.want {
				t.Errorf("%s = %q, want %q", field.name, got, field.want)
			}
		}
		if iconIndex != 0 {
			t.Errorf("icon index = %d, want 0", iconIndex)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
