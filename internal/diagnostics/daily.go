// SPDX-License-Identifier: MIT
package diagnostics

import (
	"encoding/json"
	"time"
)

// The daily stream has no file, detail, session, hardware, error or arbitrary
// metrics fields. Never read local log files back into the upload path.
type dailyRow struct {
	Action   string `json:"action"`
	At       int64  `json:"at_ms"`
	Duration int64  `json:"duration_ms"`
	Level    string `json:"level"`
	Module   string `json:"module"`
	Phase    string `json:"phase"`
	Result   string `json:"result"`
	Seq      int    `json:"seq"`
	Trace    string `json:"trace"`
}

const dailyActions = "startup shutdown config migration install update repair launch patch verify check apply artwork window tray diagnostic"
const maxEntries = 128

type dailyBatch struct {
	Day     int64
	Rows    []dailyRow
	Dropped int
}

func (j *journal) project(r logRow) {
	if !j.dailyOn || r.Fault != nil || r.At < j.since || !one(r.Action, dailyActions) || r.Module == "tracker" || !localRef.MatchString(r.Trace) {
		return
	}
	s := r.Step
	s.Detail, s.File, s.Metrics = "", nil, nil
	if !s.Valid() {
		return
	}
	d := r.At / (day * 1000)
	if d < j.current.Day || d <= j.sealed {
		return
	}
	if d != j.current.Day {
		if len(j.current.Rows) != 0 {
			j.previous = j.current
		}
		j.current = dailyBatch{Day: d}
	}
	b := &j.current
	if len(b.Rows) == 96 {
		// Preserve day start and the most recent operation context.
		copy(b.Rows[1:], b.Rows[2:])
		b.Rows = b.Rows[:95]
		b.Dropped++
	}
	b.Rows = append(b.Rows, dailyRow{r.Action, r.At, r.Duration, r.Level, r.Module, r.Phase, r.Result, r.Seq, r.Trace})
	j.changed = true
}

// Manager lock precedes journal lock. Revocation discards all unsent rows,
// including ones still in the logging goroutine. Consent is never retroactive.
func (m *Manager) dailyConsent(allow bool, since int64) {
	j := m.journal
	if !allow {
		m.state.Current = dailyBatch{}
		m.state.Previous = dailyBatch{}
	}
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.dailyOn, j.since, j.sealed = allow, since, m.state.Sealed
	j.current, j.previous = m.state.Current, m.state.Previous
	j.current.Rows = append([]dailyRow(nil), j.current.Rows...)
	j.changed = false
}

func (b dailyBatch) bundle(release string) (Bundle, error) {
	if len(b.Rows) == 0 || len(b.Rows) > 96 || !releaseRE.MatchString(release) {
		return nil, ErrInvalid
	}
	var z Bundle
	if err := z.add("manifest.json", object{"schema": 4, "policy": 4, "kind": "auto", "entries": []string{"application.log"}, "family": "application.log", "release": release, "day": b.Day, "dropped": b.Dropped}); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(b.Rows)
	if err != nil || len(raw) > 24576 {
		return nil, ErrInvalid
	}
	return append(z, Document{"application.log", raw}), nil
}

// Commit rollover and outbox together, so restarts retry the same immutable
// ticket instead of producing a second daily report. No catch-up past 7 days.
func (m *Manager) rotateDaily(now int64, closing bool) {
	j := m.journal
	if j == nil || !m.on {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	today := now / day
	if j.current.Day < today && len(j.current.Rows) > 0 {
		j.previous = j.current
		j.current = dailyBatch{Day: today}
		j.changed = true
	}
	if j.changed && (closing || now >= j.nextSync || len(j.previous.Rows) > 0) {
		m.state.Current = j.current
		m.state.Current.Rows = append([]dailyRow(nil), j.current.Rows...)
		m.state.Previous = j.previous
		m.dirty = true
		j.nextSync = now + 60
		j.changed = false
	}
	b := j.previous
	if len(b.Rows) == 0 || b.Day >= today {
		return
	}
	if b.Day <= j.sealed || b.Day < today-7 {
		j.previous, m.state.Previous = dailyBatch{}, dailyBatch{}
		m.dirty = true
		return
	}
	if len(m.state.Items) >= maxEntries {
		return
	}
	for _, q := range m.state.Items {
		if q.Created == now || q.Kind == DailyLog && q.Body != nil {
			return
		}
	}
	bundle, err := b.bundle(m.release)
	if err != nil {
		return
	}
	data, err := bundle.ZIP()
	if err != nil {
		return
	}
	m.state.Items = append(m.state.Items, entry{Schema: 4, Kind: DailyLog, Release: m.release, Origin: m.base, Created: now, Next: now, State: "pending", RetentionDays: remoteDays, Body: data})
	m.state.Sealed = b.Day
	m.state.Previous = dailyBatch{}
	if m.persist() != nil {
		m.state.Items = m.state.Items[:len(m.state.Items)-1]
		m.state.Previous, m.state.Sealed = b, j.sealed
		return
	}
	j.sealed, j.previous = b.Day, dailyBatch{}
	m.dirty = true
}

func (m *Manager) startDaily() {
	m.dailyConsent(true, time.Now().UnixMilli())
	m.local("INFO", "diagnostic", "ok", "已开启")
}
