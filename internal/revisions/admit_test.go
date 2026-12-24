package revisions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

type flakyPrincipals struct {
	Principals
	err error
}

func (p *flakyPrincipals) Principal(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error) {
	if p.err != nil {
		return auth.Principal{}, p.err
	}
	return p.Principals.Principal(ctx, kind, id)
}

func TestARunWhoseRequesterCannotBeLoadedIsReleasedThenFailsAfterThreeChecks(t *testing.T) {
	t.Parallel()
	flaky := &flakyPrincipals{}
	w := newWorld(t, func(s *Service) { flaky.Principals = s.principals; s.principals = flaky })
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Why is checkout slow?")
	flaky.err = errors.New("identity store at 10.0.0.7 down")
	for round := 1; round < maxCheckFailures; round++ {
		w.noClaim(builtin)
		row := w.row(id)
		if row.State != "queued" || row.CheckFailures != int32(round) || row.Attempts != 0 {
			t.Fatalf("round %d: %s, %d check failures, %d attempts", round, row.State, row.CheckFailures, row.Attempts)
		}
		if got := w.get(ada, id)["check_failures"]; got != float64(round) {
			t.Errorf("check_failures = %v", got)
		}
	}
	w.noClaim(builtin)
	got := w.get(ada, id)
	if got["state"] != "failed" || got["failure_code"] != string(FailureCheckFailed) || got["error"] != string(checkRequester) {
		t.Errorf("after %d failed checks = %v", maxCheckFailures, got)
	}
	failures := 0
	for _, r := range w.logs.Records(t) {
		if r["msg"] == "load agent request requester" {
			failures++
			w.logs.AssertSafeFailure(t, r, "agent_requester_load_failed", "10.0.0.7")
		}
	}
	if failures != maxCheckFailures {
		t.Errorf("logged %d failed loads", failures)
	}

	flaky.err = nil
	next := w.ask(ada, "Why is search slow?")
	if held := w.claim(builtin); held.Request.ID != next || held.Request.RequestedBy.Name != "Ada" {
		t.Errorf("claimed %+v", held.Request)
	}
}

func (w *world) turnOutcome(chat, prompt string) (state, failure, message string) {
	w.t.Helper()
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT state, failure_code, error FROM runs WHERE conversation_id = $1 AND run_prompt(input, message_id) = $2`, mustUUID(w.t, chat), prompt).Scan(&state, &failure, &message); err != nil {
		w.t.Fatal(err)
	}
	return state, failure, message
}

func TestAQueuedTurnOverTheCapOrFailingThreeTimesBecomesAFailedTurn(t *testing.T) {
	t.Parallel()
	flaky := &flakyPrincipals{}
	w := newWorld(t, func(s *Service) { flaky.Principals = s.principals; s.principals = flaky })
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)

	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	waiting := []string{w.ask(ada, "Second question"), w.ask(ada, "Third question")}
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare"}, http.StatusOK)
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	waiting = append(waiting, w.ask(ada, "Fourth question"))
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	if state, failure, message := w.turnOutcome(chat, "Then compare"); state != "failed" || failure != string(FailureTooManyRequests) || message != "the queued question could not start: "+ErrTooManyRequests.Error() {
		t.Errorf("a capped turn = %s %s %q", state, failure, message)
	}

	other := w.start(grace, map[string]any{"prompt": "Why is search slow?"})["chat_id"].(string)
	w.want(grace, http.MethodPut, "/chats/"+other+"/queued-turn", map[string]any{"prompt": "Then cart"}, http.StatusOK)
	for _, id := range waiting {
		w.want(ada, http.MethodPost, "/runs/"+id+"/cancel", nil, http.StatusOK)
	}
	held = w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	flaky.err = errors.New("identity store down")
	for attempt := 1; attempt <= MaxQueuedTurnAttempts; attempt++ {
		w.d.Exec(t, `UPDATE messages SET starting_until = now() - interval '1 second' WHERE conversation_id = $1 AND state = 'queued'`, mustUUID(t, other))
		if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
			t.Fatalf("attempt %d started %d, %v", attempt, n, err)
		}
	}
	flaky.err = nil
	if state, failure, message := w.turnOutcome(other, "Then cart"); state != "failed" || failure != string(FailureInternal) || message != queuedFailedMessage {
		t.Errorf("a turn failing three times = %s %s %q", state, failure, message)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "queued chat turn failed to start"), "queued_turn_start_failed", "identity store down")
}
