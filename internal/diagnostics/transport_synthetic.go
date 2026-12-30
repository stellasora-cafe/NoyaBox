//go:build mygo_automation && (devbuild || profile_test) && synthetic_offer

// SPDX-License-Identifier: MIT
package diagnostics

import (
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sync/atomic"
)

// The UI test can contact only its explicitly supplied local receiver. Never
// resolve test.invalid or forward any requests to a deployed service.
type fixtureTransport struct {
	timedOut atomic.Bool
	local    string
	conn     http.Transport
}

func (t *fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "test.invalid" || !regexp.MustCompile("^http://127[.]0[.]0[.]1:[1-9][0-9]{0,4}$").MatchString(t.local) {
		return nil, ErrInvalid
	}
	if req.Method == http.MethodHead && os.Getenv("NOYABOX_RETRY_OFFER") == "1" && !t.timedOut.Swap(true) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	local, _ := url.Parse(t.local)
	r := req.Clone(req.Context())
	r.URL.Scheme, r.URL.Host, r.Host = local.Scheme, local.Host, local.Host
	return t.conn.RoundTrip(r)
}
func init() { httpClient.Transport = &fixtureTransport{local: os.Getenv("NOYABOX_SYNTHETIC_RECEIVER")} }
