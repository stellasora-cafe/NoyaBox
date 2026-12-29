package camp

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stellasora-cafe/noyabox/tracker"
)

var uidPattern = regexp.MustCompile("^[1-9][0-9]{4,14}$")

func (s Summary) valid() bool {
	return s.ID != "" && uidPattern.MatchString(s.UID) && s.Revision > 0 && slices.Contains([]string{"cn", "bili", "jp", "tw", "intl", "kr"}, s.Region)
}
func (s Summary) key() string { return s.Region + "/" + s.UID }
func (s Summary) matches(t Summary) bool {
	return s.valid() && s.ID == t.ID && s.Revision == t.Revision && s.key() == t.key() && s.Active && t.Active
}
func (s Summary) dir(root, owner string) string {
	digest := sha256.Sum256([]byte(owner + "\x00" + s.ID))
	return filepath.Join(root, fmt.Sprintf("%x", digest[:16]), s.Region, s.UID, strconv.FormatInt(s.Revision, 10))
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func store(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFile(path, b)
}
func load(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

type credentials struct {
	Token   string
	Account account
}

func (c credentials) save(path string) error {
	plain, err := json.Marshal(c)
	if err != nil {
		return err
	}
	defer clear(plain)
	b, err := protect(plain, true)
	if err != nil {
		return err
	}
	return writeFile(path, b)
}
func readCredentials(path string) (credentials, error) {
	var c credentials
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	plain, err := protect(b, false)
	if err != nil {
		return c, err
	}
	defer clear(plain)
	if json.Unmarshal(plain, &c) != nil || c.Token == "" || c.Account.OwnerID == "" {
		return credentials{}, errors.New("本机授权记录不完整，请重新连接")
	}
	return c, nil
}

// The queue is scoped to a single owner, profile and binding generation.
// Unbinding or deleting makes stale queues unreachable, even after a restart.
type replica struct {
	Legacy         int `json:"-"`
	AcceptedLegacy bool
	retry          time.Time
	Remote         archive
	Pending        data
	// Preserve timestamps of fields seen offline but absent in later reads.
	Earlier  []data `json:",omitempty"`
	LastSync time.Time
}

func groupKey(g tracker.CampGroup) string {
	ids := slices.Clone(g.IDs)
	slices.Sort(ids)
	var b strings.Builder
	fmt.Fprintf(&b, "%d/%d/%d", g.Category, g.GID, g.Time)
	for _, id := range ids {
		fmt.Fprintf(&b, "/%d", id)
	}
	return b.String()
}
func (r *replica) enqueueHistory(groups []tracker.CampGroup) {
	if len(groups) == 0 {
		return
	}
	// Legacy server groups already occupy slots. A masked group is a
	// different key on the server, so never send those old occurrences again.
	legacy, cloud, queued, seen := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, g := range r.Remote.History {
		key := groupKey(g.WithoutThreeStars())
		if key == groupKey(g) {
			cloud[key]++
		} else {
			legacy[key]++
		}
	}
	for _, g := range r.Pending.History {
		queued[groupKey(g.WithoutThreeStars())]++
	}
	for _, g := range groups {
		g = g.WithoutThreeStars()
		key := groupKey(g)
		seen[key]++
		count := seen[key] - legacy[key]
		if count > cloud[key] {
			for queued[key] < count {
				r.Pending.History = append(r.Pending.History, g)
				queued[key]++
			}
		}
	}
}

func profileFields(p *tracker.CampProfile) map[string]json.RawMessage {
	b, _ := json.Marshal(p)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(b, &fields)
	return fields
}
func asProfile(fields map[string]json.RawMessage) *tracker.CampProfile {
	if len(fields) == 0 {
		return nil
	}
	b, _ := json.Marshal(fields)
	var p tracker.CampProfile
	_ = json.Unmarshal(b, &p)
	return &p
}

func coversAffinity(rows, previous []tracker.AffinityEntry) bool {
	if len(rows) == 0 || len(rows) < len(previous) {
		return false
	}
	ids := make(map[int]bool, len(rows))
	for _, r := range rows {
		if r.ID <= 0 || ids[r.ID] {
			return false
		}
		ids[r.ID] = true
	}
	for _, r := range previous {
		if !ids[r.ID] {
			return false
		}
	}
	return true
}

// Partial readings do not overwrite known fields. Compare only observed values.
func (r *replica) observe(read tracker.CampReading, at int64) (affinityComplete bool) {
	r.enqueueHistory(read.History)
	// A timed-out request may already have committed. If the player changed a
	// pending value back, send the latest observation to resolve that ambiguity.
	affinityComplete = coversAffinity(read.Affinity, r.Remote.Affinity) && coversAffinity(read.Affinity, r.Pending.Affinity)
	if affinityComplete && (len(r.Pending.Affinity) > 0 || !reflect.DeepEqual(read.Affinity, r.Remote.Affinity)) {
		r.Pending.Affinity = read.Affinity
		r.Pending.AffinityAt = at
	}
	if read.Profile.Nickname == "" {
		return
	}
	// Only send actual game observations. Never re-upload a cloud value as fresh.
	prev, next := profileFields(r.Remote.Profile), profileFields(&read.Profile)
	if r.Pending.Profile != nil {
		r.Earlier = append(r.Earlier, data{Profile: r.Pending.Profile, ProfileAt: r.Pending.ProfileAt})
	}
	keep := r.Earlier[:0]
	for _, item := range r.Earlier {
		remaining := profileFields(item.Profile)
		for k := range next {
			if _, pending := remaining[k]; pending {
				delete(prev, k)
			}
			delete(remaining, k)
		}
		if item.Profile = asProfile(remaining); item.Profile != nil {
			keep = append(keep, item)
		}
	}
	r.Earlier = keep
	for k, value := range next {
		if bytes.Equal(value, prev[k]) {
			delete(next, k)
		}
	}
	r.Pending.Profile = asProfile(next)
	r.Pending.ProfileAt = 0
	if r.Pending.Profile != nil {
		r.Pending.ProfileAt = at
	} else if n := len(keep); n > 0 {
		r.Pending.Profile, r.Pending.ProfileAt = keep[n-1].Profile, keep[n-1].ProfileAt
		r.Earlier = keep[:n-1]
	}
	return affinityComplete
}

// Leave room for the profile and affinity payload under Camp's 1 MiB limit.
// Keep equivalent groups together because the server compares multiplicities.
func historyBatches(groups []tracker.CampGroup) ([][]tracker.CampGroup, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	const budget = 640 << 10
	sizes := map[string]int{}
	items := map[string][]tracker.CampGroup{}
	order := []string{}
	for _, g := range groups {
		key := groupKey(g)
		if _, ok := items[key]; !ok {
			order = append(order, key)
		}
		b, err := json.Marshal(g)
		if err != nil {
			return nil, err
		}
		sizes[key] += len(b) + 1
		if sizes[key] > budget {
			return nil, errors.New("相同批次的抽卡数据过多，请检查本机档案")
		}
		items[key] = append(items[key], g)
	}
	var batches [][]tracker.CampGroup
	var batch []tracker.CampGroup
	size := 0
	for _, key := range order {
		if size+sizes[key] > budget {
			batches = append(batches, batch)
			batch = nil
			size = 0
		}
		batch = append(batch, items[key]...)
		size += sizes[key]
	}
	return append(batches, batch), nil
}
func (d data) empty() bool { return d.Profile == nil && len(d.Affinity) == 0 && len(d.History) == 0 }
func pullCount(groups []tracker.CampGroup) int {
	n := 0
	for _, g := range groups {
		n += len(g.IDs)
	}
	return n
}
