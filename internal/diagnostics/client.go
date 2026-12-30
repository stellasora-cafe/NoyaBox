// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"time"
)

type reply struct {
	ID, Upload, Receipt, State string
	Expires                    int64
}

var token = regexp.MustCompile("^[a-f0-9]{64}$")
var reportID = regexp.MustCompile("^[a-f0-9]{32}$")
var httpClient = &http.Client{
	Timeout:       8 * time.Second,
	Transport:     &http.Transport{DisableCompression: true, IdleConnTimeout: 15 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (m *Manager) request(ctx context.Context, route, key, channel string, body []byte) (reply, int) {
	req, err := http.NewRequestWithContext(ctx, "POST", m.base+"/v2/"+route, bytes.NewReader(body))
	if err != nil {
		return reply{}, 400
	}
	req.Header.Set("Content-Type", "application/json")
	if route == "reports" {
		req.Header.Set("Content-Type", "application/zip")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if channel != "" {
		req.Header.Set("Noyabox-Channel", channel)
	}
	req.Header.Set("User-Agent", "NoyaBox-Diagnostics/2")
	res, err := httpClient.Do(req)
	if err != nil {
		return reply{}, 0
	}
	defer res.Body.Close()
	var r reply
	if res.StatusCode/100 == 2 || res.StatusCode == http.StatusTooManyRequests {
		if json.NewDecoder(io.LimitReader(res.Body, 1024)).Decode(&r) != nil {
			if res.StatusCode == http.StatusTooManyRequests {
				return reply{}, res.StatusCode
			}
			return reply{}, 0
		}
	}
	return r, res.StatusCode
}

func (q entry) priority() int {
	if q.Kind == DailyLog {
		return 0
	}
	if q.Manual {
		return 2
	}
	return 1
}

// Send one transition per tick. Persist the deletion credential BEFORE sending
// any bytes. After an ambiguous POST only status may authorize a retry.
func (m *Manager) send(now int64) bool {
	m.mu.Lock()
	if m.base == "" {
		m.mu.Unlock()
		return false
	}
	var p entry
	selected := -1
	for i, q := range m.state.Items {
		if q.Origin != m.base || q.Next > now {
			continue
		}
		if q.State == "deleting" {
			p, selected = q, i
			break
		}
		if (m.on || q.Manual) && q.Body != nil && now-q.Created < day && now >= q.Created {
			// Keep deletions first. A newer background event must not
			// displace a player-confirmed report ready for transmission.
			if selected < 0 || q.priority() >= p.priority() {
				p, selected = q, i
			}
		}
	}
	if p.Created == 0 {
		m.mu.Unlock()
		return false
	}
	// Persist the uncertain transition before POST. A restart or a concurrent
	// cancellation may otherwise present an accepted report as unsent.
	if p.State == "pending" && p.Upload != "" && !p.Checking {
		m.state.Items[selected].Checking = true
		if m.persist() != nil {
			m.state.Items[selected].Checking = false
			m.state.Items[selected].Next = now + 300
			m.mu.Unlock()
			return false
		}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	m.cancel = cancel
	epoch := m.generation
	m.mu.Unlock()
	route, key := "reports", p.Upload
	body := p.Body
	switch {
	case p.State == "deleting" || p.Checking:
		route, key = "status", p.Receipt
		if p.State == "deleting" {
			route = "delete"
		}
		body, _ = json.Marshal(object{"id": p.ID})
	case p.Upload == "":
		route = "grants"
		schema, policy, family := p.Schema, 7, p.Kind.Rule().Family
		if schema == 4 && family == "local" {
			family = "operation.failure"
		}
		body, _ = json.Marshal(object{"schema": schema, "policy": policy, "stats": 0, "release": m.release, "family": family, "size": len(p.Body), "sha256": fmt.Sprintf("%x", sha256.Sum256(p.Body))})
	}
	channel := ""
	if route == "grants" || route == "reports" {
		switch {
		case p.Kind == DailyLog:
			channel = "daily"
		case p.Manual:
			channel = "manual"
		default:
			channel = "automatic"
		}
	}
	r, status := m.request(ctx, route, key, channel, body)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, old := range m.state.Items {
		if old.Created != p.Created || old.Local != p.Local || old.State != p.State || epoch != m.generation || ctx.Err() != nil {
			continue
		}
		ok := status/100 == 2
		p.Next = now + 1
		switch {
		case route == "delete":
			if ok && r.ID == p.ID && r.State == "deleted" {
				p.State = "deleted"
				p.Receipt = ""
			} else {
				p.Next = now + 300
			}
		case route == "grants" && ok && p.ID == "" && reportID.MatchString(r.ID) && token.MatchString(r.Upload) && token.MatchString(r.Receipt):
			p.ID, p.Upload, p.Receipt = r.ID, r.Upload, r.Receipt

		case route != "grants" && ok && r.State == "ready" && r.ID == p.ID && p.ID != "":
			p.State = "uncertain"
			// Do not manufacture a new deadline for a malformed receipt or
			// a status retry. Retain deletion ability even if clocks disagree.
			if r.Expires > now && r.Expires <= p.receiptUntil() && r.Expires <= max(now, time.Now().Unix())+remoteDays*day {
				p.State = "received"
				p.Expires = r.Expires
			}
			p.Body = nil
			p.Upload = ""
		case route == "status" && ok && r.ID == p.ID && (r.State == "expired" || r.State == "deleted"):
			p.State = r.State
			p.Receipt = ""
			p.Upload = ""
			p.Body = nil
		case route == "status" && ok && r.ID == p.ID && r.State == "issued":
			p.Checking = false
		case route == "status" && ok && r.ID == p.ID && r.State == "checking":
			p.Next = now + 30
		case route == "status" && status == 403:
			p.State = "uncertain"
			p.Body = nil
			p.Upload = ""
		case status == http.StatusTooManyRequests && r.State == "limited" && (route == "grants" || route == "reports"):
			// Only the intake can confirm that it refused this upload before
			// storage. A generic 429 or a lost reply still requires reconciliation.
			p.State = "rejected"
			p.Limited = true
			p.Checking = false
			p.Body = nil
			p.ID, p.Upload, p.Receipt = "", "", ""
		case status == 0 || status >= 500 || status == 429:
			if route == "reports" {
				p.Checking = true
			}
			p.Attempts++
			p.Next = now + []int64{0, 300, 1800, 3600}[min(3, p.Attempts)]
			if p.Attempts >= 3 {
				p.State = "uncertain"
				p.Body = nil
				p.Upload = ""
			}
		default:
			p.State = "rejected"
			p.Body = nil
			p.Upload = ""
		}

		m.state.Items[i] = p
		if m.persist() != nil && route == "grants" {
			m.state.Items[i] = old
			m.state.Items[i].State = "failed"

			m.state.Items[i].Body = nil
		}
		return true
	}
	return false
}
