package revisions

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
)

func hearsRunChange(t *testing.T, heard <-chan map[string]any, run, what string) {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		select {
		case event := <-heard:
			if event["type"] != events.TypeRunChanged {
				continue
			}
			if event["run_id"] != run || event["prompt"] != nil {
				t.Errorf("%s: heard %v", what, event)
			}
			return
		case <-timeout:
			t.Fatalf("%s told nobody", what)
		}
	}
}

func TestEveryStepAndStateMoveOfARunTellsItsReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Why is checkout slow?")
	heard := w.heardEvents()

	held := w.claim(builtin)
	hearsRunChange(t, heard, id, "a claim")
	NewSteps(w.d.DB, w.svc.logger).RecordStep(t.Context(), held.Request, Step{Phase: "query", Tool: "query_range", Status: "ok"})
	hearsRunChange(t, heard, id, "a step")
	if err := w.svc.Release(t.Context(), held.Row); err != nil {
		t.Fatal(err)
	}
	hearsRunChange(t, heard, id, "a release")
	held = w.claim(builtin)
	hearsRunChange(t, heard, id, "a second claim")
	if _, err := w.svc.Cancel(t.Context(), mustUUID(t, id), ada); err != nil {
		t.Fatal(err)
	}
	hearsRunChange(t, heard, id, "a cancel")
	if got := w.row(id).State; got != string(StateCanceling) {
		t.Fatalf("state = %s, want canceling", got)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureCanceled}); err != nil {
		t.Fatal(err)
	}
	hearsRunChange(t, heard, id, "an end")
}

func TestLiveTextShowsWhileAWorkerHoldsTheRunAndAFailedReadIsLogged(t *testing.T) {
	t.Parallel()
	var failure error
	w := newWorldWith(t, ObservebaseOptions{LiveText: func(context.Context, pgtype.UUID) (string, bool, error) {
		return "Reading the logs", failure == nil, failure
	}})
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Why is checkout slow?")
	shows := func(state string, want any) {
		t.Helper()
		if got := w.get(ada, id); got["state"] != state || got["live_text"] != want {
			t.Errorf("%v run shows %v, want %s with %v", got["state"], got["live_text"], state, want)
		}
	}
	shows("queued", nil)
	held := w.claim(builtin)
	shows("running", "Reading the logs")
	failure = errors.New("dial tcp db.internal")
	shows("running", nil)
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "read a running agent request's live text"), "agent_request_live_text_failed", "db.internal")
	failure = nil
	if _, err := w.svc.Cancel(t.Context(), mustUUID(t, id), ada); err != nil {
		t.Fatal(err)
	}
	shows("canceling", "Reading the logs")
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureCanceled}); err != nil {
		t.Fatal(err)
	}
	shows("canceled", nil)
}
