package tracker

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDrawPrivacyImportAndReimport(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "cn")
	s := storageOpen(t, t.TempDir())
	storageDo(t, s, func(tx *storageTx) {
		input := filepath.Join(t.TempDir(), "synthetic.json")
		storageOK(t, writeDiskFile(input, []byte(`{"categories":{"3":[
 {"Gid":20166,"Time":1798171200,"Ids":[211001,213001,214072,212002],"itemNames":["朝霭"]},
 {"Gid":20166,"Time":1798171200,"Ids":[211002,213001,214072,212002]}
 ]}}`)))
		added, err := tx.importFile(input)
		storageOK(t, err)
		if added.AddedPulls != 8 || added.AddedGroups != 2 {
			t.Fatal(added)
		}
		files, err := tx.exportRecords(t.TempDir())
		storageOK(t, err)
		for _, path := range files.Files {
			data := storageBytes(t, path)
			for _, forbidden := range []string{"211001", "211002", "212002", "朝霭"} {
				if bytes.Contains(data, []byte(forbidden)) {
					t.Fatal(path, forbidden)
				}
			}
		}
		for _, path := range append(files.Files, input) {
			replay, err := tx.importFile(path)
			storageOK(t, err)
			if replay.AddedGroups != 0 || replay.AddedPulls != 0 {
				t.Fatal(path, replay)
			}
		}
		snap, err := tx.snapshot()
		storageOK(t, err)
		if len(snap.Groups) != 2 || savedDrawKey(snap.Groups[0]) == savedDrawKey(snap.Groups[1]) {
			t.Fatal(snap.Groups)
		}
		for _, g := range snap.Groups {
			if !slices.Equal(g.Ids, []int{999, 213001, 214072, 999}) {
				t.Fatal(g)
			}
		}
		cat, err := loadCatalog("", serverProfiles["cn"])
		storageOK(t, err)
		v := buildRecordsView(viewInput{Groups: snap.Groups}, cat)
		if len(v.Rows) != 4 || v.Summary.Pulls != 8 || v.Summary.Five != 2 || v.Summary.Four != 2 || v.Summary.Categories[1].PityKnown {
			t.Fatal(v)
		}
		original, err := sanitizeGachaCategories(storageBytes(t, input))
		storageOK(t, err)
		merged := mergeGachaCategories(original, snap.Categories)
		if len(merged[3]) != 2 || merged[3][0].Ids[0] != 211001 || merged[3][0].Extra["itemNames"] == nil {
			t.Fatal("historical original replaced")
		}
	})
}

func TestDrawAnalysisBoundaries(t *testing.T) {
	when := time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC).Unix()
	for _, server := range serverOrder {
		cat, err := loadCatalog("", serverProfiles[server])
		storageOK(t, err)
		groups := []historyGroup{
			{Gid: 10166, Time: when, Ids: []int{211001, 166, 211002, 110, 103, 158, 999}},
			{Gid: 20166, Time: when + 1, Ids: []int{213001, 214072, 999}},
			{Gid: 5, Time: when + 2, Ids: []int{110}},
		}
		old := buildRecordsView(viewInput{Groups: groups}, cat)
		raw := encodeTest(t, groups)
		h := history{1: slices.Clone(groups)}
		minimizeDraws(h, cat)
		if !bytes.Equal(raw, encodeTest(t, groups)) {
			t.Fatal("redaction mutated caller")
		}
		v := buildRecordsView(viewInput{Groups: h[1]}, cat)
		if !bytes.Equal(encodeTest(t, v), encodeTest(t, old)) {
			t.Fatal("stats changed after redaction", server)
		}
		c := v.Summary.Categories[0]
		if !c.PityKnown || c.Pity != 5 || c.SinceFive == nil || *c.SinceFive != 1 {
			t.Fatal(c)
		}
		p, err := v.query(RecordsQueryParams{Mode: RecordsAll, Analyze: true, FourOnly: true, Category: categoryTravelerLimited, Query: "missing"})
		storageOK(t, err)
		d := p.Analysis
		if p.Total != 0 || d.Pulls != 7 || d.Five != 3 || d.Four != 1 || d.UP != 1 || d.Off != 1 || d.Secondary != 1 || d.Scale != 2 || !d.Recent[2].Partial {
			t.Fatal(d)
		}
		for _, g := range []historyGroup{{Gid: 19999, Time: when, Ids: []int{110}}, {Gid: 10166, Time: when, Ids: []int{199}}, {Gid: 10166, Time: 1, Ids: []int{166}}} {
			u := buildRecordsView(viewInput{Groups: []historyGroup{g}}, cat)
			if u.Rows[0].Result != "未知" || u.Summary.Categories[0].PityKnown {
				t.Fatal(server, u.Rows)
			}
		}
	}
}

func TestDrawLongHistory(t *testing.T) {
	cat, err := loadCatalog("", serverProfiles["cn"])
	storageOK(t, err)
	ids := slices.Repeat([]int{211001, 110, 103, 214001}, 2000)
	v := buildRecordsView(viewInput{Groups: []historyGroup{{Gid: 1, Time: 2, Ids: ids}}}, cat)
	page, err := v.query(RecordsQueryParams{Analyze: true, Mode: RecordsAll, FourOnly: true, Page: 1000, PageSize: 30})
	storageOK(t, err)
	if page.Total != 2000 || page.Page != 67 || len(page.Records) != 20 || len(page.Analysis.Recent) != RecentLimit || page.Analysis.Items[0].Count != 2000 {
		t.Fatal(page.PageInfo)
	}
	b, err := json.Marshal(page.Analysis)
	storageOK(t, err)
	if bytes.Contains(b, []byte("211001")) {
		t.Fatal("three-star details leaked")
	}
}

func TestJapanBannerAndRewardUseSameCalendar(t *testing.T) {
	cat, err := loadCatalog("", serverProfiles["jp"])
	storageOK(t, err)
	const gid = 10166
	pool, ok := cat.PoolInfo(gid)
	if !ok {
		t.Fatal("missing JP banner fixture")
	}
	end, err := time.ParseInLocation(time.DateOnly, pool.End, time.FixedZone("JST", 9*3600))
	storageOK(t, err)
	nextDay := end.AddDate(0, 0, 1).Unix()
	ids := slices.Repeat([]int{hiddenPull}, sparkPulls)
	ids[len(ids)-1] = 166
	for _, tc := range []struct {
		stamp  int64
		result string
		reward bool
	}{{nextDay - 1, "UP", true}, {nextDay, "未知", false}} {
		view := buildRecordsView(viewInput{Groups: []historyGroup{{Gid: gid, Time: tc.stamp, Ids: ids}}}, cat)
		if len(view.Rows) != 1 || view.Rows[0].Result != tc.result || view.Pools[0].Well != tc.reward {
			t.Fatalf("JP calendar mismatch at %d, got rows %v and reward %v", tc.stamp, view.Rows, view.Pools[0].Well)
		}
	}
}

func TestDrawTiedBatchesDoNotInventIntervals(t *testing.T) {
	cat, err := loadCatalog("", serverProfiles["cn"])
	storageOK(t, err)
	view := buildRecordsView(viewInput{Groups: []historyGroup{
		{Gid: 1, Time: 17, Ids: []int{999, 110, 999, 110}},
		{Gid: 1, Time: 17, Ids: []int{110, 999}},
	}}, cat)
	known := 0
	for _, row := range view.Rows {
		if row.Interval != nil {
			known++
			if *row.Interval != 2 || row.Partial {
				t.Fatalf("unexpected interval %v", row)
			}
		}
	}
	c := view.Summary.Categories[2]
	if known != 1 || c.Pulls != 6 || c.SinceFive != nil || c.PityKnown {
		t.Fatal("could not disambiguate the last batch", known, c)
	}
}
