// SPDX-License-Identifier: MIT
package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stellasora-cafe/noyabox/internal/evidence"
)

func manualFault(t *testing.T, errno syscall.Errno) Snapshot {
	s := fixture(t)
	_, tr := evidence.Begin(t.Context(), evidence.Patch{}, nil)
	r := tr.Finish("failed", evidence.Capture(errno))
	s.Event.Record = &r
	s.Identify()
	return s
}

func confirmed(t *testing.T, m *Manager, s Snapshot) Submission {
	t.Helper()
	if !m.CanSubmit(s) {
		t.Fatal("missing manual action")
	}
	b, err := s.make(true, "", true, 1)
	if err != nil {
		t.Fatal(err)
	}
	return Submission{b, s.Event, m.generation}
}

func TestManualAfterAutomaticLimit(t *testing.T) {
	now := time.Now().Unix()
	a, b, c := manualFault(t, 5), manualFault(t, 32), manualFault(t, 112)
	m := referenceManager(t, "https://test.invalid", a)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	for _, s := range []Snapshot{a, b, c} {
		m.process(job{s, m.generation}, now)
	}
	if len(m.state.Items) != 2 || len(m.state.Sent) != 2 || m.CanSubmit(a) || m.CanSubmit(b) {
		t.Fatal("automatic limit or duplicate check")
	}
	sub := confirmed(t, m, c)
	if err := m.ConfirmOnce(sub); err != nil {
		t.Fatal(err)
	}
	if len(m.state.Items) != 3 || !m.state.Items[2].Manual || len(m.state.Sent) != 2 || !m.on || m.Delivery(c.Event).ID != "" || m.CanSubmit(c) || m.ConfirmOnce(sub) == nil {
		t.Fatal("confirmation was not single-use")
	}
	// A legacy manual hit must not consume the last automatic slot after upgrade.
	m.state.Sent = append(m.state.Sent, hit{now, "once"}, hit{now - 2*day, "a"}, hit{now - 3*day, "b"}, hit{now - 4*day, "c"})
	m.trim(now)
	if len(m.state.Sent) != 5 {
		t.Fatal("legacy manual hit retained")
	}
	d := manualFault(t, 2)
	sub = confirmed(t, m, d)
	if err := m.Set(false); err != nil {
		t.Fatal(err)
	}
	if m.ConfirmOnce(sub) == nil {
		t.Fatal("stale preview accepted")
	}
	if err := m.ConfirmOnce(confirmed(t, m, d)); err != nil || m.on || len(m.state.Sent) != 5 {
		t.Fatal("manual with automatic disabled", err)
	}
}

func TestManualDoesNotThrottleAutomaticOrResume(t *testing.T) {
	a, b, c, d, e := manualFault(t, 5), manualFault(t, 32), manualFault(t, 112), manualFault(t, 2), manualFault(t, 3)
	m := referenceManager(t, "https://test.invalid", a)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	for _, s := range []Snapshot{a, b, c} {
		if err := m.ConfirmOnce(confirmed(t, m, s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.ConfirmOnce(confirmed(t, m, d)); !errors.Is(err, ErrQueueFull) {
		t.Fatal("pending uploads not bounded", err)
	}
	for _, s := range []Snapshot{d, e} {
		m.process(job{s, m.generation}, time.Now().Unix())
	}
	if len(m.state.Items) != 5 || len(m.state.Sent) != 2 {
		t.Fatal("manual suppressed automatic")
	}
	var saved persistent
	if json.Unmarshal(read(m.dir, stateFile, maxStateBytes), &saved) != nil {
		t.Fatal("missing state")
	}
	m.state = saved
	m.state.Items[1].Checking = true
	m.state.Items[1].Receipt = "preserved"
	m.cancelPending(true)
	for i, q := range m.state.Items {
		if (q.Body != nil) != (i >= 3) {
			t.Fatal("wrong restart consent", i)
		}
	}
	if q := m.state.Items[1]; q.State != "uncertain" || q.Receipt != "preserved" {
		t.Fatal("lost deletion credential")
	}
}

func TestManualConsentOnRestartWithAutomaticEnabled(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires DPAPI")
	}
	a, b := manualFault(t, 5), manualFault(t, 32)
	endpoint, disclosure := Endpoint, Disclosure
	t.Cleanup(func() { Endpoint, Disclosure = endpoint, disclosure })
	Endpoint, Disclosure = "https://test.invalid", "synthetic"
	m := referenceManager(t, Endpoint, a)
	m.secure = protect
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	m.process(job{a, m.generation}, time.Now().Unix())
	if err := m.ConfirmOnce(confirmed(t, m, b)); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop() // exercise the real restore path without starting a transfer
	restored := Open(ctx, m.dir, a.Release, true, nil)
	<-restored.Done()
	if !restored.on || !restored.Delivery(a.Event).Pending || restored.Delivery(b.Event).State != "cancelled" || restored.Delivery(b.Event).Pending {
		t.Fatal("restart changed scope or resumed a manual submission")
	}
}

func TestManualWaitsForAutomaticDecision(t *testing.T) {
	a, b := manualFault(t, 5), manualFault(t, 5)
	m := referenceManager(t, "https://test.invalid", a)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	m.events = make(chan job, 2)
	m.Record(a, m.generation)
	m.Record(b, m.generation)
	if m.CanSubmit(a) || m.CanSubmit(b) {
		t.Fatal("racing with automatic selection")
	}
	for range 2 {
		m.process(<-m.events, time.Now().Unix())
	}
	if m.CanSubmit(a) || !m.CanSubmit(b) || len(m.deciding) != 0 {
		t.Fatal("deduped operation lost manual action")
	}
}

func TestManualChannelPriority(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ch := r.Header.Get("Noyabox-Channel")
		got = append(got, ch+r.URL.Path)
		switch r.URL.Path {
		case "/v2/delete":
			json.NewEncoder(w).Encode(reply{ID: strings.Repeat("b", 32), State: "deleted"})
		case "/v2/grants":
			json.NewEncoder(w).Encode(reply{ID: strings.Repeat("a", 32), Upload: strings.Repeat("1", 64), Receipt: strings.Repeat("2", 64)})
		case "/v2/reports":
			if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("1", 64) {
				t.Error("lost credential")
			}
			w.WriteHeader(http.StatusUnprocessableEntity)
		default:
			t.Error("unexpected route")
		}
	}))
	defer srv.Close()
	a, b := manualFault(t, 5), manualFault(t, 32)
	m := referenceManager(t, srv.URL, a)
	if m.Set(true) != nil || m.ConfirmOnce(confirmed(t, m, a)) != nil {
		t.Fatal("manual queue")
	}
	now := time.Now().Unix()
	m.process(job{b, m.generation}, now)
	m.state.Items = append(m.state.Items, entry{Created: now, Origin: m.base, State: "pending", Kind: DailyLog, Schema: 4, Body: []byte("daily")}, entry{Created: now, Origin: m.base, State: "deleting", ID: strings.Repeat("b", 32), Receipt: strings.Repeat("3", 64)})
	for i := range 7 {
		if !m.send(now + 65 + int64(i)*2) {
			t.Fatal("nothing queued", i)
		}
	}
	want := "/v2/delete manual/v2/grants manual/v2/reports automatic/v2/grants automatic/v2/reports daily/v2/grants daily/v2/reports"
	if strings.Join(got, " ") != want {
		t.Fatal(got)
	}
}

func TestManualRetryAfterAutomaticRefusal(t *testing.T) {
	for _, where := range []string{"grants", "reports", "ambiguous"} {
		t.Run(where, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ch := r.Header.Get("Noyabox-Channel")
				if ch == "automatic" && (where == "grants" || r.URL.Path == "/v2/reports") {
					w.WriteHeader(429)
					if where != "ambiguous" {
						json.NewEncoder(w).Encode(reply{State: "limited"})
					}
					return
				}
				if r.URL.Path == "/v2/grants" {
					json.NewEncoder(w).Encode(reply{ID: strings.Repeat("a", 32), Upload: strings.Repeat("1", 64), Receipt: strings.Repeat("2", 64)})
					return
				}
				if ch != "manual" || r.URL.Path != "/v2/reports" {
					t.Error("unexpected retry")
				}
				json.NewEncoder(w).Encode(reply{ID: strings.Repeat("a", 32), State: "ready", Expires: time.Now().Unix() + day})
			}))
			defer srv.Close()
			s := manualFault(t, 5)
			m := referenceManager(t, srv.URL, s)
			if m.Set(true) != nil {
				t.Fatal("consent")
			}
			now := time.Now().Unix()
			m.process(job{s, m.generation}, now)
			if !m.send(now+65) || (where != "grants" && !m.send(now+67)) || m.Delivery(s.Event).ID != "" {
				t.Fatal("refusal")
			}
			if where == "ambiguous" {
				if m.CanSubmit(s) || !m.state.Items[0].Checking || m.state.Items[0].Receipt == "" {
					t.Fatal("unknown outcome must reconcile")
				}
				return
			}
			if m.Delivery(s.Event).State != "rejected" || m.send(now+400) {
				t.Fatal("automatic retry into manual quota")
			}
			sub := confirmed(t, m, s)
			if m.ConfirmOnce(sub) != nil || m.ConfirmOnce(sub) == nil || len(m.state.Items) != 1 || !m.send(now+410) || m.Delivery(s.Event).ID != "" || !m.send(now+412) || m.Delivery(s.Event).ID != strings.Repeat("a", 32) {
				t.Fatal("manual retry")
			}
		})
	}
}
