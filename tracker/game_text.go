package tracker

import (
	"context"
	"regexp"
	"strconv"
)

var gameItemName = regexp.MustCompile(`^Item\.([0-9]+)\.1$`)

// A nil filter requests all names. The catalog owner decides which missing
// traveler and disc IDs to register in the current language's catalog.
func (s *nativeGameSession) ItemNames(ctx context.Context, only []int) (map[int]string, error) {
	l := s.reader(ctx)
	wanted := map[int]bool{}
	for _, id := range only {
		wanted[id] = true
	}
	result := map[int]string{}
	for key, text := range l.configTexts(l.registry(), "Item") {
		m := gameItemName.FindStringSubmatch(key)
		if len(m) == 0 {
			continue
		}
		id, err := strconv.Atoi(m[1])
		if err != nil || only != nil && !wanted[id] {
			continue
		}
		if name := cleanGameText(text); name != "" {
			result[id] = name
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
