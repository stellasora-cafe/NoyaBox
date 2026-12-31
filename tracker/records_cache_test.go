package tracker

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRecordPageBoundedAndIndependent(t *testing.T) {
	var view recordsView
	for i := range 43 {
		row := Record{GID: i % 3, Five: i%2 == 0, Activity: i%4 != 0}
		row.ItemID, row.Name = i, "旅人"
		view.Rows = append(view.Rows, row)
	}
	original := slices.Clone(view.Rows)
	gid := 1
	for _, asc := range []bool{true, false} {
		for _, size := range []int{-1, 0, 3, 8, 300} {
			for _, page := range []int{-1, 1, 2, 3, 4, math.MaxInt} {
				q := RecordsQueryParams{Mode: RecordsAll, PageSize: size, Page: page, Ascending: asc, GID: &gid, Query: "旅", Category: "activity", FourOnly: true}
				var want []Record
				for _, r := range original {
					if r.Activity && r.GID == gid && !r.Five {
						want = append(want, r)
					}
				}
				rows, info := recordsPage(want, q)
				got, err := view.query(q)
				storageOK(t, err)
				if got.PageInfo != info || !slices.Equal(got.Records, rows) || cap(got.Records) > info.PageSize {
					t.Fatalf("%+v got page %+v, want %+v", q, got.PageInfo, info)
				}
				got.Records[0].Kind = "mutated"
				if !slices.Equal(view.Rows, original) {
					t.Fatal("page changed the cached records")
				}
			}
		}
	}
	empty, err := view.query(RecordsQueryParams{Mode: RecordsAll, Query: "no match"})
	storageOK(t, err)
	if empty.Records == nil || empty.Total != 0 || empty.Page != 1 {
		t.Fatal("empty page must serialize as []")
	}
}

func TestRecordCacheChecksContentAndOwner(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "cn")
	root := t.TempDir()
	const uid = "000000001"
	const when = 1798171200
	storageOK(t, RestoreCamp(t.Context(), root, "cn", uid, []CampGroup{{Category: 1, GID: 10166, Time: when, IDs: []int{166}}}, nil, 0))
	c := newTestEngine(t, root, fixtureGame{}, nil, nil)
	path := filepath.Join(root, uid+".json")
	data := []byte("\xef\xbb\xbf" + `{"uid":"000000001","categories":{"1":[{"Gid":10166,"Time":1798171200,"Ids":[166],"NextPackage":4,"extra":{"keep":true}}]}}`)
	storageOK(t, os.WriteFile(path, data, 0600))
	info, err := os.Stat(path)
	storageOK(t, err)
	read := func(want int) {
		t.Helper()
		p, err := c.RecordsQuery(t.Context(), RecordsQueryParams{Mode: RecordsAll})
		storageOK(t, err)
		if len(p.Records) != 1 || p.Records[0].ItemID != want {
			t.Fatalf("unexpected page %+v", p)
		}
	}
	read(166)
	read(166)
	replace := func(from, to string) {
		t.Helper()
		data = bytes.Replace(data, []byte(from), []byte(to), 1)
		storageOK(t, os.WriteFile(path, data, 0600))
		storageOK(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
	}
	replace("[166]", "[110]")
	read(110)
	storageDo(t, c.e.store, func(tx *storageTx) {
		snap, err := tx.snapshot()
		storageOK(t, err)
		g := snap.Groups[0]
		if string(g.Extra["extra"]) != `{"keep":true}` || string(g.NextPackage) != "4" || tx.archiveGroupCount(snap.AccountKey) != 1 {
			t.Fatal("extended archive fields or count lost")
		}
	})
	// Archives using the legacy Groups field count only Categories in
	// the account picker, even when records are visible in the summary.
	const legacy = `{"uid":"000000001","groups":[{"Gid":10166,"Time":1798171200,"Ids":[110]}]}`
	storageOK(t, os.WriteFile(path, []byte(legacy), 0600))
	for range 2 {
		state, err := c.AppState(t.Context())
		storageOK(t, err)
		if state.Accounts[0].Groups != 0 || state.Summary.Pulls != 1 {
			t.Fatal("legacy account group count changed")
		}
	}
	storageOK(t, os.WriteFile(path, data, 0600))
	read(110)
	replace(uid, "000000002")
	if _, err := c.AppState(t.Context()); err == nil {
		t.Fatal("reused a view for another owner")
	}
	replace("000000002", uid)
	replace("[110]", `"bad"`)
	state, err := c.AppState(t.Context())
	storageOK(t, err)
	if state.Accounts[0].Groups != -1 || state.Summary.Pulls != 0 {
		t.Fatal("malformed record accepted")
	}
}

func TestRecordCacheConcurrentRestore(t *testing.T) {
	t.Setenv("STELLASORA_SERVER", "cn")
	root := t.TempDir()
	ctx := t.Context()
	groups := []CampGroup{
		{Category: 1, GID: 10166, Time: 1798171200, IDs: []int{166}},
		{Category: 3, GID: 20166, Time: 1798171201, IDs: []int{214072}},
		{Category: 2, GID: 1, Time: 1798171202, IDs: []int{103}},
	}
	restore := func(n int) error {
		return RestoreCamp(ctx, root, "cn", "000000001", groups[:n], nil, 0)
	}
	storageOK(t, restore(1))
	c := newTestEngine(t, root, fixtureGame{}, nil, nil)
	previous := 1
	check := func() {
		t.Helper()
		state, err := c.AppState(ctx)
		storageOK(t, err)
		n := state.Summary.Pulls
		if n < previous || n > len(groups) || state.Accounts[0].Groups != n {
			t.Fatalf("inconsistent snapshot after %d pulls: %+v", previous, state)
		}
		previous = n
	}
	check()
	done := make(chan error, 1)
	go func() {
		for n := 2; n <= len(groups); n++ {
			if err := restore(n); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 5 {
		check()
	}
	storageOK(t, <-done)
	check()
	page, err := c.RecordsQuery(ctx, RecordsQueryParams{Mode: RecordsAll})
	storageOK(t, err)
	if previous != len(groups) || page.Total != len(groups) || page.Records[0].ItemID != 103 {
		t.Fatalf("incomplete multi-category archive %+v", page)
	}
}

func TestFeaturedWindowRechecksEveryRecord(t *testing.T) {
	cat, err := loadCatalog("", serverProfiles["cn"])
	storageOK(t, err)
	const when = 1798171200
	groups := []historyGroup{
		{Gid: 10166, Time: 1, Ids: []int{166}},
		{Gid: 10166, Time: when, Ids: []int{166, 158, 110, 199, 214072}},
		{Gid: 10166, Time: when + 90*86400, Ids: []int{166}},
	}
	v := buildRecordsView(viewInput{Groups: groups}, cat)
	var results []string
	for _, row := range v.Rows {
		results = append(results, row.Result)
	}
	if !slices.Equal(results, []string{"未知", "未知", "未知", "歪", "副UP", "UP", "未知"}) {
		t.Fatal(results)
	}
}
