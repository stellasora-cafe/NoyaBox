package tracker

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

const sparkPulls = 120

var sparkLocation = time.FixedZone("UTC+8", 8*60*60)
var japanLocation = time.FixedZone("JST", 9*60*60)

func bannerZone(cat catalogLookup) *time.Location {
	if c, ok := cat.(*catalogView); ok && c.profile.Key == "jp" {
		return japanLocation
	}
	return sparkLocation
}

type sparkReward struct {
	entry      PoolEntry
	start, end int64
}

func sparkName(name string) string {
	return foldGachaText(itemNameReplacer.Replace(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, name)))
}

func computeSparkRewards(groups []historyGroup, cat catalogLookup) map[int]sparkReward {
	type period struct {
		reward sparkReward
		pulls  int
	}
	zone := bannerZone(cat)
	periods := make(map[int]*period)
	for _, group := range groups {
		if group.Gid < 10000 || group.Gid >= 20000 {
			continue
		}
		p, seen := periods[group.Gid]
		if !seen {
			info, ok := cat.PoolInfo(group.Gid)
			start, startErr := time.ParseInLocation(time.DateOnly, info.Start, zone)
			end, endErr := time.ParseInLocation(time.DateOnly, info.End, zone)
			if ok && info.UP != "" && startErr == nil && endErr == nil {
				entry := PoolEntry{Name: info.UP, Kind: "traveler", Result: "井", Reward: true}
				// A selection box does not tell us which traveler was claimed.
				if choice := info.ChoiceReward; choice != nil {
					entry.ItemID, entry.Name, entry.Kind = choice.ID, choice.Name, "reward"
				}
				p = &period{reward: sparkReward{start: start.Unix(), end: end.AddDate(0, 0, 1).Unix(),
					entry: entry}}
			}
			periods[group.Gid] = p
		}
		if p != nil && group.Time >= p.reward.start && group.Time < p.reward.end {
			p.pulls += len(group.Ids)
			p.reward.entry.Time = max(p.reward.entry.Time, group.Time)
		}
	}
	rewards := make(map[int]sparkReward)
	for gid, p := range periods {
		if p == nil || p.pulls < sparkPulls {
			continue
		}
		if p.reward.entry.Kind == "reward" {
			rewards[gid] = p.reward
			continue
		}
		up := sparkName(p.reward.entry.Name)
		// Resolve against catalog names even when no UP traveler was pulled.
		// Travelers use three-digit IDs; forward IDs can have a fallback label.
		for id := 100; id < 1000; id++ {
			if !cat.IsFiveStar(id) || cat.ItemKind(id) != "traveler" {
				continue
			}
			name := cat.TravelerName(id)
			if name != "" && name != travelerPlaceholder(id) && sparkName(name) == up {
				p.reward.entry.ItemID = id
				rewards[gid] = p.reward
				break
			}
		}
	}
	return rewards
}

// Entries belong to one banner and arrive newest first. An out-of-period
// five-star keeps its position even if it shares the banner's GID.
func insertSparkRewards(entries []PoolEntry, reward sparkReward) []PoolEntry {
	index := slices.IndexFunc(entries, func(entry PoolEntry) bool {
		return !entry.Reward && entry.Time >= reward.start && entry.Time < reward.end
	})
	if index < 0 {
		index = slices.IndexFunc(entries, func(entry PoolEntry) bool { return entry.Time < reward.entry.Time })
	}
	if index < 0 {
		index = len(entries)
	}
	return slices.Insert(entries, index, reward.entry)
}
