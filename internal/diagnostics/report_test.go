package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) Snapshot {
	old := probe
	t.Cleanup(func() { probe = old })
	probe = func(s Snapshot) object {
		v := blank(s.Event.Kind)
		v["windows"] = "win11"
		v["build"] = 26100
		v["arch"] = "x64"
		v["cpu"] = object{"model": "Intel Core i7-12700H", "cores": 14, "threads": 20}
		v["ram_mib"] = 32768
		v["gpu_scan"] = "complete"
		v["render_slot"] = 1
		v["renderer"] = "d3d11"
		v["gpus"] = []object{{"model": "Intel Iris Xe Graphics", "vendor": "intel", "dedicated_mib": 128, "driver_umd": []int{31, 0, 101, 5590}}, {"model": "NVIDIA GeForce RTX 4060 Laptop GPU", "vendor": "nvidia", "dedicated_mib": 8192, "driver_umd": []int{32, 0, 15, 6094}}}
		return v
	}
	return Snapshot{Directory: "C:\\Users\\LEAK_CANARY", Release: "v0.0.2", Event: Event{Op: "repair", Kind: ReplaceBusy, Limit: "5", Elapsed: "b1_5s", Source: "primary", Retries: "0", Resume: "accepted206", Region: "bili"}}
}
func TestSyntheticZIP(t *testing.T) {
	s := fixture(t)
	b, e := s.make(true, "", true, 2)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := b.ZIP()
	if e != nil || bytes.Contains(raw, []byte("LEAK_CANARY")) {
		t.Fatal("unsafe archive", e)
	}
	if file := os.Getenv("NOYABOX_TEST_ZIP"); file != "" {
		if e = os.WriteFile(file, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, err := s.Manual("100001", true); err == nil {
		t.Fatal("unexpected uid")
	}
	s.Event = Event{Kind: Account, Region: "bili", Op: "sync", Elapsed: Unknown}
	b, e = s.Manual("100001", true)
	if e != nil || strings.Contains(b.Preview(), "cpu") || !strings.Contains(b.Preview(), "100001") {
		t.Fatal("bad account consent")
	}
	if _, e = s.make(true, "100001", true, 1); e == nil {
		t.Fatal("account escaped")
	}
	for _, suffix := range []string{" CANARY", "\x00", "\n", "\u202e", "@host", "\\VEN_TEST", "?token=FAKE", strings.Repeat("a", 150)} {
		if model("intel", "Intel Iris Xe Graphics"+suffix) != Unknown {
			t.Fatal("model accepted")
		}
	}
	if model("intel", "Intel(R) Iris(R) Xe Graphics") != "Intel Iris Xe Graphics" {
		t.Fatal("alias")
	}
}
func TestGateQueueReceipt(t *testing.T) {
	s := fixture(t)
	upload, receipt, id := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("a", 32)
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		out := reply{ID: id}
		switch r.URL.Path {
		case "/v2/grants":
			out.Upload = upload
			out.Receipt = receipt
		case "/v2/reports":
			if r.Header.Get("Authorization") != "Bearer "+upload {
				t.Error("upload token")
			}
			w.WriteHeader(503)
			return
		case "/v2/status":
			out.State = "ready"
		case "/v2/delete":
			if r.Header.Get("Authorization") != "Bearer "+receipt {
				t.Error("delete token")
			}
			out.State = "deleted"
		default:
			t.Error("unexpected route")
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer server.Close()
	m := &Manager{dir: t.TempDir(), base: server.URL, ctx: context.Background(), release: s.Release, secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }}
	now := time.Now().Unix()
	m.process(job{s, 0}, now)
	if len(m.state.Items) > 0 {
		t.Fatal("disabled")
	}
	if e := m.Set(true); e != nil {
		t.Fatal(e)
	}
	m.process(job{s, 0}, now)
	m.process(job{s, 1}, now)
	if len(m.state.Items) > 0 {
		t.Fatal("old consent counted")
	}
	m.process(job{s, 1}, now+1)
	m.process(job{s, 1}, now+2)
	if len(m.state.Items) != 1 || m.send(now+30) {
		t.Fatal("cooldown or grace")
	}
	m.send(now + 70)
	m.send(now + 72)
	m.send(now + 400)
	if m.state.Items[0].State != "received" {
		t.Fatal("missing confirmation", seen)
	}
	if m.Set(false) != nil || m.Act(now+1, true) != nil {
		t.Fatal("withdraw")
	}
	m.send(now + 410)
	if m.state.Items[0].State != "deleted" || len(seen) != 4 {
		t.Fatal(seen)
	}
	for i := 0; i < 100; i++ {
		m.process(job{s, 0}, now+int64(i))
	}
	m.flush(now+120, true)
	b, _ := os.ReadFile(filepath.Join(m.dir, historyFile))
	if len(m.logs) != 80 || bytes.Contains(b, []byte("CANARY")) {
		t.Fatal("local bound")
	}
	m.trim(now + 8*day)
	if len(m.logs) > 0 {
		t.Error("expired")
	}
}
