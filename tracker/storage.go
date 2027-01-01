package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type store struct {
	root string
	gate chan struct{}
}
type storageTx struct {
	ctx context.Context
	*store
	state accountIndex
}
type archiveSnapshot struct {
	AccountKey, UID, Path string
	Categories            history
	Groups                []historyGroup
	revision              archiveRevision
}

var storageGates sync.Map

func openStore(ctx context.Context, root string) (*store, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("缺少数据目录")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0755); err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	key := root
	if runtime.GOOS == "windows" {
		key = strings.ToLower(root)
	}
	gate, _ := storageGates.LoadOrStore(key, make(chan struct{}, 1))
	s := &store{root, gate.(chan struct{})}
	err = s.transaction(ctx, func(tx *storageTx) error {
		if err := tx.repairAccounts(); err != nil {
			return err
		}
		return tx.disableUploadPreferences()
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *store) transaction(ctx context.Context, fn func(*storageTx) error) error {
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-wait.Done():
		return wait.Err()
	}
	file, err := os.OpenFile(filepath.Join(s.root, ".storage.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	for {
		if err = wait.Err(); err != nil {
			return err
		}
		locked, err := tryStorageLock(file)
		if err != nil {
			return err
		}
		if locked {
			break
		}
		select {
		case <-time.After(25 * time.Millisecond):
		case <-wait.Done():
			return wait.Err()
		}
	}
	defer unlockStorageFile(file)
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		if _, err = file.WriteAt([]byte{0}, 0); err != nil {
			return err
		}
	}
	tx := &storageTx{store: s, ctx: ctx}
	if err = tx.loadAccounts(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return fn(tx)
}

func readDiskJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return decodeDiskJSON(b, v)
}

func decodeDiskJSON(b []byte, v any) error {
	return json.Unmarshal(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}), v)
}

func encodeDiskJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	// Legacy Windows exports use text-mode CRLF, including the JSON goldens.
	return bytes.ReplaceAll(bytes.TrimSuffix(b.Bytes(), []byte("\n")), []byte("\n"), []byte("\r\n")), nil
}

func writeDiskJSON(path string, v any) error {
	b, err := encodeDiskJSON(v)
	if err != nil {
		return err
	}
	return writeDiskFile(path, b)
}

type diskUpdate struct {
	path string
	data []byte
}

// Replace related files under the storage lock. If an individual rename fails,
// restore the original bytes of each file already replaced.
func replaceDiskFiles(updates []diskUpdate) error {
	type previousFile struct {
		data   []byte
		exists bool
	}
	old := make([]previousFile, len(updates))
	for i, update := range updates {
		b, err := os.ReadFile(update.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		old[i] = previousFile{b, err == nil}
	}
	for i, update := range updates {
		if err := writeDiskFile(update.path, update.data); err != nil {
			for j := i - 1; j >= 0; j-- {
				if old[j].exists {
					err = errors.Join(err, writeDiskFile(updates[j].path, old[j].data))
				} else {
					err = errors.Join(err, os.Remove(updates[j].path))
				}
			}
			return err
		}
	}
	return nil
}
func writeDiskFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".archive-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func exclusiveDiskFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
func diskFileExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s 不是普通文件", path)
	}
	return true, nil
}
func latestDiskFiles(dir, pattern string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type candidate struct {
		name  string
		mtime time.Time
	}
	var matches []candidate
	for _, e := range entries {
		match, _ := filepath.Match(pattern, e.Name())
		if !match || e.IsDir() || e.Name() == legacyArchive {
			continue
		}
		i, err := e.Info()
		if err != nil {
			return nil, err
		}
		matches = append(matches, candidate{e.Name(), i.ModTime()})
	}
	slices.SortFunc(matches, func(a, b candidate) int {
		if order := b.mtime.Compare(a.mtime); order != 0 {
			return order
		}
		return strings.Compare(b.name, a.name)
	})
	var paths []string
	for _, m := range matches {
		paths = append(paths, filepath.Join(dir, m.name))
	}
	return paths, nil
}

func (tx *storageTx) commitCapture(pid int, id identity, data history) (CaptureResult, error) {
	var out CaptureResult
	if err := tx.disableUploadPreferences(); err != nil {
		return out, err
	}
	if err := tx.checkSession(pid, id); err != nil {
		return out, err
	}
	if err := tx.minimizeDraws(data); err != nil {
		return out, err
	}
	if err := tx.checkAccountRecords(id.UID, data); err != nil {
		return out, err
	}
	a, err := tx.adoptUID(id.UID)
	if err != nil {
		return out, err
	}
	old, err := tx.readOwned(a, id.UID)
	if err != nil {
		return out, err
	}
	merged := mergeGachaCategories(old.Categories, data)
	if err = tx.checkAccountRecords(id.UID, merged); err != nil {
		return out, err
	}
	if err = tx.checkSession(pid, id); err != nil {
		return out, err
	}
	if err = tx.saveUIDField(a.Key, id.Field); err != nil {
		return out, err
	}
	if _, err = writeArchiveExport(tx.accountDir(a.Key), id.UID, merged); err != nil {
		return out, err
	}
	if err = tx.writeArchive(a, id.UID, merged); err != nil {
		return out, err
	}
	_, pulls := archiveCounts(merged)
	return CaptureResult{UID: id.UID, Pulls: pulls, Warnings: []string{}}, nil
}
