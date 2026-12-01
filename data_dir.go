package portable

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
	return filepath.Join(base, "ss-cafe-tool"), nil
}
