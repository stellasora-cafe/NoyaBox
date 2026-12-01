// SPDX-FileCopyrightText: trekker-camp contributors
// SPDX-License-Identifier: MIT

package toolbox

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const mebibyte = 1 << 20

type downloadRate struct {
	limit int
	mu    sync.Mutex
	next  time.Time
	bytes atomic.Int64
}

func (r *downloadRate) wait(ctx context.Context, bytes int) error {
	if r.limit == 0 {
		return ctx.Err()
	}
	now := time.Now()
	r.mu.Lock()
	if r.next.Before(now) {
		r.next = now
	}
	r.next = r.next.Add(time.Duration(bytes) * time.Second / time.Duration(r.limit*mebibyte))
	delay := r.next.Sub(now)
	r.mu.Unlock()

	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type downloadWriter struct {
	ctx    context.Context
	target io.Writer
	rate   *downloadRate
}

func (w downloadWriter) Write(p []byte) (int, error) {
	if err := w.rate.wait(w.ctx, len(p)); err != nil {
		return 0, err
	}
	n, err := w.target.Write(p)
	w.rate.bytes.Add(int64(n))
	return n, err
}
