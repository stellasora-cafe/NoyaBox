// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

const decisionFile = "noyabox-diagnostic-choice.json"

type decision struct{ Scope, Choice, Release string }

// A negative decision applies across ordinary updates. The consent marker
// remains independently bound to the precise build and approved endpoint.
func (m *Manager) shouldAsk() bool {
	if m.on || m.base == "" {
		return false
	}
	var d decision
	if json.Unmarshal(read(m.dir, decisionFile, 1024), &d) != nil {
		return true
	}
	if d.Choice == "declined" || d.Choice == "dismissed" || d.Choice == "off" {
		return false
	}
	if d.Scope != m.policyScope() {
		return true
	}
	return d.Choice == "enabled" && d.Release != m.release
}
func (m *Manager) ShouldAsk() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.shouldAsk() }
func (m *Manager) remember(choice string) error {
	b, _ := json.Marshal(decision{m.policyScope(), choice, m.release})
	return save(m.dir, decisionFile, b)
}

// Commit the off decision before displaying. Escape, close and even a forced
// process exit must never opt the user in or repeatedly present the offer.
func (m *Manager) BeginOffer() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.shouldAsk() && m.remember("dismissed") == nil
}
func (m *Manager) Decline() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.on {
		return ErrInvalid
	}
	return m.remember("declined")
}

// No report, token, client version, query or cookies go to the public
// availability check. It is never used for health polling or speed tests.
func (m *Manager) Available(ctx context.Context) bool {
	if m.base == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, m.base+"/v2/availability", nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "NoyaBox")
	r, err := httpClient.Do(req)
	if err != nil {
		return false
	}
	defer r.Body.Close()
	matches := func(name, want string) bool {
		v := r.Header.Values("Noyabox-" + name)
		return len(v) == 1 && v[0] == want
	}
	return r.StatusCode == http.StatusNoContent && matches("Policy", Number(grantPolicy)) && matches("Report-Schema", "4") && matches("Report-Policy", "7") && matches("Daily-Log", "1") &&
		matches("Storage-Format", "zip-1") && matches("Retention-Days", Number(remoteDays)) &&
		matches("Hardware", "3") && matches("Reference", "1") && matches("Release", m.release)
}
