package camp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/stellasora-cafe/noyabox/tracker"
)

func TestConnectOnStart(t *testing.T) {
	for _, tc := range []struct {
		name, saved   string
		explicit      bool
		status, opens int
	}{
		{"missing on startup", "", false, 0, 0},
		{"broken on startup", "broken", false, 0, 0},
		{"expired on startup", "saved", false, 401, 0},
		{"first connection", "", true, 0, 1},
		{"unreadable grant", "broken", true, 0, 1},
		{"valid grant", "saved", true, 200, 0},
		{"revoked grant", "saved", true, 403, 1},
		{"temporary outage", "saved", true, 503, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opens, requests := 0, 0
			w := newWorker(Options{Directory: t.TempDir(), ConnectOnStart: tc.explicit, Browser: func(string) error {
				opens++
				return errors.New("synthetic browser")
			}})
			user := account{OwnerID: "fixture", Username: "fixture"}
			switch tc.saved {
			case "saved":
				if runtime.GOOS != "windows" {
					t.Skip("Windows DPAPI")
				}
				if err := (credentials{"fixture-token", user}).save(w.authPath()); err != nil {
					t.Fatal(err)
				}
			case "broken":
				if err := writeFile(w.authPath(), []byte("unreadable")); err != nil {
					t.Fatal(err)
				}
			}
			w.processes = func(context.Context) ([]tracker.Process, error) { return nil, nil }
			w.api.http.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/api/game-profiles/list" || tc.status == 0 {
					t.Fatal("unexpected request", req.URL.Path)
				}
				requests++
				return reply(tc.status, user)
			})
			err := w.perform(t.Context(), w.initialCommand())
			if opens != tc.opens || (requests == 1) != (tc.status != 0) {
				t.Fatalf("browser opens=%d requests=%d, err=%v", opens, requests, err)
			}
			if tc.status == 200 && (err != nil || w.user.OwnerID != user.OwnerID) {
				t.Fatal("valid grant not restored", err)
			}
			if tc.status == 503 && (!errors.Is(err, errUnavailable) || w.api.token == "") {
				t.Fatal("offline grant must remain available", err)
			}
		})
	}
}

func TestCampOfflineFieldsAndMultiplicity(t *testing.T) {
	sign, clear := "old", ""
	a := tracker.CampGroup{Category: 1, GID: 101, Time: 1700000011, IDs: []int{121, 166}}
	b := a
	b.IDs = []int{166, 121}
	r := replica{Remote: archive{data: data{Profile: &tracker.CampProfile{Nickname: "camp", Signature: &sign, Titles: &[]tracker.CampTitle{{ID: 203}}}, History: []tracker.CampGroup{a}}}}
	r.observe(tracker.CampReading{Profile: tracker.CampProfile{Nickname: "camp", Signature: &clear}, History: []tracker.CampGroup{b}}, 1)
	if *r.Remote.Profile.Signature != "old" || *r.Pending.Profile.Signature != "" || len(r.Pending.History) > 0 {
		t.Fatal("cleared an unobserved value or reordered a ten-pull")
	}
	for i := range 4 {
		r.observe(tracker.CampReading{Profile: tracker.CampProfile{Nickname: "camp", Titles: &[]tracker.CampTitle{}}, History: []tracker.CampGroup{b, b}}, int64(i+2))
	}
	if len(r.Earlier) != 1 || r.Earlier[0].ProfileAt != 1 || *r.Earlier[0].Profile.Signature != "" || r.Pending.Profile.Titles == nil || len(*r.Remote.Profile.Titles) != 1 || len(r.Pending.History) != 2 || !slices.Equal(a.IDs, []int{121, 166}) {
		t.Fatal("lost partial changes or repeated groups", r)
	}
}

func TestCampLoop(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows credentials")
	}
	now := time.Unix(1800000000, 0)
	ctx := t.Context()
	var state State
	w := newWorker(Options{Directory: t.TempDir(), Changed: func(s State) { state = s }, Region: func(tracker.Process) string { return "bili" }})
	w.now = func() time.Time { return now }
	w.api.token = "test"
	w.user = account{OwnerID: "owner", Username: "fixture"}
	user := w.user
	p := Summary{ID: "test", Region: "bili", UID: "1234567", Active: true, Revision: 1}
	cloud := archive{Summary: p, data: data{History: []tracker.CampGroup{}}}
	procs := []tracker.Process{{PID: 1, Path: "test.exe"}}
	w.processes = func(context.Context) ([]tracker.Process, error) { return procs, nil }
	reads, uploads := 0, 0
	zero, signature := 0, ""
	live := tracker.CampReading{UID: p.UID, Profile: tracker.CampProfile{Nickname: "player", Level: 51, AvatarID: &zero, TitlePrefix: &zero, TitleSuffix: &zero, Signature: &signature, Titles: &[]tracker.CampTitle{{ID: 203}}, Members: &[]tracker.CampMember{}}, Affinity: []tracker.AffinityEntry{{ID: 166, Name: "sample", Level: 5}}}
	w.read = func(_ context.Context, _ tracker.Process, region string, allow func(string) bool) (tracker.CampReading, error) {
		reads++
		if reads == 1 {
			return tracker.CampReading{}, errors.New("loading")
		}
		if !allow(live.UID) {
			return tracker.CampReading{UID: live.UID, Profile: live.Profile}, nil
		}
		return live, nil
	}
	online := true
	w.api.http.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Authorization") != "Bearer test" {
			t.Fatal("missing credentials")
		}
		switch filepath.Base(req.URL.Path) {
		case "list":
			return reply(200, user)
		case "bind":
			user.Profiles = []Summary{p}
			return reply(200, p)
		case "unbind":
			user.Profiles[0].Active = false
			user.Profiles[0].Revision++
			return reply(204, nil)
		case "sync":
			var u update
			if err := json.NewDecoder(req.Body).Decode(&u); err != nil || u.ID != p.ID || u.Revision != 1 || !user.Profiles[0].Active {
				t.Fatal("wrong sync target", err)
			}
			if !online {
				return reply(503, nil)
			}
			if !u.data.empty() {
				uploads++
			}
			if u.Profile != nil {
				raw, _ := json.Marshal(u.Profile)
				if err := json.Unmarshal(raw, &cloud.Profile); err != nil {
					t.Fatal(err)
				}
				cloud.ProfileAt = u.ProfileAt
			}
			if u.Affinity != nil {
				cloud.Affinity = u.Affinity
				cloud.AffinityAt = u.AffinityAt
			}
			cloud.History = append(cloud.History, u.History...)
			return reply(200, struct {
				archive
				History []tracker.CampGroup `json:"history"`
			}{cloud, cloud.History})
		default:
			t.Fatalf("unexpected call %s", req.URL.Path)
			return nil, nil
		}
	})
	step := func(wait time.Duration, c Command) {
		t.Helper()
		now = now.Add(wait)
		c.OwnerID = w.user.OwnerID
		if err := w.perform(ctx, c); err != nil {
			t.Fatal(err)
		}
		w.emit()
	}
	step(0, Command{})
	step(5*time.Second, Command{})
	if reads != 1 || len(state.Discoveries) != 0 {
		t.Fatal("missing backoff")
	}
	step(5*time.Second, Command{})
	if reads != 2 || len(state.Discoveries) != 1 || uploads != 0 {
		t.Fatal("missing consent", state)
	}
	step(0, Command{Action: "skip", Candidate: state.Discoveries[0]})
	if !state.Discoveries[0].Skipped || uploads != 0 {
		t.Fatal("skip did not stick")
	}
	live.UID = "7654321"
	if err := w.perform(ctx, Command{Action: "bind", Candidate: state.Discoveries[0], OwnerID: w.user.OwnerID}); err == nil || len(user.Profiles) > 0 {
		t.Fatal("stale confirmation accepted")
	}
	live.UID = p.UID
	step(time.Second, Command{})
	step(0, Command{Action: "bind", Candidate: state.Discoveries[0]})
	if uploads != 1 || len(state.Cards) != 1 || len(state.Discoveries) != 0 || state.Cards[0].Travelers != 1 || !state.Cards[0].WaitingHistory || state.Status != "等待游戏加载招募记录" {
		t.Fatal("initial sync", state)
	}
	for i := range 3 {
		live.History = append(live.History, tracker.CampGroup{Time: 1700000000 + int64(i), Category: 1, GID: 10001, IDs: []int{166, 121, 156, 166, 121, 156, 166, 121, 156, 166}})
	}
	live.Profile.Titles = &[]tracker.CampTitle{{ID: 112166, Level: 23}}
	online = false
	now = now.Add(10 * time.Second)
	if err := w.tick(ctx); !errors.Is(err, errUnavailable) {
		t.Fatal(err)
	}
	w.emit()
	if state.Cards[0].WaitingHistory {
		t.Fatal("a failed upload should not ask the player to reopen loaded history")
	}
	w.copies = map[string]*replica{}
	r, err := w.replica(p)
	if err != nil || pullCount(r.Pending.History) != 30 || r.Pending.Profile.Titles == nil {
		t.Fatal("pending not durable", err)
	}
	online = true
	procs = nil
	step(31*time.Second, Command{})
	if len(w.active) != 0 || state.Status != "等待游戏启动" || state.Cards[0].Pulls != 30 || uploads != 2 || !reflect.DeepEqual(cloud.Profile.Titles, live.Profile.Titles) {
		t.Fatal("resume on exit", state)
	}
	procs = []tracker.Process{{PID: 2}}
	step(time.Second, Command{})
	step(4*time.Minute, Command{})
	if uploads != 2 || len(state.Discoveries) != 0 {
		t.Fatal("redundant upload or prompt")
	}
	live.UID = "567890"
	step(3*time.Minute, Command{})
	if len(state.Discoveries) != 1 || state.Discoveries[0].UID != live.UID || uploads != 2 {
		t.Fatal("switched to new account", state)
	}
	live.UID = p.UID
	step(0, Command{Action: "unbind", Target: p})
	if len(state.Cards) != 0 || len(state.Discoveries) != 1 || !state.Discoveries[0].Skipped {
		t.Fatal("unbind caused automatic rebind", state)
	}
	if err := w.perform(ctx, Command{Action: "logout", OwnerID: "other"}); err == nil || w.api.token == "" {
		t.Fatal("stale action")
	}
	step(0, Command{Action: "logout"})
	if _, err := os.Stat(w.authPath()); !os.IsNotExist(err) || w.user.OwnerID != "" || state.OwnerID != "" {
		t.Fatal("credentials retained")
	}
}

func TestCampWaitingHistory(t *testing.T) {
	var state State
	w := newWorker(Options{Directory: t.TempDir(), Changed: func(s State) { state = s }, Region: func(tracker.Process) string { return "cn" }})
	w.user = account{OwnerID: "owner", Profiles: []Summary{
		{ID: "one", Region: "cn", UID: "123456", Active: true, Revision: 1},
		{ID: "two", Region: "cn", UID: "654321", Active: true, Revision: 1},
		{ID: "three", Region: "bili", UID: "123456", Active: true, Revision: 1},
	}}
	history := []tracker.CampGroup{{Category: 1, GID: 10001, Time: 1700000000, IDs: []int{166}}}
	for _, p := range w.user.Profiles {
		w.copies[p.ID] = &replica{Remote: archive{Summary: p, data: data{History: history}}}
	}
	now := time.Unix(1800000000, 0)
	w.now = func() time.Time { return now }
	procs := []tracker.Process{{PID: 1}}
	w.processes = func(context.Context) ([]tracker.Process, error) { return procs, nil }
	live := tracker.CampReading{UID: "123456"}
	var readErr error
	w.read = func(context.Context, tracker.Process, string, func(string) bool) (tracker.CampReading, error) {
		return live, readErr
	}
	check := func(wait time.Duration, waiting string) {
		t.Helper()
		now = now.Add(wait)
		if err := w.scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.emit()
		if len(state.Cards) != 3 {
			t.Fatal("missing cards", state)
		}
		for _, c := range state.Cards {
			if c.WaitingHistory != (c.ID == waiting) {
				t.Fatalf("waiting for %q, got %+v", waiting, state.Cards)
			}
		}
	}
	check(0, "one")
	if state.Cards[0].Pulls != 1 || state.Status != "正在补读个人资料，请打开游戏好友页" {
		t.Fatal("cloud totals or profile retry priority lost", state)
	}
	check(time.Second, "one") // Retain the hint between scheduled reads.
	live.UID = "654321"
	check(time.Minute, "two")
	readErr = errors.New("loading")
	check(time.Minute, "")
	readErr = nil
	check(2*time.Minute, "two")
	live.UID = "765432"
	check(2*time.Minute, "")
	live.UID = "123456"
	check(3*time.Minute, "one")
	w.user.Profiles[0].Revision++
	check(time.Second, "") // A new binding must not inherit the old session's hint.
	check(2*time.Minute, "one")
	procs = nil
	check(time.Second, "")
}

func TestCampRevertWhileOffline(t *testing.T) {
	a, b := "old", "changed"
	first := []tracker.AffinityEntry{{ID: 1, Level: 1}, {ID: 2, Level: 2}}
	second := []tracker.AffinityEntry{{ID: 1, Level: 1}, {ID: 2, Level: 3}}
	r := replica{Remote: archive{data: data{Profile: &tracker.CampProfile{Nickname: "camp", Signature: &a}, Affinity: first}}}
	r.observe(tracker.CampReading{Profile: tracker.CampProfile{Nickname: "camp", Signature: &b}, Affinity: second}, 2)
	if r.observe(tracker.CampReading{Affinity: first[:1]}, 3) || !reflect.DeepEqual(r.Pending.Affinity, second) {
		t.Fatal("partial affinity replaced full data")
	}
	r.observe(tracker.CampReading{Profile: tracker.CampProfile{Nickname: "camp", Signature: &a}, Affinity: first}, 4)
	file := filepath.Join(t.TempDir(), "sync.json")
	if err := store(file, &r); err != nil {
		t.Fatal(err)
	}
	var restored replica
	if err := load(file, &restored); err != nil || restored.Pending.ProfileAt != 4 || *restored.Pending.Profile.Signature != a || !reflect.DeepEqual(restored.Pending.Affinity, first) {
		t.Fatal("stale pending values after restart", err)
	}
}

func TestCampLargeHistory(t *testing.T) {
	var groups []tracker.CampGroup
	for i := range 18000 {
		groups = append(groups, tracker.CampGroup{Category: 1, GID: 12345, Time: 1700000000 + int64(i), IDs: []int{123, 166, 121, 123, 166, 121, 123, 166, 121, 121}})
	}
	groups = append(groups, groups[0])
	batches, err := historyBatches(groups)
	if err != nil || len(batches) < 2 || groupKey(batches[0][0]) != groupKey(batches[0][1]) {
		t.Fatal("not partitioned by identity", err)
	}
	total := 0
	for _, batch := range batches {
		raw, _ := json.Marshal(update{ID: "test", Revision: 1, data: data{History: batch}})
		if len(raw) >= 1<<20 {
			t.Fatal("request larger than Camp limit")
		}
		total += len(batch)
	}
	if total != len(groups) {
		t.Fatal("dropped groups")
	}
}

func TestCampIsolation(t *testing.T) {
	p := Summary{ID: "A", UID: "12345", Region: "cn", Revision: 1, Active: true}
	dir := p.dir("root", "first")
	if dir == p.dir("root", "second") {
		t.Fatal("shared owner directory")
	}
	for _, change := range []func(*Summary){func(s *Summary) { s.Region = "bili" }, func(s *Summary) { s.Revision++ }, func(s *Summary) { s.UID = "123456" }, func(s *Summary) { s.ID = "second" }} {
		q := p
		change(&q)
		if p.matches(q) || dir == q.dir("root", "first") {
			t.Fatal("crossed bindings")
		}
	}
}
