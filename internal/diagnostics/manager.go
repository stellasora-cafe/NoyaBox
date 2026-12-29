// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/stellasora-cafe/noyabox/internal/evidence"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Bound to a reviewed release. Empty in ordinary builds, including development.
var Endpoint, Disclosure string

const preferencesFile = "noyabox-diagnostic-settings.json"

type Preferences struct{ NoLog, NoPrompt bool }

const historyFile = "noyabox-events.json"
const stateFile = "noyabox-reports.bin"
const grantFile = "noyabox-diagnostic-consent"
const day = 86400

type entry struct {
	RetentionDays              int64  `json:",omitempty"`
	Release                    string `json:",omitempty"`
	Nonce                      string `json:",omitempty"`
	Expires                    int64  `json:",omitempty"`
	Created, Next              int64
	Kind                       Kind
	Origin                     string
	State, ID, Upload, Receipt string
	Body                       []byte
	Attempts                   int
	Checking                   bool
}
type Item struct {
	Release            string
	Created            int64
	State, ID          string
	Kind               Kind
	Pending, Deletable bool
}
type hit struct {
	At  int64
	Key string
}
type persistent struct {
	Policy       string
	Items        []entry
	Recent, Sent []hit
}
type job struct {
	Snap  Snapshot
	Epoch uint64
}
type Manager struct {
	mu                 sync.Mutex
	dir, base, release string
	state              persistent
	ctx                context.Context
	cancel             context.CancelFunc
	stopSample         context.CancelFunc
	sampleDone         chan struct{}
	collect            func() object
	generation         uint64

	on     bool
	logs   []Event
	dirty  bool
	erased bool
	prefs  Preferences
	done   chan struct{}
	events chan job
	notify func()
	secure func([]byte, bool) ([]byte, error)
}

func read(dir, name string, max int) []byte {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, int64(max+1)))
	if err != nil || len(buf) > max {
		return nil
	}
	return buf
}
func save(dir, name string, data []byte) error {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := ".diag-" + rand.Text()
	f, err := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer r.Remove(tmp)
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return r.Rename(tmp, name)
}
func Open(ctx context.Context, dir, release string, enabledBuild bool, notify func()) *Manager {
	m := &Manager{dir: dir, release: release, secure: protect, ctx: ctx, notify: notify, done: make(chan struct{}), events: make(chan job, 128), generation: 1}
	u, err := url.Parse(Endpoint)
	if enabledBuild && releaseRE.MatchString(release) && err == nil && u.Hostname() != "" && u.User == nil && u.Scheme == "https" && Endpoint == "https://"+u.Host && strings.TrimSpace(Disclosure) != "" {
		m.base = Endpoint
		// Reserved offline test origins must never inspect the runner's hardware.
		if !strings.HasSuffix(strings.ToLower(u.Hostname()), ".invalid") {
			m.collect = samplePlatform
		}
	}
	_ = json.Unmarshal(read(dir, preferencesFile, 256), &m.prefs)
	var logs []Event
	if !m.prefs.NoLog && json.Unmarshal(read(dir, historyFile, 64<<10), &logs) == nil {
		for _, e := range logs {
			if e.Valid() {
				m.logs = append(m.logs, e)
			}
		}
	}
	if raw, e := m.secure(read(dir, stateFile, 128<<10), false); e == nil {
		var p persistent
		if json.Unmarshal(raw, &p) == nil && len(p.Items) <= 32 {
			m.state = p
		}
	}
	m.on = m.base != "" && m.state.Policy == m.scope() && string(read(dir, grantFile, 4096)) == m.scope()
	if !m.on {
		// Never reactivate a pre-upgrade opt-in after a later downgrade.
		if root, err := os.OpenRoot(dir); err == nil {
			_ = root.Remove(grantFile)
			_ = root.Close()
		}
		wasEnabled := m.state.Policy != ""
		m.drop()
		if wasEnabled {
			_ = m.persist()
		}
	}
	m.dirty = true
	m.trim(time.Now().Unix())
	go m.loop()
	return m
}

// The new scope covers diagnosis and anonymous counts together. A previous
// diagnosis-only grant can never satisfy it, even for the same endpoint.
func (m *Manager) scope() string { return m.policyScope() + "/diagnosis+statistics/" + m.release }
func (m *Manager) policyScope() string {
	digest := sha256.Sum256([]byte(m.base + "\n" + Disclosure))
	return Policy + "/" + hex.EncodeToString(digest[:])
}
func (m *Manager) Status() (bool, bool, uint64, []Item) {
	if m == nil {
		return false, false, 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var list []Item
	for _, p := range m.state.Items {
		state := p.State
		if state == "received" && p.receiptUntil() <= time.Now().Unix() {
			state = "expired"
		}
		if !ValidReference(p.ID) {
			p.ID = ""
		}
		list = append(list, Item{p.Release, p.Created, state, p.ID, p.Kind, p.Body != nil, p.Origin == m.base && p.Receipt != "" && state != "deleted" && state != "expired"})
	}
	return m.base != "", m.on, m.generation, list
}
func (m *Manager) Preferences() Preferences {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prefs
}
func (m *Manager) Configure(next Preferences) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, _ := json.Marshal(next)
	if err := save(m.dir, preferencesFile, b); err != nil {
		return err
	}
	m.prefs = next
	if next.NoLog {
		m.logs = nil
		return save(m.dir, historyFile, []byte("[]"))
	}
	return nil
}
func (m *Manager) Recent() []Event { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.logs) }
func (m *Manager) Clear()          { m.mu.Lock(); defer m.mu.Unlock(); m.logs = nil; m.dirty = true }
func (m *Manager) Record(s Snapshot, epoch uint64) {
	if m == nil || !s.Event.Valid() {
		return
	}
	select {
	case m.events <- job{s, epoch}:
	default:
	}
}
func (m *Manager) persist() error {
	b, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	data, err := m.secure(b, true)
	if err != nil || len(data) > 128<<10 {
		return ErrInvalid
	}
	return save(m.dir, stateFile, data)
}
func (m *Manager) drop() {
	if m.stopSample != nil {
		m.stopSample()
		m.stopSample = nil
	}
	m.state.Policy = ""
	m.state.Recent = nil
	for i, p := range m.state.Items {
		if p.Body != nil {
			p.Body = nil
			p.Nonce = ""
			p.Upload = ""
			p.State = "cancelled"
			if p.Checking {
				p.State = "uncertain"
			}
			m.state.Items[i] = p
		}
	}
}
func (m *Manager) Set(on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on && m.on {
		return nil
	}
	m.generation++
	evidence.Traffic.Reset()
	m.on = false
	if m.cancel != nil {
		m.cancel()
	}
	wasEnabled := m.state.Policy != ""
	m.drop()
	if on {
		if wasEnabled {
			// A fresh grant must invalidate the old marker even if
			// persisting the new choice subsequently fails.
			root, err := os.OpenRoot(m.dir)
			if err != nil {
				return err
			}
			err = root.Remove(grantFile)
			_ = root.Close()
			if err != nil && !os.IsNotExist(err) {
				_ = m.persist()
				return err
			}
		}
		if m.base == "" {
			return ErrInvalid
		}
		if err := m.remember("enabled"); err != nil {
			return err
		}
		m.state.Policy = m.scope()
		if m.persist() != nil {
			m.drop()
			return ErrInvalid
		}
		if err := save(m.dir, grantFile, []byte(m.scope())); err != nil {
			m.drop()
			_ = m.persist()
			return err
		}
		m.on = true
		m.startSample()
		return nil
	}
	// Invalidate the independent marker first, even if DPAPI is unavailable.
	r, err := os.OpenRoot(m.dir)
	if err == nil {
		err = r.Remove(grantFile)
		_ = r.Close()
		if os.IsNotExist(err) {
			err = nil
		}
	}
	// Clear the independently protected decision even if a locked file
	// prevented marker removal. Never carry approval through a downgrade.
	if wasEnabled || len(m.state.Items) != 0 {
		if e := m.persist(); e != nil {
			return e
		}
	}
	if wasEnabled {
		if e := m.remember("off"); e != nil {
			return e
		}
	}
	return err
}
func (m *Manager) Act(created int64, remove bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.state.Items {
		p := &m.state.Items[i]
		if p.Created != created {
			continue
		}
		if m.cancel != nil {
			m.cancel()
		}
		p.Body = nil
		p.Nonce = ""
		p.Upload = ""
		p.State = "cancelled"
		if p.Checking {
			p.State = "uncertain"
		}
		if remove && p.Receipt != "" {
			p.State = "deleting"
			p.Next = 0
			p.Attempts = 0
		}
		return m.persist()
	}
	return ErrInvalid
}
func (m *Manager) Preview(created int64) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.state.Items {
		if p.Created == created {
			return slices.Clone(p.Body)
		}
	}
	return nil
}

// Never extend an older receipt. A lost acknowledgement can delay the
// known arrival time by up to the one-day offline queue window.
func (e entry) receiptUntil() int64 {
	days := int64(7)
	if e.RetentionDays == remoteDays {
		days = remoteDays
	}
	end := e.Created + (days+1)*day
	if e.Expires > 0 {
		end = min(end, e.Expires)
	}
	return end
}
func (m *Manager) trim(now int64) {
	m.logs = slices.DeleteFunc(m.logs, func(e Event) bool { return e.At <= now-7*day || e.At > now })
	if len(m.logs) > 80 {
		m.logs = m.logs[len(m.logs)-80:]
	}
	p := &m.state
	p.Recent = slices.DeleteFunc(p.Recent, func(h hit) bool { return h.At <= now-1800 })
	p.Sent = slices.DeleteFunc(p.Sent, func(h hit) bool { return h.At <= now-7*day })
	hadItems := len(p.Items) > 0
	p.Items = slices.DeleteFunc(p.Items, func(e entry) bool {
		return e.Created <= now-30*day && (e.Receipt == "" || e.receiptUntil() <= now)
	})
	if hadItems && len(p.Items) == 0 {
		m.erased = true
	}
	for i := range p.Items {
		e := &p.Items[i]
		if e.Body != nil && (e.Created <= now-day || e.Created > now) {
			e.State = "expired"
			e.Nonce = ""
			e.Body = nil
			e.Upload = ""
		}
		if e.Receipt != "" && e.receiptUntil() <= now {
			e.Receipt = ""
			e.State = "expired"
		}
	}
}
func (m *Manager) process(j job, now int64) {
	if j.Snap.Event.Kind.Remote() {
		j.Snap.Identify()
	}
	e := j.Snap.Event
	e.At = now
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.prefs.NoLog {
		m.logs = append(m.logs, e)
	}
	m.dirty = true
	m.trim(now)
	if e.Kind == PatchRecovered || e.Kind == PatchSuccess && e.Patch != nil && e.Patch.Reason != "preload" {
		reset := PatchBlocked
		if e.Kind == PatchSuccess {
			reset = PatchFailure
		}
		prefix := Number(int(reset)) + "/" + e.Region + "/"
		m.state.Recent = slices.DeleteFunc(m.state.Recent, func(h hit) bool { return strings.HasPrefix(h.Key, prefix) })
	}
	p := &m.state
	if !m.on || !e.Kind.Remote() || !token.MatchString(j.Snap.nonce) || reference(j.Snap.nonce) != e.IssueID || j.Epoch != m.generation || m.ctx.Err() != nil {
		return
	}
	key := Number(int(e.Kind)) + "/" + e.Region + "/" + e.Op
	if e.Patch != nil {
		key += "/" + e.Patch.Stage + "/" + e.Patch.Reason + "/" + e.Patch.Local.Game + "/" + Number(e.Patch.Revision)
	}
	if e.Kind == Pressure {
		if len(j.Snap.Network) != 1 {
			return
		}
		key += "/" + j.Snap.Network[0].Category
	}
	count := 1
	for _, h := range p.Recent {
		if h.Key == key {
			if e.Kind == PatchBlocked && now-h.At < 60 {
				return
			}
			count++
		}
	}
	p.Recent = append(p.Recent, hit{now, key})
	if len(p.Recent) > 128 {
		p.Recent = p.Recent[1:]
	}
	if count < 2 && e.Kind != Signature && e.Kind != Restore {
		return
	}
	if len(p.Sent) >= 5 || len(p.Items) >= 32 {
		return
	}
	daily, pending := 0, 0
	for _, h := range p.Sent {
		if now-h.At < day {
			if h.Key == key {
				return
			}
			daily++
		}
	}
	for _, i := range p.Items {
		if i.Body != nil {
			pending++
		}
		if i.Created == now || i.ID == e.IssueID {
			return
		}
	}
	if daily >= 2 || pending >= 2 {
		return
	}
	m.mu.Unlock()
	j.Snap.Release = m.release
	bundle, err := j.Snap.make(true, "", true, count)
	data, zipErr := bundle.ZIP()
	m.mu.Lock()
	if err != nil || zipErr != nil || !m.on || m.generation != j.Epoch || m.ctx.Err() != nil {
		return
	}
	p.Items = append(p.Items, entry{RetentionDays: remoteDays, Release: m.release, ID: e.IssueID, Nonce: j.Snap.nonce, Origin: m.base, Created: now, Next: time.Now().Unix() + 61, State: "pending", Kind: e.Kind, Body: data})
	p.Sent = append(p.Sent, hit{now, key})
	if m.persist() != nil {
		p.Items = p.Items[:len(p.Items)-1]
	}
}
func (m *Manager) flush(now int64, force bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.dirty && !m.erased && (!force || len(m.logs) == 0 && len(m.state.Items) == 0) {
		return
	}
	m.trim(now)
	b, _ := json.Marshal(m.logs)
	for len(b) > 64<<10 && len(m.logs) > 0 {
		m.logs = m.logs[1:]
		b, _ = json.Marshal(m.logs)
	}
	if len(b) <= 64<<10 {
		if !m.prefs.NoLog {
			_ = save(m.dir, historyFile, b)
		}
	}
	if m.on || m.erased || len(m.state.Items) > 0 {
		if m.persist() == nil {
			m.erased = false
		}
	}
	m.dirty = false
}
func (m *Manager) loop() {
	defer close(m.done)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			m.mu.Lock()
			done := m.sampleDone
			m.mu.Unlock()
			if done != nil {
				<-done
			}
			m.flush(time.Now().Unix(), false)
			return
		case j := <-m.events:
			m.process(j, time.Now().Unix())
			m.notify()
		case t := <-tick.C:
			m.flush(t.Unix(), t.Unix()%60 == 0)
			if m.send(t.Unix()) {
				m.notify()
			}
		}
	}
}

// Done is closed after cancellation and the final local flush.
func (m *Manager) Done() <-chan struct{} { return m.done }
