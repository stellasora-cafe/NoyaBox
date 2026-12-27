package tracker

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

func sortedCatalogIDs(ids map[int]bool) []int { return slices.Sorted(maps.Keys(ids)) }
func (c *catalogView) addBanners(data []byte) error {
	var doc struct {
		Version      int
		Server, Lang string
		Banners      []struct {
			GID int
			poolInfo
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Banners) == 0 || !validSnapshotHeader(doc.Version, doc.Server, doc.Lang, c.profile) {
		return errors.New("卡池快照格式或区服不匹配")
	}
	for _, row := range doc.Banners {
		if row.GID <= 0 || strings.TrimSpace(row.Name) == "" {
			return errors.New("无效的卡池条目")
		}
		if reward := row.ChoiceReward; reward != nil && (reward.ID <= 0 || strings.TrimSpace(reward.Name) == "") {
			return errors.New("无效的卡池自选奖励")
		}
	}
	for _, row := range doc.Banners {
		c.banners[row.GID] = row.poolInfo
	}
	return nil
}
func (c *catalogView) PoolInfo(gid int) (poolInfo, bool) { p, ok := c.banners[gid]; return p, ok }
func (c *catalogView) BannerType(gid int) string         { return c.banners[gid].Type }
func (c *catalogView) IsActivityPool(gid int) bool {
	typ := strings.ToLower(c.BannerType(gid))
	for _, word := range []string{"自选", "活动", "特殊", "联动", "纪念", "合作", "collab", "anniversary"} {
		if strings.Contains(typ, word) {
			return true
		}
	}
	return gid >= 100 && (gid < 10000 || gid >= 30000)
}
func (c *catalogView) PoolDisplayName(gid int) string {
	name := c.banners[gid].Name
	if c.IsActivityPool(gid) {
		if name == "" {
			return fmt.Sprintf("活动卡池 %d", gid)
		}
		if !strings.Contains(name, "活动") {
			return name + "（活动）"
		}
	}
	if name != "" {
		return name
	}
	return fmt.Sprintf("卡池 %d", gid)
}
