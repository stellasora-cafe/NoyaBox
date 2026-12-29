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
	limiter         *downloadLimiter
	bytes           atomic.Int64
	resume, sources atomic.Uint32
	retries         atomic.Int64
}

// Simultaneous downloads share a bandwidth budget, but not byte counters.
type downloadLimiter struct {
	limit int
	mu    sync.Mutex
	next  time.Time
}

func (l *downloadLimiter) setLimit(limit int) {
	l.mu.Lock()
	l.limit = limit
	l.mu.Unlock()
}

func (r *downloadRate) wait(ctx context.Context, bytes int) error {
	l := r.limiter
	if l == nil {
		return ctx.Err()
	}
	l.mu.Lock()
	if l.limit == 0 {
		l.mu.Unlock()
		return ctx.Err()
	}
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	l.next = l.next.Add(time.Duration(bytes) * time.Second / time.Duration(l.limit*mebibyte))
	delay := l.next.Sub(now)
	l.mu.Unlock()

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
