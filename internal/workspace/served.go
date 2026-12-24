package workspace

import (
	"bytes"
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/google/uuid"
)

type Set interface {
	All() []Workspace
}

type Served struct {
	mu      sync.RWMutex
	slugs   map[uuid.UUID]string
	ids     map[string]uuid.UUID
	rank    map[uuid.UUID]int
	changed chan struct{}
}

func NewServed(ws ...Workspace) *Served {
	s := &Served{slugs: make(map[uuid.UUID]string, len(ws)), ids: map[string]uuid.UUID{}, changed: make(chan struct{})}
	for _, w := range ws {
		s.slugs[w.ID] = ""
	}
	return s
}

func (s *Served) Serve(w Workspace, slug string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.slugs[w.ID]
	if ok && old == slug {
		return
	}
	s.forgetSlugLocked(w, old)
	s.slugs[w.ID] = slug
	if slug != "" {
		s.ids[slug] = w.ID
	}
	s.announceLocked()
}

func (s *Served) Retire(w Workspace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.slugs[w.ID]
	if !ok {
		return
	}
	s.forgetSlugLocked(w, old)
	delete(s.slugs, w.ID)
	s.announceLocked()
}

func (s *Served) forgetSlugLocked(w Workspace, slug string) {
	if s.ids[slug] == w.ID {
		delete(s.ids, slug)
	}
}

func (s *Served) announceLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Served) next() <-chan struct{} {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.changed
}

func (s *Served) Serves(w Workspace) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.slugs[w.ID]
	return ok
}

func (s *Served) Slug(w Workspace) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.slugs[w.ID]
}

func (s *Served) BySlug(slug string) (Workspace, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.ids[slug]
	return Workspace{ID: id}, ok
}

func (s *Served) Order(ws []Workspace) {
	rank := make(map[uuid.UUID]int, len(ws))
	for i, w := range ws {
		rank[w.ID] = i
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rank = rank
}

func (s *Served) All() []Workspace {
	s.mu.RLock()
	out := make([]Workspace, 0, len(s.slugs))
	for id := range s.slugs {
		out = append(out, Workspace{ID: id})
	}
	rank := s.rank
	s.mu.RUnlock()
	slices.SortFunc(out, func(a, b Workspace) int {
		ra, aRanked := rank[a.ID]
		rb, bRanked := rank[b.ID]
		switch {
		case aRanked && bRanked:
			return cmp.Compare(ra, rb)
		case aRanked != bRanked:
			return cmp.Compare(rankLast(aRanked), rankLast(bRanked))
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	return out
}

func rankLast(ranked bool) int {
	if ranked {
		return 0
	}
	return 1
}

func (s *Served) Each(ctx context.Context, fn func(context.Context)) {
	running := map[uuid.UUID]context.CancelFunc{}
	var wg sync.WaitGroup
	defer func() {
		for _, cancel := range running {
			cancel()
		}
		wg.Wait()
	}()
	for {
		changed := s.next()
		current := map[uuid.UUID]bool{}
		for _, w := range s.All() {
			current[w.ID] = true
			if _, ok := running[w.ID]; ok {
				continue
			}
			wctx, cancel := context.WithCancel(With(ctx, w))
			running[w.ID] = cancel
			wg.Go(func() { fn(wctx) })
		}
		for id, cancel := range running {
			if !current[id] {
				cancel()
				delete(running, id)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}

func (s *Served) Admit(ctx context.Context, logger *slog.Logger, channel, field string) (context.Context, bool) {
	id, err := uuid.Parse(field)
	if err != nil {
		logger.DebugContext(ctx, "notification with a malformed workspace dropped", slog.String("channel", channel))
		return ctx, false
	}
	w := Workspace{ID: id}
	if !s.Serves(w) {
		logger.DebugContext(ctx, "notification for a workspace this server does not serve dropped", slog.String("channel", channel), slog.String("workspace_id", w.ID.String()))
		return ctx, false
	}
	return With(ctx, w), true
}

func Field(ctx context.Context) string {
	if w, ok := From(ctx); ok {
		return w.ID.String()
	}
	return ""
}
