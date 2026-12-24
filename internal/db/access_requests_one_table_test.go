package db_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAnAccessRequestIsOpenByItsDecisionAndItsTarget(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	insert := func(target, kind, decision, age string) string {
		return rawScalar[string](t, raw, `INSERT INTO access_requests (workspace_id, id, dashboard_id, observation_id, datasource_id, requester_kind, requester_id, requester_name, granters, decision, decided_at, created_at)
			VALUES ($1, gen_random_uuid(), CASE WHEN $2::text = 'dashboard' THEN $3::uuid END, CASE WHEN $2::text = 'observation' THEN $3::uuid END, CASE WHEN $2::text = 'datasource' THEN $3::uuid END, 'user', $4, 'Ada', '{}', $5::text, CASE WHEN $5::text IS NOT NULL THEN now() END, now() - $6::interval)
			RETURNING id::text`, w.aID, kind, target, w.user, pgtype.Text{String: decision, Valid: decision != ""}, age)
	}
	source := rawScalar[string](t, raw, `INSERT INTO datasources (workspace_id, uid, type, name, config) VALUES ($1, 'loki', 'loki', 'Logs', '{}') RETURNING id::text`, w.aID)
	dashboard := board.ID.String()
	requests := map[string]string{
		"superseded":         insert(dashboard, "dashboard", "", "2 days"),
		"granted":            insert(dashboard, "dashboard", "granted", "1 day"),
		"declined":           insert(source, "datasource", "declined", "2 days"),
		"open":               insert(source, "datasource", "", "1 day"),
		"older than 30 days": insert(dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Old").ID.String(), "dashboard", "", "31 days"),
	}
	openness := func() map[string]bool {
		out := map[string]bool{}
		for name, id := range requests {
			out[name] = rawScalar[bool](t, raw, `SELECT access_request_open(r) FROM access_requests r WHERE id = $1`, id)
		}
		return out
	}
	for name, open := range openness() {
		if open != (name == "open") {
			t.Errorf("the %s request is open = %v", name, open)
		}
	}
}

func TestDeletingADashboardDeletesItsAccessRequests(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	other := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Other")
	ask := func(dashboard pgtype.UUID) {
		t.Helper()
		raw.Exec(t, `INSERT INTO access_requests (workspace_id, id, dashboard_id, requester_kind, requester_id, requester_name, granters) VALUES ($1, gen_random_uuid(), $2, 'user', $3, 'Ada', '{}')`, w.aID, dashboard, w.user)
	}
	ask(board.ID)
	ask(other.ID)

	raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, board.ID)

	if got := rawScalar[string](t, raw, `SELECT string_agg(target_id::text, ',') FROM access_requests`); got != other.ID.String() {
		t.Errorf("after deleting a dashboard the requests name %s, want only the other dashboard", got)
	}
}
