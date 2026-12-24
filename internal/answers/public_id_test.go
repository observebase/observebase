package answers_test

import (
	"errors"
	"testing"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
)

func TestAnAnswerKeptInAnObservationResolvesByItsRunIDAfterItsDashboardIsDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	run := w.run(t, ed, board)
	w.save(t, ed, answers.SaveInput{AgentRequestID: run, Evidence: evidence(t, 1)})
	saved, _, err := w.svc.SaveAsObservation(ctxAs(t, ed), ed, run)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != run.String() || saved.RowID == saved.ID || saved.ObservationID == "" {
		t.Fatalf("saved answer: id %s, row %s, observation %q, run %s", saved.ID, saved.RowID, saved.ObservationID, run)
	}

	if err := w.dash.Delete(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if err := w.dash.Purge(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if got := w.count(t, `SELECT count(*) FROM runs WHERE id = $1`, run); got != 1 {
		t.Fatalf("runs left after their dashboard was purged = %d, want 1", got)
	}

	got, err := w.svc.Get(ctxAs(t, ed), ed, id(t, saved.ID))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != saved.ID || got.RowID != saved.RowID || got.ObservationID != saved.ObservationID || got.AgentRequestID != run.String() {
		t.Errorf("get by run id = id %s, row %s, observation %s, run %q", got.ID, got.RowID, got.ObservationID, got.AgentRequestID)
	}
	if _, err := w.svc.Get(ctxAs(t, ed), ed, id(t, saved.RowID)); !errors.Is(err, answers.ErrNotFound) {
		t.Errorf("get by row id = %v, want not found", err)
	}
}

func TestAnAdminReadsAnUnsavedAnswerWhoseDashboardWasPurged(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	admin := w.superuser(t, "admin")
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	f := w.save(t, ed, answers.SaveInput{AgentRequestID: w.run(t, ed, board), DashboardID: board})
	run := id(t, f.AgentRequestID)
	if err := w.dash.Delete(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}
	if err := w.dash.Purge(ctxAs(t, ed), ed, board); err != nil {
		t.Fatal(err)
	}

	got, found, err := w.svc.ForRequest(ctxAs(t, admin), admin, run)
	if err != nil || !found || got.Markdown != f.Markdown {
		t.Fatalf("an Admin reads %+v %v %v, want the answer", got, found, err)
	}
	if got.SavableBy(admin) {
		t.Error("an Admin is offered to save an answer whose dashboard's folder is unknown")
	}
	if _, _, err := w.svc.SaveAsObservation(ctxAs(t, admin), admin, run); !errors.Is(err, answers.ErrNotFound) {
		t.Errorf("an Admin saves it: %v, want not found", err)
	}
	if _, found, err := w.svc.ForRequest(ctxAs(t, ed), ed, run); err != nil || found {
		t.Errorf("the requester reads it: %v %v, want not found", found, err)
	}
}
