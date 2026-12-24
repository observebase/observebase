package queryproxy

import (
	"context"
	"maps"
	"slices"
	"sync"

	"golang.org/x/sync/semaphore"

	"github.com/observebase/observebase/internal/workspace"
)

const (
	DefaultMaxConcurrentQueries = 32
	maxUpstreamCalls            = 32
)

var defaultSlots = NewSlots(nil, nil)

type SlotUsage struct {
	Datasource string
	InUse      int
	Limit      int
}

type slotKey struct {
	workspace string
	uid       string
}

type Slots struct {
	share   func(total int) int
	process *semaphore.Weighted

	mu     sync.Mutex
	owned  map[string]int
	totals map[slotKey]int
	inUse  map[slotKey]int
	freed  chan struct{}
}

func NewSlots(totals map[string]int, share func(total int) int) *Slots {
	if share == nil {
		share = func(total int) int { return total }
	}
	return &Slots{
		share:   share,
		process: semaphore.NewWeighted(maxUpstreamCalls),
		owned:   maps.Clone(totals),
		totals:  map[slotKey]int{},
		inUse:   map[slotKey]int{},
		freed:   make(chan struct{}),
	}
}

func WithSlots(s *Slots) RunnerOption {
	return func(r *Runner) { r.slots = s }
}

func (s *Slots) wakeLocked() {
	close(s.freed)
	s.freed = make(chan struct{})
}

func (s *Slots) keyLocked(ctx context.Context, uid string) slotKey {
	if _, owned := s.owned[uid]; owned {
		return slotKey{uid: uid}
	}
	return slotKey{workspace: workspace.Field(ctx), uid: uid}
}

func (s *Slots) SetOwnedTotal(datasourceUID string, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.owned == nil {
		s.owned = map[string]int{}
	}
	s.owned[datasourceUID] = total
	s.wakeLocked()
}

func (s *Slots) SetTotal(ctx context.Context, datasourceUID string, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := slotKey{workspace: workspace.Field(ctx), uid: datasourceUID}
	if total < 1 {
		delete(s.totals, k)
	} else {
		s.totals[k] = total
	}
	s.wakeLocked()
}

func (s *Slots) limitLocked(k slotKey) int {
	total, owned := s.owned[k.uid]
	if !owned || k.workspace != "" {
		total = s.totals[k]
	}
	if total < 1 {
		total = DefaultMaxConcurrentQueries
	}
	return max(1, s.share(total))
}

func (s *Slots) limit(ctx context.Context, datasourceUID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limitLocked(s.keyLocked(ctx, datasourceUID))
}

func (s *Slots) Acquire(ctx context.Context, datasourceUID string) (release func(), err error) {
	k, err := s.takeDatasource(ctx, datasourceUID)
	if err != nil {
		return nil, err
	}
	if err := s.process.Acquire(ctx, 1); err != nil {
		s.releaseDatasource(k)
		return nil, err
	}
	return func() {
		s.process.Release(1)
		s.releaseDatasource(k)
	}, nil
}

func (s *Slots) takeDatasource(ctx context.Context, datasourceUID string) (slotKey, error) {
	for {
		s.mu.Lock()
		k := s.keyLocked(ctx, datasourceUID)
		if s.inUse[k] < s.limitLocked(k) {
			s.inUse[k]++
			s.mu.Unlock()
			return k, nil
		}
		freed := s.freed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return slotKey{}, ctx.Err()
		case <-freed:
		}
	}
}

func (s *Slots) releaseDatasource(k slotKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inUse[k]--; s.inUse[k] <= 0 {
		delete(s.inUse, k)
	}
	s.wakeLocked()
}

func (s *Slots) Usage(ctx context.Context) []SlotUsage {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := workspace.Field(ctx)
	return s.usageLocked(func(k slotKey) bool { return k.workspace == w || k.workspace == "" })
}

func (s *Slots) UsageOfEveryWorkspace() []SlotUsage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usageLocked(func(slotKey) bool { return true })
}

func (s *Slots) usageLocked(visible func(slotKey) bool) []SlotUsage {
	keys := map[slotKey]struct{}{}
	for k := range s.totals {
		keys[k] = struct{}{}
	}
	for k := range s.inUse {
		keys[k] = struct{}{}
	}
	for uid := range s.owned {
		keys[slotKey{uid: uid}] = struct{}{}
	}
	byUID := map[string]SlotUsage{}
	for k := range keys {
		if !visible(k) {
			continue
		}
		u := byUID[k.uid]
		u.Datasource = k.uid
		u.InUse += s.inUse[k]
		u.Limit += s.limitLocked(k)
		byUID[k.uid] = u
	}
	usage := make([]SlotUsage, 0, len(byUID))
	for _, uid := range slices.Sorted(maps.Keys(byUID)) {
		usage = append(usage, byUID[uid])
	}
	return usage
}
