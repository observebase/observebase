package ratelimit

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/workspace"
)

const maxKeys = 10000

type bucket struct {
	mu     sync.Mutex
	counts map[string]int
	start  time.Time
}

type Window struct {
	limit   int
	share   func(total int) int
	window  time.Duration
	maxKeys int
	now     func() time.Time
	buckets *workspace.Keyed[*bucket]
	shared  *bucket
}

func New(limit int, window time.Duration, share func(total int) int) *Window {
	if share == nil {
		share = func(total int) int { return total }
	}
	return &Window{
		limit: limit, share: share, window: window, maxKeys: maxKeys, now: time.Now,
		buckets: workspace.NewKeyed(func() *bucket { return &bucket{counts: map[string]int{}} }),
	}
}

func NewShared(limit int, window time.Duration, share func(total int) int) *Window {
	w := New(limit, window, share)
	w.shared = &bucket{counts: map[string]int{}}
	return w
}

func (w *Window) bucketOf(ctx context.Context) *bucket {
	if w.shared != nil {
		return w.shared
	}
	return w.buckets.For(ctx)
}

func (w *Window) Limit() int {
	return w.share(w.limit)
}

func (w *Window) Allow(ctx context.Context, key string) bool {
	b := w.bucketOf(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	now := w.now()
	if b.start.IsZero() || now.Sub(b.start) >= w.window {
		b.counts = map[string]int{}
		b.start = now
	}
	n, seen := b.counts[key]
	if !seen && len(b.counts) >= w.maxKeys {
		return true
	}
	if n >= w.share(w.limit) {
		return false
	}
	b.counts[key] = n + 1
	return true
}

func (w *Window) giveBack(ctx context.Context, key string) {
	b := w.bucketOf(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.counts[key] > 1 {
		b.counts[key]--
		return
	}
	delete(b.counts, key)
}

func (w *Window) Spent(ctx context.Context, key string) bool {
	b := w.bucketOf(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.start.IsZero() || w.now().Sub(b.start) >= w.window {
		return false
	}
	return b.counts[key] >= w.share(w.limit)
}

func (w *Window) RetryAfterSeconds(ctx context.Context) int {
	b := w.bucketOf(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	left := b.start.Add(w.window).Sub(w.now())
	return max(1, int((left+time.Second-1)/time.Second))
}

type Gate struct {
	PerClient *Window
	Total     *Window
}

func (g Gate) Allow(ctx context.Context, client string) (refusedBy *Window) {
	if !g.PerClient.Allow(ctx, client) {
		return g.PerClient
	}
	if !g.Total.Allow(ctx, "") {
		g.PerClient.giveBack(ctx, client)
		return g.Total
	}
	return nil
}

func ClientKey(addr netip.Addr) string {
	addr = addr.WithZone("").Unmap()
	if addr.Is6() {
		prefix, _ := addr.Prefix(64)
		return prefix.String()
	}
	return addr.String()
}
