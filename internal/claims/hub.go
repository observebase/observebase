package claims

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	listenBackoff    = time.Second
	maxListenBackoff = 30 * time.Second
)

type hub struct {
	mu      sync.Mutex
	changed chan struct{}
	waiting map[string]int
	all     *atomic.Int64
}

func newHub(all *atomic.Int64) *hub {
	return &hub{changed: make(chan struct{}), waiting: map[string]int{}, all: all}
}

func (h *hub) wait() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.changed
}

func (h *hub) wake() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.changed)
	h.changed = make(chan struct{})
}

func (h *hub) acquire(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.waiting[key] >= maxWaitersPerClaimer {
		return false
	}
	for {
		n := h.all.Load()
		if n >= maxWaiters {
			return false
		}
		if h.all.CompareAndSwap(n, n+1) {
			break
		}
	}
	h.waiting[key]++
	return true
}

func (h *hub) release(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.waiting[key] == 0 {
		return
	}
	h.waiting[key]--
	if h.waiting[key] == 0 {
		delete(h.waiting, key)
	}
	h.all.Add(-1)
}

func (s *Service) Run(ctx context.Context) {
	backoff := listenBackoff
	for ctx.Err() == nil {
		established := false
		err := s.listen(ctx, revisions.WakeChannel, func() {
			established = true
			s.hubs.Each((*hub).wake)
			s.anyWorkspace.wake()
		}, func(payload string) {
			if in, ok := s.served.Admit(ctx, s.logger, revisions.WakeChannel, revisions.WakeWorkspace(payload)); ok {
				s.hubs.For(in).wake()
				s.anyWorkspace.wake()
			}
		})
		if ctx.Err() != nil {
			return
		}
		s.logger.Warn("agent claim listener failed", logattrs.Failure("claims_listener_failed", err, slog.Duration("retry_in", backoff))...)
		if established {
			backoff = listenBackoff
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxListenBackoff)
	}
}
