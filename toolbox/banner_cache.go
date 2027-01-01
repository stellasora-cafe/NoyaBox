// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

const bannerCacheTTL = time.Hour

// Each slot holds the URL digest, content digest and original encoded image.
// A fixed slot count bounds disk use even when campaign URLs change daily.
// invalid marks an unreadable or corrupt slot. A different campaign, an
// expired entry or an absent file is an ordinary miss.
func readBanner(path, raw string) (bitmap *ui.Bitmap, invalid bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, !os.IsNotExist(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, true
	}
	if age := time.Since(info.ModTime()); age < 0 || age >= bannerCacheTTL {
		return nil, false
	}
	size := info.Size() - 2*sha256.Size
	if size <= 0 || size > maxArtworkBytes {
		return nil, true
	}
	var key, digest [sha256.Size]byte
	if _, err := io.ReadFull(f, key[:]); err != nil {
		return nil, true
	}
	if key != sha256.Sum256([]byte(raw)) {
		return nil, false
	}
	if _, err := io.ReadFull(f, digest[:]); err != nil {
		return nil, true
	}
	data, err := readArtworkBytes(f, size)
	if err != nil || sha256.Sum256(data) != digest {
		return nil, true
	}
	bitmap, err = launcherArt.decode(data, digest)
	if err != nil {
		return nil, true
	}
	return bitmap, false
}

type bannerSource interface {
	fetchArtwork(context.Context, string) ([]byte, error)
}

// Optional. The observer receives only the lookup outcome, never any key,
// path, URL or image bytes. No diagnostics dependency is required.
type bannerCacheObserver interface {
	observeBannerCache(hit, invalid bool)
}

type bannerFlight struct {
	done      chan struct{}
	image     *ui.Bitmap
	err       error
	abandoned bool
}

// CN and Bilibili can refresh the same display slot concurrently. Only the
// owner does a cache lookup and fetch. A waiting view is not another hit.
var bannerFlights sync.Map

func loadBanner(ctx context.Context, dir, path, raw string, source bannerSource) (*ui.Bitmap, error) {
	if dir == "" {
		return fetchBanner(ctx, dir, path, raw, source)
	}
	key := struct {
		slot     string
		campaign [sha256.Size]byte
	}{path, sha256.Sum256([]byte(raw))}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		current := &bannerFlight{done: make(chan struct{})}
		f, waiting := bannerFlights.LoadOrStore(key, current)
		if !waiting {
			defer close(current.done)
			defer bannerFlights.Delete(key)
			current.image, current.err = fetchBanner(ctx, dir, path, raw, source)
			current.abandoned = current.err != nil && ctx.Err() != nil
			return current.image, current.err
		}
		active := f.(*bannerFlight)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-active.done:
			if active.abandoned {
				continue
			}
			return active.image, active.err
		}
	}
}

func fetchBanner(ctx context.Context, dir, path, raw string, source bannerSource) (*ui.Bitmap, error) {
	if dir != "" {
		bitmap, invalid := readBanner(path, raw)
		if o, ok := source.(bannerCacheObserver); ok {
			o.observeBannerCache(bitmap != nil, invalid)
		}
		if bitmap != nil {
			return bitmap, nil
		}
	}
	data, err := source.fetchArtwork(ctx, raw)
	if err != nil {
		return nil, err
	}
	bitmap, err := decodeArtwork(data)
	if err != nil || dir == "" || ctx.Err() != nil {
		return bitmap, err
	}
	f, err := os.CreateTemp(dir, ".stella-banner-*")
	if err != nil {
		return bitmap, nil
	}
	defer os.Remove(f.Name())
	key, digest := sha256.Sum256([]byte(raw)), sha256.Sum256(data)
	_, writeErr := io.Copy(f, io.MultiReader(bytes.NewReader(key[:]), bytes.NewReader(digest[:]), bytes.NewReader(data)))
	if f.Close() == nil && writeErr == nil && ctx.Err() == nil {
		_ = os.Rename(f.Name(), path)
	}
	return bitmap, nil
}
