// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchesInstallLocation(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "尘沙工具箱 NoyaBox")
	exe := filepath.Join(dir, "NoyaBox.exe")
	for _, tc := range []struct {
		executable, location string
		want                 bool
	}{
		{exe, dir, true},
		{strings.ToLower(exe), dir + `\`, true},
		{filepath.Join(dir, "NoyaBox-portable.exe"), dir, false},
		{filepath.Join(root, "Portable", "NoyaBox.exe"), dir, false},
		{exe, "", false},
		{"NoyaBox.exe", ".", false},
		{exe, exe, false},
	} {
		if got := matchesInstallLocation(tc.executable, tc.location); got != tc.want {
			t.Errorf("matchesInstallLocation(%q, %q) = %v, want %v", tc.executable, tc.location, got, tc.want)
		}
	}
}
