//go:build !windows

package noyabox

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func dataReparsePoint(info fs.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}

func checkDataFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return &os.PathError{Op: "migrate", Path: f.Name(), Err: fs.ErrInvalid}
	}
	return nil
}

func removeMigrationEntry(ctx context.Context, parent *os.Root, e migrationEntry) error {
	name := filepath.Join(LegacyDataDirName, e.name)
	// Root constrains symlinks to its subtree, but cleanup must also reject
	// links to a different place inside that subtree.
	for dir, leaf, ok := strings.Cut(name, "/"); ok; dir, leaf, ok = strings.Cut(name, "/") {
		before, err := parent.Lstat(dir)
		if err != nil {
			return err
		}
		if !before.IsDir() || dataReparsePoint(before) {
			return fs.ErrInvalid
		}
		parent, err = parent.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer parent.Close()
		if !sameMigrationDir(parent, ".", before) {
			return fs.ErrInvalid
		}
		name = leaf
	}
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if dataReparsePoint(info) || !os.SameFile(info, e.info) {
		return fs.ErrInvalid
	}
	if !info.IsDir() {
		f, err := parent.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := e.verify(ctx, f); err != nil {
			return err
		}
	}
	return parent.Remove(name)
}

func publishDataDir(stage, current string) error {
	return os.Rename(stage, current)
}
