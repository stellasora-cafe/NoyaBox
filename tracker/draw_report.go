package tracker

import (
	"strings"
	"time"
)

type featuredWindow struct {
	kind       string
	start, end int64
}

// Resolve both rate-ups once per pool in this view's catalog. A banner
// snapshot covers calendar dates, not exact switchover times.
func resolveFeatured(cat catalogLookup, gid int, p poolInfo) featuredWindow {
	if p.UP == "" {
		return featuredWindow{}
	}
	kind := "traveler"
	if gid >= 20000 {
		kind = "disc"
	}
	zone := bannerZone(cat)
	if c, ok := cat.(*catalogView); ok {
		// A localized or stale name not resolvable in this catalog is not evidence of a miss.
		primary, secondary := false, p.SecondaryUP == ""
		for _, item := range c.items {
			if item.Kind != kind || item.Rarity < 5 {
				continue
			}
			if !primary && sameItemName(item.Name, p.UP) {
				primary = true
			}
			if !secondary && sameItemName(item.Name, p.SecondaryUP) {
				secondary = true
			}
			if primary && secondary {
				break
			}
		}
		if !primary || !secondary {
			return featuredWindow{}
		}
	}
	start, e1 := time.ParseInLocation(time.DateOnly, p.Start, zone)
	end, e2 := time.ParseInLocation(time.DateOnly, p.End, zone)
	if e1 != nil || e2 != nil {
		return featuredWindow{}
	}
	return featuredWindow{kind, start.Unix(), end.AddDate(0, 0, 1).Unix()}
}

func (w featuredWindow) includes(cat catalogLookup, r Record) bool {
	if r.Time <= 0 || r.Time < w.start || r.Time >= w.end || r.Kind != w.kind || r.Name == "" || strings.Contains(r.Name, "#") {
		return false
	}
	if c, ok := cat.(*catalogView); ok {
		_, found := c.items[r.ItemID]
		return found
	}
	return true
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
