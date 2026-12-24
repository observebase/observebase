package db_test

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAnAnswerKeptInAnObservationStaysWhenTheDashboardItsRunWasOnGoes(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	ops := folderIn(w.a, t, q, "Ops")
	board := dashboardIn(w.a, t, q, ops.ID, w.user, "Board")
	obs := observationIn(w.a, t, q, ops.ID, w.user, "Outage")
	run, err := runOnDashboardIn(w.a, q, board.ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	finding := pgUUID(t, rawScalar[string](t, raw, `INSERT INTO answers (workspace_id, answer_id, run_id, ask_dashboard_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		VALUES ($1, $2, $2, $3, 'Cause', 'text', now() - interval '1 hour', now(), 'user', $4, 'Ada') RETURNING id::text`, w.aID, run.ID, board.ID, w.user))
	state := func() string {
		return rawScalar[string](t, raw, `SELECT coalesce(observation_id::text, '-') || '/' || (kept_at IS NOT NULL)::text || '/' || (run_id IS NOT NULL)::text || '/' || (ask_dashboard_id IS NOT NULL)::text FROM answers WHERE id = $1`, finding)
	}
	observation := rawScalar[string](t, raw, `SELECT $1::uuid::text`, obs.ID)

	if err := q.KeepFindingInObservation(w.a, dbsqlc.KeepFindingInObservationParams{ID: finding, ObservationID: obs.ID}); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != observation+"/true/true/true" {
		t.Errorf("answer after keeping = %s", got)
	}

	raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, board.ID)
	if got := state(); got != observation+"/true/true/false" {
		t.Errorf("answer after the dashboard went = %s, want it kept with its run and no ask dashboard", got)
	}
}
