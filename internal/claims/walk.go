package claims

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const maxRememberedRuns = 4096

type walkResult[T any] struct {
	in       context.Context
	value    T
	found    bool
	failures []error
}

func (r walkResult[T]) everyStepFailed(steps int) bool {
	return steps > 0 && len(r.failures) == steps
}

func firstFound[T any](logger *slog.Logger, code string, ins []context.Context, try func(context.Context) (T, bool, error)) walkResult[T] {
	var r walkResult[T]
	for _, in := range ins {
		value, found, err := try(in)
		if err != nil && len(ins) > 1 {
			logger.ErrorContext(in, "a workspace failed while walking the served workspaces; skipping it", logattrs.Failure(code, err)...)
		}
		if err != nil {
			r.failures = append(r.failures, err)
			continue
		}
		if found {
			r.in, r.value, r.found = in, value, true
			return r
		}
	}
	return r
}

func (r walkResult[T]) err() error {
	return errors.Join(r.failures...)
}

type runPlaces struct {
	mu     sync.Mutex
	places map[pgtype.UUID]workspace.Workspace
}

func (p *runPlaces) remember(in context.Context, run pgtype.UUID) {
	w, ok := workspace.From(in)
	if !ok {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.places == nil || len(p.places) >= maxRememberedRuns {
		p.places = make(map[pgtype.UUID]workspace.Workspace)
	}
	p.places[run] = w
}

func (p *runPlaces) of(run pgtype.UUID) (workspace.Workspace, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w, ok := p.places[run]
	return w, ok
}
