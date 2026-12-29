// SPDX-License-Identifier: MIT
package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOptInSampleProjection(t *testing.T) {
	s := fixture(t)
	v := probe(s)
	v["uid"] = "CANARY"
	p := projectSample(v)
	if p != (samplePayload{CPU: "Intel Core i7", GPU: "NVIDIA GeForce RTX 4060 Laptop GPU", RAM: 3, VRAM: 3}) {
		t.Fatal("wrong labels", p)
	}
	v["render_slot"] = Unknown
	if p := projectSample(v); p.GPU != "" || p.VRAM != 0 {
		t.Fatal("ambiguous multi-GPU")
	}
	v["gpus"] = v["gpus"].([]object)[:1]
	if p := projectSample(v); p.GPU != "Intel Iris Xe Graphics" || p.VRAM != 1 {
		t.Fatal("unique card missing")
	}
	v["cpu"].(object)["model"] = "Intel Core i7-12700H CANARY"
	v["gpus"].([]object)[0]["model"] = "Intel Iris Xe Graphics CANARY"
	v["gpus"].([]object)[0]["dedicated_mib"] = Unknown
	v["ram_mib"] = uint64(1 << 63)
	if projectSample(v) != (samplePayload{}) {
		t.Fatal("free text escaped")
	}
	for i, n := range []int{8, 16, 32, 64} {
		for _, num := range []any{n * 1024, uint64(n * 1024)} {
			if memoryBand(num, 8, 16, 32, 64) != i+1 || memoryBand(n*1024+1, 8, 16, 32, 64) != i+2 {
				t.Fatal("band edge")
			}
		}
	}
}

func TestOptInImmediateOnlyOnce(t *testing.T) {
	s := fixture(t)
	var requests, collections atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "POST" || r.URL.RequestURI() != "/v2/hardware" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("unexpected request")
		}
		b, _ := io.ReadAll(r.Body)
		var p samplePayload
		if json.Unmarshal(b, &p) != nil || !token.MatchString(p.Nonce) || p.Release != s.Release || p.Policy != 6 || p.Day != time.Now().Unix()/day {
			t.Error("wire envelope")
		}
		expected := samplePayload{CPU: "Intel Core i7", GPU: "NVIDIA GeForce RTX 4060 Laptop GPU", RAM: 3, VRAM: 3, Policy: 6, Release: s.Release, Day: p.Day, Nonce: p.Nonce}
		raw, _ := json.Marshal(expected)
		if !bytes.Equal(raw, b) || len(b) > 256 {
			t.Error("unexpected fields")
		}
		io.WriteString(w, `{"state":"accepted"}`)
	}))
	defer srv.Close()
	m := referenceManager(t, srv.URL, s)
	collector := func() object { collections.Add(1); return probe(s) }
	m.collect = collector
	if !m.BeginOffer() || m.Decline() != nil || requests.Load() != 0 || collections.Load() != 0 {
		t.Fatal("pre-consent")
	}
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.sampleDone:
	case <-time.After(3 * time.Second):
		t.Fatal("no immediate request")
	}
	if requests.Load() != 1 || len(m.state.Items) != 0 {
		t.Fatal("no fault needed or created")
	}
	if info, err := os.Stat(filepath.Join(m.dir, sampleMarker)); err != nil || info.Size() != 0 {
		t.Fatal("marker must not contain data")
	}
	files, _ := os.ReadDir(m.dir)
	for _, f := range files {
		if b := string(read(m.dir, f.Name(), 128<<10)); strings.Contains(b, "Intel") || strings.Contains(b, "RTX") || strings.Contains(b, "nonce") {
			t.Fatal("sample persisted")
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			if m.Set(true) != nil {
				t.Error("duplicate click")
			}
		})
	}
	wg.Wait()
	if m.Set(false) != nil || m.Set(true) != nil {
		t.Fatal("re-enable")
	}
	next := referenceManager(t, srv.URL, s)
	next.dir = m.dir
	next.collect = collector
	if next.Set(true) != nil || next.sampleDone != nil || collections.Load() != 1 || requests.Load() != 1 {
		t.Fatal("recount on new session")
	}
}

func TestOptInOfflineAndCancellation(t *testing.T) {
	s := fixture(t)
	for _, mode := range []string{"recover", "exhaust", "permanent", "withdraw", "exit", "persist-error", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			calls := make(chan string, 6)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				calls <- string(b)
				switch {
				case mode == "recover" && len(calls) > 1:
					io.WriteString(w, `{"state":"accepted"}`)
				case mode == "permanent":
					w.WriteHeader(422)
				default:
					w.WriteHeader(503)
				}
			}))
			defer srv.Close()
			m := referenceManager(t, srv.URL, s)
			m.collect = func() object { return probe(s) }
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			m.ctx = ctx
			switch mode {
			case "persist-error":
				m.secure = func([]byte, bool) ([]byte, error) { return nil, ErrInvalid }
				if m.Set(true) == nil || m.on || m.sampleDone != nil {
					t.Fatal("failed consent")
				}
			case "withdraw", "exit":
				if err := m.Set(true); err != nil {
					t.Fatal(err)
				}
				select {
				case <-calls:
				case <-time.After(3 * time.Second):
					t.Fatal("initial attempt")
				}
				if mode == "exit" {
					stop()
				} else if err := m.Set(false); err != nil {
					t.Fatal(err)
				}
				select {
				case <-m.sampleDone:
				case <-time.After(time.Second):
					t.Fatal("cancellation blocked")
				}
			default:
				if mode == "unknown" {
					m.collect = func() object { return object{} }
				}
				m.sendSample(ctx, time.Millisecond, time.Millisecond)
			}
			want := map[string]int{"permanent": 1, "recover": 2, "exhaust": 3}[mode]
			if len(calls) != want {
				t.Fatalf("requests %d want %d", len(calls), want)
			}
			if want > 0 {
				first := <-calls
				for len(calls) > 0 {
					if <-calls != first {
						t.Fatal("retry changed one-time token or body")
					}
				}
			}
		})
	}
}
