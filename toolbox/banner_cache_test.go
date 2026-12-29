// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

type testBannerSource struct {
	fetch                 func(context.Context, string) ([]byte, error)
	hits, misses, invalid int
}

func (s *testBannerSource) fetchArtwork(ctx context.Context, raw string) ([]byte, error) {
	return s.fetch(ctx, raw)
}
func (s *testBannerSource) observeBannerCache(hit, invalid bool) {
	if hit {
		s.hits++
	} else {
		s.misses++
	}
	if invalid {
		s.invalid++
	}
}

func TestBannerDiskCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "slot")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	calls := 0
	source := &testBannerSource{}
	source.fetch = func(context.Context, string) ([]byte, error) {
		calls++
		return encoded.Bytes(), nil
	}
	check := func(url string, want int) {
		t.Helper()
		bitmap, err := loadBanner(context.Background(), dir, path, url, source)
		if err != nil || bitmap == nil || calls != want {
			t.Fatalf("%s: err=%v, downloads=%d, want %d", url, err, calls, want)
		}
	}
	check("a", 1)
	check("a", 1)
	check("b", 2)
	old := time.Now().Add(-2 * bannerCacheTTL)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	check("b", 3)
	if err := os.Truncate(path, 5); err != nil {
		t.Fatal(err)
	}
	check("b", 4)
	check("b", 4)
	// A failed replacement must leave the previous image intact.
	bad := func(context.Context, string) ([]byte, error) { return []byte("invalid"), nil }
	if _, err := loadBanner(context.Background(), dir, path, "c", &testBannerSource{fetch: bad}); err == nil {
		t.Fatal("accepted invalid image")
	}
	check("b", 4)
	if source.hits != 3 || source.misses != 4 || source.invalid != 1 {
		t.Fatalf("hits/misses/invalid = %d/%d/%d", source.hits, source.misses, source.invalid)
	}
}

func TestBannerConcurrentLookups(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "slot")
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		gate := make(chan struct{})
		calls := 0
		src := &testBannerSource{fetch: func(context.Context, string) ([]byte, error) {
			calls++
			<-gate
			return data.Bytes(), nil
		}}
		results := make(chan error, 3)
		start := func(ctx context.Context) {
			go func() { _, err := loadBanner(ctx, dir, path, "same", src); results <- err }()
			synctest.Wait()
		}
		start(t.Context())
		start(t.Context())
		waiter, cancel := context.WithCancel(t.Context())
		start(waiter)
		cancel()
		if err := <-results; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		close(gate)
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		if calls != 1 || src.misses != 1 || src.hits != 0 || src.invalid != 0 {
			t.Fatalf("duplicate download or observation: %d, %+v", calls, src)
		}
	})
}
