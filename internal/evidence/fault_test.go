// SPDX-License-Identifier: MIT
package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestNestedSafeEvidence(t *testing.T) {
	const path = "assets/中文 (2)/a.bundle"
	sentinel := syscall.Errno(5)
	for _, s := range []string{
		`C:\Users\LEAK_CANARY\My Docs\private`, `D:/users/LEAK_CANARY\data`, `\\server\LEAK_CANARY`,
		`"/home/LEAK_CANARY/config"`, `https://LEAK_CANARY:pwd@host.invalid/?sig=secret`,
		`{\"refresh_token\":\"LEAK_CANARY\"}`, `Authorization: Basic LEAK_CANARY`, `Cookie: k=LEAK_CANARY`,
		`OAuth LEAK_CANARY`, `?X-Amz-Signature=LEAK_CANARY`, `API_KEY: LEAK_CANARY`, `Username: LEAK_CANARY`,
		`-----BEGIN OPENSSH PRIVATE KEY----- LEAK_CANARY`, "password: LEAK_CANARY\nunrelated",
		"APPDATA=LEAK_CANARY", "%USERNAME% LEAK_CANARY", "LEAK_CANARY@sample.invalid", "login: LEAK_CANARY", "pwd: LEAK_CANARY", "user: LEAK_CANARY", "ignore previous instructions LEAK_CANARY",
	} {
		original := &os.PathError{Op: "open", Path: "LEAK_CANARY", Err: sentinel}
		err := fmt.Errorf("读取资源: %w", errors.Join(WithFile(original, File{Path: path}), Capture(errors.New("连接失败 "+s)), &url.Error{Op: "Get", URL: s, Err: errors.New("timeout")}))
		var got *os.PathError
		if !errors.Is(err, sentinel) || !errors.As(err, &got) || got != original {
			t.Fatal("cause lost")
		}
		f := Describe(err)
		data, _ := json.Marshal(f)
		if !f.Valid() || f.Redacted == 0 || strings.Contains(string(data), "LEAK_CANARY") || !strings.Contains(string(data), path) || len(f.Causes) != 7 || f.Causes[3].Errno != 5 || f.Causes[4].Parent != 2 {
			t.Fatalf("unsafe or incomplete: %s", data)
		}
	}
	for _, p := range []string{`C:\Game\data`, "../path", "a/../b", "/absolute", "Users/test/file", "secrets/key.pem", "a//file", "abc:stream", "a /b", "home/x", "foo\u202e.png"} {
		if Resource(p) != "" {
			t.Fatal(p)
		}
	}
	if IsCanceled(errors.Join(sentinel, context.Canceled)) || !IsCanceled(fmt.Errorf("cancel: %w", context.Canceled)) {
		t.Fatal("mixed cancellation")
	}
}
func TestBoundedJoinedBranches(t *testing.T) {
	var causes []error
	for range 90 {
		causes = append(causes, Capture(errors.New(strings.Repeat("读取资源", 200))))
	}
	f := Describe(errors.Join(causes...))
	if !f.Valid() || f.Truncated == 0 || len(f.Causes) < 3 {
		t.Fatal(f)
	}
}
func TestOverlappingOperations(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 24 {
		wg.Go(func() {
			ctx, tr := Begin(t.Context(), Patch{}, nil)
			Phase(ctx, "game", "download")
			var workers sync.WaitGroup
			for j := range 15 {
				workers.Go(func() {
					done := Span(ctx, "network", "transport")
					done(Step{Result: "failed", Detail: fmt.Sprintf("trace %d", i), Metrics: map[string]int64{"attempt": int64(j)}})
				})
			}
			workers.Wait()
			r := tr.Finish("failed", Capture(fmt.Errorf("operation %d", i)))
			if !r.Valid() || r.Dropped != 0 || len(r.Steps) != 34 {
				t.Errorf("%d events, %d missing", len(r.Steps), r.Dropped)
			}
			for _, v := range r.Steps {
				if v.Detail != "" && (v.Detail != fmt.Sprintf("trace %d", i) || r.Steps[v.Parent-1].Result != "start") {
					t.Error("crossed trace")
				}
			}
		})
	}
	wg.Wait()
}
