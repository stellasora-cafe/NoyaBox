package tracker

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

var archiveCategories = []int{1, 2, 3, 4, 6}

func validateCategories(h history) error {
	if h == nil {
		return errors.New("无效的抽卡分类")
	}
	for cat, groups := range h {
		if !slices.Contains(archiveCategories, cat) || groups == nil {
			return fmt.Errorf("抽卡分类 %d 无效，只支持 1/2/3/4/6", cat)
		}
		for _, g := range groups {
			if g.Gid <= 0 || g.Time <= 0 || len(g.Ids) == 0 {
				return errors.New("无效的卡池、时间或抽卡结果")
			}
			for _, id := range g.Ids {
				if id <= 0 {
					return errors.New("无效的抽卡结果")
				}
			}
		}
	}
	return nil
}
func sortArchiveGroups(rows []historyGroup) {
	slices.SortStableFunc(rows, func(a, b historyGroup) int {
		if d := cmp.Compare(a.Time, b.Time); d != 0 {
			return d
		}
		return cmp.Compare(a.Gid, b.Gid)
	})
}
func normalizeCategoryKeys(h history) (history, error) {
	if err := validateCategories(h); err != nil {
		return nil, err
	}
	out := history{}
	for _, cat := range archiveCategories {
		for _, g := range h[cat] {
			key := cat
			if cat != 6 {
				switch {
				case g.Gid == 1001:
					key = 6
				case g.Gid == 1:
					key = 2
				case g.Gid == 2:
					key = 4
				case g.Gid >= 10000 && g.Gid < 20000:
					key = 1
				case g.Gid >= 20000 && g.Gid < 30000:
					key = 3
				}
			}
			out[key] = append(out[key], g)
		}
	}
	for _, groups := range out {
		sortArchiveGroups(groups)
	}
	return out, nil
}

type archiveFingerprint struct {
	gid  int
	time int64
	ids  string
}

func groupFingerprint(g historyGroup) archiveFingerprint {
	key := savedDrawKey(g)
	if key == "" {
		key = drawDigest(g)
	}
	return archiveFingerprint{g.Gid, g.Time, key}
}
func mergeGachaCategories(old, current history) history {
	return mergeArchiveGroups(old, current, false)
}

func mergeArchiveGroups(old, current history, fromCSV bool) history {
	out := history{}
	for _, cat := range archiveCategories {
		positions := map[archiveFingerprint]int{}
		var groups []historyGroup
		for source, src := range []history{old, current} {
			for _, row := range src[cat] {
				key := groupFingerprint(row)
				if i, ok := positions[key]; ok {
					if savedDrawKey(row) != "" && savedDrawKey(groups[i]) == "" {
						// Re-importing a redacted copy must not replace a legacy original.
						continue
					}
					if fromCSV && source == 1 {
						switch string(groups[i].NextPackage) {
						case "", "null", `""`:
							if len(row.NextPackage) > 0 && string(row.NextPackage) != `""` {
								groups[i].NextPackage = row.NextPackage
							}
						}
					} else {
						groups[i] = row
					}
				} else {
					positions[key] = len(groups)
					groups = append(groups, row)
				}
			}
		}
		if len(groups) > 0 {
			sortArchiveGroups(groups)
			out[cat] = groups
		}
	}
	return out
}
func archiveCounts(h history) (groups, pulls int) {
	for _, list := range h {
		groups += len(list)
		for _, g := range list {
			pulls += len(g.Ids)
		}
	}
	return
}
func flatArchiveGroups(h history) []historyGroup {
	out := []historyGroup{}
	for _, cat := range archiveCategories {
		out = append(out, h[cat]...)
	}
	return out
}
