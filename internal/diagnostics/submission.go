// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
	"errors"
	"time"
)

// Only a live receipt can disclose a server-issued ID.
func (m *Manager) Received(id string) bool {
	if !ValidReference(id) {
		return false
	}
	_, _, _, items := m.Status()
	for _, v := range items {
		if v.State == "received" && v.ID == id {
			return true
		}
	}
	return false
}
func (m *Manager) Export(s Snapshot, uid string, hardware bool) (Bundle, error) {
	s.Event.IssueID = m.Delivery(s.Event).ID
	return s.make(false, uid, hardware, 1)
}

// Submission holds only the bytes previewed by the user. It can be confirmed
// once, in the same session and consent generation. No statistics grant.
type Submission struct {
	bundle     Bundle
	event      Event
	generation uint64
}

func (s Submission) Preview() Bundle { return s.bundle }
func (m *Manager) CanSubmit(s Snapshot) bool {
	if m == nil || s.Event.IssueRelease != "" && s.Event.IssueRelease != m.release || !s.Event.Valid() || !s.Event.remote() || s.Event.schema() != 4 || !localRef.MatchString(s.Event.Local) || s.Event.IssueID != "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.allowedOnce(s.Event.Local)
}
func (m *Manager) allowedOnce(id string) bool {
	if m.base == "" || m.ctx.Err() != nil || m.deciding[id] > 0 || m.recovering == id {
		return false
	}
	for _, q := range m.state.Items {
		if q.Local == id && !q.retryManually() {
			return false
		}
	}
	return true
}

func (q entry) retryManually() bool {
	return q.Limited && !q.Manual && q.State == "rejected" && q.ID == "" && q.Receipt == "" && q.Body == nil
}

var ErrQueueFull = errors.New("diagnostic queue full")

// Manual uploads require a fresh preview and confirmation for each event.
// Bound simultaneous pending bodies independently of automatic sampling.
func (m *Manager) manualSpace(id string) bool {
	pending := 0
	replacing := false
	for _, q := range m.state.Items {
		if q.Local == id && q.retryManually() {
			replacing = true
		}
		if q.Manual && q.Body != nil {
			pending++
		}
	}
	return pending < 3 && (replacing || len(m.state.Items) < maxEntries)
}

func (m *Manager) Prepare(ctx context.Context, s Snapshot) (Submission, error) {
	_, _, epoch, _ := m.Status()
	if !m.CanSubmit(s) || !m.Available(ctx) {
		return Submission{}, ErrInvalid
	}
	s.Release = m.release
	b, err := s.make(true, "", true, 1)
	if err != nil {
		return Submission{}, err
	}
	return Submission{b, s.Event, epoch}, nil
}
func (m *Manager) ConfirmOnce(sub Submission) error {
	data, err := sub.bundle.ZIP()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := sub.event.Local
	if sub.generation != m.generation || !localRef.MatchString(id) || !m.allowedOnce(id) {
		return ErrInvalid
	}
	if !m.manualSpace(id) {
		return ErrQueueFull
	}
	now := time.Now().Unix()
	next := entry{Manual: true, Schema: 4, RetentionDays: remoteDays, Release: m.release, Local: id, Origin: m.base, Created: now, Next: now, State: "pending", Kind: sub.event.Kind, Body: data}
	for i, q := range m.state.Items {
		if q.Local == id && q.retryManually() {
			m.state.Items[i] = next
			if err = m.persist(); err != nil {
				m.state.Items[i] = q
			}
			return err
		}
	}
	m.state.Items = append(m.state.Items, next)
	if err = m.persist(); err != nil {
		m.state.Items = m.state.Items[:len(m.state.Items)-1]
	}
	return err
}
