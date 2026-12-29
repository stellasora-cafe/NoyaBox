package camp

import (
	"slices"
	"testing"

	"github.com/stellasora-cafe/noyabox/tracker"
)

func TestCampHiddenDrawMultiplicity(t *testing.T) {
	g := tracker.CampGroup{Category: 3, GID: 20166, Time: 1, IDs: []int{211001, 214072}}
	r := replica{}
	r.Remote.History = []tracker.CampGroup{g}
	r.enqueueHistory([]tracker.CampGroup{g})
	if len(r.Pending.History) != 0 {
		t.Fatal("legacy batch enqueued twice")
	}
	h := g
	h.IDs = []int{211002, 214072}
	for range 2 {
		r.enqueueHistory([]tracker.CampGroup{g, h})
	}
	if len(r.Pending.History) != 1 || !slices.Equal(r.Pending.History[0].IDs, []int{999, 214072}) || g.IDs[0] != 211001 || h.IDs[0] != 211002 {
		t.Fatal(r.Pending.History)
	}
	r.Remote.History = append(r.Remote.History, r.Pending.History...)
	r.Pending.History = nil
	r.enqueueHistory([]tracker.CampGroup{g, h})
	if len(r.Pending.History) != 0 {
		t.Fatal("fresh mirror replayed masked data")
	}
}
