package tracker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type statsTestItem struct {
	Rarity     int
	ID         int
	Name, Kind string
	Five       bool `json:"five_star"`
}

type statsTestCatalog struct {
	items map[int]statsTestItem
	pools map[int]poolInfo
}

func readStatsFixture(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, dst); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func loadStatsTestCatalog(t *testing.T) *statsTestCatalog {
	t.Helper()
	c := &statsTestCatalog{items: make(map[int]statsTestItem), pools: make(map[int]poolInfo)}
	var catalog struct{ Items []statsTestItem }
	readStatsFixture(t, "data/cn/catalog.json", &catalog)
	for _, item := range catalog.Items {
		c.items[item.ID] = item
	}
	for _, path := range []string{"data/cn/banners.json", "testdata/baseline/input/official_banners_cn.json"} {
		var snapshot struct {
			Banners []struct {
				GID int
				poolInfo
			}
		}
		readStatsFixture(t, path, &snapshot)
		for _, banner := range snapshot.Banners {
			c.pools[banner.GID] = banner.poolInfo
		}
	}
	return c
}

func (c *statsTestCatalog) TravelerName(id int) string {
	if item, ok := c.items[id]; ok && item.Kind == "traveler" {
		return item.Name
	}
	return fmt.Sprintf("旅人 #%d", id)
}

func (c *statsTestCatalog) ItemName(id int) string {
	if item, ok := c.items[id]; ok {
		return item.Name
	}
	switch c.ItemKind(id) {
	case "traveler":
		return c.TravelerName(id)
	case "disc":
		return fmt.Sprintf("秘纹 #%d", id)
	}
	return fmt.Sprintf("物品 #%d", id)
}

func (c *statsTestCatalog) ItemKind(id int) string {
	if item := c.items[id]; item.Five {
		return item.Kind
	}
	switch {
	case id >= 161 && id < 200:
		return "traveler"
	case id >= 214000 && id < 215000:
		return "disc"
	}
	return "unknown"
}

func (c *statsTestCatalog) Rarity(id int) int {
	if c.IsFiveStar(id) {
		return 5
	}
	return c.items[id].Rarity
}
func (c *statsTestCatalog) IsFiveStar(id int) bool  { return c.ItemKind(id) != "unknown" }
func (c *statsTestCatalog) IsGachaItem(id int) bool { return id != 997 && id != 998 && id != 999 }
func (c *statsTestCatalog) PoolInfo(gid int) (poolInfo, bool) {
	info, ok := c.pools[gid]
	return info, ok
}
func (c *statsTestCatalog) BannerType(gid int) string { return c.pools[gid].Type }
func (c *statsTestCatalog) IsActivityPool(gid int) bool {
	return c.BannerType(gid) == "anniversary" || gid >= 100 && (gid < 10000 || gid >= 30000)
}
func (c *statsTestCatalog) PoolDisplayName(gid int) string {
	name := c.pools[gid].Name
	if name == "" {
		if c.IsActivityPool(gid) {
			return fmt.Sprintf("活动卡池 %d", gid)
		}
		return fmt.Sprintf("卡池 %d", gid)
	}
	if c.IsActivityPool(gid) && !strings.Contains(name, "活动") {
		return name + "（活动）"
	}
	return name
}

func readStatsArchive(t *testing.T, file string) viewInput {
	t.Helper()
	var archive struct {
		UID        string
		Categories map[int][]historyGroup
	}
	readStatsFixture(t, "testdata/baseline/input/"+file, &archive)
	input := viewInput{UID: archive.UID}
	for _, k := range slices.Sorted(maps.Keys(archive.Categories)) {
		input.Groups = append(input.Groups, archive.Categories[k]...)
	}
	return input
}

// Keep the expected JSON untyped so a missing field, null or empty array
// cannot silently acquire the Go DTO's zero value during comparison.
func assertStatsGolden(t *testing.T, actual any, expected json.RawMessage) {
	t.Helper()
	got, err := json.Marshal(actual)
	if err != nil {
		t.Fatal(err)
	}
	canonical := func(raw []byte) []byte {
		var value any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	got, want := canonical(got), canonical(expected)
	if !bytes.Equal(got, want) {
		gotLines, wantLines := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
		for i := range min(len(gotLines), len(wantLines)) {
			if gotLines[i] != wantLines[i] {
				t.Fatalf("JSON line %d: got %s; want %s", i+1, gotLines[i], wantLines[i])
			}
		}
		t.Fatalf("JSON length: got %d lines; want %d", len(gotLines), len(wantLines))
	}
}

func TestGachaGoldenResponses(t *testing.T) {
	const base = "testdata/baseline/"
	cat := loadStatsTestCatalog(t)
	views := map[string]*recordsView{}
	for key, file := range map[string]string{
		"10000001": "10000001.json", "10000002": "10000002.json",
		"default": "accounts/default/stellasora_gacha_archive.json",
	} {
		views[key] = buildRecordsView(readStatsArchive(t, file), cat)
	}
	var golden struct {
		Cases map[string]struct {
			Response struct{ Result json.RawMessage }
		}
	}
	var manifest struct {
		Requests []struct {
			Request struct {
				ID, Method string
				Params     json.RawMessage
			}
		}
	}
	readStatsFixture(t, base+"expected/responses.json", &golden)
	readStatsFixture(t, base+"manifest.json", &manifest)
	active := "10000001"
	for _, step := range manifest.Requests {
		r := step.Request
		view := views[active]
		expected := golden.Cases[r.ID].Response.Result
		switch r.Method {
		case "accounts.switch":
			var account struct{ Key string }
			if err := json.Unmarshal(r.Params, &account); err != nil {
				t.Fatal(err)
			}
			active = account.Key
		case "app.state":
			t.Run(r.ID, func(t *testing.T) {
				var state struct{ Summary json.RawMessage }
				if err := json.Unmarshal(expected, &state); err != nil {
					t.Fatal(err)
				}
				assertStatsGolden(t, view.Summary, state.Summary)
			})
		case "home.summary":
			t.Run(r.ID, func(t *testing.T) {
				// Cache summaries come from the caller. Replay those inputs and
				// independently compute account identity and recent real pulls.
				var caches struct{ Roster, Affinity CacheSummary }
				if err := json.Unmarshal(expected, &caches); err != nil {
					t.Fatal(err)
				}
				assertStatsGolden(t, buildHomeSummary(active, view.Summary.UID, view, caches.Roster, caches.Affinity), expected)
			})
		case "records.query":
			t.Run(r.ID, func(t *testing.T) {
				var params RecordsQueryParams
				if err := json.Unmarshal(r.Params, &params); err != nil {
					t.Fatal(err)
				}
				result, err := view.query(params)
				if err != nil {
					t.Fatal(err)
				}
				var items any = result.Pools
				if params.Mode == RecordsAll {
					items = result.Records
				}
				assertStatsGolden(t, struct {
					Items any `json:"items"`
					PageInfo
				}{items, result.PageInfo}, expected)
			})
		}
	}
}

func TestGachaRoundingAndNames(t *testing.T) {
	for _, tc := range []struct {
		value, want float64
		places      int
	}{{2.25, 2.2, 1}, {2.75, 2.8, 1}, {2.675, 2.67, 2}, {-2.25, -2.2, 1}} {
		if got := roundHalfEven(tc.value, tc.places); got != tc.want {
			t.Errorf("round(%g, %d) = %g, want %g", tc.value, tc.places, got, tc.want)
		}
	}
	for _, tc := range []struct {
		a, b string
		want bool
	}{{"菈 露（圣夜）", "菈露(圣夜)", true}, {"Straße", "STRASSE", true}, {"İ", "i\u0307", true},
		{"猫眼", "猫", false}, {"A\tB", "AB", false}} {
		if got := sameItemName(tc.a, tc.b); got != tc.want {
			t.Errorf("sameItemName(%q, %q) = %t", tc.a, tc.b, got)
		}
	}
}

func TestGachaUnknownPoolAndPity(t *testing.T) {
	cat := loadStatsTestCatalog(t)
	for _, ids := range [][]int{{997, 998, 999}, {997, 998, 211001}, {103, 211001}, {103, 211001, 211002}} {
		group := historyGroup{Gid: 33333, Ids: ids}
		view := buildRecordsView(viewInput{Groups: []historyGroup{group}}, cat)
		if len(view.Pools) != 1 || view.Pools[0].Category != categoryOther || view.Pools[0].Pulls != len(ids) {
			t.Errorf("unidentified pool must remain separate with all pulls: %v", view.Pools)
		}
		for _, c := range view.Summary.Categories {
			if c.Pulls != 0 || c.PityKnown {
				t.Fatalf("unknown pool affected %s", c.Name)
			}
		}
	}
	for _, tc := range []struct {
		groups []historyGroup
		pity   int
	}{{[]historyGroup{{Gid: 10901, Time: 1767196801, Ids: []int{103, 114, 103}}}, 3}, // no primary UP reset
		{[]historyGroup{{Gid: 10901, Time: 1767196801, Ids: []int{110, 114, 103}}}, 2}, // UP reset before off-banner
		{[]historyGroup{{Gid: 19999, Ids: []int{110, 114, 103}}}, 3},                   // unknown banner cannot establish a reset
		{[]historyGroup{{Gid: 10901, Time: 1767196801, Ids: []int{103, 107}}}, 2}} {
		view := buildRecordsView(viewInput{Groups: tc.groups}, cat)
		card := view.Summary.Categories[0]
		if card.Pity != tc.pity {
			t.Errorf("%v: pity = %d, want %d", tc.groups, card.Pity, tc.pity)
		}
		if card.Five == 0 && (card.Average != nil || view.Summary.Average != nil) {
			t.Error("zero five-stars must have a null average")
		}
	}
}

func TestGachaHolidayFeaturedAndChoice(t *testing.T) {
	for _, server := range serverOrder {
		t.Run(server, func(t *testing.T) {
			cat, err := loadCatalog("", serverProfiles[server])
			storageOK(t, err)
			when := time.Date(2026, 12, 22, 13, 0, 0, 0, sparkLocation).Unix()
			for _, tc := range []struct {
				gid, primary, secondary, other, card int
			}{{10166, 166, 158, 110, 0}, {20166, 214072, 214048, 214001, 1}} {
				h := historyGroup{Gid: tc.gid, Time: when, Ids: []int{tc.secondary}}
				view := buildRecordsView(viewInput{Groups: []historyGroup{h}}, cat)
				if view.Rows[0].Result != "副UP" || view.Summary.Categories[tc.card].Pity != 1 {
					t.Fatalf("secondary reset pity in %d: %+v", tc.gid, view)
				}
				h.Ids = []int{tc.primary, tc.other, tc.secondary}
				view = buildRecordsView(viewInput{Groups: []historyGroup{h}}, cat)
				if view.Rows[0].Result != "副UP" || view.Rows[1].Result != "歪" || view.Rows[2].Result != "UP" ||
					view.Summary.Categories[tc.card].Pity != 2 || view.Summary.Five != 3 {
					t.Fatalf("unexpected results for %d: %+v", tc.gid, view)
				}
			}
			view := buildRecordsView(viewInput{Groups: []historyGroup{
				{Gid: 10121, Time: when - 86400, Ids: []int{121, 103}},
				{Gid: 10166, Time: when, Ids: append(slices.Repeat([]int{103}, 119), 158)},
			}}, cat)
			pool := view.Pools[0]
			if !pool.Well || len(pool.Entries) != 2 || view.Summary.Five != 2 || view.Summary.Categories[0].Pity != 121 {
				t.Fatalf("incorrect cross-banner pity or reward: %+v", pool)
			}
			reward := pool.Entries[0]
			if !reward.Reward || reward.ItemID != 86023 || reward.Kind != "reward" || reward.Name == "" || reward.Result != "井" {
				t.Fatalf("expected a selection box, got %+v", reward)
			}
		})
	}
}

func TestGachaSparkWindow(t *testing.T) {
	cat := loadStatsTestCatalog(t)
	const start, end int64 = 1767196800, 1767369600 // Jan 1 and Jan 3, midnight UTC+8
	for _, n := range []int{119, 120, 240} {
		groups := []historyGroup{
			{Gid: 10901, Time: start - 1, Ids: []int{114}},
			{Gid: 10901, Time: start, Ids: slices.Repeat([]int{103}, n-1)},
			{Gid: 10901, Time: end - 1, Ids: []int{107}},
			{Gid: 10901, Time: end, Ids: []int{114}},
		}
		view := buildRecordsView(viewInput{Groups: groups}, cat)
		pool := view.Pools[0]
		if view.Summary.Pulls != n+2 || view.Summary.Five != 2 || len(view.recentFive(4)) != 2 {
			t.Fatalf("%d pulls: spark changed real pull counts", n)
		}
		if n == 119 {
			if pool.Well || len(pool.Entries) != 2 {
				t.Fatal("119 in-window pulls produced a reward")
			}
			continue
		}
		if !pool.Well || len(pool.Entries) != 3 {
			t.Fatalf("%d pulls: want a single reward; got %+v", n, pool)
		}
		reward := pool.Entries[1]
		if !reward.Reward || reward.Time != end-1 || reward.ItemID != 110 || reward.Interval != nil || reward.Result != "井" {
			t.Errorf("%d pulls: misplaced or incorrect reward %+v", n, reward)
		}
	}
}

func TestGachaQueryLimits(t *testing.T) {
	cat := loadStatsTestCatalog(t)
	view := buildRecordsView(viewInput{Groups: []historyGroup{{Gid: 1, Ids: slices.Repeat([]int{110}, 205)}}}, cat)
	page, err := view.query(RecordsQueryParams{})
	if err != nil || len(page.Pools) != 1 || page.PageSize != 50 {
		t.Fatalf("default query: %+v, %v", page.PageInfo, err)
	}
	if p := page.Pools[0]; len(p.Entries) != 60 || p.EntriesTotal != 205 {
		t.Errorf("entries = %d, total = %d", len(p.Entries), p.EntriesTotal)
	}
	page, err = view.query(RecordsQueryParams{Mode: RecordsAll, PageSize: 201, Page: 999})
	if err != nil || page.PageSize != 200 || page.Page != 2 || len(page.Records) != 5 {
		t.Errorf("clamped query: %+v, %v", page.PageInfo, err)
	}
	page, err = view.query(RecordsQueryParams{PageSize: -3})
	if err != nil || page.PageSize != 1 {
		t.Errorf("negative page size: %+v, %v", page.PageInfo, err)
	}
	for _, params := range []RecordsQueryParams{{Mode: "invalid"}, {Category: categoryAnniversary}} {
		if _, err := view.query(params); err == nil {
			t.Errorf("invalid filter accepted: %+v", params)
		}
	}
}
