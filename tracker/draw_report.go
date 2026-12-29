package tracker

import (
	"strings"
	"time"
)

// A banner snapshot covers calendar dates, not exact switchover times.
// A placeholder, missing catalog target, wrong item type or expired snapshot
// cannot establish a loss. Resolve both rate-ups against the same server.
func featuredKnown(cat catalogLookup, g historyGroup, p poolInfo, r Record) bool {
	if p.UP == "" || r.Name == "" || strings.Contains(r.Name, "#") || g.Time <= 0 {
		return false
	}
	kind := "traveler"
	if g.Gid >= 20000 {
		kind = "disc"
	}
	if r.Kind != kind {
		return false
	}
	zone := bannerZone(cat)
	if c, ok := cat.(*catalogView); ok {
		if _, ok := c.items[r.ItemID]; !ok {
			return false
		}
		// A localized or stale name not resolvable in this catalog is not evidence of a miss.
		primary, secondary := false, p.SecondaryUP == ""
		for _, item := range c.items {
			if item.Kind != kind || item.Rarity < 5 {
				continue
			}
			if sameItemName(item.Name, p.UP) {
				primary = true
			}
			if sameItemName(item.Name, p.SecondaryUP) {
				secondary = true
			}
		}
		if !primary || !secondary {
			return false
		}
	}
	start, e1 := time.ParseInLocation(time.DateOnly, p.Start, zone)
	end, e2 := time.ParseInLocation(time.DateOnly, p.End, zone)
	return e1 == nil && e2 == nil && g.Time >= start.Unix() && g.Time < end.AddDate(0, 0, 1).Unix()
}

// DrawReport deliberately has no account, UID or path fields. Scope is a
// pool selection, before text search, display order and page slicing.
type DrawReport struct {
	Progress                                              []Category
	Pulls, Five, Four, UP, Secondary, Off, Unknown, Scale int
	Items                                                 []DrawItem
	Recent                                                []Record
}
type DrawItem struct {
	ID, Count  int
	Name, Kind string
}

const RecentLimit = 30

func (v *recordsView) report(match func(int, string, bool) bool) *DrawReport {
	d := &DrawReport{}
	for _, p := range v.Pools {
		if match(p.GID, p.Category, p.Activity) {
			d.Pulls += p.Pulls
		}
	}
	for _, c := range v.Summary.Categories {
		if c.Pulls > 0 && match(0, c.Key, false) {
			d.Progress = append(d.Progress, c)
		}
	}
	positions := make(map[int]int)
	for _, r := range v.Rows {
		if !match(r.GID, r.Category, r.Activity) {
			continue
		}
		if !r.Five {
			d.Four++
			continue
		}
		d.Five++
		if r.Interval != nil {
			d.Scale = max(d.Scale, *r.Interval)
		}
		switch r.Result {
		case "UP":
			d.UP++
		case "副UP":
			d.Secondary++
		case "歪":
			d.Off++
		case "未知":
			d.Unknown++
		}
		if len(d.Recent) < RecentLimit {
			d.Recent = append(d.Recent, r)
		}
		i, ok := positions[r.ItemID]
		if !ok {
			i = len(d.Items)
			positions[r.ItemID] = i
			d.Items = append(d.Items, DrawItem{ID: r.ItemID, Name: r.Name, Kind: r.Kind})
		}
		d.Items[i].Count++
	}
	return d
}
