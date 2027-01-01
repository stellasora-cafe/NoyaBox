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

// Allow for base64 expansion of two automatic faults, three confirmed
// uploads, a daily batch, and the protected receipt index.
const maxStateBytes = 640 << 10

type entry struct {
	Manual                     bool   `json:",omitempty"` // Identifies one-shot entries to discard at startup.
	Limited                    bool   `json:",omitempty"` // Explicit server quota refusal, never an ambiguous upload.
	Schema                     int    `json:",omitempty"`
	RetentionDays              int64  `json:",omitempty"`
	Release                    string `json:",omitempty"`
	Local                      string `json:",omitempty"`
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
	Local              string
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
	Current, Previous dailyBatch
	Sealed            int64
	Policy            string
	Items             []entry
	Recent, Sent      []hit
}
type job struct {
	Snap  Snapshot
	Epoch uint64
}
type Manager struct {
	journal            *journal
	recovered          *Snapshot
	recovering         string
	deciding           map[string]int
	mu                 sync.Mutex
	dir, base, release string
	state              persistent
	ctx                context.Context
	cancel             context.CancelFunc
	stopSample         context.CancelFunc
	sampleDone         chan struct{}
	collect            func() object
	generation         uint64

	savedHistory os.FileInfo
	retryHistory bool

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
	return OpenApplication(ctx, dir, release, enabledBuild, false, notify)
}

func OpenApplication(ctx context.Context, dir, release string, enabledBuild, installed bool, notify func()) *Manager {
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
	m.journal = &journal{dir: dir, session: evidence.ID(), disabled: m.prefs.NoLog, wake: make(chan struct{}, 1)}
	var logs []Event
	if !m.prefs.NoLog && json.Unmarshal(read(dir, historyFile, 2<<20), &logs) == nil {
		for _, e := range logs {
			if e.Valid() {
				m.logs = append(m.logs, e)
			}
		}
	}
	if raw, e := m.secure(read(dir, stateFile, maxStateBytes), false); e == nil {
		var p persistent
		if json.Unmarshal(raw, &p) == nil && len(p.Items) <= maxEntries {
			m.state = p
			m.cancelPending(true)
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
	if m.on {
		m.dailyConsent(true, 0)
	}
	m.startSession()
	m.restoreCrash(installed)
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
		if state == "received" && (p.receiptUntil() <= time.Now().Unix() || p.Expires <= time.Now().Unix()) {
			state = "expired"
		}
		if p.Kind == DailyLog || state != "received" || p.Origin != m.base || !token.MatchString(p.Receipt) || !ValidReference(p.ID) {
			p.ID = ""
		}
		list = append(list, Item{p.Local, p.Release, p.Created, state, p.ID, p.Kind, p.Body != nil, p.Origin == m.base && p.Receipt != "" && state != "deleted" && state != "expired"})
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
	if next.NoLog != m.prefs.NoLog {
		m.journal.reset(next.NoLog)
	}
	m.prefs = next
	if next.NoLog {
		m.recovered = nil
		m.logs = nil
		m.savedHistory, m.retryHistory = nil, false
		return save(m.dir, historyFile, []byte("[]"))
	}
	return nil
}
func (m *Manager) Recent() []Event { m.mu.Lock(); defer m.mu.Unlock(); return slices.Clone(m.logs) }
func (m *Manager) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logs = nil
	m.recovered = nil
	m.dirty = true
	m.journal.reset(m.prefs.NoLog)
}
func (m *Manager) Record(s Snapshot, epoch uint64) {
	if m == nil || !s.Event.Valid() {
		return
	}
	if r := s.Event.Record; r != nil && r.Fault != nil {
		// Don't offer a competing manual submission while the worker is
		// deciding whether this same operation will be sent automatically.
		if s.Event.remote() && s.Event.Local != "" {
			m.mu.Lock()
			if m.deciding == nil {
				m.deciding = make(map[string]int)
			}
			m.deciding[s.Event.Local]++
			m.mu.Unlock()
		}
		m.journal.push(logRow{Trace: r.ID, Action: s.Event.Op, Region: s.Event.Region, Step: r.Steps[len(r.Steps)-1], Fault: r.Fault})
	}
	select {
	case m.events <- job{s, epoch}:
	default:
		if s.Event.Record != nil && s.Event.Record.Fault != nil {
			m.process(job{s, epoch}, time.Now().Unix())
		}
	}
}
func (m *Manager) persist() error {
	b, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	data, err := m.secure(b, true)
	if err != nil || len(data) > maxStateBytes {
		return ErrInvalid
	}
	return save(m.dir, stateFile, data)
}
func (m *Manager) drop() {
	if m.stopSample != nil {
		m.stopSample()
		m.stopSample = nil
	}
	m.dailyConsent(false, 0)
	m.state.Policy = ""
	m.state.Recent = nil
	m.cancelPending(false)
}

// Consent for a manual upload never survives a restart, even if automatic
// reports remain enabled. Preserve deletion credentials for ambiguous POSTs.
func (m *Manager) cancelPending(manualOnly bool) {
	for i, p := range m.state.Items {
		if p.Body != nil && (!manualOnly || p.Manual) {
			p.Body = nil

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
		m.startDaily()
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
func (m *Manager) Act(created int64, remove bool, local ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.state.Items {
		p := &m.state.Items[i]
		if p.Created != created || len(local) > 0 && p.Local != local[0] {
			continue
		}
		if m.cancel != nil {
			m.cancel()
		}
		p.Body = nil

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
func (m *Manager) Preview(created int64, local ...string) []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.state.Items {
		if p.Created == created && (len(local) == 0 || p.Local == local[0]) {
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
		m.logs = slices.Delete(m.logs, 0, len(m.logs)-80)
	}
	p := &m.state
	p.Recent = slices.DeleteFunc(p.Recent, func(h hit) bool { return h.At <= now-1800 })
	p.Sent = slices.DeleteFunc(p.Sent, func(h hit) bool { return h.Key == "once" || h.At <= now-7*day })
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
	if j.Snap.Event.remote() {
		j.Snap.Identify()
	}
	e := j.Snap.Event
	// A recovered crash is already in history with its original timestamp.
	recovered := e.Kind == Crash && e.At != 0
	if !recovered {
		e.At = now
	} else {
		defer m.finishRecovery(e.Local, j.Epoch)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.deciding[e.Local]; n > 0 {
		defer func() {
			if m.deciding[e.Local]--; m.deciding[e.Local] == 0 {
				delete(m.deciding, e.Local)
			}
		}()
	}
	if !recovered && !m.prefs.NoLog {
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
	if !m.on || !e.remote() || !localRef.MatchString(e.Local) || j.Epoch != m.generation || m.ctx.Err() != nil {
		return
	}
	key := Number(int(e.Kind)) + "/" + e.Region + "/" + e.Op
	if e.schema() == 4 {
		for _, c := range e.Record.Fault.Causes {
			if c.Errno > 0 || c.HTTP > 0 {
				key += "/" + Number(int(c.Errno)) + "/" + Number(c.HTTP)
				break
			}
		}
	}
	if e.Kind == Crash {
		// Different failing frames in the same operation are independent faults.
		for _, c := range e.Record.Fault.Causes {
			if len(c.Stack) > 0 {
				sum := sha256.Sum256([]byte(c.Type + "/" + c.Stack[0]))
				key += "/" + hex.EncodeToString(sum[:8])
				break
			}
		}
	}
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
	if e.Record == nil && count < 2 && e.Kind != Signature && e.Kind != Restore {
		return
	}
	// Recheck after the unlocked system probe. Two failures may finish
	// within the same second, but each has an independent operation ID.
	eligible := func() bool {
		if len(p.Sent) >= 5 || len(p.Items) >= maxEntries {
			return false
		}
		daily, pending := 0, 0
		for _, h := range p.Sent {
			if now-h.At < day {
				if h.Key == key {
					return false
				}
				daily++
			}
		}
		for _, i := range p.Items {
			if i.Body != nil && i.Kind != DailyLog && !i.Manual {
				pending++
			}
			if i.Local == e.Local {
				return false
			}
		}
		if daily >= 2 || pending >= 2 {
			return false
		}
		return true
	}
	if !eligible() {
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
	if !eligible() {
		return
	}
	delay := int64(61)
	if e.schema() == 4 {
		delay = 1
	}
	p.Items = append(p.Items, entry{Schema: e.schema(), RetentionDays: remoteDays, Release: m.release, Local: e.Local, Origin: m.base, Created: now, Next: time.Now().Unix() + delay, State: "pending", Kind: e.Kind, Body: data})
	p.Sent = append(p.Sent, hit{now, key})
	if m.persist() != nil {
		p.Items = p.Items[:len(p.Items)-1]
		p.Sent = p.Sent[:len(p.Sent)-1]
	}
}

func historyInfo(dir string) os.FileInfo {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	info, _ := root.Lstat(historyFile)
	return info
}

// A clean minute tick still checks for a removed, replaced or changed file.
// Keep only metadata, never the serialized history or an open handle.
func (m *Manager) flushHistory(changed bool) {
	if !changed && m.savedHistory != nil {
		prev, now := m.savedHistory, historyInfo(m.dir)
		if now != nil && os.SameFile(prev, now) && prev.Size() == now.Size() && prev.ModTime().Equal(now.ModTime()) {
			return
		}
	}
	b, _ := json.Marshal(m.logs)
	for len(b) > 2<<20 && len(m.logs) > 0 {
		m.logs = slices.Delete(m.logs, 0, 1)
		b, _ = json.Marshal(m.logs)
	}
	m.savedHistory = nil
	m.retryHistory = save(m.dir, historyFile, b) != nil
	if !m.retryHistory {
		m.savedHistory = historyInfo(m.dir)
	}
}

func (m *Manager) flush(now int64, force bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	closing := m.ctx != nil && m.ctx.Err() != nil
	m.rotateDaily(now, closing)
	retry := m.retryHistory && (force || closing)
	periodic := force && (len(m.logs) > 0 || len(m.state.Items) > 0)
	if !m.dirty && !m.erased && !retry && !periodic {
		return
	}
	count := len(m.logs)
	m.trim(now)
	if !m.prefs.NoLog {
		m.flushHistory(m.dirty || closing || count != len(m.logs))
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
	defer m.stopSession()
	var wake <-chan struct{}
	if m.journal != nil {
		wake = m.journal.wake
	}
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
			for len(m.events) > 0 {
				m.process(<-m.events, time.Now().Unix())
			}
			m.flush(time.Now().Unix(), false)
			return
		case <-wake:
			m.journal.flush()
		case j := <-m.events:
			m.process(j, time.Now().Unix())
			if j.Snap.Event.Record != nil && j.Snap.Event.Record.Fault != nil {
				m.flush(time.Now().Unix(), false)
			}
			if m.notify != nil {
				m.notify()
			}
		case t := <-tick.C:
			m.journal.flush()
			m.flush(t.Unix(), t.Unix()%60 == 0)
			if m.send(t.Unix()) && m.notify != nil {
				m.notify()
			}
		}
	}
}

// Done is closed after cancellation and the final local flush.
func (m *Manager) Done() <-chan struct{} { return m.done }
