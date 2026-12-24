package revisions

import (
	"sync/atomic"
	"time"
)

const ClaimSweepEvery = 5 * time.Second

type sweepGate struct {
	every time.Duration
	last  atomic.Int64
}

func (g *sweepGate) take(now time.Time) (undo func(), ok bool) {
	if g.every <= 0 {
		return func() {}, true
	}
	last := g.last.Load()
	if last != 0 && now.Sub(time.Unix(0, last)) < g.every {
		return nil, false
	}
	at := now.UnixNano()
	if !g.last.CompareAndSwap(last, at) {
		return nil, false
	}
	return func() { g.last.CompareAndSwap(at, last) }, true
}

func (g *sweepGate) swept(at time.Time) {
	g.last.Store(at.UnixNano())
}

func WithClaimSweepEvery(d time.Duration) Option {
	return func(s *Service) { s.sweepEvery = d }
}
