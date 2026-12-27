// Package camp connects an explicitly authorized desktop installation to Trekker Camp.
package camp

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stellasora-cafe/noyabox/tracker"
)

const Origin = "https://camp.stellasora.cafe"
const clientID = Origin + "/oauth/noyabox.json"
const permissions = "read:game-profiles write:game-profiles"

type Summary struct {
	ID       string `json:"id"`
	Region   string `json:"region"`
	UID      string `json:"uid"`
	Active   bool   `json:"active"`
	Revision int64  `json:"revision"`
	Nickname string `json:"nickname,omitempty"`
}
type account struct {
	OwnerID  string    `json:"ownerId"`
	Username string    `json:"username"`
	Profiles []Summary `json:"profiles"`
}
type data struct {
	Profile    *tracker.CampProfile    `json:"profile,omitempty"`
	ProfileAt  int64                   `json:"profileAt,omitempty"`
	Affinity   []tracker.AffinityEntry `json:"affinity,omitempty"`
	AffinityAt int64                   `json:"affinityAt,omitempty"`
	History    []tracker.CampGroup     `json:"history,omitempty"`
}
type update struct {
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	data
}
type archive struct {
	Summary
	data
}

var errUnauthorized = errors.New("旅人营地授权已失效，请重新连接")
var errUnavailable = errors.New("暂时无法连接旅人营地，将自动重试")

type api struct {
	http  *http.Client
	token string
}

func newAPI() *api {
	return &api{http: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (a *api) post(ctx context.Context, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", Origin+"/api/game-profiles/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.token)
	return a.send(req, out)
}

func (a *api) send(req *http.Request, out any) error {
	req.Header.Set("X-Camp-Client", "third-party-v1")
	resp, err := a.http.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return errUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return errUnauthorized
	}
	if resp.StatusCode >= 500 || resp.StatusCode == 429 {
		return errUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("营地未接受请求（HTTP %d），请检查授权与绑定状态", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(out) != nil {
		return errors.New("无法读取营地响应，已保留本机档案")
	}
	return nil
}

func randomValue() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// A temporary IPv4 loopback listener accepts a single response for this attempt.
func (a *api) authorize(ctx context.Context, open func(string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var listener net.Listener
	for port := 47631; port <= 47635; port++ {
		l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			listener = l
			break
		}
	}
	if listener == nil {
		return errors.New("授权回调端口 47631–47635 被占用，请稍后重试")
	}
	defer listener.Close()
	host := listener.Addr().String()
	redirect := "http://" + host + "/callback"
	state, verifier := randomValue(), randomValue()
	digest := sha256.Sum256([]byte(verifier))
	query := url.Values{"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "scope": {permissions}, "code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "state": {state}}
	result := make(chan string, 1)
	srv := http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8192, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Method != "GET" || r.Host != host || r.URL.Path != "/callback" || len(q["state"]) != 1 || q.Get("state") != state || len(q["iss"]) != 1 || q.Get("iss") != Origin || len(q["code"]) > 1 {
			http.Error(w, "授权信息不匹配，请回到尘沙工具箱。", 400)
			return
		}
		code := q.Get("code")
		if q.Has("error") {
			code = ""
		}
		select {
		case result <- code:
			fmt.Fprint(w, "已收到授权结果。请关闭本页，返回尘沙工具箱。")
		default:
			http.Error(w, "授权已结束", 409)
		}
	})}
	go srv.Serve(listener)
	defer func() {
		stop, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		_ = srv.Shutdown(stop)
	}()
	if open(Origin+"/oauth/authorize?"+query.Encode()) != nil {
		return errors.New("无法打开系统浏览器")
	}
	select {
	case <-ctx.Done():
		return errors.New("授权已取消或超时")
	case code := <-result:
		if code == "" {
			return errors.New("已取消授权")
		}
		body := url.Values{"grant_type": {"authorization_code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "code": {code}, "code_verifier": {verifier}}
		req, err := http.NewRequestWithContext(ctx, "POST", Origin+"/oauth/token", strings.NewReader(body.Encode()))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		var reply struct {
			AccessToken string `json:"access_token"`
		}
		if err = a.send(req, &reply); err != nil {
			return err
		}
		if reply.AccessToken == "" {
			return errors.New("营地未返回授权，请重试")
		}
		a.token = reply.AccessToken
		return nil
	}
}
