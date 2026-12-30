// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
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
	if m.on || m.base == "" || m.ctx.Err() != nil || len(m.state.Items) >= maxEntries || len(m.state.Sent) >= 5 {
		return false
	}
	now := time.Now().Unix()
	n := 0
	for _, h := range m.state.Sent {
		if now-h.At < day {
			n++
		}
	}
	if n >= 2 {
		return false
	}
	for _, q := range m.state.Items {
		if q.Local == id || q.Body != nil && q.Kind != DailyLog {
			return false
		}
	}
	return true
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
	now := time.Now().Unix()
	m.state.Items = append(m.state.Items, entry{once: true, Schema: 4, RetentionDays: remoteDays, Release: m.release, Local: id, Origin: m.base, Created: now, Next: now, State: "pending", Kind: sub.event.Kind, Body: data})
	m.state.Sent = append(m.state.Sent, hit{now, "once"})
	if err = m.persist(); err != nil {
		m.state.Items = m.state.Items[:len(m.state.Items)-1]
		m.state.Sent = m.state.Sent[:len(m.state.Sent)-1]
	}
	return err
}
