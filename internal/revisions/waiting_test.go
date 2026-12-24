package revisions

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) runner() Assignee {
	w.t.Helper()
	var account pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ('runner', true, '00000000-0000-0000-0000-000000000001') RETURNING id`).Scan(&account); err != nil {
		w.t.Fatal(err)
	}
	return Assignee{Kind: AssignServiceAccount, ID: account}
}

func (w *world) revise(by auth.Principal, dash pgtype.UUID, assignee Assignee) (Run, error) {
	w.t.Helper()
	return w.svc.submitFollowUp(w.t.Context(), EnqueueParams{DashboardID: dash, Prompt: "Add a panel", BaseVersion: 1, By: by, Assignee: assignee}, nil)
}

func (w *world) waiting(by auth.Principal, dash pgtype.UUID, assignee Assignee) string {
	w.t.Helper()
	row, err := w.revise(by, dash, assignee)
	if err != nil {
		w.t.Fatal(err)
	}
	return row.ID.String()
}

func (w *world) age(id string, by string) {
	w.t.Helper()
	w.d.Exec(w.t, `UPDATE runs SET created_at = created_at - $2::interval WHERE id = $1`, mustUUID(w.t, id), by)
}

func (w *world) goSilent(id string) {
	w.t.Helper()
	w.d.Exec(w.t, `UPDATE runs SET lease_until = now() - interval '11 minutes' WHERE id = $1`, mustUUID(w.t, id))
	w.sweep()
}

func TestARunWaitsForItsOutsideAgentAsLongAsTheAgentAllows(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	id := w.waiting(ada, w.dashboard("Checkout", pgtype.UUID{}), runner)

	w.age(id, "23 hours")
	w.sweep()
	got := w.get(ada, id)
	until, err := time.Parse(time.RFC3339, got["waits_until"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(until); got["state"] != "queued" || left < 58*time.Minute || left > time.Hour {
		t.Errorf("after 23 hours the run is %v and waits another %s, want queued for about an hour more", got["state"], left)
	}
	if got["queue_position"] != nil || got["assigned_to"].(map[string]any)["name"] != "runner" {
		t.Errorf("a waiting run shows position %v and agent %v", got["queue_position"], got["assigned_to"])
	}

	w.d.Exec(t, `UPDATE agents SET run_wait_hours = 48 WHERE service_account_id = $1`, runner.ID)
	w.age(id, "24 hours")
	w.sweep()
	if state := w.row(id).State; state != "queued" {
		t.Errorf("47 hours into a wait of 48 the run is %s", state)
	}
	w.age(id, "2 hours")
	w.sweep()
	if got := w.get(ada, id); got["state"] != "failed" || got["failure_code"] != string(FailureAgentUnavailable) || got["waits_until"] != nil {
		t.Errorf("past its wait the run is %v, %v, waiting until %v", got["state"], got["failure_code"], got["waits_until"])
	}
}

func TestARunWhoseOutsideAgentIsLostWaitsForItToComeBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	id := w.waiting(ada, w.dashboard("Checkout", pgtype.UUID{}), runner)
	claimant := Claimant{Kind: runner.Kind, ID: runner.ID.String()}
	first := w.claim(claimant)
	if got := w.get(ada, id); got["waits_until"] != nil {
		t.Errorf("a run its agent holds waits until %v", got["waits_until"])
	}

	w.d.Exec(t, `UPDATE runs SET created_at = now() - interval '3 days', lease_until = now() - interval '11 minutes' WHERE id = $1`, first.Row.ID)
	w.sweep()
	got := w.get(ada, id)
	shown, _ := got["waits_until"].(string)
	if until, err := time.Parse(time.RFC3339, shown); got["state"] != "queued" || err != nil || time.Until(until) < 23*time.Hour {
		t.Errorf("a run whose agent went away is %v, waiting until %v, want a whole wait from when it was lost", got["state"], got["waits_until"])
	}
	if second := w.claim(claimant); second.Row.ID != first.Row.ID || second.Row.Attempts != 2 {
		t.Errorf("the agent came back to %s, attempt %d", second.Row.ID, second.Row.Attempts)
	}
}

func TestTheAgentThatWentSilentCannotWriteToTheRunItLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	id := w.waiting(ada, w.dashboard("Checkout", pgtype.UUID{}), runner)
	claimant := Claimant{Kind: runner.Kind, ID: runner.ID.String()}
	refused := func(when string, old Claimed) {
		t.Helper()
		before := w.row(id)
		if _, err := w.svc.RenewLease(t.Context(), old.Row); !errors.Is(err, ErrLeaseLost) {
			t.Errorf("%s: a late renewal = %v", when, err)
		}
		NewSteps(w.d.DB, w.svc.logger).RecordStep(t.Context(), old.Request, Step{Phase: "query", Tool: "late", Status: "ok"})
		if _, err := w.svc.End(t.Context(), old.Row, Ending{Failure: FailureProviderError}); !errors.Is(err, ErrLeaseLost) {
			t.Errorf("%s: a late result = %v", when, err)
		}
		now := w.row(id)
		steps, err := now.Steps(t.Context(), w.d.Queries())
		if err != nil {
			t.Fatal(err)
		}
		if now.State != before.State || now.ClaimEpoch == old.Row.ClaimEpoch || len(steps) != 0 {
			t.Errorf("%s: the run went from %s to %s at epoch %d of %d with %d late steps", when, before.State, now.State, old.Row.ClaimEpoch, now.ClaimEpoch, len(steps))
		}
	}

	first := w.claim(claimant)
	w.goSilent(id)
	refused("waiting again", first)
	second := w.claim(claimant)
	refused("held by the next claim", first)
	w.goSilent(id)
	if got := w.get(ada, id); got["state"] != "failed" || got["failure_code"] != string(FailureLeaseExpired) || got["error"] != ExhaustedMessage || got["waits_until"] != nil {
		t.Errorf("a run lost twice is %v, %v, %v, waiting until %v", got["state"], got["failure_code"], got["error"], got["waits_until"])
	}
	if _, err := w.svc.End(t.Context(), second.Row, Ending{Failure: FailureProviderError}); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("a late result of the second attempt = %v", err)
	}
	w.sweep()
	w.noClaim(claimant)
}

func TestARunOfAnAgentThatCannotComeDoesNotWaitADay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	id := w.waiting(ada, w.dashboard("Checkout", pgtype.UUID{}), runner)
	w.d.Exec(t, `UPDATE service_accounts SET takes_runs = false WHERE id = $1`, runner.ID)
	w.age(id, "11 minutes")
	w.sweep()
	if state := w.row(id).State; state != "failed" {
		t.Errorf("the run of an account that takes no runs is %s", state)
	}
}

func TestAWaitingRunCanBeCanceled(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	id := w.waiting(ada, w.dashboard("Checkout", pgtype.UUID{}), runner)
	if got := w.get(ada, id); got["can_cancel"] != true {
		t.Errorf("a waiting run can be canceled = %v", got["can_cancel"])
	}
	w.d.Exec(t, `UPDATE runs SET cancel_requested_at = now() WHERE id = $1`, mustUUID(t, id))
	if got := w.get(ada, id); got["waits_until"] != nil {
		t.Errorf("a run asked to stop still waits until %v", got["waits_until"])
	}
	w.d.Exec(t, `UPDATE runs SET cancel_requested_at = NULL WHERE id = $1`, mustUUID(t, id))
	w.want(ada, http.MethodPost, "/runs/"+id+"/cancel", nil, http.StatusOK)
	w.sweep()
	if state := w.row(id).State; state != "canceled" {
		t.Errorf("the canceled waiting run is %s", state)
	}
}

func TestWaitingRunsHoldNoPlaceOfOtherRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	dash := w.dashboard("Checkout", pgtype.UUID{})
	for range MaxActive {
		w.waiting(ada, dash, runner)
	}
	held := w.claim(Claimant{Kind: runner.Kind, ID: runner.ID.String()})
	w.goSilent(held.Row.ID.String())

	mine := w.waiting(ada, dash, Assignee{Kind: AssignBuiltin})
	if got := w.get(ada, mine); got["queue_position"] != 1.0 {
		t.Errorf("the built-in run is at %v behind runs that wait for another agent", got["queue_position"])
	}
	if claimed := w.claim(builtin); claimed.Row.ID.String() != mine {
		t.Errorf("claimed %s, want the built-in run %s", claimed.Row.ID, mine)
	}
	w.noClaim(Claimant{Kind: runner.Kind, ID: runner.ID.String()})
}

func TestWaitingRunsAreLeftOutOfTheLimitsOnActiveRuns(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		kind      string
		each, all int
	}{
		"builds":         {kind: "auto", each: MaxActiveObservebasePerPrincipal, all: MaxActiveObservebase},
		"investigations": {kind: "investigate", each: MaxActiveInvestigatePerPrincipal, all: MaxActiveInvestigate},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			body := map[string]any{"prompt": "Look at checkout", "kind": tc.kind}
			var people []auth.Principal
			var ids []string
			for len(ids) < tc.all {
				if len(ids)%tc.each == 0 {
					people = append(people, w.user(fmt.Sprint("user", len(people)), auth.RoleEditor))
				}
				ids = append(ids, w.start(people[len(people)-1], body)["id"].(string))
			}
			ada := w.user("Ada", auth.RoleEditor)
			for code, by := range map[string]auth.Principal{"too_many_requests": people[0], "agent_busy": ada} {
				if got := w.want(by, http.MethodPost, "/runs", body, http.StatusTooManyRequests); got["code"] != code {
					t.Errorf("one more active run = %v, want %s", got, code)
				}
			}

			w.assignTo(w.a2aAgent(ada, "Pager bot"), ids...)
			w.start(people[0], body)
			w.start(ada, body)
		})
	}
}

func TestATurnHeldBackStartsOnceTheRunBeforeItWaitsForItsAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	w.want(ada, http.MethodPut, "/chats/"+first["chat_id"].(string)+"/queued-turn", map[string]any{"prompt": "Then compare to last week"}, http.StatusOK)
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 0 {
		t.Fatalf("behind an active run %d turns started, %v", n, err)
	}
	w.svc.startChatQueuedTurn(t.Context(), queuedStart{chat: mustUUID(t, first["chat_id"].(string))})
	if n, _ := w.startedTurns(w.d.SQLDB(t), first["chat_id"].(string)); n != 0 {
		t.Errorf("a late call started %d turns that are not due", n)
	}
	w.assignTo(w.a2aAgent(ada, "Pager bot"), first["id"].(string))
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Errorf("behind a waiting run %d turns started, %v", n, err)
	}
}

func TestATurnHeldBackBehindTwoRunsStartsWhenTheOneThatIsNotWaitingEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := first["chat_id"].(string)
	w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat})
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare to last week"}, http.StatusOK)
	w.assignTo(w.a2aAgent(ada, "Pager bot"), first["id"].(string))
	w.endNext(t)
	select {
	case kick := <-w.svc.queuedKick:
		w.svc.startChatQueuedTurn(t.Context(), kick)
	default:
		t.Fatal("the end of the last active run did not call for the held turn")
	}
	if n, _ := w.startedTurns(w.d.SQLDB(t), chat); n != 1 {
		t.Errorf("%d held turns started", n)
	}
}

func TestARunOfTheBuiltInAgentIsNotPutBackWhenItsHolderIsLost(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.ask(w.user("Ada", auth.RoleEditor), "Why is checkout slow?")
	w.claim(builtin)
	w.goSilent(id)
	if state := w.row(id).State; state != "running" {
		t.Errorf("a built-in run whose holder is lost is %s, want running until the next claim", state)
	}
	if again := w.claim(builtin); again.Row.Attempts != 2 {
		t.Errorf("the next claim is attempt %d", again.Row.Attempts)
	}
}

func TestCountingActiveRunsCallsNoFunctionPerRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	rows, err := w.d.SQLDB(t).QueryContext(t.Context(), `EXPLAIN (VERBOSE) SELECT count(*) FROM runs r WHERE NOT run_waits(r)`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "agent_kind") || strings.Contains(plan.String(), "run_waits") {
		t.Errorf("run_waits is no longer inlined:\n%s", plan.String())
	}
}

func TestTooManyRunsWaitingForOneAgentAreRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	runner := w.runner()
	dash := w.dashboard("Checkout", pgtype.UUID{})
	for range MaxWaitingForAgent {
		w.waiting(ada, dash, runner)
	}
	if _, err := w.revise(ada, dash, runner); !errors.Is(err, ErrAgentBusy) {
		t.Errorf("one more waiting run = %v, want %v", err, ErrAgentBusy)
	}
	if _, err := w.revise(ada, dash, Assignee{Kind: AssignBuiltin}); err != nil {
		t.Errorf("a built-in run beside them = %v", err)
	}
}

func TestAChatGoesOnWhileARunInItWaitsForItsAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleAdmin)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := first["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare"}, http.StatusOK)
	w.assignTo(w.a2aAgent(ada, "Pager bot"), first["id"].(string))

	if got := w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then cart"}, http.StatusConflict); got["code"] != CodeNoActiveTurn {
		t.Errorf("holding a turn back behind a waiting run = %v", got)
	}
	second := w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat})
	if claimed := w.claim(builtin); claimed.Row.ID.String() != second["id"] {
		t.Errorf("claimed %s, want the later turn %s", claimed.Row.ID, second["id"])
	}
}
