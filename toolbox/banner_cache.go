// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"os"
	"time"

	"github.com/egoist/mygo/ui"
)

const bannerCacheTTL = time.Hour

// Each slot holds the URL digest, content digest and original encoded image.
// A fixed slot count bounds disk use even when campaign URLs change daily.
func readBanner(path, raw string) *ui.Bitmap {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if age := time.Since(info.ModTime()); age < 0 || age >= bannerCacheTTL {
		return nil
	}
	var key, digest [sha256.Size]byte
	if _, err := io.ReadFull(f, key[:]); err != nil || key != sha256.Sum256([]byte(raw)) {
		return nil
	}
	if _, err := io.ReadFull(f, digest[:]); err != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxArtworkBytes+1))
	if err != nil || len(data) > maxArtworkBytes || sha256.Sum256(data) != digest {
		return nil
	}
	bitmap, err := decodeArtwork(data)
	if err != nil {
		return nil
	}
	return bitmap
}

func loadBanner(ctx context.Context, dir, path, raw string, fetch func(context.Context, string) ([]byte, error)) (*ui.Bitmap, error) {
	if dir != "" {
		if bitmap := readBanner(path, raw); bitmap != nil {
			return bitmap, nil
		}
	}
	data, err := fetch(ctx, raw)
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
