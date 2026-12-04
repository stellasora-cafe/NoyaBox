package tracker

import (
	"context"
	"strings"
	"time"
)

var gameLangMarkers = map[string][]string{
	"cn": {"翡冷翠", "花原", "埃莉诺", "猫神降歌", "空与花与诗", "你与我相似"},
	"en": {"Firenze", "Nanoha", "Eleanor", "Meowing Cat God", "Sky, Flowers, Poem", "Seed Alike"},
	"jp": {"フィレン", "ナノハ", "エレノア", "在りし日の記憶", "空と花の詩", "似たもの同士"},
}

func (s *nativeGameSession) Language(ctx context.Context, pinned string) (string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	budget, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	order := []string{"jp", "cn", "en"}
	switch strings.ToLower(strings.TrimSpace(pinned)) {
	case "en":
		order = []string{"en", "jp", "cn"}
	case "cn":
		order = []string{"cn", "jp", "en"}
	}
	regions := heapRegions(s.Regions())
	for _, lang := range order {
		required, count := 1, 3
		if lang == "en" {
			required, count = 2, 2
		}
		hits := 0
		for _, marker := range gameLangMarkers[lang][:count] {
			scanMemory(budget, s, regions, [][]byte{[]byte(marker)}, func(uint64, int) bool {
				hits++
				return false
			})
			if err := ctx.Err(); err != nil {
				return "", "", err
			}
			if hits >= required {
				return lang, gameLangMarkers[lang][0], nil
			}
			if budget.Err() != nil {
				return "", "", ctx.Err()
			}
		}
	}
	return "", "", ctx.Err()
}
