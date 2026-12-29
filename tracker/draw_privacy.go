package tracker

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
)

// 999 is already a non-item in the archive and fits the positive-ID wire
// format. Keep one slot per pull, including consecutive and trailing misses.
const hiddenPull = 999
const drawKey = "NoyaDrawKey"

// Resolve rarity from a validated catalog, never from a guessed ID range.
// Unknown IDs must survive a future catalog refresh.
func minimizeDraws(h history, cat *catalogView) {
	for _, groups := range h {
		for i := range groups {
			g := &groups[i]
			var ids []int
			for j, id := range g.Ids {
				if cat.items[id].Rarity != 3 {
					continue
				}
				if ids == nil {
					ids = slices.Clone(g.Ids)
				}
				ids[j] = hiddenPull
			}
			if ids != nil {
				// A whole-group digest keeps distinct pulls made in the same second
				// distinct even when their visible slots coincide.
				key := drawDigest(*g)
				g.Ids = ids
				g.Extra = map[string]json.RawMessage{drawKey: json.RawMessage(strconv.Quote(key))}
			}
		}
	}
}

func (tx *storageTx) minimizeDraws(h history) error {
	profile, _ := loadServer(tx.root)
	cat, err := loadCatalog(tx.root, profile)
	if err != nil {
		return err
	}
	minimizeDraws(h, cat)
	return nil
}

func drawDigest(g historyGroup) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d/%d/%v", g.Gid, g.Time, g.Ids))))
}

func savedDrawKey(g historyGroup) string {
	var key string
	if len(g.Extra[drawKey]) == 66 && slices.Contains(g.Ids, hiddenPull) && json.Unmarshal(g.Extra[drawKey], &key) == nil && len(key) == 64 {
		for _, c := range key {
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return ""
			}
		}
		return key
	}
	return ""
}

// Camp compares the sorted multiset of IDs and its multiplicity, not the
// local archive digest. Only mask entries classified identically by all
// embedded server profiles. Never mutate the source replica or a legacy file.
var sharedLowIDs = sync.OnceValue(func() map[int]bool {
	lows := map[int]bool{}
	for i, key := range serverOrder {
		cat, err := loadCatalog("", serverProfiles[key])
		if err != nil {
			return nil
		}
		if i == 0 {
			for id, item := range cat.items {
				if item.Rarity == 3 {
					lows[id] = true
				}
			}
		} else {
			for id := range lows {
				if cat.Rarity(id) != 3 {
					delete(lows, id)
				}
			}
		}
	}
	return lows
})

func (g CampGroup) WithoutThreeStars() CampGroup {
	lows := sharedLowIDs()
	copied := false
	for i, id := range g.IDs {
		if lows[id] {
			if !copied {
				g.IDs = slices.Clone(g.IDs)
				copied = true
			}
			g.IDs[i] = hiddenPull
		}
	}
	return g
}
