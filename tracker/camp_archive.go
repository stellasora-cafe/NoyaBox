package tracker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// RestoreCamp creates a native tracker snapshot in a dedicated binding directory.
// Never pass a user's ordinary tracker directory here.
func RestoreCamp(ctx context.Context, dir, region, uid string, groups []CampGroup, affinity []AffinityEntry, affinityAt int64) error {
	key := campCatalog(region)
	if _, ok := serverProfiles[key]; !ok || !archiveUID.MatchString(uid) {
		return errors.New("无法识别资料卡区服或 UID")
	}
	h := history{}
	for _, g := range groups {
		h[g.Category] = append(h[g.Category], historyGroup{Gid: g.GID, Time: g.Time, Ids: g.IDs})
	}
	if err := validateCategories(h); err != nil {
		return err
	}
	cat, err := loadCatalog("", serverProfiles[key])
	if err != nil {
		return err
	}
	minimizeDraws(h, cat)
	for _, rows := range h {
		sortArchiveGroups(rows)
	}
	s, err := openStore(ctx, dir)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(tx *storageTx) error {
		a, err := tx.account("")
		if err != nil || len(tx.state.Accounts) != 1 || a.UID != "" && a.UID != uid {
			return errors.New("营地档案与本地账号不匹配")
		}
		if a.UID == "" {
			if _, err = tx.saveUID(uid); err != nil {
				return err
			}
		}
		archive := archivePayload{1, uid, time.Now().UTC().Format(time.RFC3339Nano), h}
		files := []diskUpdate{}
		add := func(path string, v any) error {
			b, err := encodeDiskJSON(v)
			if err == nil {
				files = append(files, diskUpdate{path, b})
			}
			return err
		}
		if err = add(filepath.Join(tx.root, "server.json"), serverSettings{Server: key, Manual: true}); err != nil {
			return err
		}
		if err = add(filepath.Join(tx.root, uid+".json"), archive); err != nil {
			return err
		}
		if len(affinity) > 0 {
			if err = add(gameCachePath(tx.root, uid, "affinity"), struct {
				cacheHeader
				Entries []AffinityEntry `json:"entries"`
			}{cacheHeader{1, uid, time.UnixMilli(affinityAt).UTC().Format(time.RFC3339)}, affinity}); err != nil {
				return err
			}
		}
		return replaceDiskFiles(files)
	})
}

// LegacyCampGroups is read only. The old files lack a region and may only be
// merged after an explicit choice of their destination.
func LegacyCampGroups(dir, uid string) ([]CampGroup, error) {
	if !archiveUID.MatchString(uid) {
		return nil, errors.New("无效 UID")
	}
	p, err := readArchiveFile(filepath.Join(dir, uid+".json"), uid)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h, err := normalizeCategoryKeys(p.Categories)
	if err != nil {
		return nil, err
	}
	return campGroups(h), nil
}
