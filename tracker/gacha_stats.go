package tracker

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	categoryTravelerLimited  = "traveler_limited"
	categoryDiscLimited      = "disc_limited"
	categoryTravelerStandard = "traveler_standard"
	categoryDiscStandard     = "disc_standard"
	categoryOther            = "other"
	categoryAnniversary      = "anniversary_selected"
)

// The anniversary pool has its own records but no regular pity card.
var displayCategories = [...]Category{
	{Key: categoryTravelerLimited, Name: "旅人限时招募", Limit: 160},
	{Key: categoryDiscLimited, Name: "秘纹限时招募", Limit: 120},
	{Key: categoryTravelerStandard, Name: "旅人常驻招募", Limit: 160},
	{Key: categoryDiscStandard, Name: "秘纹常驻招募", Limit: 120},
	{Key: categoryAnniversary}, {Key: categoryOther},
}

var itemNameReplacer = strings.NewReplacer("（", "(", "）", ")", " ", "")

func sameItemName(actual, expected string) bool {
	return foldGachaText(itemNameReplacer.Replace(actual)) == foldGachaText(itemNameReplacer.Replace(expected))
}

func foldGachaText(value string) string {
	var folded strings.Builder
	folded.Grow(len(value))
	for _, r := range value {
		switch {
		case r == 'İ':
			folded.WriteString("i\u0307")
		case unicode.Is(unicode.Cherokee, r):
			folded.WriteRune(unicode.ToUpper(r))
		default:
			lower := unicode.ToLower(r)
			if expansion, ok := fullGachaFolds[lower]; ok {
				folded.WriteString(expansion)
			} else {
				folded.WriteRune(lower)
			}
		}
	}
	return folded.String()
}

// FormatFloat rounds the binary float directly to the requested decimal
// place. Multiplying first can turn a value such as 2.675 into a false tie.
func roundHalfEven(v float64, places int) float64 {
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', places, 64), 64)
	return rounded
}

func pullsAverage(pulls, five int) *float64 {
	if five == 0 {
		return nil
	}
	return new(roundHalfEven(float64(pulls)/float64(five), 1))
}

func displayCategory(group historyGroup) string {
	switch {
	case group.Gid >= 10000 && group.Gid < 20000:
		return categoryTravelerLimited
	case group.Gid >= 20000 && group.Gid < 30000:
		return categoryDiscLimited
	case group.Gid == 1:
		return categoryTravelerStandard
	case group.Gid == 2:
		return categoryDiscStandard
	case group.Gid == 1001:
		return categoryAnniversary
	}
	var travelers, discs int
	for _, id := range group.Ids {
		switch {
		case id <= 0 || id == 997 || id == 998 || id == 999:
			continue
		case id >= 200000:
			discs++
		default:
			travelers++
		}
	}
	if discs > travelers {
		return categoryDiscLimited
	}
	if travelers > 0 {
		return categoryTravelerLimited
	}
	return ""
}

func groupGachaByDisplayCategory(groups []historyGroup) map[string][]historyGroup {
	grouped := make(map[string][]historyGroup)
	for _, g := range groups {
		key := displayCategory(g)
		if g.Gid != 1 && g.Gid != 2 && g.Gid != 1001 && (g.Gid < 10000 || g.Gid >= 30000) {
			key = categoryOther
		}
		grouped[key] = append(grouped[key], g)
	}
	for _, category := range grouped {
		slices.SortStableFunc(category, func(a, b historyGroup) int {
			return cmp.Or(cmp.Compare(a.Time, b.Time), cmp.Compare(a.Gid, b.Gid))
		})
	}
	return grouped
}

func computeOverviewStats(in viewInput, cards []Category, cat catalogLookup) Summary {
	s := Summary{UID: in.UID, Groups: len(in.Groups), Categories: cards, Activity: computeActivityPools(in.Groups, cat)}
	for i, g := range in.Groups {
		if i == 0 || g.Time < s.FirstTime {
			s.FirstTime = g.Time
		}
		if i == 0 || g.Time > s.LastTime {
			s.LastTime = g.Time
		}
		s.Pulls += len(g.Ids)
		for _, id := range g.Ids {
			if cat.IsFiveStar(id) {
				s.Five++
			} else if cat.Rarity(id) == 4 {
				s.Four++
			}
		}
	}
	s.Average = pullsAverage(s.Pulls, s.Five)
	if s.Pulls > 0 {
		s.Rate = roundHalfEven(float64(s.Five)/float64(s.Pulls)*100, 2)
	}
	return s
}

// Groups are in stable (time, gid) order. A card tracks UP resets, while
// pool entries and real rows share an interval that resets at every five-star.
func buildBannerStatsWithSharedPity(card Category, groups []historyGroup, cat catalogLookup) (Category, []Pool, []indexedRecord) {
	limited := card.Key == categoryTravelerLimited || card.Key == categoryDiscLimited
	byGID := make(map[int]*Pool)
	var rows []indexedRecord
	var lastFive, lastReset int
	var hasFive, hasReset bool
	var lastGID int
	for groupIndex, group := range groups {
		info, known := cat.PoolInfo(group.Gid)
		if card.Key == categoryOther && group.Gid != lastGID {
			lastFive = card.Pulls
			hasFive = false
		}
		lastGID = group.Gid
		// Do not infer an order between separate batches timestamped to the same second.
		tied := (groupIndex > 0 && groups[groupIndex-1].Time == group.Time) || (groupIndex+1 < len(groups) && groups[groupIndex+1].Time == group.Time)
		if tied {
			hasFive, hasReset = false, false
		}
		pool := byGID[group.Gid]
		if pool == nil {
			name := info.Name
			if !known {
				name = cat.PoolDisplayName(group.Gid)
			}
			pool = &Pool{GID: group.Gid, Category: card.Key, Name: name, Start: info.Start, End: info.End,
				Activity: cat.IsActivityPool(group.Gid), Entries: []PoolEntry{}}
			byGID[group.Gid] = pool
		}
		if group.Time != 0 {
			pool.LastTime = group.Time
		}
		for index, id := range group.Ids {
			pool.Pulls++
			card.Pulls++
			rarity := cat.Rarity(id)
			if rarity < 4 {
				if rarity == 0 && cat.IsGachaItem(id) {
					hasFive, hasReset = false, false
					lastFive = card.Pulls
				}
				continue
			}
			row := Record{
				RecentFive: RecentFive{Key: card.Key + ":" + strconv.Itoa(groupIndex) + ":" + strconv.Itoa(index),
					Name: cat.ItemName(id), Kind: cat.ItemKind(id), ItemID: id, Time: group.Time, PoolName: pool.Name, Result: "—"},
				GID: group.Gid, Category: card.Key, Activity: pool.Activity, Five: cat.IsFiveStar(id),
			}
			if row.Five {
				row.Partial = !hasFive
				row.Interval = new(card.Pulls - lastFive)
				hasFive = !tied
				lastFive = card.Pulls
				card.Five++
				pool.Five++
				if limited {
					row.Result = "未知"
					if known && featuredKnown(cat, group, info, row) {
						row.Result = "歪"
						if sameItemName(row.Name, info.UP) {
							row.Result = "UP"
						} else if info.SecondaryUP != "" && sameItemName(row.Name, info.SecondaryUP) {
							row.Result = "副UP"
						}
					} else {
						hasReset = false
					}
				}
				if !limited || row.Result == "UP" {
					lastReset = card.Pulls
					hasReset = !tied
				}
				pool.Entries = append(pool.Entries, PoolEntry{ItemID: id, Name: row.Name, Kind: row.Kind,
					Time: row.Time, Interval: row.Interval, Result: row.Result, Partial: row.Partial})
			}
			rows = append(rows, indexedRecord{row, index})
		}
	}
	card.Pity = card.Pulls - lastReset
	card.PityKnown = hasReset && card.Pity < card.Limit
	if hasFive {
		card.SinceFive = new(card.Pulls - lastFive)
	}
	card.Average = pullsAverage(card.Pulls, card.Five)
	pools := make([]Pool, 0, len(byGID))
	for _, pool := range byGID {
		if pool.Pulls > 0 {
			slices.Reverse(pool.Entries)
			pools = append(pools, *pool)
		}
	}
	return card, pools, rows
}

func computeActivityPools(groups []historyGroup, cat catalogLookup) []ActivityPool {
	byGID := make(map[int]*ActivityPool)
	for _, group := range groups {
		if !cat.IsActivityPool(group.Gid) {
			continue
		}
		pool := byGID[group.Gid]
		if pool == nil {
			pool = &ActivityPool{GID: group.Gid, Name: cat.PoolDisplayName(group.Gid)}
			byGID[group.Gid] = pool
		}
		for _, id := range group.Ids {
			pool.Pulls++
			if cat.IsFiveStar(id) {
				pool.FiveStars++
			}
		}
		if group.Time != 0 {
			if pool.Start == 0 || group.Time < pool.Start {
				pool.Start = group.Time
			}
			if pool.End == 0 || group.Time > pool.End {
				pool.End = group.Time
			}
		}
	}
	pools := make([]ActivityPool, 0, len(byGID))
	for _, pool := range byGID {
		pools = append(pools, *pool)
	}
	slices.SortFunc(pools, func(a, b ActivityPool) int {
		return cmp.Or(cmp.Compare(b.Pulls, a.Pulls), cmp.Compare(a.GID, b.GID))
	})
	return pools
}

// Unicode full case folds that differ from the lowercase rune.
var fullGachaFolds = map[rune]string{
	'µ': "μ", 'ß': "ss", 'ŉ': "ʼn", 'ſ': "s", 'ǰ': "ǰ",
	'ͅ': "ι", 'ΐ': "ΐ", 'ΰ': "ΰ", 'ς': "σ", 'ϐ': "β",
	'ϑ': "θ", 'ϕ': "φ", 'ϖ': "π", 'ϰ': "κ", 'ϱ': "ρ",
	'ϵ': "ε", 'և': "եւ", 'ᲀ': "в", 'ᲁ': "д", 'ᲂ': "о",
	'ᲃ': "с", 'ᲄ': "т", 'ᲅ': "т", 'ᲆ': "ъ", 'ᲇ': "ѣ",
	'ᲈ': "ꙋ", 'ẖ': "ẖ", 'ẗ': "ẗ", 'ẘ': "ẘ", 'ẙ': "ẙ",
	'ẚ': "aʾ", 'ẛ': "ṡ", 'ὐ': "ὐ", 'ὒ': "ὒ", 'ὔ': "ὔ",
	'ὖ': "ὖ", 'ᾀ': "ἀι", 'ᾁ': "ἁι", 'ᾂ': "ἂι", 'ᾃ': "ἃι",
	'ᾄ': "ἄι", 'ᾅ': "ἅι", 'ᾆ': "ἆι", 'ᾇ': "ἇι", 'ᾐ': "ἠι",
	'ᾑ': "ἡι", 'ᾒ': "ἢι", 'ᾓ': "ἣι", 'ᾔ': "ἤι", 'ᾕ': "ἥι",
	'ᾖ': "ἦι", 'ᾗ': "ἧι", 'ᾠ': "ὠι", 'ᾡ': "ὡι", 'ᾢ': "ὢι",
	'ᾣ': "ὣι", 'ᾤ': "ὤι", 'ᾥ': "ὥι", 'ᾦ': "ὦι", 'ᾧ': "ὧι",
	'ᾲ': "ὰι", 'ᾳ': "αι", 'ᾴ': "άι", 'ᾶ': "ᾶ", 'ᾷ': "ᾶι",
	'ι': "ι", 'ῂ': "ὴι", 'ῃ': "ηι", 'ῄ': "ήι", 'ῆ': "ῆ",
	'ῇ': "ῆι", 'ῒ': "ῒ", 'ΐ': "ΐ", 'ῖ': "ῖ", 'ῗ': "ῗ",
	'ῢ': "ῢ", 'ΰ': "ΰ", 'ῤ': "ῤ", 'ῦ': "ῦ", 'ῧ': "ῧ",
	'ῲ': "ὼι", 'ῳ': "ωι", 'ῴ': "ώι", 'ῶ': "ῶ", 'ῷ': "ῶι",
	'ﬀ': "ff", 'ﬁ': "fi", 'ﬂ': "fl", 'ﬃ': "ffi", 'ﬄ': "ffl",
	'ﬅ': "st", 'ﬆ': "st", 'ﬓ': "մն", 'ﬔ': "մե", 'ﬕ': "մի",
	'ﬖ': "վն", 'ﬗ': "մխ",
}
