package tracker

import (
	"cmp"
	"errors"
	"slices"
	"strings"
)

type viewInput struct {
	UID    string
	Groups []historyGroup
}

type recordsView struct {
	Summary Summary
	Pools   []Pool
	Rows    []Record
}

type indexedRecord struct {
	Record
	index int
}

func buildRecordsView(in viewInput, cat catalogLookup) *recordsView {
	grouped := groupGachaByDisplayCategory(in.Groups)
	rewards := computeSparkRewards(grouped[categoryTravelerLimited], cat)
	view := &recordsView{Pools: []Pool{}}
	cards := make([]Category, 0, 4)
	var indexed []indexedRecord
	for _, category := range displayCategories {
		card, pools, rows := buildBannerStatsWithSharedPity(category, grouped[category.Key], cat)
		if card.Limit > 0 {
			cards = append(cards, card)
		}
		for _, pool := range pools {
			if reward, ok := rewards[pool.GID]; ok {
				pool.Well = true
				pool.Entries = insertSparkRewards(pool.Entries, reward)
			}
			view.Pools = append(view.Pools, pool)
		}
		indexed = append(indexed, rows...)
	}
	view.Summary = computeOverviewStats(in, cards, cat)
	slices.SortStableFunc(view.Pools, func(a, b Pool) int {
		return cmp.Or(cmp.Compare(b.LastTime, a.LastTime), cmp.Compare(b.GID, a.GID))
	})
	slices.SortStableFunc(indexed, func(a, b indexedRecord) int {
		return cmp.Or(cmp.Compare(b.Time, a.Time), cmp.Compare(b.GID, a.GID), cmp.Compare(b.index, a.index))
	})
	view.Rows = make([]Record, len(indexed))
	for i := range indexed {
		view.Rows[i] = indexed[i].Record
	}
	return view
}

func (view *recordsView) query(params RecordsQueryParams) (RecordsQueryResult, error) {
	if params.Mode == "" {
		params.Mode = RecordsFive
	}
	if params.Category == "" {
		params.Category = "all"
	}
	if params.Mode != RecordsFive && params.Mode != RecordsAll {
		return RecordsQueryResult{}, errors.New("记录筛选无效")
	}
	switch params.Category {
	case "all", "activity", categoryTravelerLimited, categoryTravelerStandard, categoryDiscLimited, categoryDiscStandard, categoryOther:
	default:
		return RecordsQueryResult{}, errors.New("记录筛选无效")
	}

	matchesPool := func(gid int, category string, activity bool) bool {
		if params.GID != nil && gid != *params.GID {
			return false
		}
		return params.Category == "all" || params.Category == category || (params.Category == "activity" && activity)
	}
	term := []rune(foldGachaText(strings.TrimSpace(params.Query)))
	query := string(term[:min(len(term), 200)])
	var result RecordsQueryResult
	if params.Analyze {
		result.Analysis = view.report(matchesPool)
	}
	if params.Mode == RecordsAll {
		rows := make([]Record, 0)
		for _, row := range view.Rows {
			if !matchesPool(row.GID, row.Category, row.Activity) || (params.FiveOnly && !row.Five) || (params.FourOnly && row.Five) {
				continue
			}
			if query == "" || strings.Contains(foldGachaText(row.Name+" "+row.PoolName), query) {
				rows = append(rows, row)
			}
		}
		result.Records, result.PageInfo = recordsPage(rows, params)
		return result, nil
	}

	pools := make([]Pool, 0)
	for _, pool := range view.Pools {
		if !matchesPool(pool.GID, pool.Category, pool.Activity) {
			continue
		}
		matchAll := query == "" || strings.Contains(foldGachaText(pool.Name), query)
		if matchAll {
			pool.EntriesTotal = len(pool.Entries)
			pool.Entries = slices.Clone(pool.Entries[:min(60, pool.EntriesTotal)])
		} else {
			entries := make([]PoolEntry, 0, min(60, len(pool.Entries)))
			for _, entry := range pool.Entries {
				if strings.Contains(foldGachaText(entry.Name), query) {
					pool.EntriesTotal++
					if len(entries) < 60 {
						entries = append(entries, entry)
					}
				}
			}
			if pool.EntriesTotal == 0 {
				continue
			}
			pool.Entries = entries
		}
		pools = append(pools, pool)
	}
	result.Pools, result.PageInfo = recordsPage(pools, params)
	return result, nil
}

func recordsPage[T any](items []T, params RecordsQueryParams) ([]T, PageInfo) {
	size := params.PageSize
	if size == 0 {
		size = 50
	}
	size = min(200, max(1, size))
	total := len(items)
	page := min(max(1, params.Page), max(1, (total+size-1)/size))
	if params.Ascending {
		slices.Reverse(items)
	}
	start := (page - 1) * size
	return items[start:min(start+size, total)], PageInfo{Page: page, PageSize: size, Total: total}
}
