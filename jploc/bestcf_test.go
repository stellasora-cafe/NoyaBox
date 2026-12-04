package jploc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBestCFParse(t *testing.T) {
	csv := "\ufeffIP 地址,已发送,已接收,丢包率,平均延迟,下载速度 (MB/s)\r\n" +
		"104.20.0.1,4,3,25%,10,80\r\n" +
		"104.20.0.2,4,4,0.00,90,40\r\n" +
		"104.20.0.3,4,4,0.00,90,80\r\n" +
		"104.20.0.4,4,4,0.00,50,10\r\n" +
		"104.20.0.4,4,4,0.00,55,10\r\n" +
		"104.20.0.5,4,4,0.00,NaN,10\r\n" +
		"127.0.0.2,4,4,0.00,1,20\r\n"
	txt := "104.20.0.3\r\n127.0.0.1\r\n10.0.0.1\r\n169.254.1.1\r\n100.64.0.1\r\n" +
		"192.0.2.1\r\n198.51.100.1\r\n203.0.113.1\r\n198.18.1.1\r\n240.0.0.1\r\n" +
		"255.255.255.255\r\n224.0.0.1\r\n0.0.0.0\r\n1.2.3.999\r\n::ffff:104.20.0.1\r\n" +
		" 162.159.132.5 \r\n104.20.0.3\r\n"
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"CSV", csv, []string{"104.20.0.4", "104.20.0.3", "104.20.0.2", "104.20.0.1"}},
		{"TXT", txt, []string{"104.20.0.3", "162.159.132.5"}},
		{"JSON", `{"ipv4":["104.20.0.2","192.168.1.2","104.20.0.2"],"candidates":[{"ip":"104.20.0.4"},{"ip":"bad"}]}`, []string{"104.20.0.2", "104.20.0.4"}},
		{"annotated CSV", "104.20.0.2:443#SG,4,4,0,12,8", []string{"104.20.0.2"}},
		{"annotated TXT", "162.159.128.34#CM-Default\n104.16.132.229:443#SG\n104.16.132.229\n104.20.0.1:80", []string{"162.159.128.34", "104.16.132.229"}},
		{"annotated JSON", `{"ipv4":["162.159.128.34#CM-Default"],"candidates":[{"ip":"104.16.132.229:443#SG"}]}`, []string{"162.159.128.34", "104.16.132.229"}},
		{"no public candidates", "172.16.1.2\n127.0.0.1", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ips, err := parseBestCF(tc.body)
			if (err != nil) != (tc.want == nil) || !slices.Equal(ips, tc.want) {
				t.Fatalf("parseBestCF() = %v, %v; want %v", ips, err, tc.want)
			}
		})
	}

	var list strings.Builder
	for n := bestCFProbeLimit + 8; n >= 1; n-- {
		fmt.Fprintf(&list, "104.20.0.%d,4,4,0,%d,40\n", n, n)
	}
	ips, err := parseBestCF(list.String())
	must(t, err)
	if len(ips) != bestCFProbeLimit || ips[0] != "104.20.0.1" || ips[len(ips)-1] != "104.20.0.32" {
		t.Fatalf("unexpected capped CSV ranking %v", ips)
	}
}

func newBestCFTestServer(t *testing.T, hello func(string), hosts ...string) (*httptest.Server, *x509.Certificate) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     hosts,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	must(t, err)
	cert, err := x509.ParseCertificate(der)
	must(t, err)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s %s", r.Host, r.Proto)
	}))
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: private}},
		GetConfigForClient: func(info *tls.ClientHelloInfo) (*tls.Config, error) {
			if hello != nil {
				hello(info.ServerName)
			}
			return nil, nil
		},
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, cert
}

func TestBestCFTLSProbeAndTransport(t *testing.T) {
	const (
		fast      = "104.20.0.1"
		slow      = "104.20.0.2"
		third     = "104.20.0.3"
		fourth    = "104.20.0.4"
		wrongName = "104.20.0.5"
		untrusted = "104.20.0.6"
	)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, strings.Join([]string{slow, wrongName, fourth, fast, untrusted, third}, "\n"))
	}))
	defer feed.Close()

	sni := make(chan string, 32)
	server, cert := newBestCFTestServer(t, func(host string) { sni <- host }, bestCFAssets)
	wrong, wrongCert := newBestCFTestServer(t, nil, "wrong.example")
	unknown, _ := newBestCFTestServer(t, nil, bestCFAssets)
	selector := NewBestCFSelector(t.TempDir())
	selector.Sources = []string{feed.URL}
	selector.rootCAs = x509.NewCertPool()
	selector.rootCAs.AddCert(cert)
	selector.rootCAs.AddCert(wrongCert)
	dialer := &net.Dialer{}
	routes := map[string]net.Addr{
		fast: server.Listener.Addr(), slow: server.Listener.Addr(),
		third: server.Listener.Addr(), fourth: server.Listener.Addr(),
		wrongName: wrong.Listener.Addr(), untrusted: unknown.Listener.Addr(),
		bestCFAssets: server.Listener.Addr(),
	}
	delays := map[string]time.Duration{slow: 100 * time.Millisecond, third: 200 * time.Millisecond, fourth: 300 * time.Millisecond}
	var mu sync.Mutex
	var dialed []string
	selector.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		dialed = append(dialed, strings.ToLower(host))
		destination := routes[strings.ToLower(host)]
		mu.Unlock()
		if destination == nil {
			return nil, fmt.Errorf("test route unavailable: %s", host)
		}
		if delay := delays[host]; delay > 0 {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		return dialer.DialContext(ctx, network, destination.String())
	}

	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	transport := selector.transport(bestCFAssets, base)
	client := &http.Client{Transport: transport}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, DefaultBaseURL, nil)
	must(t, err)
	resp, err := client.Do(req)
	must(t, err)
	must(t, resp.Body.Close())
	status := selector.Status(bestCFAssets)
	if len(status.Candidates) != 4 || status.ActiveIP != slow ||
		status.Candidates[0].IP != fast || status.Candidates[1].IP != slow ||
		status.Candidates[2].IP != third || status.Candidates[3].IP != fourth ||
		status.LatencyMS != status.Candidates[1].LatencyMS {
		t.Fatalf("unexpected measured selection %+v", status)
	}

	checkRequest := func(wantDials ...string) {
		t.Helper()
		client.CloseIdleConnections()
		mu.Lock()
		dialed = nil
		mu.Unlock()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+strings.ToUpper(bestCFAssets)+"/", nil)
		must(t, err)
		resp, err := client.Do(req)
		must(t, err)
		body, err := io.ReadAll(resp.Body)
		must(t, err)
		must(t, resp.Body.Close())
		if !strings.EqualFold(string(body), bestCFAssets+" HTTP/2.0") {
			t.Fatalf("unexpected Host header or protocol: %s", body)
		}
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(dialed, wantDials) {
			t.Fatalf("dialed %v, want %v", dialed, wantDials)
		}
	}
	checkRequest(slow)
	rotated := selector.Rotate(strings.ToUpper(bestCFAssets))
	if rotated.ActiveIP != fourth || rotated.LatencyMS != status.Candidates[3].LatencyMS ||
		!rotated.UpdatedAt.Equal(status.UpdatedAt) {
		t.Fatalf("unexpected manual rotation %+v", rotated)
	}
	checkRequest(fourth)
	mu.Lock()
	delete(routes, fast)
	mu.Unlock()
	checkRequest(fast, slow)
	if active := selector.Status(bestCFAssets).ActiveIP; active != slow {
		t.Fatalf("degraded endpoint was still active: %s", active)
	}
	for _, want := range []string{third, fourth, slow} {
		if got := selector.Rotate(bestCFAssets).ActiveIP; got != want {
			t.Fatalf("rotation with a degraded endpoint = %s, want %s", got, want)
		}
	}
	mu.Lock()
	// A TCP connection can succeed and still fail certificate verification.
	routes[slow] = wrong.Listener.Addr()
	delete(routes, third)
	delete(routes, fourth)
	mu.Unlock()
	checkRequest(slow, third, fourth, bestCFAssets)
	checkRequest(bestCFAssets)
	if active := selector.Status(bestCFAssets).ActiveIP; active != "" {
		t.Fatalf("all preferred endpoints were degraded: %s", active)
	}
	for len(sni) > 0 {
		if got := <-sni; got != bestCFAssets {
			t.Fatalf("TLS SNI = %q, want %q", got, bestCFAssets)
		}
	}
}

func TestBestCFTransportBypass(t *testing.T) {
	var preferredCalls atomic.Int32
	selector := NewBestCFSelector(t.TempDir())
	selector.dial = func(context.Context, string, string) (net.Conn, error) {
		preferredCalls.Add(1)
		return nil, fmt.Errorf("preferred dial was called")
	}
	selector.Sources = []string{"http://127.0.0.1:1"}
	local, cert := newBestCFTestServer(t, nil, "localhost", "nova-static.stellasora.jp", "custom.example", bestCFNotice, bestCFAssets)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	base.TLSClientConfig = &tls.Config{RootCAs: roots}
	dialer := &net.Dialer{}
	var baseCalls atomic.Int32
	base.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		baseCalls.Add(1)
		return dialer.DialContext(ctx, network, local.Listener.Addr().String())
	}
	client := &http.Client{Transport: selector.transport(bestCFAssets, base)}
	defer client.CloseIdleConnections()
	for _, host := range []string{"localhost", "nova-static.stellasora.jp", "custom.example", bestCFNotice, bestCFAssets + ":444"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+host, nil)
		must(t, err)
		resp, err := client.Do(req)
		must(t, err)
		resp.Body.Close()
	}
	if baseCalls.Load() != 5 || preferredCalls.Load() != 0 {
		t.Fatalf("unexpected non-target dials: base=%d preferred=%d", baseCalls.Load(), preferredCalls.Load())
	}

	var proxyCalls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect && r.Host == bestCFAssets+":443" {
			proxyCalls.Add(1)
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	must(t, err)
	proxied := http.DefaultTransport.(*http.Transport).Clone()
	proxied.Proxy = http.ProxyURL(proxyURL)
	proxyClient := &http.Client{Transport: selector.transport(bestCFAssets, proxied)}
	defer proxyClient.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, DefaultBaseURL, nil)
	must(t, err)
	resp, err := proxyClient.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || proxyCalls.Load() != 1 || preferredCalls.Load() != 0 {
		t.Fatalf("proxy calls=%d, preferred calls=%d, err=%v", proxyCalls.Load(), preferredCalls.Load(), err)
	}
}

func TestBestCFSelectorCache(t *testing.T) {
	const ip = "104.20.0.7"
	var calls atomic.Int32
	var offline atomic.Bool
	feeds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if offline.Load() || r.URL.Path == "/csv" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/txt" {
			fmt.Fprintln(w, "127.0.0.1")
			return
		}
		fmt.Fprintf(w, `{"ipv4":[%q]}`, ip)
	}))
	defer feeds.Close()
	local, cert := newBestCFTestServer(t, nil, bestCFAssets)
	dir := t.TempDir()
	configure := func(s *BestCFSelector) {
		s.Sources = []string{feeds.URL + "/csv", feeds.URL + "/txt", feeds.URL + "/worker"}
		s.rootCAs = x509.NewCertPool()
		s.rootCAs.AddCert(cert)
		s.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			if address != ip+":443" {
				return nil, fmt.Errorf("unexpected probe address %q", address)
			}
			return (&net.Dialer{}).DialContext(ctx, network, local.Listener.Addr().String())
		}
	}

	m := NewManager(dir)
	if m.RemoteClient.BestCF != m.ProbeClient.BestCF || !m.RemoteClient.UseBestCF || !m.ProbeClient.UseBestCF {
		t.Fatalf("manager clients do not share an enabled selector")
	}
	if source := m.withBestCF(RemoteClient{}); !source.UseBestCF || source.BestCF != m.RemoteClient.BestCF {
		t.Fatal("apply download source did not inherit the manager's selection")
	}
	configure(m.RemoteClient.BestCF)
	initial, err := m.RefreshBestCF(t.Context())
	must(t, err)
	if !initial.Enabled || initial.ActiveIP != ip || initial.Source != feeds.URL+"/worker" ||
		initial.UpdatedAt.IsZero() || calls.Load() != 3 {
		t.Fatalf("unexpected first selection %+v, %d feed calls", initial, calls.Load())
	}

	m = NewManager(dir)
	configure(m.RemoteClient.BestCF)
	cached := m.BestCFStatus(t.Context())
	if cached.ActiveIP != ip || cached.Source != initial.Source || !cached.UpdatedAt.Equal(initial.UpdatedAt) {
		t.Fatalf("disk cache mismatch %+v", cached)
	}
	cached.Candidates[0].IP = "10.0.0.1"
	cached, err = m.RemoteClient.BestCF.Select(t.Context(), bestCFAssets, false)
	must(t, err)
	if cached.ActiveIP != ip || calls.Load() != 3 {
		t.Fatalf("fresh cache missed or was mutated: %+v, %d feed calls", cached, calls.Load())
	}
	refreshed, err := m.RefreshBestCF(t.Context())
	must(t, err)
	if calls.Load() != 6 || !refreshed.UpdatedAt.After(cached.UpdatedAt) {
		t.Fatalf("force refresh did not replace the cache: %+v, %d feed calls", refreshed, calls.Load())
	}

	expired := refreshed.UpdatedAt.Add(-bestCFTTL - time.Minute)
	must(t, writeJSON(m.RemoteClient.BestCF.cachePath, bestCFCache{bestCFAssets, refreshed.Candidates, expired, refreshed.Source}))
	m = NewManager(dir)
	configure(m.RemoteClient.BestCF)
	offline.Store(true)
	stale, err := m.RemoteClient.BestCF.Select(t.Context(), bestCFAssets, false)
	must(t, err)
	if stale.ActiveIP != ip || !stale.UpdatedAt.Equal(expired) || calls.Load() != 9 {
		t.Fatalf("expired cache fallback = %+v, %d feed calls", stale, calls.Load())
	}
	stale, err = m.RefreshBestCF(t.Context())
	if err == nil || stale.ActiveIP != ip || !stale.UpdatedAt.Equal(expired) || calls.Load() != 12 {
		t.Fatalf("failed forced refresh = %+v, %v, %d feed calls", stale, err, calls.Load())
	}

	offline.Store(false)
	m = NewManager(dir)
	configure(m.RemoteClient.BestCF)
	current, err := m.RemoteClient.BestCF.Select(t.Context(), bestCFAssets, false)
	must(t, err)
	if !current.UpdatedAt.After(expired) || calls.Load() != 15 {
		t.Fatalf("expired disk cache was not refreshed: %+v, %d feed calls", current, calls.Load())
	}
	m.RemoteClient.BaseURL = "https://custom.example"
	if m.BestCFStatus(t.Context()).Enabled {
		t.Fatal("preferred IPs were enabled for a custom host")
	}
}

func TestBestCFCacheCoexistsAcrossProfiles(t *testing.T) {
	const jpIP = "104.20.0.7"
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cn" {
			fmt.Fprintln(w, "162.159.128.34\n104.16.132.229")
			return
		}
		fmt.Fprintln(w, jpIP)
	}))
	defer feed.Close()
	local, cert := newBestCFTestServer(t, nil, bestCFAssets, bestCFCNAssets)
	dir := t.TempDir()
	jp := NewManager(dir)
	cn := NewManagerWithProfile(dir, CNUncensorProfile())
	cn.RemoteClient.BaseURL = ""
	for manager, path := range map[*Manager]string{jp: "/jp", cn: "/cn"} {
		selector := manager.RemoteClient.BestCF
		selector.Sources = []string{feed.URL + path}
		selector.rootCAs = x509.NewCertPool()
		selector.rootCAs.AddCert(cert)
		selector.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, local.Listener.Addr().String())
		}
	}

	var workers sync.WaitGroup
	for _, manager := range []*Manager{jp, cn} {
		workers.Go(func() {
			if _, err := manager.RefreshBestCF(t.Context()); err != nil {
				t.Errorf("refresh %s: %v", manager.Profile().ID, err)
			}
		})
	}
	workers.Wait()

	cached := NewBestCFSelector(dir)
	if status := cached.Status(bestCFAssets); status.ActiveIP != jpIP || status.Source != feed.URL+"/jp" {
		t.Fatalf("unexpected JP cache %+v", status)
	}
	initial := cn.BestCFStatus(t.Context())
	if status := cached.Status(bestCFCNAssets); len(initial.Candidates) != 2 ||
		status.ActiveIP != initial.ActiveIP || status.Source != feed.URL+"/cn" {
		t.Fatalf("unexpected CN cache %+v, live selection %+v", status, initial)
	}
	if status := cn.RotateBestCF(); status.ActiveIP != initial.Candidates[1].IP ||
		status.LatencyMS != initial.Candidates[1].LatencyMS || !status.UpdatedAt.Equal(initial.UpdatedAt) {
		t.Fatalf("unexpected CN rotation %+v", status)
	}
	for _, host := range []string{bestCFNotice, bestCFCNNotice} {
		if BestCFHost("https://"+host) != host || !cached.Rotate(host).Enabled {
			t.Errorf("notice host %s did not enable preferred IPs", host)
		}
	}
}

func TestBestCFDefaultFeedAggregation(t *testing.T) {
	for _, host := range []string{bestCFAssets, bestCFNotice, bestCFCNAssets, bestCFCNNotice, "tracker.stellasora.cafe"} {
		if BestCFHost("https://"+host+"/tracker") != host || defaultBestCFSources(host)[0] != "https://"+host+"/v1/bestcf" {
			t.Fatalf("missing project host or primary Worker feed: %s", host)
		}
	}
	const (
		shared   = "104.20.0.1"
		secondIP = "162.159.128.34"
		thirdIP  = "188.114.96.125"
		workerIP = "172.67.74.130"
	)
	const count = 5
	var requests atomic.Int32
	started := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == count {
			close(started)
		}
		select {
		case <-started:
		case <-r.Context().Done():
			return
		}
		switch r.URL.Path {
		case "/first":
			for n := 1; n <= bestCFProbeLimit; n++ {
				fmt.Fprintf(w, "104.20.0.%d\n", n)
			}
		case "/second":
			fmt.Fprintf(w, "%s\n%s#CM-Default\n", shared, secondIP)
		case "/third":
			fmt.Fprintf(w, "%s:443#SG\n", thirdIP)
		case "/v1/bestcf":
			fmt.Fprintf(w, `{"candidates":[{"ip":%q}]}`, workerIP)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer feed.Close()

	local, cert := newBestCFTestServer(t, nil, bestCFCNAssets)
	selector := NewBestCFSelector(t.TempDir())
	selector.rootCAs = x509.NewCertPool()
	selector.rootCAs.AddCert(cert)
	probed := make(chan string, count*bestCFProbeLimit)
	selector.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		probed <- address
		return (&net.Dialer{}).DialContext(ctx, network, local.Listener.Addr().String())
	}
	sources := []string{feed.URL + "/v1/bestcf", feed.URL + "/first", feed.URL + "/second", feed.URL + "/offline", feed.URL + "/third"}
	cache, err := selector.refreshAggregated(t.Context(), bestCFCNAssets, sources)
	must(t, err)
	if len(cache.SelectedIPs) != bestCFSelected || cache.Source != feed.URL+"/v1/bestcf (4/5 feeds)" {
		t.Fatalf("unexpected aggregated selection %+v", cache)
	}
	close(probed)
	seen := make(map[string]int)
	for addr := range probed {
		seen[addr]++
	}
	if len(seen) != bestCFProbeLimit {
		t.Fatalf("probed %d unique endpoints, want %d", len(seen), bestCFProbeLimit)
	}
	for _, ip := range []string{shared, secondIP, thirdIP, workerIP} {
		if calls := seen[net.JoinHostPort(ip, "443")]; calls != 1 {
			t.Errorf("probed %s %d times, want one", ip, calls)
		}
	}
	for addr, calls := range seen {
		if calls != 1 {
			t.Errorf("probed %s %d times", addr, calls)
		}
	}
}

func TestBestCFStatusAndConcurrentSelect(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	release := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
			fmt.Fprintln(w, "104.20.0.7")
		}
	}))
	defer feed.Close()
	local, cert := newBestCFTestServer(t, nil, bestCFAssets)
	m := NewManager(t.TempDir())
	selector := m.RemoteClient.BestCF
	selector.Sources = []string{feed.URL}
	selector.rootCAs = x509.NewCertPool()
	selector.rootCAs.AddCert(cert)
	selector.dial = func(ctx context.Context, netw, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, netw, local.Listener.Addr().String())
	}

	var callers sync.WaitGroup
	const count = 12
	results := make(chan error, count)
	startSelect := func() {
		callers.Go(func() {
			status, err := selector.Select(t.Context(), bestCFAssets, false)
			if err == nil && status.ActiveIP != "104.20.0.7" {
				err = fmt.Errorf("unexpected shared selection %+v", status)
			}
			results <- err
		})
	}
	startSelect()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("refresh did not reach the candidate feed")
	}
	if status := m.BestCFStatus(t.Context()); !status.Enabled || status.ActiveIP != "" {
		t.Fatalf("unexpected status during refresh %+v", status)
	}
	for range count - 1 {
		startSelect()
	}
	close(release)
	callers.Wait()
	close(results)
	for err := range results {
		must(t, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("concurrent selections fetched the feed %d times", calls.Load())
	}
}

func TestLiveBestCF(t *testing.T) {
	if os.Getenv("JPLOC_CHECK_LIVE") == "" {
		t.Skip("set JPLOC_CHECK_LIVE to probe public Cloudflare IPs")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	status, err := NewManager(t.TempDir()).RefreshBestCF(ctx)
	must(t, err)
	if !publicBestCFIPv4(status.ActiveIP) {
		t.Fatalf("no verified public IPv4: %+v", status)
	}
	t.Logf("%s: %s, %d ms, %d verified endpoints (%s)", bestCFAssets, status.ActiveIP, status.LatencyMS, len(status.Candidates), status.Source)
}
