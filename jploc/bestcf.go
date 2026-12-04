package jploc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	bestCFIPDB         = "https://raw.githubusercontent.com/ymyuuu/IPDB/main/"
	bestCFAssets       = "assets-nova-jp.stellasora.cafe"
	bestCFNotice       = "notice-nova-jp.stellasora.cafe"
	bestCFCNAssets     = "assets-nova-cn.stellasora.cafe"
	bestCFCNNotice     = "notice-nova-cn.stellasora.cafe"
	bestCFTTL          = time.Hour
	bestCFRetry        = time.Minute
	bestCFProbeTimeout = 2 * time.Second
	bestCFProbeLimit   = 32
	bestCFSelected     = 6
)

// BestCFEndpoint is a verified IPv4 address and its TCP plus TLS latency.
type BestCFEndpoint struct {
	IP        string `json:"ip"`
	LatencyMS int    `json:"latency_ms"`
}

// BestCFStatus describes the current preferred IP selection for a Cloudflare host.
type BestCFStatus struct {
	Enabled    bool
	ActiveIP   string
	LatencyMS  int
	Candidates []BestCFEndpoint
	Source     string
	UpdatedAt  time.Time
}

type bestCFCache struct {
	TargetHost  string           `json:"target_host"`
	SelectedIPs []BestCFEndpoint `json:"selected_ips"`
	UpdatedAt   time.Time        `json:"updated_at"`
	Source      string           `json:"source"`
}

type bestCFCacheFile struct {
	Hosts map[string]bestCFCache `json:"hosts"`
}

var bestCFCacheMu sync.Mutex

type bestCFFlight struct {
	done chan struct{}
	err  error
}

type bestCFHost struct {
	cache      bestCFCache
	nextIdx    int
	degraded   map[string]time.Time
	flight     *bestCFFlight
	retryAt    time.Time
	refreshErr error
}

type bestCFDial func(context.Context, string, string) (net.Conn, error)

// BestCFSelector discovers and caches preferred Cloudflare IPs. Configure
// Sources before first use. The selector may be shared by concurrent clients.
type BestCFSelector struct {
	// Sources overrides the default CSV, TXT and Worker feeds, in priority order.
	Sources []string

	cachePath string
	rootCAs   *x509.CertPool
	dial      bestCFDial

	mu         sync.Mutex
	hosts      map[string]*bestCFHost
	transports map[string]*bestCFTransport
}

// NewBestCFSelector stores selections under dataDir/jploc/cache.
func NewBestCFSelector(dataDir string) *BestCFSelector {
	s := &BestCFSelector{
		cachePath:  filepath.Join(dataDir, "jploc", "cache", "bestcf.json"),
		hosts:      make(map[string]*bestCFHost),
		transports: make(map[string]*bestCFTransport),
	}
	bestCFCacheMu.Lock()
	caches, _ := readBestCFCaches(s.cachePath)
	bestCFCacheMu.Unlock()
	for host, cache := range caches {
		s.hosts[host] = &bestCFHost{cache: cache}
	}
	return s
}

func readBestCFCaches(path string) (map[string]bestCFCache, error) {
	caches := make(map[string]bestCFCache)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return caches, nil
	}
	if err != nil {
		return nil, err
	}
	var file bestCFCacheFile
	if json.Unmarshal(b, &file) != nil {
		return caches, nil
	}
	if file.Hosts == nil {
		var legacy bestCFCache
		if json.Unmarshal(b, &legacy) == nil {
			file.Hosts = map[string]bestCFCache{legacy.TargetHost: legacy}
		}
	}
	now := time.Now()
	for name, cache := range file.Hosts {
		host := bestCFHostName(name)
		if host == "" || bestCFHostName(cache.TargetHost) != host || cache.UpdatedAt.IsZero() || cache.UpdatedAt.After(now) {
			continue
		}
		cache.SelectedIPs = validBestCFEndpoints(cache.SelectedIPs)
		if len(cache.SelectedIPs) == 0 {
			continue
		}
		sort.SliceStable(cache.SelectedIPs, func(i, j int) bool {
			return cache.SelectedIPs[i].LatencyMS < cache.SelectedIPs[j].LatencyMS
		})
		cache.TargetHost = host
		cache.SelectedIPs = cache.SelectedIPs[:min(bestCFSelected, len(cache.SelectedIPs))]
		caches[host] = cache
	}
	return caches, nil
}

func saveBestCFCache(path string, cache bestCFCache) error {
	bestCFCacheMu.Lock()
	defer bestCFCacheMu.Unlock()
	caches, err := readBestCFCaches(path)
	if err != nil {
		return err
	}
	if cache.UpdatedAt.Before(caches[cache.TargetHost].UpdatedAt) {
		return nil
	}
	caches[cache.TargetHost] = cache
	return writeJSON(path, bestCFCacheFile{Hosts: caches})
}

func bestCFHostName(host string) string {
	host = strings.ToLower(host)
	switch host {
	case bestCFAssets, bestCFNotice, bestCFCNAssets, bestCFCNNotice, "tracker.stellasora.cafe":
		return host
	}
	return ""
}

// BestCFHost returns the supported preferred-IP host for an HTTPS URL.
func BestCFHost(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return bestCFHTTPSHost(u)
}

func bestCFHTTPSHost(u *url.URL) string {
	if u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") {
		return ""
	}
	return bestCFHostName(u.Hostname())
}

var bestCFReservedIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

func publicBestCFIPv4(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}
	for _, prefix := range bestCFReservedIPv4 {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func validBestCFEndpoints(endpoints []BestCFEndpoint) []BestCFEndpoint {
	seen := make(map[string]bool)
	var valid []BestCFEndpoint
	for _, endpoint := range endpoints {
		if endpoint.LatencyMS >= 0 && publicBestCFIPv4(endpoint.IP) && !seen[endpoint.IP] {
			seen[endpoint.IP] = true
			valid = append(valid, endpoint)
		}
	}
	return valid
}

func parseBestCF(body string) ([]string, error) {
	body = strings.TrimSpace(strings.TrimPrefix(body, "\ufeff"))
	var ips []string
	first, _, _ := strings.Cut(body, "\n")
	switch {
	case strings.HasPrefix(body, "{"):
		var payload struct {
			IPv4       []string `json:"ipv4"`
			Candidates []struct {
				IP string `json:"ip"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			return nil, err
		}
		ips = payload.IPv4
		for _, candidate := range payload.Candidates {
			ips = append(ips, candidate.IP)
		}
	case strings.Count(first, ",") >= 5:
		ips = parseBestCFCSV(body)
	default:
		ips = strings.Split(body, "\n")
	}
	seen := make(map[string]bool)
	var result []string
	for _, ip := range ips {
		ip, _, _ = strings.Cut(ip, "#")
		ip = strings.TrimSuffix(strings.TrimSpace(ip), ":443")
		if publicBestCFIPv4(ip) && !seen[ip] {
			seen[ip] = true
			result = append(result, ip)
			if len(result) == bestCFProbeLimit {
				break
			}
		}
	}
	if len(result) == 0 {
		return nil, errors.New("no public IPv4 candidates")
	}
	return result, nil
}

func parseBestCFCSV(body string) []string {
	type row struct {
		ip                   string
		loss, latency, speed float64
	}
	reader := csv.NewReader(strings.NewReader(body))
	reader.FieldsPerRecord = 6
	reader.TrimLeadingSpace = true
	var rows []row
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		loss, lossErr := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(record[3]), "%"), 64)
		latency, latencyErr := strconv.ParseFloat(strings.TrimSpace(record[4]), 64)
		speed, speedErr := strconv.ParseFloat(strings.TrimSpace(record[5]), 64)
		if lossErr != nil || latencyErr != nil || speedErr != nil ||
			!(loss >= 0 && loss <= 100 && latency >= 0 && speed >= 0) ||
			math.IsInf(latency, 0) || math.IsInf(speed, 0) {
			continue
		}
		rows = append(rows, row{record[0], loss, latency, speed})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].loss != rows[j].loss {
			return rows[i].loss < rows[j].loss
		}
		if rows[i].latency != rows[j].latency {
			return rows[i].latency < rows[j].latency
		}
		return rows[i].speed > rows[j].speed
	})
	ips := make([]string, 0, len(rows))
	for _, row := range rows {
		ips = append(ips, row.ip)
	}
	return ips
}

// Status reads the current selection without starting a network request.
func (s *BestCFSelector) Status(host string) BestCFStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hosts[host].status()
}

// Rotate advances the cached preferred IP for targetHost without refreshing it.
func (s *BestCFSelector) Rotate(targetHost string) BestCFStatus {
	host := bestCFHostName(targetHost)
	if host == "" {
		return BestCFStatus{}
	}
	s.mu.Lock()
	h := s.hosts[host]
	var transport *bestCFTransport
	if h != nil {
		now := time.Now()
		if current := h.healthyIndex(h.nextIdx, now); current >= 0 {
			h.nextIdx = h.healthyIndex(current+1, now)
			if h.nextIdx != current {
				transport = s.transports[host]
			}
		}
	}
	status := h.status()
	s.mu.Unlock()
	if transport != nil {
		transport.direct.CloseIdleConnections()
	}
	return status
}

// healthyIndex requires the selector lock.
func (h *bestCFHost) healthyIndex(start int, now time.Time) int {
	endpoints := h.cache.SelectedIPs
	for offset := range len(endpoints) {
		index := (start + offset) % len(endpoints)
		if !h.degraded[endpoints[index].IP].After(now) {
			return index
		}
	}
	return -1
}

func (h *bestCFHost) status() BestCFStatus {
	status := BestCFStatus{Enabled: true}
	if h == nil {
		return status
	}
	status.Candidates = slices.Clone(h.cache.SelectedIPs)
	status.Source, status.UpdatedAt = h.cache.Source, h.cache.UpdatedAt
	if index := h.healthyIndex(h.nextIdx, time.Now()); index >= 0 {
		endpoint := status.Candidates[index]
		status.ActiveIP, status.LatencyMS = endpoint.IP, endpoint.LatencyMS
	}
	return status
}

// Select returns a fresh cached selection or fetches and verifies a new one.
// A failed forced refresh can return the cached selection alongside its error.
func (s *BestCFSelector) Select(ctx context.Context, targetHost string, forceRefresh bool) (BestCFStatus, error) {
	host := bestCFHostName(targetHost)
	if host == "" {
		return BestCFStatus{}, fmt.Errorf("unsupported preferred IP host %q", targetHost)
	}
	s.mu.Lock()
	if s.hosts == nil {
		s.hosts = make(map[string]*bestCFHost)
	}
	h := s.hosts[host]
	if h == nil {
		h = &bestCFHost{}
		s.hosts[host] = h
	}
	if !forceRefresh && (time.Since(h.cache.UpdatedAt) < bestCFTTL || time.Now().Before(h.retryAt)) {
		status, err := bestCFResult(h.status(), h.refreshErr, false)
		s.mu.Unlock()
		return status, err
	}
	if flight := h.flight; flight != nil {
		s.mu.Unlock()
		select {
		case <-flight.done:
			return bestCFResult(s.Status(host), flight.err, forceRefresh)
		case <-ctx.Done():
			return s.Status(host), ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		status := h.status()
		s.mu.Unlock()
		return status, err
	}
	flight := &bestCFFlight{done: make(chan struct{})}
	h.flight = flight
	s.mu.Unlock()

	cache, refreshErr := s.refresh(ctx, host)
	var writeErr error
	if refreshErr == nil && s.cachePath != "" {
		if err := saveBestCFCache(s.cachePath, cache); err != nil {
			writeErr = fmt.Errorf("save preferred IP cache: %w", err)
		}
	}
	s.mu.Lock()
	if refreshErr == nil {
		h.cache = cache
		h.nextIdx = 0
		h.degraded = nil
		h.retryAt = time.Time{}
	} else if !errors.Is(refreshErr, context.Canceled) {
		h.retryAt = time.Now().Add(bestCFRetry)
	}
	h.refreshErr = refreshErr
	flight.err = errors.Join(refreshErr, writeErr)
	h.flight = nil
	close(flight.done)
	status, err := bestCFResult(h.status(), flight.err, forceRefresh)
	s.mu.Unlock()
	return status, err
}

func bestCFResult(status BestCFStatus, err error, forceRefresh bool) (BestCFStatus, error) {
	if len(status.Candidates) != 0 && !forceRefresh {
		err = nil
	}
	return status, err
}

func defaultBestCFSources(host string) []string {
	return []string{
		"https://" + host + "/v1/bestcf",
		"https://ipdb.api.030101.xyz/?type=bestcf",
		bestCFIPDB + "BestCF/ipv4.csv",
		bestCFIPDB + "BestCF/bestcfv4.txt",
		bestCFIPDB + "bestcf.txt",
		"https://addressesapi.090227.xyz/CloudFlareYes",
		"https://ip.164746.xyz/ipTop10.html",
	}
}

func (s *BestCFSelector) refresh(ctx context.Context, host string) (bestCFCache, error) {
	if len(s.Sources) == 0 {
		return s.refreshAggregated(ctx, host, defaultBestCFSources(host))
	}
	var failures []error
	for _, source := range s.Sources {
		ips, err := fetchBestCF(ctx, source)
		if err == nil {
			endpoints := s.probe(ctx, host, ips)
			if ctx.Err() == nil && len(endpoints) > 0 {
				return bestCFCache{host, endpoints, time.Now(), source}, nil
			}
			err = errors.New("no candidate passed TLS verification")
		}
		if ctx.Err() != nil {
			return bestCFCache{}, ctx.Err()
		}
		failures = append(failures, fmt.Errorf("%s: %w", source, err))
	}
	return bestCFCache{}, errors.Join(failures...)
}

func (s *BestCFSelector) refreshAggregated(ctx context.Context, host string, sources []string) (bestCFCache, error) {
	type feedResult struct {
		ips []string
		err error
	}
	results := make([]feedResult, len(sources))
	var workers sync.WaitGroup
	for i, source := range sources {
		workers.Go(func() {
			results[i].ips, results[i].err = fetchBestCF(ctx, source)
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return bestCFCache{}, err
	}
	var failures []error
	var feeds [][]string
	var primary string
	for i, result := range results {
		if result.err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", sources[i], result.err))
			continue
		}
		if len(feeds) == 0 {
			primary = sources[i]
		}
		feeds = append(feeds, result.ips)
	}
	if len(feeds) == 0 {
		return bestCFCache{}, errors.Join(failures...)
	}
	endpoints := s.probe(ctx, host, interleaveBestCFFeeds(feeds))
	if err := ctx.Err(); err != nil {
		return bestCFCache{}, err
	}
	if len(endpoints) == 0 {
		return bestCFCache{}, errors.Join(append(failures, errors.New("no candidate passed TLS verification"))...)
	}
	source := fmt.Sprintf("%s (%d/%d feeds)", primary, len(feeds), len(sources))
	return bestCFCache{host, endpoints, time.Now(), source}, nil
}

func interleaveBestCFFeeds(feeds [][]string) []string {
	seen := make(map[string]bool)
	ips := make([]string, 0, bestCFProbeLimit)
	for len(ips) < bestCFProbeLimit {
		before := len(ips)
		for i := range feeds {
			for len(feeds[i]) > 0 {
				ip := feeds[i][0]
				feeds[i] = feeds[i][1:]
				if !seen[ip] {
					seen[ip] = true
					ips = append(ips, ip)
					break
				}
			}
			if len(ips) == bestCFProbeLimit {
				break
			}
		}
		if len(ips) == before {
			break
		}
	}
	return ips
}

func fetchBestCF(ctx context.Context, source string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	const limit = 128 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, errors.New("preferred IP list too large")
	}
	return parseBestCF(string(body))
}

func (s *BestCFSelector) probe(ctx context.Context, host string, ips []string) []BestCFEndpoint {
	type result struct {
		ip      string
		latency time.Duration
	}
	jobs := make(chan string, len(ips))
	results := make(chan result, len(ips))
	for _, ip := range ips {
		jobs <- ip
	}
	close(jobs)
	dial := s.dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	config := &tls.Config{ServerName: host, RootCAs: s.rootCAs}
	var workers sync.WaitGroup
	for range min(8, len(ips)) {
		workers.Go(func() {
			for ip := range jobs {
				if ctx.Err() != nil {
					return
				}
				probeCtx, cancel := context.WithTimeout(ctx, bestCFProbeTimeout)
				start := time.Now()
				conn, err := dialBestCFTLS(probeCtx, dial, "tcp", net.JoinHostPort(ip, "443"), config, 0)
				latency := time.Since(start)
				ok := false
				if err == nil {
					ok = probeBestCFHTTP(probeCtx, conn, host)
					conn.Close()
				}
				cancel()
				if ok {
					results <- result{ip, latency}
				}
			}
		})
	}
	workers.Wait()
	close(results)
	ranked := make([]result, 0, len(results))
	for result := range results {
		ranked = append(ranked, result)
	}
	sort.Slice(ranked, func(i, j int) bool {
		return ranked[i].latency < ranked[j].latency
	})
	endpoints := make([]BestCFEndpoint, min(bestCFSelected, len(ranked)))
	for i, result := range ranked[:len(endpoints)] {
		endpoints[i] = BestCFEndpoint{result.ip, int(result.latency.Milliseconds())}
	}
	return endpoints
}

func probeBestCFHTTP(ctx context.Context, conn net.Conn, host string) bool {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := "HEAD / HTTP/1.1\r\nHost: " + host + "\r\nUser-Agent: ss-cafe-tool\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		return false
	}
	var buf [64]byte
	n, err := conn.Read(buf[:])
	if n == 0 || (err != nil && !errors.Is(err, io.EOF)) {
		return false
	}
	line, _, _ := strings.Cut(string(buf[:n]), "\n")
	fields := strings.Fields(line)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return false
	}
	code, err := strconv.Atoi(fields[1])
	if err != nil {
		return false
	}
	// Reject Cloudflare edge/WAF rejections (400/403) and 52x origin/edge errors.
	return code != http.StatusBadRequest && code != http.StatusForbidden && (code < 520 || code > 530)
}

func dialBestCFTLS(ctx context.Context, dial bestCFDial, network, addr string, config *tls.Config, handshakeTimeout time.Duration) (net.Conn, error) {
	raw, err := dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	if handshakeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, handshakeTimeout)
		defer cancel()
	}
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return conn, nil
}

type bestCFTransport struct {
	host     string
	selector *BestCFSelector
	base     *http.Transport
	direct   *http.Transport
}

// NewPreferredHTTPClient copies base and enables preferred IPs for targetHost.
// Explicit custom transports retain their caller-configured behavior.
func NewPreferredHTTPClient(base *http.Client, targetHost string, selector *BestCFSelector) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	host := bestCFHostName(targetHost)
	transport, ok := http.DefaultTransport.(*http.Transport)
	if selector != nil && host != "" && ok && (client.Transport == nil || client.Transport == transport) {
		client.Transport = selector.transport(host, transport)
	}
	return &client
}

func (s *BestCFSelector) transport(host string, base *http.Transport) *bestCFTransport {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.transports[host]; t != nil && t.base == base {
		return t
	}
	direct := base.Clone()
	direct.Proxy = nil
	t := &bestCFTransport{host, s, base, direct}
	direct.DialTLSContext = t.dialTLS
	if s.transports == nil {
		s.transports = make(map[string]*bestCFTransport)
	}
	s.transports[host] = t
	return t
}

func (t *bestCFTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if bestCFHTTPSHost(req.URL) != t.host {
		return t.base.RoundTrip(req)
	}
	if t.base.Proxy != nil {
		proxy, err := t.base.Proxy(req)
		if err != nil || proxy != nil {
			return t.base.RoundTrip(req)
		}
	}
	ctx, cancel := context.WithTimeout(req.Context(), 12*time.Second)
	_, _ = t.selector.Select(ctx, t.host, false)
	cancel()
	return t.direct.RoundTrip(req)
}

func (t *bestCFTransport) CloseIdleConnections() {
	t.direct.CloseIdleConnections()
	t.base.CloseIdleConnections()
}

func (t *bestCFTransport) dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	dial := t.selector.dial
	if dial == nil {
		dial = t.direct.DialContext
		if dial == nil {
			dial = (&net.Dialer{}).DialContext
		}
	}
	config := &tls.Config{}
	if t.direct.TLSClientConfig != nil {
		config = t.direct.TLSClientConfig.Clone()
	}
	if t.selector.rootCAs != nil {
		config.RootCAs = t.selector.rootCAs
	}
	config.ServerName = host
	if port == "443" && strings.EqualFold(host, t.host) {
		config.ServerName = t.host
		s := t.selector
		s.mu.Lock()
		state := s.hosts[t.host]
		var cache bestCFCache
		first := -1
		if state != nil {
			cache = state.cache
			first = state.healthyIndex(state.nextIdx, time.Now())
			if first >= 0 {
				state.nextIdx = (first + 1) % len(cache.SelectedIPs)
			}
		}
		s.mu.Unlock()
		for offset := 0; first >= 0 && offset < len(cache.SelectedIPs); offset++ {
			endpoint := cache.SelectedIPs[(first+offset)%len(cache.SelectedIPs)]
			s.mu.Lock()
			degraded := state.degraded[endpoint.IP].After(time.Now())
			s.mu.Unlock()
			if degraded {
				continue
			}
			attemptCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			conn, err := dialBestCFTLS(attemptCtx, dial, network, net.JoinHostPort(endpoint.IP, port), config, 0)
			cancel()
			if err == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			s.mu.Lock()
			if state.cache.UpdatedAt.Equal(cache.UpdatedAt) {
				if state.degraded == nil {
					state.degraded = make(map[string]time.Time)
				}
				state.degraded[endpoint.IP] = time.Now().Add(bestCFRetry)
			}
			s.mu.Unlock()
		}
	}
	return dialBestCFTLS(ctx, dial, network, addr, config, t.direct.TLSHandshakeTimeout)
}
