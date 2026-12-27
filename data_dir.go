package noyabox

import (
	"io"
	"os"
	"path/filepath"
)

// LegacyDataDirName is also used by shortcuts created before the rename.
const LegacyDataDirName = "ss-cafe-tool"

// DefaultDataDir is shared by the launcher and its desktop shortcuts.
func DefaultDataDir(executable string) (string, error) {
	if DevBuild {
		return filepath.Dir(executable), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, ID), nil
}

// LegacyDataDir checks for a migration candidate without creating either
// directory. An existing target records the user's choice, even when empty.
func LegacyDataDir(current string) (string, error) {
	if _, err := os.Lstat(current); !os.IsNotExist(err) {
		return "", err
	}
	legacy := filepath.Join(filepath.Dir(current), LegacyDataDirName)
	info, err := os.Lstat(legacy)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || dataReparsePoint(info) {
		return "", nil
	}
	dir, err := os.Open(legacy)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if _, err := dir.Readdirnames(1); err == io.EOF {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return legacy, nil
}
