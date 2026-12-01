//go:build devbuild

package portable

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

const DevBuild = true

//go:embed build/engine/StellaSoraEngine.exe build/engine/assets/*/*.png
var bundle embed.FS

// Prepare expands the packaged engine in a private directory for this session.
func Prepare() (func(), error) {
	files, err := fs.Sub(bundle, "build/engine")
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "ss-cafe-tool-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	if err := os.CopyFS(dir, files); err != nil {
		cleanup()
		return nil, err
	}
	for name, relative := range map[string]string{
		"SS_CAFE_TRACKER_ENGINE": "StellaSoraEngine.exe",
		"SS_CAFE_TRACKER_ASSETS": "assets",
	} {
		if err := os.Setenv(name, filepath.Join(dir, relative)); err != nil {
			cleanup()
			return nil, err
		}
	}
	return cleanup, nil
}
