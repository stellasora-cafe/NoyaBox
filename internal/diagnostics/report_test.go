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
	if model("cpu", "Intel(R) Core(TM) i7-10700K CPU @ 3.80GHz") != "Intel Core i7-10700K" || model("cpu", "Intel(R) Core(TM) i7-10700K CPU @ CANARY") != Unknown {
		t.Fatal("unsafe CPU normalization")
	}
	if model("intel", "Intel(R) Iris(R) Xe Graphics") != "Intel Iris Xe Graphics" {
		t.Fatal("alias")
	}
}
func TestGateQueueReceipt(t *testing.T) {
	s := fixture(t)
	upload, receipt, id := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("a", 32)
	dir := t.TempDir()
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.URL.Path)
		out := reply{ID: id}
		switch r.URL.Path {
		case "/v2/grants":
			var in struct {
				Nonce  string
				Stats  *int
				Policy int
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || !token.MatchString(in.Nonce) || in.Stats == nil || *in.Stats != 1 || in.Policy != 5 {
				t.Error("no binding")
			}
			id = reference(in.Nonce)
			out.ID = id
			out.Upload = upload
			out.Receipt = receipt
		case "/v2/reports":
			var queued persistent
			if json.Unmarshal(read(dir, stateFile, 128<<10), &queued) != nil || len(queued.Items) != 1 || !queued.Items[0].Checking || queued.Items[0].Receipt != receipt {
				t.Error("POST before durable status-only recovery")
			}
			if r.Header.Get("Authorization") != "Bearer "+upload {
				t.Error("upload token")
			}
			w.WriteHeader(503)
			return
		case "/v2/status":
			out.State = "ready"
			out.Expires = time.Now().Unix() + 30*day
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
	m := &Manager{dir: dir, base: server.URL, ctx: context.Background(), release: s.Release, secure: func(b []byte, _ bool) ([]byte, error) { return b, nil }}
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

// Emit one synthetic example per allowed terminal condition, including
// unavailable hardware. The Worker contract test consumes these Go bytes.
func TestSyntheticContract(t *testing.T) {
	s := fixture(t)
	dir := os.Getenv("NOYABOX_CONTRACT_DIR")
	total := 0
	base := s.Event
	for k := Other; k <= Stall; k++ {
		if !k.Remote() {
			continue
		}
		for _, op := range []string{"check", "apply", "install", "update", "repair"} {
			e := base
			e.Kind = k
			e.Op = op
			if k.Rule().Family == "app.update" {
				e = Event{Kind: k, Op: op, Elapsed: Unknown}
			}
			if k == BadRange {
				e.Resume = "bad_range"
			}
			if !e.Valid() {
				continue
			}
			for _, missing := range []bool{true, false} {
				original := probe
				if missing {
					probe = func(s Snapshot) object { return blank(s.Event.Kind) }
				}
				s.Event = e
				count := 2
				if k == Signature || k == Restore {
					count = 1
				}
				b, err := s.make(true, "", true, count)
				probe = original
				if err != nil {
					t.Fatal(k, op, err)
				}
				raw, err := b.ZIP()
				if err != nil {
					t.Fatal(err)
				}
				if dir != "" {
					name := Number(int(k)) + "-" + op + "-" + Number(total) + ".zip"
					if err := os.WriteFile(filepath.Join(dir, name), raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
				total++
			}
		}
	}
	if total != 38 {
		t.Fatalf("review contract cases: %d", total)
	}
}
