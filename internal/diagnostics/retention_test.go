// SPDX-License-Identifier: MIT
package diagnostics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestReceiptAndLocalWindows(t *testing.T) {
	const start = int64(1800000000)
	for _, tt := range []struct {
		name                       string
		days, delay, received, end int64
	}{
		{"legacy", 0, 0, 7, 7 * day},
		{"legacy-unknown", 0, 0, 0, 8 * day},
		{"new", 30, 0, 30, 30 * day},
		{"offline", 30, day - 5, 30, 31*day - 5},
		{"unconfirmed", 30, 0, 0, 31 * day},
		{"shorter", 30, 0, 10, 10 * day},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := entry{RetentionDays: tt.days, Created: start, Receipt: "proof", State: "uncertain"}
			if tt.received != 0 {
				e.State = "received"
				e.Expires = start + tt.delay + tt.received*day
			}
			m := &Manager{logs: []Event{{At: start}}, state: persistent{Items: []entry{e}, Sent: []hit{{At: start}}}}
			m.trim(start + 7*day - 1)
			if len(m.logs) != 1 || len(m.state.Sent) != 1 {
				t.Fatal("early deletion")
			}
			m.trim(start + tt.end - 1)
			if len(m.state.Items) != 1 || m.state.Items[0].Receipt == "" {
				t.Fatal("lost deletion credential")
			}
			m.trim(start + tt.end)
			if len(m.logs) != 0 || len(m.state.Sent) != 0 || len(m.state.Items) > 0 && (m.state.Items[0].Receipt != "" || m.state.Items[0].State != "expired") {
				t.Fatal("retained past deadline")
			}
		})
	}
}

func TestOnlyMatchingServiceOffersNewPurpose(t *testing.T) {
	for _, h := range [][4]string{
		{"3", "", "", ""}, {"4", "30", "1", ""}, {"5", "30", "2", ""}, {"5", "30", "2", "zip-1"},
		{"6", "30", "2", ""}, {"6", "30", "2", "other"}, {"6", "7", "2", "zip-1"}, {"6", "30", "1", "zip-1"},
		{"6", "30", "3", "duplicate"}, {"6", "30", "2", "zip-1"}, {"6", "30", "3", "zip-1"}, {"6", "30", "3", ""}, {"6", "7", "3", "zip-1"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Noyabox-Report-Schema", "4")
			w.Header().Set("Noyabox-Report-Policy", "7")
			w.Header().Set("Noyabox-Daily-Log", "1")
			w.Header().Set("Noyabox-Policy", h[0])
			w.Header().Set("Noyabox-Retention-Days", h[1])
			w.Header().Set("Noyabox-Hardware", h[2])
			if h[3] == "duplicate" {
				w.Header().Add("Noyabox-Storage-Format", "zip-1")
			}
			if h[3] != "" {
				w.Header().Add("Noyabox-Storage-Format", h[3])
			}
			w.Header().Set("Noyabox-Reference", "1")
			w.Header().Set("Noyabox-Release", "v0.0.2")
			w.WriteHeader(204)
		}))
		m := &Manager{dir: t.TempDir(), base: server.URL, release: "v0.0.2"}
		ok := m.Available(t.Context())
		server.Close()
		if ok != (h == [4]string{"6", "30", "3", "zip-1"}) {
			t.Fatal("availability", h)
		}
	}
}

func TestPurposeChangeDropsQueueAndPreservesNo(t *testing.T) {
	s := fixture(t)
	m := referenceManager(t, "https://example.invalid", s)
	for _, choice := range []string{"declined", "dismissed", "off", "enabled"} {
		b, _ := json.Marshal(decision{"1.4/diagnostics-3/ref-1/30d/hardware-1/old", choice, s.Release})
		if save(m.dir, decisionFile, b) != nil || m.ShouldAsk() != (choice == "enabled") {
			t.Fatal("old choice", choice)
		}
	}
	if m.Set(true) != nil || !m.on {
		t.Fatal("separate consent")
	}
	now := time.Now().Unix()
	m.process(job{s, 1}, now)
	m.process(job{s, 1}, now+1)
	if len(m.state.Items) != 1 || m.state.Items[0].Body == nil {
		t.Fatal("missing pending report")
	}
	if m.Set(false) != nil || m.state.Items[0].Body != nil || m.on || m.ShouldAsk() {
		t.Fatal("withdraw both purposes")
	}
	m.process(job{s, 1}, now+2)
	if len(m.state.Recent) > 0 || len(m.state.Sent) != 1 {
		t.Fatal("old jobs or lost throttle")
	}
}
