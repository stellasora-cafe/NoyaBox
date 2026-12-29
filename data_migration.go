package noyabox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrLegacyCleanup means the verified new profile is ready to use, but some
// original files could not be safely removed. Do not retry the migration.
var ErrLegacyCleanup = errors.New("已迁移档案，但未能完全清理旧目录")

// MigrateDataDir leaves the source untouched until the verified copy is
// published. After that point only unchanged snapshot entries are removed.
func MigrateDataDir(ctx context.Context, legacy, current string) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	legacy, current = filepath.Clean(legacy), filepath.Clean(current)
	if !filepath.IsAbs(legacy) || !filepath.IsAbs(current) || filepath.Dir(legacy) != filepath.Dir(current) ||
		filepath.Base(legacy) != LegacyDataDirName || filepath.Base(current) != ID {
		return fs.ErrInvalid
	}
	parent, err := os.OpenRoot(filepath.Dir(current))
	if err != nil {
		return err
	}
	defer parent.Close()
	if _, err := parent.Lstat(ID); err == nil {
		return fs.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	info, err := parent.Lstat(LegacyDataDirName)
	if err != nil {
		return err
	}
	if !info.IsDir() || dataReparsePoint(info) {
		return fs.ErrInvalid
	}
	src, err := parent.OpenRoot(LegacyDataDirName)
	if err != nil {
		return err
	}
	defer src.Close()
	stage, err := os.MkdirTemp(filepath.Dir(current), ".noyabox-migrate-")
	if err != nil {
		return err
	}
	stageName := filepath.Base(stage)
	stageInfo, err := parent.Lstat(stageName)
	if err != nil {
		return err
	}
	defer func() {
		if stageName != "" && sameMigrationDir(parent, stageName, stageInfo) {
			err = errors.Join(err, parent.RemoveAll(stageName))
		}
	}()
	dst, err := parent.OpenRoot(stageName)
	if err != nil {
		return err
	}
	entries, err := stageMigration(ctx, src, dst)
	if err == nil {
		err = verifyMigration(ctx, src, entries, false)
	}
	if err == nil {
		err = verifyMigration(ctx, dst, entries, true)
	}
	if err = errors.Join(err, dst.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !os.SameFile(info, entries[0].info) || !sameMigrationDir(parent, LegacyDataDirName, info) ||
		!sameMigrationDir(parent, stageName, stageInfo) {
		return fs.ErrInvalid
	}
	if err := publishDataDir(stage, current); err != nil {
		return err
	}
	stageName = ""
	// Never walk the directory again to decide what to delete. In particular,
	// a new file makes the non-recursive removal of its parent fail safely.
	var first error
	for i := len(entries) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: %v", ErrLegacyCleanup, err)
		}
		e := entries[i]
		if err := removeMigrationEntry(ctx, parent, e); err != nil && first == nil {
			first = fmt.Errorf("%w: %s: %v", ErrLegacyCleanup, e.name, err)
		}
	}
	return first
}

func sameMigrationDir(parent *os.Root, name string, original fs.FileInfo) bool {
	info, err := parent.Lstat(name)
	return err == nil && info.IsDir() && !dataReparsePoint(info) && os.SameFile(info, original)
}

type migrationEntry struct {
	name string
	info fs.FileInfo
	sum  [sha256.Size]byte
}

func stageMigration(ctx context.Context, src, dst *os.Root) ([]migrationEntry, error) {
	var entries []migrationEntry
	err := fs.WalkDir(src.FS(), ".", func(name string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Root.Lstat captures the file ID now, including on Windows.
		info, err := src.Lstat(name)
		if err != nil {
			return err
		}
		if dataReparsePoint(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return fmt.Errorf("无法迁移链接或特殊文件 %q", name)
		}
		e := migrationEntry{name: name, info: info}
		if info.IsDir() {
			if skipMigrationEntry(name) {
				return fs.ErrInvalid
			}
			if name != "." {
				err = dst.Mkdir(name, 0700)
			}
		} else {
			err = e.copy(ctx, src, dst)
		}
		entries = append(entries, e)
		return err
	})
	return entries, err
}

// WalkDir's deterministic order also detects additions and removals. Read
// both trees back from disk, including old files excluded from the new copy.
func verifyMigration(ctx context.Context, root *os.Root, entries []migrationEntry, staged bool) error {
	next := func() {
		for staged && len(entries) > 0 && skipMigrationEntry(entries[0].name) {
			entries = entries[1:]
		}
	}
	err := fs.WalkDir(root.FS(), ".", func(name string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		next()
		if len(entries) == 0 || entries[0].name != name {
			return fmt.Errorf("迁移时目录内容发生变化 %q", name)
		}
		e := entries[0]
		entries = entries[1:]
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if dataReparsePoint(info) || info.Mode().Type() != e.info.Mode().Type() || (!staged && !os.SameFile(e.info, info)) {
			return fs.ErrInvalid
		}
		if info.IsDir() {
			return nil
		}
		f, err := root.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		if staged {
			e.info = info
		}
		return e.verify(ctx, f)
	})
	if err != nil {
		return err
	}
	next()
	if len(entries) != 0 {
		return fmt.Errorf("迁移时文件缺失 %q", entries[0].name)
	}
	return nil
}

func skipMigrationEntry(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case ".stella-instance-state", "noyabox-consent.txt", "noyabox-diagnostic-consent", "noyabox-diagnostic-choice.json", "noyabox-diagnostic-settings.json", "noyabox-events.json", "noyabox-reports.bin", "noyabox-hardware-counted", "camp-consent.txt", "camp/authorization.dat":
		return true
	}
	return strings.HasPrefix(name, "camp/.new-")
}

func (e *migrationEntry) copy(ctx context.Context, src, dst *os.Root) error {
	in, err := src.Open(e.name)
	if err != nil {
		return err
	}
	defer in.Close()
	// Consent, the previous instance and OAuth state are never copied. Record
	// their fingerprints too so a concurrent login cannot be discarded.
	if skipMigrationEntry(e.name) {
		e.sum, err = e.digest(ctx, in, nil)
		return err
	}
	out, err := dst.OpenFile(e.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	e.sum, err = e.digest(ctx, in, out)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	// The tracker uses modification times to pick the latest local archive.
	return dst.Chtimes(e.name, e.info.ModTime(), e.info.ModTime())
}

func (e migrationEntry) digest(ctx context.Context, f *os.File, out io.Writer) (sum [sha256.Size]byte, err error) {
	if err := checkDataFile(f); err != nil {
		return sum, err
	}
	info, err := f.Stat()
	if err != nil {
		return sum, err
	}
	if !os.SameFile(info, e.info) || !info.ModTime().Equal(e.info.ModTime()) || info.Size() != e.info.Size() {
		return sum, fmt.Errorf("迁移时文件发生变化 %q", e.name)
	}
	h := sha256.New()
	if out == nil {
		out = h
	} else {
		out = io.MultiWriter(h, out)
	}
	n, err := io.Copy(out, migrationReader{ctx, f})
	if err == nil && n != info.Size() {
		err = io.ErrUnexpectedEOF
	}
	h.Sum(sum[:0])
	return sum, err
}

func (e migrationEntry) verify(ctx context.Context, f *os.File) error {
	sum, err := e.digest(ctx, f, nil)
	if err == nil && sum != e.sum {
		return fmt.Errorf("迁移时文件校验失败 %q", e.name)
	}
	return err
}

type migrationReader struct {
	ctx context.Context
	src io.Reader
}

func (r migrationReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}
