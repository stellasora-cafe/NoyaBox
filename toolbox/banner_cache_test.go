// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBannerDiskCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "slot")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	calls := 0
	fetch := func(context.Context, string) ([]byte, error) {
		calls++
		return encoded.Bytes(), nil
	}
	check := func(url string, want int) {
		t.Helper()
		bitmap, err := loadBanner(context.Background(), dir, path, url, fetch)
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
	if _, err := loadBanner(context.Background(), dir, path, "c", bad); err == nil {
		t.Fatal("accepted invalid image")
	}
	check("b", 4)
}
