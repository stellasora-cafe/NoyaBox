// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/stellasora-cafe/noyabox"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\NoyaBox`

func installedToolbox() bool {
	exe, err := os.Executable()
	if err != nil || noyabox.DevBuild || !strings.EqualFold(filepath.Base(exe), "NoyaBox.exe") {
		return false
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer key.Close()
	dir, _, err := key.GetStringValue("InstallLocation")
	return err == nil && matchesInstallLocation(exe, dir)
}

func syncInstalledVersion(version string) {
	if !installedToolbox() {
		return
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer key.Close()
	if old, _, _ := key.GetStringValue("DisplayVersion"); old != version {
		_ = key.SetStringValue("DisplayVersion", version)
	}
}

// In contrast to os.Rename, MoveFile refuses to overwrite a previous backup.
func moveUpdateFile(src, dst string) error {
	a, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFile(a, b)
}

func matchesInstallLocation(exe, dir string) bool {
	return filepath.IsAbs(dir) && strings.EqualFold(filepath.Clean(exe), filepath.Join(dir, "NoyaBox.exe"))
}
