// SPDX-License-Identifier: MIT
package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type synthetic func(*http.Request) (*http.Response, error)

func (s synthetic) RoundTrip(r *http.Request) (*http.Response, error) { return s(r) }

func TestPrivateRollingWindow(t *testing.T) {
	now := time.Unix(1800000000, 0)
	m := &Meter{now: func() time.Time { return now }}
	client := &http.Client{Transport: synthetic(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("CANARY"))}, nil
	})}
	r, _ := http.NewRequest("GET", "https://example.invalid/CANARY?token=CANARY", nil)
	r.Header.Set("Authorization", "CANARY")
	for i := 0; i < 30; i++ {
		a, _ := m.do(client, r, News)
		b, _ := m.do(client, r, News)
		io.Copy(io.Discard, a.Body)
		a.Body.Close()
		b.Body.Close()
	}
	m.Cache(Artwork, 0)
	m.Cache(Artwork, 1)
	m.Cache(Artwork, 2)
	_, rows := m.Summary("5", false)
	if len(rows) != 2 || rows[0].Peak != 2 || rows[0].HTTP[5] != 60 || rows[0].Bytes != 180 || rows[0].Requests != 60 || rows[1].Cache != [3]int{1, 1, 1} {
		t.Fatal(rows)
	}
	b, _ := json.Marshal(rows)
	if strings.Contains(string(b), "CANARY") {
		t.Fatal("free text escaped")
	}
	now = now.Add(time.Minute)
	_, bad := m.Summary("off", true)
	if len(bad) != 1 || bad[0].Category != "news" {
		t.Fatal("threshold", bad)
	}
	bad[0].Category = "download"
	if bad[0].Abnormal() {
		t.Fatal("ordinary download triggered")
	}
	now = now.Add(4 * time.Minute)
	if _, rows := m.Summary("off", false); len(rows) != 0 {
		t.Fatal("stale")
	}
	a, _ := m.do(client, r, Update)
	m.Reset()
	io.Copy(io.Discard, a.Body)
	a.Body.Close()
	if _, rows := m.Summary("off", false); len(rows) != 0 {
		t.Fatal("preconsent data")
	}
}
func TestNetworkFailures(t *testing.T) {
	m := &Meter{now: time.Now}
	for _, e := range []error{&net.DNSError{Name: "CANARY"}, &net.OpError{Op: "dial", Err: errors.New("CANARY")}, context.DeadlineExceeded, errors.New("CANARY"), context.Canceled} {
		client := &http.Client{Transport: synthetic(func(*http.Request) (*http.Response, error) { return nil, e })}
		r, _ := http.NewRequest("GET", "https://example.invalid", nil)
		if _, err := m.do(client, r, Startup); err == nil {
			t.Fatal("expected failure")
		}
	}
	_, rows := m.Summary("unknown", false)
	if len(rows) != 1 || rows[0].Failures != [4]int{1, 1, 1, 1} || rows[0].Abnormal() {
		t.Fatal(rows)
	}
}

func TestCompletionAcrossMinuteBoundary(t *testing.T) {
	now := time.Unix(1800000059, 0)
	m := &Meter{now: func() time.Time { return now }}
	client := &http.Client{Transport: synthetic(func(*http.Request) (*http.Response, error) {
		now = now.Add(time.Second)
		return nil, context.DeadlineExceeded
	})}
	r, _ := http.NewRequest("GET", "https://example.invalid", nil)
	if _, err := m.do(client, r, Artwork); err == nil {
		t.Fatal("expected failure")
	}
	now = now.Add(4 * time.Minute)
	_, rows := m.Summary("off", false)
	if len(rows) != 1 || rows[0].Requests != 0 || rows[0].Failures[2] != 1 {
		t.Fatal(rows)
	}
	now = now.Add(time.Minute)
	if _, rows := m.Summary("off", false); len(rows) != 0 {
		t.Fatal("timeout retained")
	}
}

func TestCacheValidationIsNotNetworkPressure(t *testing.T) {
	now := time.Unix(1800000059, 0)
	m := &Meter{now: func() time.Time { return now }}
	for range 100 {
		m.Cache(Artwork, CacheCorruptMiss)
	}
	m.Cache(Artwork, CacheHit)
	m.Cache(Artwork, CacheMiss)
	m.Cache(Artwork, CacheResult(255))
	_, rows := m.Summary("off", false)
	if len(rows) != 1 || rows[0].Cache != [3]int{1, 101, 100} || rows[0].Requests != 0 || rows[0].Bytes != 0 || rows[0].Abnormal() {
		t.Fatal(rows)
	}
	now = now.Add(time.Second)
	if _, bad := m.Summary("off", true); len(bad) != 0 {
		t.Fatal("cache results must not trigger reports")
	}
}
