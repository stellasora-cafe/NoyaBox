//go:build integration

package camp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stellasora-cafe/noyabox/tracker"
)

// Build with go test -tags integration -c ./camp. Supply that binary as
// NOYABOX_INTEGRATION_BIN to the isolated Trekker Camp game-profiles e2e test.
// Vitest issues an OAuth token for a disposable account and sends it over stdin.
type backendLoopback struct {
	host  string
	local *http.Transport
}

func (b backendLoopback) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme+"://"+req.URL.Host != Origin || !strings.HasPrefix(req.URL.Path, "/api/game-profiles/") {
		return nil, errors.New("unexpected integration target")
	}
	testReq := req.Clone(req.Context())
	testReq.URL.Scheme, testReq.URL.Host, testReq.Host = "http", b.host, b.host
	return b.local.RoundTrip(testReq)
}

func TestCampBackendIntegration(t *testing.T) {
	if os.Getenv("NOYABOX_INTEGRATION_BIN") == "" {
		t.Skip("run via the Trekker Camp game-profiles e2e suite")
	}
	var fixture struct {
		Port           int
		OwnerID, Token string
	}
	if json.NewDecoder(os.Stdin).Decode(&fixture) != nil || fixture.Port < 1024 || fixture.Port > 65535 || fixture.OwnerID == "" || fixture.Token == "" {
		t.Fatal("invalid integration fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	local := &http.Transport{}
	defer local.CloseIdleConnections()
	device := func() *worker {
		w := newWorker(Options{Directory: t.TempDir()})
		w.api.http.Transport = backendLoopback{net.JoinHostPort("127.0.0.1", strconv.Itoa(fixture.Port)), local}
		w.api.token = fixture.Token
		if err := w.api.post(ctx, "list", struct{}{}, &w.user); err != nil || w.user.OwnerID != fixture.OwnerID {
			t.Fatalf("list did not identify temporary account: %v", err)
		}
		return w
	}
	a := device()
	const uid = "123456789"
	var cn Summary
	for _, region := range []string{"cn", "bili", "jp", "tw", "intl", "kr"} {
		var binding Summary
		if err := a.api.post(ctx, "bind", map[string]string{"uid": uid, "region": region}, &binding); err != nil || !binding.valid() || binding.Region != region || binding.UID != uid || !binding.Active {
			t.Fatalf("%s bind: %v", region, err)
		}
		if region == "cn" {
			cn = binding
		}
	}
	b := device()
	if len(b.user.Profiles) != 6 {
		t.Fatal("six regions did not produce six separate bindings")
	}
	groups := func(start, count int, reverse bool) []tracker.CampGroup {
		var out []tracker.CampGroup
		for i := range count {
			ids := []int{121, 166, 156, 166, 156, 121, 121, 121, 156, 156}
			if reverse {
				slices.Reverse(ids)
			}
			out = append(out, tracker.CampGroup{Category: 1, GID: 10001, Time: 1700000000 + int64(start+i), IDs: ids})
		}
		return out
	}
	now := time.Now().UnixMilli()
	zero, avatar, prefix, suffix, signature := 0, 166, 23, 42, "旅人营地"
	profile := tracker.CampProfile{
		Nickname: "CampTest", Level: 51, AvatarID: &avatar, FrameID: &zero, ShowSkinID: &zero, TitlePrefix: &prefix, TitleSuffix: &suffix, Signature: &signature,
		Titles:  &[]tracker.CampTitle{{ID: 103, Level: 2}, {ID: 0}},
		Members: &[]tracker.CampMember{{ID: 166, Name: "小禾（圣夜）", Level: 90}, {ID: 156, Name: "小禾", Level: 90}, {ID: 121, Name: "尘沙（源初）", Level: 90}},
	}
	affinity := []tracker.AffinityEntry{{ID: 166, Name: "小禾（圣夜）", Level: 2, Exp: 3, Need: 10, Ratio: 0.3, Favorite: true}}
	ar, br := &replica{}, &replica{}
	ar.observe(tracker.CampReading{UID: uid, Profile: profile, History: groups(0, 30, false), Affinity: affinity}, now)
	br.observe(tracker.CampReading{UID: uid, Profile: tracker.CampProfile{Nickname: "stale"}, History: groups(26, 5, true)}, now-1000)
	exchange := func(w *worker, r *replica, want int) {
		t.Helper()
		if err := w.exchange(ctx, cn, r); err != nil {
			t.Fatalf("exchange: %v", err)
		}
		if !r.Pending.empty() || !reflect.DeepEqual(r.Remote.Profile, &profile) || !reflect.DeepEqual(r.Remote.Affinity, affinity) || pullCount(r.Remote.History) != want {
			t.Fatalf("incorrect restored data, expected %d pulls", want)
		}
		dir := filepath.Join(cn.dir(w.root(), w.user.OwnerID), "tracker")
		stored, err := tracker.LegacyCampGroups(dir, cn.UID)
		if err != nil || pullCount(stored) != want {
			t.Fatalf("tracker mirror: %v", err)
		}
	}
	exchange(a, ar, 300)
	exchange(b, br, 310)
	exchange(a, ar, 310)
	exchange(device(), &replica{}, 310)
	// Identical draws with the same second can appear twice in a later import.
	// Preserve their observed multiplicity and ignore a replay from another PC.
	twins := append(groups(30, 1, false), groups(30, 1, true)...)
	ar.enqueueHistory(twins)
	exchange(a, ar, 320)
	br.enqueueHistory(twins)
	exchange(b, br, 320)
	// The real HTTP server caps each sync request at 1 MiB. A large archive
	// must reach the server in full and remain restorable on a fresh device.
	large := groups(31, 12500, false)
	if raw, err := json.Marshal(large); err != nil || len(raw) <= 1<<20 {
		t.Fatal("expected a fixture larger than one backend request")
	}
	ar.enqueueHistory(large)
	exchange(a, ar, 125320)
	exchange(device(), &replica{}, 125320)
	if err := a.api.post(ctx, "unbind", update{ID: cn.ID, Revision: cn.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.exchange(ctx, cn, br); err == nil {
		t.Fatal("stale binding still accepted")
	}
	// The temporary account revokes this one OAuth grant. Both devices must stop
	// retrying as soon as the backend no longer accepts it.
	body, err := json.Marshal(map[string]string{"token": fixture.Token})
	if err != nil {
		t.Fatal(err)
	}
	revoke, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(fixture.Port)+"/api/i/revoke-token", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	revoke.Header.Set("Authorization", "Bearer "+fixture.Token)
	revoke.Header.Set("Content-Type", "application/json")
	revoke.Header.Set("X-Camp-Client", "third-party-v1")
	res, err := local.RoundTrip(revoke)
	if err != nil {
		t.Fatal("could not revoke temporary grant")
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke: HTTP %d", res.StatusCode)
	}
	if err := a.api.post(ctx, "list", struct{}{}, &a.user); !errors.Is(err, errUnauthorized) {
		t.Fatalf("list should require new authorization after revoke, got %v", err)
	}
	if err := b.exchange(ctx, cn, br); !errors.Is(err, errUnauthorized) {
		t.Fatalf("exchange should require new authorization after revoke, got %v", err)
	}
}
