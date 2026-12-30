// SPDX-License-Identifier: MIT
package evidence

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"time"
)

type Class uint8

const (
	Startup Class = iota
	News
	Artwork
	Update
	Patches
	Download
	classes
)

var labels = [classes]string{"startup", "news", "artwork", "update", "patch", "download"}

type classKey struct{}
type downloadSourceKey struct{}

// WithDownloadSource labels the manifest slot without retaining the URL.
func WithDownloadSource(ctx context.Context, slot int) context.Context {
	if From(ctx) == nil {
		return ctx
	}
	return context.WithValue(ctx, downloadSourceKey{}, slot+1)
}

func WithClass(ctx context.Context, c Class) context.Context {
	return context.WithValue(ctx, classKey{}, c)
}
func HTTP(code int, err error) string {
	if err != nil {
		var dns *net.DNSError
		var op *net.OpError
		var ne net.Error
		switch {
		case errors.Is(err, context.Canceled):
			return "cancelled"
		case errors.As(err, &dns):
			return "dns"
		case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
			return "timeout"
		case errors.As(err, &op) && op.Op == "dial":
			return "connect"
		default:
			return "io"
		}
	}
	if code == 404 || code == 429 {
		if code == 404 {
			return "404"
		}
		return "429"
	}
	if code >= 200 && code < 600 {
		return []string{"2xx", "3xx", "4xx", "5xx"}[code/100-2]
	}
	return "other"
}

// Fixed counters by class. No request log, destinations, headers or request bodies.
type Stats struct {
	Category string `json:"category"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
	Peak     int    `json:"peak"`
	Duration string `json:"max_duration"`
	Rate     string `json:"peak_rate"`
	Limit    string `json:"limit_mib"`
	// 2xx 3xx 404 429 other4xx 5xx other
	HTTP [7]int `json:"http"`
	// DNS, connect, timeout, other IO. Cancellations are not failures.
	Failures [4]int `json:"failures"`
	Cache    [3]int `json:"cache"` // hit, miss, invalid
}
type cell struct {
	minute          int64
	data            Stats
	longest         time.Duration
	second          int64
	bytes, peakRate int64
}
type Meter struct {
	mu    sync.Mutex
	now   func() time.Time
	era   uint64
	live  [classes]int
	slots [classes][5]cell
}

var Traffic = Meter{now: time.Now}

func (m *Meter) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.slots = [classes][5]cell{}
	m.live = [classes]int{}
	m.era++
}
func (m *Meter) current(c Class, now time.Time) *cell {
	minute := now.Unix() / 60
	a := &m.slots[c][minute%5]
	if a.minute != minute {
		*a = cell{minute: minute}
	}
	return a
}

type CacheResult uint8

const (
	CacheHit CacheResult = iota
	CacheMiss
	CacheInvalid
	CacheCorruptMiss
)

func (m *Meter) Cache(c Class, kind CacheResult) {
	if c >= classes || kind > CacheCorruptMiss {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.current(c, m.now())
	// A corrupt slot is one miss and one validation failure in the same
	// window. Keep the wire format [hit, miss, invalid] and update atomically.
	if kind == CacheCorruptMiss {
		inc(&a.data.Cache[CacheInvalid])
		kind = CacheMiss
	}
	inc(&a.data.Cache[kind])
}
func inc(x *int) { *x = min(*x+1, 65535) }

type responseBody struct {
	io.ReadCloser
	m     *Meter
	cat   Class
	start time.Time
	era   uint64
	once  sync.Once
}

func (b *responseBody) Read(buf []byte) (int, error) {
	n, e := b.ReadCloser.Read(buf)
	if n > 0 {
		m := b.m
		m.mu.Lock()
		if m.era == b.era {
			t := m.now()
			a := m.current(b.cat, t)
			a.data.Bytes = min(1<<40, a.data.Bytes+int64(n))
			if a.second != t.Unix() {
				a.second = t.Unix()
				a.bytes = 0
			}
			a.bytes += int64(n)
			a.peakRate = max(a.peakRate, a.bytes)
			a.data.Peak = max(a.data.Peak, min(1024, m.live[b.cat]))
		}
		m.mu.Unlock()
	}
	if e != nil {
		if e == io.EOF {
			b.finish(nil)
		} else {
			b.finish(e)
		}
	}
	return n, e
}
func (b *responseBody) Close() error { err := b.ReadCloser.Close(); b.finish(err); return err }
func (b *responseBody) finish(err error) {
	b.once.Do(func() {
		m := b.m
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.era != b.era {
			return
		}
		t := m.now()
		a := m.current(b.cat, t)
		m.live[b.cat]--
		a.longest = max(a.longest, t.Sub(b.start))
		if err != nil && !errors.Is(err, context.Canceled) {
			i, ok := map[string]int{"dns": 0, "connect": 1, "timeout": 2}[HTTP(0, err)]
			if !ok {
				i = 3
			}
			inc(&a.data.Failures[i])
		}
	})
}

// Do wraps only explicit public game/launcher calls. The report, login and
// account clients never pass here. The existing transport and timeouts remain.
func Do(client *http.Client, r *http.Request, c Class) (*http.Response, error) {
	if label, ok := r.Context().Value(classKey{}).(Class); ok && label < classes {
		c = label
	}
	ctx := r.Context()
	if From(ctx) == nil {
		return Traffic.do(client, r, c)
	}
	done := Span(ctx, "network", "transport")
	var lock sync.Mutex
	start := time.Now()
	phase := map[string]time.Time{}
	metrics := map[string]int64{}
	mark := func(k string) { lock.Lock(); defer lock.Unlock(); phase[k] = time.Now() }
	finish := func(k string) {
		lock.Lock()
		defer lock.Unlock()
		if t, ok := phase[k]; ok {
			metrics[k] = time.Since(t).Milliseconds()
		}
	}
	phase["first_byte_ms"] = start
	if r.Header.Get("Range") != "" {
		metrics["range"] = 1
	}
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { mark("dns_ms") }, DNSDone: func(httptrace.DNSDoneInfo) { finish("dns_ms") },
		ConnectStart: func(string, string) { mark("connect_ms") }, ConnectDone: func(string, string, error) { finish("connect_ms") },
		TLSHandshakeStart: func() { mark("tls_ms") }, TLSHandshakeDone: func(tls.ConnectionState, error) { finish("tls_ms") },
		GotFirstResponseByte: func() { finish("first_byte_ms") },
	})
	res, err := Traffic.do(client, r.WithContext(ctx), c)
	lock.Lock()
	observed := make(map[string]int64, len(metrics)+1)
	for k, n := range metrics {
		observed[k] = n
	}
	lock.Unlock()
	result := "ok"
	code := 0
	if res != nil {
		code = res.StatusCode
		observed["status"] = int64(code)
	}
	if err != nil || code >= 400 {
		result = "failed"
	}
	detail := HTTP(code, err)
	if slot, ok := ctx.Value(downloadSourceKey{}).(int); ok && slot > 0 {
		observed["attempt"] = int64(slot)
		if slot == 1 {
			detail = "primary " + detail
		} else {
			detail = "backup " + detail
		}
	}
	done(Step{Result: result, Detail: detail, Metrics: observed})
	return res, Capture(err)
}
func (m *Meter) do(client *http.Client, r *http.Request, c Class) (*http.Response, error) {
	m.mu.Lock()
	b := &responseBody{m: m, cat: c, start: m.now(), era: m.era}
	a := m.current(c, b.start)
	inc(&a.data.Requests)
	m.live[c]++
	a.data.Peak = max(a.data.Peak, min(1024, m.live[c]))
	m.mu.Unlock()
	res, err := client.Do(r)
	if err != nil {
		b.finish(err)
		return res, err
	}
	m.mu.Lock()
	if b.era == m.era {
		a := m.current(c, m.now())
		i := map[string]int{"2xx": 0, "3xx": 1, "404": 2, "429": 3, "4xx": 4, "5xx": 5, "other": 6}[HTTP(res.StatusCode, nil)]
		inc(&a.data.HTTP[i])
	}
	m.mu.Unlock()
	b.ReadCloser = res.Body
	res.Body = b
	return res, nil
}
func (s Stats) Abnormal() bool {
	if !one(s.Category, "startup news artwork") {
		return false
	}
	failures := s.HTTP[3] + s.HTTP[5]
	for _, n := range s.Failures {
		failures += n
	}
	return failures >= 3 && (s.Bytes >= 16<<20 || s.Requests >= 60)
}
func (s Stats) Valid() bool {
	if !one(s.Category, "startup news artwork update patch download") || !one(s.Limit, "off 1 5 10 25 50 unknown") || !one(s.Duration, "lt250ms lt1s lt5s lt15s ge15s") || !one(s.Rate, "zero lt128k lt1m lt5m lt20m ge20m") {
		return false
	}
	for _, a := range [][]int{s.HTTP[:], s.Failures[:], s.Cache[:]} {
		for _, x := range a {
			if x < 0 || x > 65535 {
				return false
			}
		}
	}
	return s.Requests >= 0 && s.Requests <= 65535 && s.Peak >= 0 && s.Peak <= 1024 && s.Bytes >= 0 && s.Bytes <= 1<<40
}
func (m *Meter) Summary(limit string, previous bool) (int64, []Stats) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().Unix() / 60
	var out []Stats
	for c := Startup; c < classes; c++ {
		v := Stats{Category: labels[c], Limit: limit}
		var longest time.Duration
		var speed int64
		for _, a := range m.slots[c] {
			if a.minute > now || a.minute <= now-5 || previous && a.minute != now-1 {
				continue
			}
			s := a.data
			v.Requests = min(65535, v.Requests+s.Requests)
			v.Bytes = min(1<<40, v.Bytes+s.Bytes)
			v.Peak = max(v.Peak, s.Peak)
			for i, x := range s.HTTP {
				v.HTTP[i] = min(65535, v.HTTP[i]+x)
			}
			for i, x := range s.Failures {
				v.Failures[i] = min(65535, v.Failures[i]+x)
			}
			for i, x := range s.Cache {
				v.Cache[i] = min(65535, v.Cache[i]+x)
			}
			longest = max(longest, a.longest)
			speed = max(speed, a.peakRate)
		}
		// A previous minute's request can finish without reading a byte.
		if v.Requests == 0 && v.Peak == 0 && v.Bytes == 0 && v.Cache == [3]int{} && v.HTTP == [7]int{} && v.Failures == [4]int{} {
			continue
		}
		v.Duration = "ge15s"
		for i, d := range []time.Duration{250 * time.Millisecond, time.Second, 5 * time.Second, 15 * time.Second} {
			if longest < d {
				v.Duration = []string{"lt250ms", "lt1s", "lt5s", "lt15s"}[i]
				break
			}
		}
		v.Rate = "ge20m"
		for i, n := range []int64{1, 128 << 10, 1 << 20, 5 << 20, 20 << 20} {
			if speed < n {
				v.Rate = []string{"zero", "lt128k", "lt1m", "lt5m", "lt20m"}[i]
				break
			}
		}
		if v.Valid() && (!previous || v.Abnormal()) {
			out = append(out, v)
		}
	}
	return now - 1, out
}
