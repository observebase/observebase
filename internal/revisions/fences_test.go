package revisions

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/lifecycle"
)

func TestARunThatSavedAVersionIsHandedOutOnceMoreAndThenSettlesAsSucceeded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Build a checkout dashboard")
	held := w.claim(builtin).Row
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	w.d.Exec(t, `UPDATE dashboard_versions SET run_id = $1 WHERE dashboard_id = $2`, held.ID, dashboard)
	w.d.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, ref_version, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'version', 'dashboard', $2, 1, '{}')`, held.ID, dashboard)
	w.d.Exec(t, `UPDATE runs SET committed_kind = 'version', committed_version = 1, committed_dashboard_id = $2 WHERE id = $1`, held.ID, dashboard)
	mark := func(epoch int32) int64 {
		n, err := w.d.Queries().MarkRunCommitted(t.Context(), dbsqlc.MarkRunCommittedParams{ID: held.ID, ClaimEpoch: epoch})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := mark(held.ClaimEpoch + 1); n != 0 {
		t.Fatalf("a marker at another epoch wrote %d rows", n)
	}
	if n := mark(held.ClaimEpoch); n != 1 {
		t.Fatalf("the holder's marker wrote %d rows", n)
	}

	pending := w.get(ada, id)
	if pending["state"] != "running" || pending["result_kind"] != "version" || pending["result_version"] != 1.0 ||
		pending["dashboard_id"] != dashboard.String() || pending["build_state"] != "committed" || pending["finished_at"] != nil {
		t.Errorf("a marked running run reads %v", pending)
	}
	w.noClaim(builtin)
	if err := w.svc.Release(t.Context(), held); err != nil {
		t.Fatal(err)
	}
	if row := w.row(id); row.State != "running" || row.ClaimEpoch != held.ClaimEpoch || row.Attempts != 1 {
		t.Fatalf("a release requeued the marked run: %s epoch %d attempt %d", row.State, row.ClaimEpoch, row.Attempts)
	}
	w.sweep()
	if row := w.row(id); row.State != "running" {
		t.Fatalf("the sweep settled a run whose lease is live: %s", row.State)
	}

	w.expireLease(held.ID)
	again := w.claim(builtin).Row
	if again.ID != held.ID || again.Attempts != 2 || again.ClaimEpoch == held.ClaimEpoch {
		t.Fatalf("the reclaim is run %s attempt %d epoch %d", again.ID, again.Attempts, again.ClaimEpoch)
	}
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureProviderError}); !errors.Is(err, ErrLeaseLost) {
		t.Errorf("the old holder ends a reclaimed run: %v", err)
	}
	w.expireLease(held.ID)
	w.noClaim(builtin)
	row := w.row(id)
	if row.State != "succeeded" || row.ResultKind != "version" || row.ResultVersion.Int32 != 1 || row.DashboardID != dashboard ||
		row.FailureCode.Valid || row.ClaimEpoch != again.ClaimEpoch || row.Attempts != 2 {
		t.Errorf("settled row = %s %s v%d dashboard %v failure %q epoch %d attempt %d",
			row.State, row.ResultKind, row.ResultVersion.Int32, row.DashboardID, row.FailureCode.String, row.ClaimEpoch, row.Attempts)
	}
	w.saysLost(row)
}

func (w *world) saysLost(row Run) {
	w.t.Helper()
	steps, err := row.Steps(w.t.Context(), w.d.Queries())
	if err != nil {
		w.t.Fatal(err)
	}
	if n := len(steps); n == 0 || steps[n-1].Message != LostAfterSavingMessage || steps[n-1].Attempt != int(row.Attempts) {
		w.t.Errorf("the steps %+v do not end with the loss of the agent", steps)
	}
}

func TestLossesBeforeAndAfterASaveCountTogether(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	id := w.waiting(ada, dash, Assignee{Kind: AssignBuiltin})
	w.expireLease(w.claim(builtin).Row.ID)
	second := w.claim(builtin).Row
	w.savedBy(second.ID, dash, 2, ada)
	w.expireLease(second.ID)
	w.noClaim(builtin)
	if row := w.row(id); row.State != "succeeded" || row.ResultVersion.Int32 != 2 || row.Attempts != 2 {
		t.Errorf("a run lost, saved and lost again is %s v%d after %d attempts", row.State, row.ResultVersion.Int32, row.Attempts)
	}
	w.saysLost(w.row(id))
}

func TestARunThatSavedAnythingButAVersionSettlesAtItsFirstLoss(t *testing.T) {
	t.Parallel()
	for kind, save := range map[string]func(w *world, run Run, by auth.Principal){
		"answer": func(w *world, run Run, _ auth.Principal) {
			w.finding(run, nil)
			w.d.Exec(w.t, `UPDATE runs SET committed_kind = 'finding' WHERE id = $1`, run.ID)
		},
		"proposal": func(w *world, run Run, by auth.Principal) {
			w.d.Exec(w.t, `UPDATE proposals SET run_id = $1 WHERE id = $2`, run.ID, mustUUID(w.t, w.proposal(run.DashboardID, by)))
			w.d.Exec(w.t, `UPDATE runs SET committed_kind = 'proposal' WHERE id = $1`, run.ID)
		},
		"draft": func(w *world, run Run, _ auth.Principal) {
			w.d.Exec(w.t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, body) VALUES ($1, $2, 1, 'draft', '{}')`, testWorkspace, run.ID)
			w.d.Exec(w.t, `UPDATE runs SET committed_kind = 'draft' WHERE id = $1`, run.ID)
		},
	} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			id := w.waiting(ada, w.dashboard("Checkout", pgtype.UUID{}), Assignee{Kind: AssignBuiltin})
			held := w.claim(builtin).Row
			save(w, held, ada)
			w.expireLease(held.ID)
			w.noClaim(builtin)
			if row := w.row(id); row.State != "succeeded" || row.Attempts != 1 {
				t.Errorf("the run is %s after %d attempts", row.State, row.Attempts)
			}
		})
	}
}

func TestASavedRunNobodyResumesSettlesAsSucceeded(t *testing.T) {
	t.Parallel()
	for name, assignee := range map[string]func(w *world) Assignee{
		"built-in agent": func(*world) Assignee { return Assignee{Kind: AssignBuiltin} },
		"outside agent":  (*world).runner,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			dash := w.dashboard("Checkout", pgtype.UUID{})
			agent := assignee(w)
			id := w.waiting(ada, dash, agent)
			claimant := Claimant{Kind: agent.Kind}
			if agent.ID.Valid {
				claimant.ID = agent.ID.String()
			}
			w.savedBy(w.claim(claimant).Row.ID, dash, 2, ada)
			w.expireLease(mustUUID(t, id))
			w.sweep()
			if row := w.row(id); row.State != "running" {
				t.Fatalf("just after its agent was lost the run is %s, want it open to a reclaim", row.State)
			}
			w.goSilent(id)
			if row := w.row(id); row.State != "succeeded" || row.ResultVersion.Int32 != 2 {
				t.Errorf("a saved run nobody resumed is %s v%d", row.State, row.ResultVersion.Int32)
			}
			w.saysLost(w.row(id))
		})
	}
}

func TestASavedRunThatMayNoLongerRunKeepsItsVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	id := w.waiting(ada, dash, Assignee{Kind: AssignBuiltin})
	w.savedBy(w.claim(builtin).Row.ID, dash, 2, ada)
	w.expireLease(mustUUID(t, id))
	w.d.Exec(t, `UPDATE workspace_members SET role = 'viewer' WHERE user_id = $1`, mustUUID(t, ada.ID))
	w.noClaim(builtin)
	if row := w.row(id); row.State != "succeeded" || row.ResultVersion.Int32 != 2 || row.FailureCode.Valid {
		t.Errorf("a saved run whose requester lost access is %s v%d, failure %q", row.State, row.ResultVersion.Int32, row.FailureCode.String)
	}
}

func TestARunTakesOneSuccessorWhetherItWasRetriedOrContinued(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.ask(ada, "Build a checkout dashboard")
	held := w.claim(builtin).Row
	w.d.Exec(t, `INSERT INTO run_drafts (workspace_id, run_id, kind, body) VALUES ('00000000-0000-0000-0000-000000000001', $1::uuid, 'build', '{"spec":{"title":"x","panels":[]},"summary":"one panel","panels":1,"saves":1}')`, held.ID)
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureProviderError, Message: "provider down"}); err != nil {
		t.Fatal(err)
	}
	if got := strs(w.get(ada, id)["allowed_actions"]); fmt.Sprint(got) != "[keep_build continue retry rerun pin archive]" {
		t.Fatalf("a failed run with a build offers %v", got)
	}

	var mu sync.Mutex
	var started []string
	var refused int
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			var next Run
			var err error
			if i%2 == 0 {
				next, err = w.svc.Retry(t.Context(), held.ID, ada)
			} else {
				next, err = w.svc.Continue(t.Context(), held.ID, ada, "")
			}
			mu.Lock()
			defer mu.Unlock()
			var refusal *lifecycle.Refusal
			switch {
			case err == nil:
				started = append(started, next.ID.String())
			case errors.As(err, &refusal):
				refused++
			default:
				t.Errorf("attempt %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	if len(started) != 1 || refused != 7 {
		t.Fatalf("successors = %v, refusals = %d; want one successor", started, refused)
	}
	var successors int
	if err := w.d.SQLDB(t).QueryRow(`SELECT count(*) FROM runs WHERE coalesce(CASE WHEN input ? 'retry' THEN rerun_of END, continues_id) = $1`, held.ID.String()).Scan(&successors); err != nil {
		t.Fatal(err)
	}
	if successors != 1 {
		t.Errorf("rows naming the run as predecessor = %d", successors)
	}
	view := w.get(ada, id)
	for _, a := range strs(view["allowed_actions"]) {
		if a == "retry" || a == "continue" || a == "resume" {
			t.Errorf("a run with a successor still offers %s", a)
		}
	}
	if view["continued_by"] == nil && view["retried_by"] == nil {
		t.Errorf("the run does not name its successor: %v", view)
	}

	other := w.ask(w.user("Grace", auth.RoleEditor), "Another question")
	err := w.exec(`UPDATE runs SET rerun_of = $1, input = input || '{"retry": true}' WHERE id = $2`, held.ID.String(), other)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != successorKeyIndex {
		t.Errorf("a second successor by hand = %v, want %s", err, successorKeyIndex)
	}
}

func TestAHolderWriteIsFencedOnTheClaimEpochAndAReleasedAttemptIsReusedUnderAHigherEpoch(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var runs []string
	for i := range 3 {
		runs = append(runs, w.ask(w.user(fmt.Sprint("user", i), auth.RoleEditor), "question"))
	}
	epochs := map[string]int32{}
	claimAll := func() map[string]Run {
		var mu sync.Mutex
		got := map[string]Run{}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				claimed, found, err := w.svc.Claim(t.Context(), builtin)
				if err != nil {
					t.Error(err)
					return
				}
				if !found {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				if _, twice := got[claimed.Request.ID]; twice {
					t.Errorf("run %s was handed out twice", claimed.Request.ID)
				}
				got[claimed.Request.ID] = claimed.Row
			})
		}
		wg.Wait()
		if len(got) != len(runs) {
			t.Fatalf("claimed %d runs, want %d", len(got), len(runs))
		}
		return got
	}
	var previous map[string]Run
	for round := range 3 {
		held := claimAll()
		for id, row := range held {
			if row.Attempts != 1 || row.ClaimEpoch <= epochs[id] {
				t.Fatalf("round %d: run %s attempt %d epoch %d after epoch %d", round, id, row.Attempts, row.ClaimEpoch, epochs[id])
			}
			epochs[id] = row.ClaimEpoch
			if old, ok := previous[id]; ok {
				stale := RequestOf(old)
				if _, err := w.svc.RenewLease(t.Context(), old); !errors.Is(err, ErrLeaseLost) {
					t.Errorf("an old holder at the same attempt renewed: %v", err)
				}
				NewSteps(w.d.DB, w.svc.logger).RecordStep(t.Context(), stale, Step{Phase: "query", Tool: "stale", Status: "ok"})
				if err := w.svc.Release(t.Context(), old); err != nil {
					t.Fatal(err)
				}
				if _, err := w.svc.End(t.Context(), old, Ending{Failure: FailureProviderError}); !errors.Is(err, ErrLeaseLost) {
					t.Errorf("an old holder ended the run: %v", err)
				}
				now := w.row(id)
				steps, err := now.Steps(t.Context(), w.d.Queries())
				if err != nil {
					t.Fatal(err)
				}
				if now.State != "running" || now.ClaimEpoch != row.ClaimEpoch || len(steps) > 0 {
					t.Errorf("an old holder's writes landed: %s epoch %d steps %d", now.State, now.ClaimEpoch, len(steps))
				}
			}
			if _, err := w.svc.RenewLease(t.Context(), row); err != nil {
				t.Errorf("the holder could not renew: %v", err)
			}
		}
		for _, row := range held {
			if err := w.svc.Release(t.Context(), row); err != nil {
				t.Fatal(err)
			}
			if now := w.row(row.ID.String()); now.State != "queued" || now.Attempts != 0 || now.ClaimEpoch != row.ClaimEpoch {
				t.Fatalf("released row = %s attempt %d epoch %d", now.State, now.Attempts, now.ClaimEpoch)
			}
		}
		previous = held
	}
}
