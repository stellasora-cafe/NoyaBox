package tracker

import (
	"context"
	"testing"
)

func BenchmarkRecordPagination(b *testing.B) {
	ctx := b.Context()
	const n = 5000
	var groups []CampGroup
	for i := range n {
		ids := []int{999, 999, 999, 999, 999, 999, 999, 999, 999, 103}
		if i%5 == 0 {
			ids[4] = 166
		}
		groups = append(groups, CampGroup{Category: 1, GID: 10166, Time: 1798171200 + int64(i), IDs: ids})
	}
	root := b.TempDir()
	if err := RestoreCamp(ctx, root, "cn", "000000001", groups, nil, 0); err != nil {
		b.Fatal(err)
	}
	c, err := Start(ctx, Options{OutputDir: root, Offline: true}, nil)
	if err != nil {
		b.Fatal(err)
	}
	defer c.Close(context.Background())
	q := RecordsQueryParams{Mode: RecordsAll, Page: 1, PageSize: 8, Analyze: true}
	page, err := c.RecordsQuery(ctx, q)
	if err != nil || page.Total != n+n/5 {
		b.Fatalf("synthetic archive has %d rows, error %v", page.Total, err)
	}
	b.Run("View", func(b *testing.B) {
		for b.Loop() {
			page, err := c.e.view.query(q)
			if err != nil || len(page.Records) != 8 {
				b.Fatalf("got %d records, error %v", len(page.Records), err)
			}
		}
	})
	b.Run("Client", func(b *testing.B) {
		for b.Loop() {
			page, err := c.RecordsQuery(ctx, q)
			if err != nil || len(page.Records) != 8 {
				b.Fatalf("got %d records, error %v", len(page.Records), err)
			}
		}
	})
	b.Run("FirstState", func(b *testing.B) {
		for b.Loop() {
			fresh, err := Start(ctx, Options{OutputDir: root, Offline: true}, nil)
			if err != nil {
				b.Fatal(err)
			}
			state, err := fresh.AppState(ctx)
			if closeErr := fresh.Close(ctx); closeErr != nil {
				b.Fatal(closeErr)
			}
			if err != nil || state.Summary.Pulls != n*10 || len(state.Accounts) != 1 || state.Accounts[0].Groups != n {
				b.Fatalf("unexpected state, error %v", err)
			}
		}
	})
}
