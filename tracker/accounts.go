package tracker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type diskAccount struct {
	Key  string `json:"key"`
	UID  string `json:"uid"`
	Name string `json:"name"`
}

// Missing optional names and UIDs are valid in older indexes. Explicit null
// or a non-string value signals a damaged field.
func (a *diskAccount) UnmarshalJSON(data []byte) error {
	fields := struct{ Key, UID, Name *string }{&a.Key, &a.UID, &a.Name}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields.Key == nil || fields.UID == nil || fields.Name == nil {
		return errors.New("账号索引字段必须是字符串")
	}
	return nil
}

type accountIndex struct {
	Active   string        `json:"active"`
	Accounts []diskAccount `json:"accounts"`
}

var archiveUID = regexp.MustCompile("^[0-9]{5,15}$")
var badAccountChars = regexp.MustCompile("[^0-9A-Za-z_-]")
var uidFieldPattern = regexp.MustCompile("^[A-Za-z0-9_]{1,32}$")

func normalizeAccountKey(value string) string {
	s := badAccountChars.ReplaceAllString(strings.TrimSpace(value), "_")
	if s == "" {
		return "default"
	}
	return s[:min(64, len(s))]
}
func (tx *storageTx) accountDir(key string) string {
	return filepath.Join(tx.root, "accounts", normalizeAccountKey(key))
}
func (tx *storageTx) account(key string) (diskAccount, error) {
	if key == "" {
		key = tx.state.Active
	}
	for _, a := range tx.state.Accounts {
		if a.Key == key {
			return a, nil
		}
	}
	return diskAccount{}, errors.New("账号不存在")
}
func (tx *storageTx) findUID(uid string) (diskAccount, bool) {
	if uid != "" {
		for _, a := range tx.state.Accounts {
			if a.UID == uid {
				return a, true
			}
		}
	}
	return diskAccount{}, false
}
func (tx *storageTx) saveAccounts(state accountIndex) error {
	if err := writeDiskJSON(filepath.Join(tx.root, "accounts.json"), state); err != nil {
		return err
	}
	tx.state = state
	return nil
}
func (tx *storageTx) loadAccounts() error {
	path := filepath.Join(tx.root, "accounts.json")
	var state accountIndex
	err := readDiskJSON(path, &state)
	if err == nil {
		seen := map[string]bool{}
		for _, row := range state.Accounts {
			if row.Key == "" || row.Key != normalizeAccountKey(row.Key) || seen[row.Key] ||
				(row.UID != "" && !archiveUID.MatchString(row.UID)) {
				return errors.New("账号索引中存在无效或重复的账号")
			}
			seen[row.Key] = true
		}
		if !seen[state.Active] {
			return errors.New("账号索引中缺少当前账号")
		}
		tx.state = state
		return os.MkdirAll(tx.accountDir(state.Active), 0755)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	files, err := latestDiskFiles(tx.root, "*.json")
	if err != nil {
		return err
	}
	for _, file := range files {
		uid := strings.TrimSuffix(filepath.Base(file), ".json")
		if !archiveUID.MatchString(uid) {
			continue
		}
		if _, err := readArchiveFile(file, uid); err == nil {
			state.Accounts = append(state.Accounts, diskAccount{Key: uid, UID: uid})
		}
	}
	legacy := filepath.Join(tx.root, legacyArchive)
	if present, err := diskFileExists(legacy); err != nil {
		return err
	} else if present {
		var owner struct{ UID string }
		_ = readDiskJSON(legacy, &owner)
		if !archiveUID.MatchString(owner.UID) {
			owner.UID = ""
		}
		key := normalizeAccountKey(owner.UID)
		if !slices.ContainsFunc(state.Accounts, func(a diskAccount) bool { return a.Key == key }) {
			state.Accounts = append(state.Accounts, diskAccount{Key: key, UID: owner.UID})
		}
		files := []string{legacy}
		if owner.UID != "" {
			files = append(files, filepath.Join(tx.root, owner.UID+".json"))
		}
		for _, src := range files {
			b, err := os.ReadFile(src)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if err = exclusiveDiskFile(filepath.Join(tx.accountDir(key), filepath.Base(src)), b); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		}
	}
	if len(state.Accounts) == 0 {
		state.Accounts = []diskAccount{{Key: "default"}}
	}
	if state.Active == "" {
		state.Active = state.Accounts[0].Key
	}
	if err = os.MkdirAll(tx.accountDir(state.Active), 0755); err != nil {
		return err
	}
	return tx.saveAccounts(state)
}
func (tx *storageTx) listAccounts() []Account {
	return tx.listAccountsWithRevision(archiveRevision{})
}

func (tx *storageTx) listAccountsWithRevision(rev archiveRevision) []Account {
	out := make([]Account, 0, len(tx.state.Accounts))
	for _, a := range tx.state.Accounts {
		label := a.Name
		if label == "" {
			label = "默认账号"
			if a.UID != "" {
				label = "UID " + a.UID
			}
		}
		// Reuse a validated count only for the exact account and canonical
		// archive read in this transaction. Legacy fallbacks keep their rules.
		groups := rev.groups
		if rev.account != a.Key || rev.path != tx.archivePath(a) {
			groups = tx.archiveGroupCount(a.Key)
		}
		out = append(out, Account{Key: a.Key, UID: a.UID, Name: a.Name, Label: label, Groups: groups})
	}
	return out
}
func (tx *storageTx) archiveGroupCount(key string) int {
	a, err := tx.account(key)
	if err != nil {
		return -1
	}
	path := tx.archivePath(a)
	if _, err = os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		path = filepath.Join(tx.accountDir(a.Key), legacyArchive)
	}
	// Counting still validates the known field types, but doesn't need the
	// extra-field maps that historyGroup preserves for archive round trips.
	type countGroup historyGroup
	var p struct{ Categories map[int][]countGroup }
	if err = readDiskJSON(path, &p); err != nil {
		return -1
	}
	n := 0
	for _, groups := range p.Categories {
		n += len(groups)
	}
	return n
}
func (tx *storageTx) repairAccounts() error {
	for _, a := range tx.state.Accounts {
		if a.UID != "" {
			continue
		}
		var p struct{ UID string }
		if readDiskJSON(filepath.Join(tx.accountDir(a.Key), legacyArchive), &p) == nil && archiveUID.MatchString(p.UID) {
			if _, found := tx.findUID(p.UID); !found {
				if err := tx.setUID(a.Key, p.UID); err != nil {
					return err
				}
			}
		}
	}
	a, _ := tx.account("")
	if a.UID == "" && tx.archiveGroupCount(a.Key) <= 0 {
		var other string
		for _, row := range tx.state.Accounts {
			if tx.archiveGroupCount(row.Key) > 0 {
				if other != "" {
					return nil
				}
				other = row.Key
			}
		}
		if other != "" {
			return tx.switchAccount(other)
		}
	}
	return nil
}
func (tx *storageTx) switchAccount(key string) error {
	a, err := tx.account(key)
	if err != nil {
		return err
	}
	if a.Key == tx.state.Active {
		return nil
	}
	if err = os.MkdirAll(tx.accountDir(a.Key), 0755); err != nil {
		return err
	}
	state := tx.state
	state.Active = a.Key
	return tx.saveAccounts(state)
}
func trimAccountName(name string) string {
	r := []rune(strings.TrimSpace(name))
	return string(r[:min(len(r), 100)])
}
func (tx *storageTx) createAccount(uid, name string) (diskAccount, error) {
	uid = strings.TrimSpace(uid)
	if uid != "" && !archiveUID.MatchString(uid) {
		return diskAccount{}, errors.New("无效的 UID")
	}
	if a, ok := tx.findUID(uid); ok {
		return a, tx.switchAccount(a.Key)
	}
	key := uid
	if key == "" {
		for i := 1; ; i++ {
			key = fmt.Sprintf("account_%d", i)
			if _, err := tx.account(key); err != nil {
				break
			}
		}
	} else if _, err := tx.account(key); err == nil {
		key = fmt.Sprintf("%s_%d", uid, time.Now().UnixMicro())
	}
	a := diskAccount{key, uid, trimAccountName(name)}
	if err := os.MkdirAll(tx.accountDir(key), 0755); err != nil {
		return diskAccount{}, err
	}
	return a, tx.saveAccounts(accountIndex{key, append(slices.Clone(tx.state.Accounts), a)})
}
func (tx *storageTx) updateAccount(a diskAccount) error {
	state := tx.state
	state.Accounts = slices.Clone(state.Accounts)
	for i, row := range state.Accounts {
		if row.Key == a.Key {
			state.Accounts[i] = a
			return tx.saveAccounts(state)
		}
	}
	return errors.New("账号不存在")
}
func (tx *storageTx) renameAccount(key, name string) error {
	a, err := tx.account(key)
	if err != nil {
		return err
	}
	a.Name = trimAccountName(name)
	return tx.updateAccount(a)
}
func (tx *storageTx) setUID(key, uid string) error {
	a, err := tx.account(key)
	if err != nil {
		return err
	}
	if uid != "" && !archiveUID.MatchString(uid) {
		return errors.New("无效的 UID")
	}
	a.UID = uid
	return tx.updateAccount(a)
}
func (tx *storageTx) adoptUID(uid string) (diskAccount, error) {
	if !archiveUID.MatchString(uid) {
		return diskAccount{}, errors.New("无效的游戏 UID")
	}
	if a, ok := tx.findUID(uid); ok {
		return a, tx.switchAccount(a.Key)
	}
	a, _ := tx.account("")
	if a.UID == "" && tx.archiveGroupCount(a.Key) <= 0 {
		p, err := tx.readOwned(a, "")
		if err != nil {
			return diskAccount{}, err
		}
		if n, _ := archiveCounts(p.Categories); n == 0 {
			a.UID = uid
			return a, tx.updateAccount(a)
		}
	}
	return tx.createAccount(uid, "")
}
func (tx *storageTx) removeAccount(key string) error { return tx.removeAndSwitch(key, "") }
func (tx *storageTx) removeAndSwitch(key, next string) error {
	a, err := tx.account(key)
	if err != nil {
		return err
	}
	if len(tx.state.Accounts) <= 1 {
		return errors.New("至少保留一个账号")
	}
	state := tx.state
	state.Accounts = slices.DeleteFunc(slices.Clone(state.Accounts), func(row diskAccount) bool { return row.Key == a.Key })
	if next != "" {
		state.Active = next
	} else if state.Active == a.Key {
		state.Active = state.Accounts[0].Key
	}
	dir := tx.accountDir(a.Key)
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	kept := fmt.Sprintf("%s.deleted_%d", dir, time.Now().UnixMicro())
	if err = os.Rename(dir, kept); err != nil {
		return err
	}
	flat := tx.archivePath(a)
	saved := filepath.Join(kept, "removed_"+filepath.Base(flat))
	moved := false
	if filepath.Dir(flat) == tx.root && !slices.ContainsFunc(state.Accounts, func(row diskAccount) bool { return row.UID == a.UID }) {
		var present bool
		present, err = diskFileExists(flat)
		if err == nil && present {
			if _, e := os.Lstat(saved); e == nil {
				err = fs.ErrExist
			} else if !errors.Is(e, fs.ErrNotExist) {
				err = e
			} else {
				err = os.Rename(flat, saved)
				moved = err == nil
			}
		}
	}
	if err == nil {
		err = tx.saveAccounts(state)
	}
	if err != nil {
		if moved {
			err = errors.Join(err, os.Rename(saved, flat))
		}
		return errors.Join(err, os.Rename(kept, dir))
	}
	return nil
}
func (tx *storageTx) mergeAccounts(source, target string) error {
	if source == target || source == "" || target == "" {
		return errors.New("需要选择两个不同的账号")
	}
	a, err := tx.account(source)
	if err != nil {
		return err
	}
	b, err := tx.account(target)
	if err != nil {
		return err
	}
	for _, row := range []diskAccount{a, b} {
		if _, err = tx.backup(row.Key); err != nil {
			return err
		}
	}
	pa, err := tx.readMergeArchive(a)
	if err != nil {
		return err
	}
	pb, err := tx.readMergeArchive(b)
	if err != nil {
		return err
	}
	if len(pa.Categories) > 0 || len(pb.Categories) > 0 {
		if pa.UID == "" || pa.UID != pb.UID {
			return errors.New("只能合并归属已确认且 UID 相同的归档")
		}
	}
	left, err := normalizeCategoryKeys(pb.Categories)
	if err != nil {
		return err
	}
	right, err := normalizeCategoryKeys(pa.Categories)
	if err != nil {
		return err
	}
	uid := b.UID
	if pb.UID != "" {
		uid = pb.UID
	}
	if err = tx.writeArchive(b, uid, mergeGachaCategories(left, right)); err != nil {
		return err
	}
	return tx.removeAndSwitch(source, target)
}

func (tx *storageTx) readMergeArchive(a diskAccount) (archivePayload, error) {
	if a.UID != "" {
		return tx.readOwned(a, a.UID)
	}
	path := tx.archivePath(a)
	present, err := diskFileExists(path)
	if err != nil {
		return archivePayload{}, err
	}
	if !present {
		files, err := latestDiskFiles(tx.accountDir(a.Key), "stellasora_gacha_*.json")
		if err != nil {
			return archivePayload{}, err
		}
		if len(files) == 0 {
			return archivePayload{Version: 1, Categories: history{}}, nil
		}
		path = files[0]
	}
	var header struct{ UID string }
	if err := readDiskJSON(path, &header); err != nil {
		return archivePayload{}, err
	}
	if header.UID != "" && !archiveUID.MatchString(header.UID) {
		return archivePayload{}, errors.New("归档 UID 无效")
	}
	return readArchiveFile(path, header.UID)
}
func (tx *storageTx) uidSettings(key string) map[string]any {
	var data map[string]any
	_ = readDiskJSON(filepath.Join(tx.accountDir(key), "uid.json"), &data)
	if data == nil {
		data = map[string]any{}
	}
	return data
}
func (tx *storageTx) uidField() string {
	field, _ := tx.uidSettings(tx.state.Active)["field"].(string)
	if uidFieldPattern.MatchString(field) {
		return field
	}
	return ""
}
func (tx *storageTx) saveUIDField(key, field string) error {
	if !uidFieldPattern.MatchString(field) {
		return nil
	}
	data := tx.uidSettings(key)
	if data["field"] == field {
		return nil
	}
	data["field"] = field
	return writeDiskJSON(filepath.Join(tx.accountDir(key), "uid.json"), data)
}
func (tx *storageTx) saveUID(uid string) (UIDResult, error) {
	uid = strings.TrimSpace(uid)
	if uid != "" && !archiveUID.MatchString(uid) {
		return UIDResult{}, errors.New("无效的 UID")
	}
	a, _ := tx.account("")
	p, err := tx.readOwned(a, a.UID)
	if err != nil {
		return UIDResult{}, err
	}
	if uid != "" && len(p.Categories) > 0 && uid != p.UID {
		return UIDResult{}, errors.New("当前归档 UID 缺失或属于其他账号，已停止修改")
	}
	if other, ok := tx.findUID(uid); ok && other.Key != a.Key {
		if _, err := tx.readOwned(other, uid); err != nil {
			return UIDResult{}, err
		}
		a = other
	}
	data := tx.uidSettings(a.Key)
	data["uid"] = uid
	settings, err := encodeDiskJSON(data)
	if err != nil {
		return UIDResult{}, err
	}
	updates := []diskUpdate{{filepath.Join(tx.accountDir(a.Key), "uid.json"), settings}}
	state := tx.state
	if a.Key != state.Active || (uid != "" && uid != a.UID) {
		state.Active = a.Key
		state.Accounts = slices.Clone(state.Accounts)
		for i := range state.Accounts {
			if state.Accounts[i].Key == a.Key {
				state.Accounts[i].UID = uid
				break
			}
		}
		index, err := encodeDiskJSON(state)
		if err != nil {
			return UIDResult{}, err
		}
		updates = append(updates, diskUpdate{filepath.Join(tx.root, "accounts.json"), index})
	}
	if err := replaceDiskFiles(updates); err != nil {
		return UIDResult{}, err
	}
	tx.state = state
	if uid == "" {
		uid = a.UID
	}
	return UIDResult{UID: uid}, nil
}
