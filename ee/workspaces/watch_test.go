package workspaces

import (
	"context"
	"testing"
	"time"

	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestTheWatcherRefreshesAtOnceWhenAWorkspaceChangesElsewhere(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	logger, _ := extensiontest.NewLogger()
	refreshed := make(chan string)
	w := NewWatcher(e.d.DB, func(ctx context.Context) {
		slugs := e.one(`SELECT string_agg(slug, ' ' ORDER BY slug) FROM workspaces`)
		select {
		case refreshed <- slugs:
		case <-ctx.Done():
		}
	}, logger)
	w.every = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	next := func() string {
		t.Helper()
		select {
		case slugs := <-refreshed:
			return slugs
		case <-time.After(20 * time.Second):
			t.Fatal("the watcher did not refresh")
			return ""
		}
	}
	if got := next(); got != "default" {
		t.Errorf("the first refresh saw %s", got)
	}
	if got := next(); got != "default" {
		t.Errorf("the refresh once listening saw %s", got)
	}
	e.add("payments")
	if got := next(); got != "default payments" {
		t.Errorf("the refresh after a create saw %s", got)
	}
}
