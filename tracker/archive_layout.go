package tracker

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

const legacyArchive = "stellasora_gacha_archive.json"

type archivePayload struct {
	Version    int     `json:"version"`
	UID        string  `json:"uid,omitempty"`
	UpdatedAt  string  `json:"updatedAt,omitempty"`
	Categories history `json:"categories"`
}
type migrationReceipt struct {
	Version int    `json:"version"`
	UID     string `json:"uid"`
}

func (tx *storageTx) archivePath(a diskAccount) string {
	if archiveUID.MatchString(a.UID) {
		return filepath.Join(tx.root, a.UID+".json")
	}
	return filepath.Join(tx.accountDir(a.Key), legacyArchive)
}
func hasArchiveReceipt(dir, uid string) bool {
	var fields map[string]json.RawMessage
	if readDiskJSON(filepath.Join(dir, "archive_layout.json"), &fields) != nil || len(fields) != 2 {
		return false
	}
	var version int
	var owner string
	return json.Unmarshal(fields["version"], &version) == nil && version == 1 && json.Unmarshal(fields["uid"], &owner) == nil && owner == uid
}
func readArchiveFile(path, uid string) (archivePayload, error) {
	p := archivePayload{Version: 1}
	var fields map[string]json.RawMessage
	if err := readDiskJSON(path, &fields); err != nil {
		return p, err
	}
	if raw, ok := fields["version"]; ok {
		if string(raw) != "1" {
			return p, errors.New("不支持的归档版本")
		}
	}
	if raw, ok := fields["uid"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &p.UID); err != nil {
			return p, err
		}
	} else if filepath.Base(path) == uid+".json" && archiveUID.MatchString(uid) {
		p.UID = uid
	}
	if p.UID != uid {
		return p, fmt.Errorf("归档 %s 的 UID 缺失或不一致", filepath.Base(path))
	}
	if raw := fields["updatedAt"]; raw != nil {
		if err := json.Unmarshal(raw, &p.UpdatedAt); err != nil {
			return p, err
		}
	}
	var cats map[string][]json.RawMessage
	if err := json.Unmarshal(fields["categories"], &cats); err != nil {
		return p, err
	}
	if cats == nil {
		return p, errors.New("无效的抽卡分类")
	}
	p.Categories = history{}
	for k, v := range cats {
		switch k {
		case "1", "2", "3", "4", "6":
			if v == nil {
				return p, errors.New("无效的记录列表")
			}
		default:
			return p, fmt.Errorf("不支持的抽卡分类 %s", k)
		}
		groups := make([]historyGroup, 0, len(v))
		for _, raw := range v {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				return p, err
			}
			g := historyGroup{NextPackage: fields["NextPackage"]}
			if err := json.Unmarshal(fields["Gid"], &g.Gid); err != nil {
				return p, err
			}
			if err := json.Unmarshal(fields["Time"], &g.Time); err != nil {
				return p, err
			}
			if err := json.Unmarshal(fields["Ids"], &g.Ids); err != nil {
				return p, err
			}
			for _, key := range []string{"Gid", "Time", "Ids", "NextPackage"} {
				delete(fields, key)
			}
			if len(fields) > 0 {
				g.Extra = fields
			}
			groups = append(groups, g)
		}
		p.Categories[int(k[0]-'0')] = groups
	}
	return p, validateCategories(p.Categories)
}
func (tx *storageTx) ensureArchive(a diskAccount) (string, error) {
	path := tx.archivePath(a)
	if !archiveUID.MatchString(a.UID) {
		return path, nil
	}
	exists, err := diskFileExists(path)
	if err != nil {
		return path, err
	}
	var pending, sources []string
	for _, peer := range tx.state.Accounts {
		if peer.UID != a.UID {
			continue
		}
		dir := tx.accountDir(peer.Key)
		if hasArchiveReceipt(dir, a.UID) {
			if !exists {
				return path, fmt.Errorf("UID %s 的主归档缺失，已停止写入；请从备份恢复 %s.json", a.UID, a.UID)
			}
			continue
		}
		pending = append(pending, dir)
		n := len(sources)
		for _, name := range []string{legacyArchive, a.UID + ".json"} {
			src := filepath.Join(dir, name)
			present, err := diskFileExists(src)
			if err != nil {
				return path, err
			}
			if present {
				sources = append(sources, src)
			}
		}
		if len(sources) == n {
			files, err := latestDiskFiles(dir, "stellasora_gacha_*.json")
			if err != nil {
				return path, err
			}
			if len(files) > 0 {
				sources = append(sources, files[0])
			}
		}
	}
	if len(pending) == 0 {
		return path, nil
	}
	if exists {
		sources = append(sources, path)
	}
	if len(sources) == 0 {
		return path, nil
	}
	merged := history{}
	var last archivePayload
	for _, src := range sources {
		last, err = readArchiveFile(src, a.UID)
		if err != nil {
			return path, fmt.Errorf("UID %s 的归档迁移未完成：%w", a.UID, err)
		}
		normalized, err := normalizeCategoryKeys(last.Categories)
		if err != nil {
			return path, err
		}
		merged = mergeGachaCategories(merged, normalized)
	}
	var fields map[string]json.RawMessage
	if err = readDiskJSON(sources[len(sources)-1], &fields); err != nil {
		return path, err
	}
	if !exists || !reflect.DeepEqual(last.Categories, merged) || string(fields["version"]) != "1" || fields["uid"] == nil {
		if exists {
			original, err := os.ReadFile(path)
			if err != nil {
				return path, err
			}
			err = exclusiveDiskFile(filepath.Join(pending[0], "pre_migration_"+a.UID+".json"), original)
			if err != nil && !errors.Is(err, fs.ErrExist) {
				return path, err
			}
		}
		fields["version"] = json.RawMessage("1")
		fields["uid"], _ = json.Marshal(a.UID)
		fields["categories"], err = json.Marshal(merged)
		if err != nil {
			return path, err
		}
		if err = writeDiskJSON(path, fields); err != nil {
			return path, err
		}
	}
	for _, dir := range pending {
		if err = writeDiskJSON(filepath.Join(dir, "archive_layout.json"), migrationReceipt{1, a.UID}); err != nil {
			return path, err
		}
	}
	return path, nil
}
func (tx *storageTx) readOwned(a diskAccount, uid string) (archivePayload, error) {
	path, err := tx.ensureArchive(a)
	if err != nil {
		return archivePayload{}, err
	}
	if a.UID != "" && a.UID != uid {
		return archivePayload{}, errors.New("归档 UID 与账号不一致")
	}
	p, err := readArchiveFile(path, uid)
	if !errors.Is(err, fs.ErrNotExist) {
		return p, err
	}
	files, err := latestDiskFiles(tx.accountDir(a.Key), "stellasora_gacha_*.json")
	if err != nil {
		return p, err
	}
	if len(files) > 0 {
		return readArchiveFile(files[0], uid)
	}
	return archivePayload{Version: 1, Categories: history{}}, nil
}
func (tx *storageTx) writeArchive(a diskAccount, uid string, h history) error {
	if err := validateCategories(h); err != nil {
		return err
	}
	if _, err := tx.readOwned(a, uid); err != nil {
		return err
	}
	p := archivePayload{1, uid, time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"), h}
	if a.UID == "" && uid != "" {
		if !archiveUID.MatchString(uid) {
			return errors.New("无效的归档 UID")
		}
		share := filepath.Join(tx.accountDir(a.Key), uid+".json")
		if _, err := readArchiveFile(share, uid); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		data, err := encodeDiskJSON(p)
		if err != nil {
			return err
		}
		return replaceDiskFiles([]diskUpdate{{tx.archivePath(a), data}, {share, data}})
	}
	if err := writeDiskJSON(tx.archivePath(a), p); err != nil {
		return err
	}
	_, err := tx.ensureArchive(a)
	return err
}
func (tx *storageTx) archiveOwner(a diskAccount) (string, error) {
	manual, _ := tx.uidSettings(a.Key)["uid"].(string)
	if manual == "" {
		return a.UID, nil
	}
	if !archiveUID.MatchString(manual) || (a.UID != "" && manual != a.UID) {
		return "", errors.New("手动 UID 无效或与账号 UID 不一致")
	}
	return manual, nil
}

type archiveRevision struct {
	account, owner, path string
	size, mtime          int64
	sum                  [sha256.Size]byte
	groups               int
}

func (r *archiveRevision) matches(account, owner, path string) bool {
	if r == nil || r.account != account || r.owner != owner || r.path != path {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() != r.size || info.ModTime().UnixNano() != r.mtime {
		return false
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return err == nil && bytes.Equal(h.Sum(nil), r.sum[:])
}

func (tx *storageTx) snapshot() (archiveSnapshot, error) {
	return tx.readSnapshot(nil)
}

// A nonzero revision belongs to an immutable, already validated records view.
// Re-read the file even on a hit: edits can preserve its size and timestamp.
// Only the view reader may skip decoding; writers and exports need all fields.
func (tx *storageTx) readSnapshot(previous *archiveRevision) (archiveSnapshot, error) {
	a, err := tx.account("")
	if err != nil {
		return archiveSnapshot{}, err
	}
	uid, err := tx.archiveOwner(a)
	if err != nil {
		return archiveSnapshot{}, err
	}
	primary, err := tx.ensureArchive(a)
	paths := []string{primary}
	dir := tx.accountDir(a.Key)
	canonical := filepath.Join(dir, legacyArchive)
	if err != nil {
		paths = []string{canonical}
	} else if canonical != primary {
		paths = append(paths, canonical)
	}
	files, err := latestDiskFiles(dir, "stellasora_gacha_*.json")
	if err != nil {
		return archiveSnapshot{}, err
	}
	if len(files) > 0 {
		paths = append(paths, files[0])
	}
	result := archiveSnapshot{AccountKey: a.Key, UID: uid, Path: primary, Categories: history{}, Groups: []historyGroup{}}
	for _, path := range paths {
		if previous.matches(a.Key, uid, path) {
			result.Path, result.revision = path, *previous
			return result, nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var p struct {
			UID        string
			Categories history
			Groups     []historyGroup
		}
		if decodeDiskJSON(data, &p) != nil {
			continue
		}
		if uid != "" && p.UID != "" && uid != p.UID {
			return archiveSnapshot{}, errors.New("账号 UID 与归档 UID 不一致，已停止读取归档")
		}
		hasCategories := p.Categories != nil
		if !hasCategories && len(p.Groups) > 0 {
			p.Categories = history{1: p.Groups}
		}
		if validateCategories(p.Categories) != nil {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			return result, err
		}
		result.Path = path
		result.Categories = p.Categories
		result.Groups = flatArchiveGroups(p.Categories)
		if previous != nil {
			result.revision = archiveRevision{
				account: a.Key, owner: uid, path: path, size: info.Size(),
				mtime: info.ModTime().UnixNano(), sum: sha256.Sum256(data),
			}
			if hasCategories {
				result.revision.groups = len(result.Groups)
			}
		}
		if result.UID == "" {
			result.UID = p.UID
		}
		break
	}
	return result, nil
}
