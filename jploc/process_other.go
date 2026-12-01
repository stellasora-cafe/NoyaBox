//go:build !windows

package jploc

import "os"

func isReparsePoint(path string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	return info.Mode()&os.ModeSymlink != 0, nil
}
func checkStopped(dir string) error                { return checkStoppedFor(dir, "StellaSora.exe") }
func checkStoppedFor(dir, executable string) error { return nil }
