package tracker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func (tx *storageTx) sessionPath(pid int, creationTime uint64) (string, error) {
	if pid <= 0 || creationTime == 0 {
		return "", errors.New("无法确认游戏进程的启动标识，已停止读取，请重启游戏后重试")
	}
	return filepath.Join(tx.root, "account_sessions", fmt.Sprintf("%d-%d", pid, creationTime)), nil
}
func (tx *storageTx) sessionUID(pid int, creationTime uint64) (string, error) {
	base, err := tx.sessionPath(pid, creationTime)
	if err != nil {
		return "", err
	}
	var receipt migrationReceipt
	err = readDiskJSON(base+".json", &receipt)
	missing := errors.Is(err, fs.ErrNotExist)
	if !missing && (err != nil || receipt.Version != 1 || !archiveUID.MatchString(receipt.UID)) {
		return "", errors.New("无法校验本次游戏的账号标记，已停止保存")
	}
	exists, err := diskFileExists(base + ".blocked")
	if err != nil {
		return "", err
	}
	if exists {
		return "", errors.New("这次游戏启动期间已检测到账号切换，已停止保存。请完全退出并重启游戏")
	}
	return receipt.UID, nil
}
func (tx *storageTx) checkSession(pid int, id identity) error {
	if !archiveUID.MatchString(id.UID) || id.Ambiguous {
		return errors.New("无效的游戏 UID，已停止读取")
	}
	base, err := tx.sessionPath(pid, id.CreationTime)
	if err != nil {
		return err
	}
	exists, err := diskFileExists(base + ".json")
	if err != nil {
		return err
	}
	if !exists {
		// Only a verified live UID can start a new receipt and retire an orphan block.
		if e := os.Remove(base + ".blocked"); e != nil && !errors.Is(e, fs.ErrNotExist) {
			return e
		}
		b, _ := json.Marshal(migrationReceipt{1, id.UID})
		err = exclusiveDiskFile(base+".json", b)
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	previous, err := tx.sessionUID(pid, id.CreationTime)
	if err != nil {
		return err
	}
	if previous != id.UID {
		if err = exclusiveDiskFile(base+".blocked", nil); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		return fmt.Errorf("同一次游戏启动中，UID 从 %s 变为 %s，已停止保存。请完全退出并重启游戏", previous, id.UID)
	}
	return nil
}
func (tx *storageTx) checkAccountRecords(uid string, h history) error {
	if err := validateCategories(h); err != nil {
		return err
	}
	type key struct {
		cat int
		archiveFingerprint
	}
	current := map[key]bool{}
	for cat, groups := range h {
		for _, g := range groups {
			current[key{cat, groupFingerprint(g)}] = true
		}
	}
	if len(current) == 0 {
		return nil
	}
	paths := []string{}
	add := func(dir string, canonical bool) error {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if (canonical && name == legacyArchive) || (strings.HasSuffix(name, ".json") && archiveUID.MatchString(strings.TrimSuffix(name, ".json"))) {
				paths = append(paths, filepath.Join(dir, name))
			}
		}
		return nil
	}
	if err := add(tx.root, false); err != nil {
		return err
	}
	dirs, err := os.ReadDir(filepath.Join(tx.root, "accounts"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, d := range dirs {
		if !d.IsDir() || strings.Contains(d.Name(), ".deleted_") {
			continue
		}
		dir := filepath.Join(tx.root, "accounts", d.Name())
		if a, err := tx.account(d.Name()); err == nil && archiveUID.MatchString(a.UID) && hasArchiveReceipt(dir, a.UID) {
			exists, err := diskFileExists(tx.archivePath(a))
			if err != nil {
				return err
			}
			if exists {
				continue
			}
		}
		if err := add(dir, true); err != nil {
			return err
		}
	}
	for _, path := range paths {
		fail := func(err error) error {
			return fmt.Errorf("无法核验账号归档 %s，已停止操作：%w", filepath.Base(path), err)
		}
		var fields map[string]json.RawMessage
		if err := readDiskJSON(path, &fields); err != nil {
			return fail(err)
		}
		if fields == nil {
			return fail(errors.New("无效的归档"))
		}
		name := strings.TrimSuffix(filepath.Base(path), ".json")
		owner := ""
		raw, present := fields["uid"]
		if present {
			if err := json.Unmarshal(raw, &owner); err != nil {
				return fail(err)
			}
		} else if archiveUID.MatchString(name) {
			owner = name
		}
		if owner == "" && filepath.Base(path) == legacyArchive {
			continue
		}
		if !archiveUID.MatchString(owner) || (archiveUID.MatchString(name) && name != owner) {
			return fail(errors.New("归档 UID 无效或不一致"))
		}
		if owner == uid {
			continue
		}
		p, err := readArchiveFile(path, owner)
		if err != nil {
			return fail(err)
		}
		overlap := map[key]bool{}
		times := map[int64]bool{}
		for cat, groups := range p.Categories {
			for _, g := range groups {
				k := key{cat, groupFingerprint(g)}
				if current[k] {
					overlap[k] = true
					times[g.Time] = true
				}
			}
		}
		if len(overlap) >= 3 && len(times) >= 2 {
			return fmt.Errorf("UID %s 与 UID %s 存在 %d 条卡池、时间和结果完全相同的招募记录，疑似混号。已停止操作", uid, owner, len(overlap))
		}
	}
	return nil
}
