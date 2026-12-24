package inbound_test

import (
	"context"
	"errors"
	"iter"
	"sync/atomic"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/a2a/inbound"
	"github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/auth"
)

func runningTask(t *testing.T, runs *fakeRuns) string {
	t.Helper()
	run, err := runs.Start(t.Context(), inbound.Start{Prompt: "q"})
	if err != nil {
		t.Fatal(err)
	}
	runs.move(run.ID, inbound.RunRunning, nil)
	return run.ID
}

func asServiceAccount(ctx context.Context, id string) context.Context {
	return auth.WithPrincipal(ctx, auth.Principal{Kind: auth.KindServiceAccount, ID: id})
}

func refusedAs(t *testing.T, err error, kind serve.RefusalKind) {
	t.Helper()
	var refusal *serve.Refusal
	if !errors.As(err, &refusal) || refusal.Kind != kind {
		t.Fatalf("err %v, want a refusal of kind %d", err, kind)
	}
}

func opened(ctx context.Context, t *testing.T, tasks *inbound.Tasks, id string) (next func() (serve.Event, error, bool), stop func()) {
	t.Helper()
	next, stop = iter.Pull2(tasks.Subscribe(ctx, id))
	return next, stop
}

func TestACallerHoldsOnlyAFewStreamsOpenAtOnce(t *testing.T) {
	runs := newRuns()
	id := runningTask(t, runs)
	tasks := inbound.New(runs, inbound.WithPoll(time.Hour), inbound.WithStreamLimit(2))
	ada, bob := asServiceAccount(t.Context(), "ada"), asServiceAccount(t.Context(), "bob")

	var stops []func()
	for range 2 {
		next, stop := opened(ada, t, tasks, id)
		stops = append(stops, stop)
		if _, err, _ := next(); err != nil {
			t.Fatal(err)
		}
	}
	third, stopThird := opened(ada, t, tasks, id)
	defer stopThird()
	_, err, _ := third()
	refusedAs(t, err, serve.KindUnavailable)

	other, stopOther := opened(bob, t, tasks, id)
	defer stopOther()
	if _, err, _ := other(); err != nil {
		t.Fatalf("another caller is limited by ada's streams: %v", err)
	}

	stops[0]()
	again, stopAgain := opened(ada, t, tasks, id)
	defer stopAgain()
	if _, err, _ := again(); err != nil {
		t.Fatalf("a closed stream did not free its slot: %v", err)
	}
	stops[1]()
}

func TestAStreamEndsWhenItsCallerNoLongerTakesTasks(t *testing.T) {
	runs := newRuns()
	id := runningTask(t, runs)
	var on atomic.Bool
	on.Store(true)
	tasks := inbound.New(runs, inbound.WithPoll(5*time.Millisecond), inbound.WithStillAllowed(func(context.Context) (bool, error) { return on.Load(), nil }))
	next, stop := opened(asServiceAccount(t.Context(), "ada"), t, tasks, id)
	defer stop()
	if _, err, _ := next(); err != nil {
		t.Fatal(err)
	}
	on.Store(false)
	_, err, ok := next()
	if !ok {
		t.Fatal("stream ended without saying why")
	}
	refusedAs(t, err, serve.KindForbidden)
}

func TestAStreamEndsWhenTheSwitchCannotBeRead(t *testing.T) {
	runs := newRuns()
	id := runningTask(t, runs)
	broken := errors.New("db down")
	tasks := inbound.New(runs, inbound.WithPoll(5*time.Millisecond), inbound.WithStillAllowed(func(context.Context) (bool, error) { return false, broken }))
	next, stop := opened(asServiceAccount(t.Context(), "ada"), t, tasks, id)
	defer stop()
	if _, err, _ := next(); err != nil {
		t.Fatal(err)
	}
	if _, err, _ := next(); !errors.Is(err, broken) {
		t.Fatalf("err %v", err)
	}
}
