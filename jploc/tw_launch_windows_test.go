// SPDX-License-Identifier: MIT

package jploc

import (
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const twTestKey = "synthetic-tw-key"

type twTestRemote struct {
	revision, maintenance uint64
	catalog, effective    string
	noManifest, duplicate bool
}

func (u twTestRemote) client(t *testing.T) ProbeClient {
	t.Helper()
	if u.catalog == "" {
		u.catalog = twTestCatalog
	}
	if u.effective == "" {
		u.effective = twTestEffective
	}
	if u.revision == 0 {
		u.revision = 152
	}
	folder := strings.Repeat("a", 32)
	entry := func(name, data string) []byte {
		return val(1, join(val(1, []byte(name)), val(2, fmt.Appendf(nil, "%x", md5.Sum([]byte(data)))), num(3, 152), val(4, []byte(folder))))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("unexpected request %s", r.URL)
		}
		switch r.URL.Path {
		case "/meta/serverlist.html":
			w.Write(encryptedWithKey(join(num(1, u.revision), val(2, num(3, 1)), num(3, u.maintenance)), twTestKey))
		case "/meta/win.html":
			if u.noManifest {
				http.NotFound(w, r)
				return
			}
			delta := entry("p_9_m.ss_win.mani", u.effective)
			index := join(entry("ss_win.mani", u.catalog), delta)
			if u.duplicate {
				index = join(index, delta)
			}
			w.Write(encryptedWithKey(index, twTestKey))
		case "/res/win/152/" + folder + "/ss_win.mani":
			fmt.Fprint(w, u.catalog)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return ProbeClient{ExpectedTag: twGameTag, UpstreamURL: server.URL, MetaAESKey: twTestKey, CloudURL: server.URL}
}

func TestTWProtectedLaunch(t *testing.T) {
	ctx := t.Context()
	s, pack := twFixture(t)
	d, err := PrepareTWLaunch(ctx, s.m.DataDir, s.dir)
	must(t, err)
	if !d.AllowLaunch || d.Probe.Source != "" {
		t.Fatal(d)
	}
	_, err = s.run(ctx, "apply", pack)
	must(t, err)
	check := func() (TWTextResult, error) { return s.run(ctx, "guard", "") }
	active, err := check()
	must(t, err)
	for _, tc := range []struct {
		name   string
		remote twTestRemote
		status ProbeStatus
	}{
		{"same", twTestRemote{}, ProbeMatch},
		{"new revision", twTestRemote{revision: 153}, ProbeUpdate},
		{"new revision missing manifest", twTestRemote{revision: 153, noManifest: true}, ProbeUpdate},
		{"effective resource advanced", twTestRemote{catalog: strings.Replace(twTestCatalog, "9|1234", "9|1235", 1)}, ProbeUpdate},
		{"new full catalog resets diff", twTestRemote{catalog: strings.Replace(twTestEffective, "1234", "1240", 1)}, ProbeUpdate},
		{"diff advanced", twTestRemote{catalog: strings.ReplaceAll(strings.Replace(twTestCatalog, "VER:9", "VER:10", 1), "INFO:9", "INFO:10")}, ProbeUpdate},
		{"maintenance", twTestRemote{maintenance: 1, revision: 153}, ProbeMaintenance},
		{"stale revision", twTestRemote{revision: 151}, ProbeUnknown},
		{"regressed resource", twTestRemote{catalog: strings.Replace(twTestCatalog, "9|1234", "9|1233", 1)}, ProbeUnknown},
		{"wrong client", twTestRemote{catalog: strings.Replace(twTestCatalog, "2.0.0", "3.0.0", 1)}, ProbeUnknown},
		{"wrong effective digest", twTestRemote{effective: "other"}, ProbeUnknown},
		{"ambiguous diff", twTestRemote{duplicate: true}, ProbeUnknown},
		{"conflicting diff identities", twTestRemote{catalog: twTestCatalog + "$BIN_DIFF_PATCH_INFO:9|1235|0|0\n"}, ProbeUnknown},
		{"offline index", twTestRemote{noManifest: true}, ProbeUnknown},
		{"missing diff", twTestRemote{catalog: twTestEffective + "$BIN_DIFF_PATCH_VER:9\n"}, ProbeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := prepareTWLaunch(ctx, s.dir, active, tc.remote.client(t), check)
			must(t, err)
			if d.Probe.Source != "direct" || d.Probe.Status != tc.status || d.AllowLaunch != (tc.status == ProbeMatch) || !d.HasCompleteBackup || d.PatchedCount != 3 || d.Restored || d.RestoreTransactionID != active.transactionID {
				t.Fatalf("%+v", d)
			}
			twAssert(t, s, true)
		})
	}
	state, err := s.m.state()
	must(t, err)
	must(t, os.Remove(s.m.backup(state.Files[s.lock.Review.Files[0].Path])))
	for _, rev := range []uint64{152, 153} {
		d, err = prepareTWLaunch(ctx, s.dir, active, twTestRemote{revision: rev}.client(t), check)
		must(t, err)
		if d.HasCompleteBackup || d.MissingBackupCount != 1 || d.AllowLaunch != (rev == 152) || (d.Warning != "") != d.AllowLaunch {
			t.Fatal(d)
		}
	}
	s.restoreFor = d.RestoreTransactionID
	if _, err = s.run(ctx, "restore", ""); err == nil {
		t.Fatal("restored with a missing backup")
	}
	twAssert(t, s, true)
}

type twTestTransport func(*http.Request) (*http.Response, error)

func (f twTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTWLaunchCancellationTimeoutAndIsolation(t *testing.T) {
	s, pack := twFixture(t)
	_, err := s.run(t.Context(), "apply", pack)
	must(t, err)
	check := func() (TWTextResult, error) { return s.run(t.Context(), "guard", "") }
	active, err := check()
	must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requests := 0
	p := ProbeClient{ExpectedTag: twGameTag, CloudURL: "https://example.invalid", HTTPClient: &http.Client{Transport: twTestTransport(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.String() != twUpstream+"/meta/serverlist.html" {
			t.Fatalf("wrong region %s", r.URL)
		}
		if end, ok := r.Context().Deadline(); !ok || time.Until(end) > twProbeTimeout {
			t.Fatal("missing deadline")
		}
		if requests == 2 {
			cancel()
		}
		return nil, context.DeadlineExceeded
	})}}
	if r := p.Probe(ctx, s.dir); r.Status != ProbeUnknown || requests != 0 {
		t.Fatal(r)
	}
	p.UpstreamURL = twUpstream
	if r := p.Probe(ctx, s.dir); r.Status != ProbeUnknown || requests != 0 {
		t.Fatal(r)
	}
	p.MetaAESKey = twTestKey
	d, err := prepareTWLaunch(ctx, s.dir, active, p, check)
	must(t, err)
	if d.Probe.Status != ProbeUnknown || d.AllowLaunch || requests != 1 {
		t.Fatal(d)
	}
	d, err = prepareTWLaunch(ctx, s.dir, active, p, check)
	if d != nil || !errors.Is(err, context.Canceled) || requests != 2 {
		t.Fatal(d, err)
	}
	twAssert(t, s, true)
}

func TestTWLaunchRechecksAndBindsRestore(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	_, err := s.run(ctx, "apply", pack)
	must(t, err)
	active, err := s.run(ctx, "guard", "")
	must(t, err)
	_, err = prepareTWLaunch(ctx, s.dir, active, twTestRemote{}.client(t), func() (TWTextResult, error) {
		_, err := s.run(ctx, "restore", "")
		must(t, err)
		_, err = s.run(ctx, "apply", pack)
		must(t, err)
		return s.run(ctx, "guard", "")
	})
	if err == nil {
		t.Fatal("accepted a different installation")
	}
	s.restoreFor = active.transactionID
	if _, err = s.run(ctx, "restore", ""); err == nil {
		t.Fatal("stale confirmation accepted")
	}
	twAssert(t, s, true)
	current, err := s.run(ctx, "guard", "")
	must(t, err)
	s.restoreFor = current.transactionID
	_, err = s.run(ctx, "restore", "")
	must(t, err)
	twAssert(t, s, false)
	d, err := PrepareTWLaunch(ctx, s.m.DataDir, s.dir)
	must(t, err)
	if !d.AllowLaunch || d.Probe.Source != "" {
		t.Fatal("stock launch should permit the official update")
	}
}

func TestTWLaunchHotfixDuringCheckOrConfirmation(t *testing.T) {
	s, pack := twFixture(t)
	ctx := t.Context()
	_, err := s.run(ctx, "apply", pack)
	must(t, err)
	active, err := s.run(ctx, "guard", "")
	must(t, err)
	d, err := prepareTWLaunch(ctx, s.dir, active, twTestRemote{revision: 153}.client(t), func() (TWTextResult, error) {
		return s.run(ctx, "guard", "")
	})
	must(t, err)
	_, err = prepareTWLaunch(ctx, s.dir, active, twTestRemote{}.client(t), func() (TWTextResult, error) {
		twSimulateHotfix(t, s, "old1")
		return s.run(ctx, "guard", "")
	})
	if err == nil {
		t.Fatal("allowed a partial hotfix during the probe")
	}
	s.restoreFor = d.RestoreTransactionID
	if _, err = s.run(ctx, "restore", ""); err == nil {
		t.Fatal("restored following a stale hotfix prompt")
	}
	files := s.lock.Review.Files
	checkFile(t, s.dir, files[0].File, hash("order2"))
	checkFile(t, s.dir, files[1].File, files[1].PatchedSHA256)
}
