package camp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func reply(code int, data any) (*http.Response, error) {
	b, _ := json.Marshal(data)
	return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(b))}, nil
}

func TestCampOAuth(t *testing.T) {
	a := newAPI()
	var params url.Values
	a.http.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.String() != Origin+"/oauth/token" || req.Header.Get("X-Camp-Client") != "third-party-v1" || req.ParseForm() != nil {
			t.Fatal("unexpected token request")
		}
		digest := sha256.Sum256([]byte(req.Form.Get("code_verifier")))
		if params.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(digest[:]) || req.Form.Get("client_id") != clientID || req.Form.Get("redirect_uri") != params.Get("redirect_uri") || req.Form.Get("code") != "test-code" {
			t.Fatal("PKCE mismatch")
		}
		return reply(200, map[string]string{"access_token": "test-access"})
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := a.authorize(ctx, func(target string) error {
		u, err := url.Parse(target)
		if err != nil {
			return err
		}
		params = u.Query()
		if !strings.HasPrefix(target, Origin+"/oauth/authorize?") || params.Get("scope") != permissions || params.Get("code_challenge_method") != "S256" || !strings.HasPrefix(params.Get("redirect_uri"), "http://127.0.0.1:4763") || params.Get("state") == "" || params.Has("code_verifier") {
			t.Fatal("invalid authorization request")
		}
		send := func(iss, state string, want int) {
			q := url.Values{"iss": {iss}, "state": {state}, "code": {"test-code"}}
			r, _ := http.NewRequestWithContext(ctx, http.MethodGet, params.Get("redirect_uri")+"?"+q.Encode(), nil)
			resp, e := http.DefaultClient.Do(r)
			if e != nil {
				t.Fatal(e)
			}
			defer resp.Body.Close()
			if resp.StatusCode != want {
				t.Fatalf("callback %d, want %d", resp.StatusCode, want)
			}
		}
		send(Origin, "incorrect", 400)
		send("https://example.invalid", params.Get("state"), 400)
		send(Origin, params.Get("state"), 200)
		return nil
	})
	if err != nil || a.token != "test-access" {
		t.Fatal("authorization failed", err)
	}
	a.http.Transport = testTransport(func(*http.Request) (*http.Response, error) { return reply(401, nil) })
	if !errors.Is(a.post(ctx, "list", nil, nil), errUnauthorized) {
		t.Fatal("did not stop on revoked scope")
	}
	a = newAPI()
	if err := a.authorize(ctx, func(string) error { cancel(); return nil }); err == nil || a.token != "" {
		t.Fatal("cancelled request accepted")
	}
}
func TestCampCredentialStorage(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows DPAPI")
	}
	c := credentials{"synthetic-authorization", account{OwnerID: "owner", Username: "demo"}}
	path := filepath.Join(t.TempDir(), "authorization.dat")
	if err := c.save(path); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || bytes.Contains(b, []byte(c.Token)) {
		t.Fatal("unprotected token")
	}
	if v, err := readCredentials(path); err != nil || !reflect.DeepEqual(v, c) {
		t.Fatal("credential read failed", err)
	}
}
