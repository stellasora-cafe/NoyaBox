package noyabox

import (
	"os"
	"path/filepath"
)

// DefaultDataDir is shared by the launcher and its desktop shortcuts.
func DefaultDataDir(executable string) (string, error) {
	if DevBuild {
		return filepath.Dir(executable), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	// Only fall back when the new path is absent. Never silently switch
	// profiles when a directory is inaccessible.
	current := filepath.Join(base, ID)
	if _, err := os.Stat(current); !os.IsNotExist(err) {
		return current, err
	}
	legacy := filepath.Join(base, "ss-cafe-tool")
	info, err := os.Stat(legacy)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err == nil && info.IsDir() {
		return legacy, nil
	}
	return current, nil
}
