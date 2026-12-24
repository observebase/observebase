package workspaces

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
)

const changedChannel = "workspaces_changed"

type Watcher struct {
	db      *extension.DB
	refresh func(context.Context)
	logger  *slog.Logger
	every   time.Duration
}

func NewWatcher(database *extension.DB, refresh func(context.Context), logger *slog.Logger) *Watcher {
	return &Watcher{db: database, refresh: refresh, logger: logger, every: PollInterval}
}

func (w *Watcher) Run(ctx context.Context) {
	wake := make(chan struct{}, 1)
	nudge := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	var listening sync.WaitGroup
	defer listening.Wait()
	listening.Go(func() { w.listen(ctx, nudge) })
	ticker := time.NewTicker(w.every)
	defer ticker.Stop()
	for {
		w.refresh(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-wake:
		}
	}
}

func (w *Watcher) listen(ctx context.Context, nudge func()) {
	for {
		err := w.db.Listen(ctx, changedChannel, nudge, func(string) { nudge() })
		if ctx.Err() != nil {
			return
		}
		w.logger.WarnContext(ctx, "workspace listener failed", httpapi.Failure("workspace_listener_failed", err, slog.Duration("retry_in", w.every))...)
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.every):
		}
	}
}
