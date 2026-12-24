package db_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestUsageAndHealthOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	boardA := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	opsB := folderIn(w.b, t, q, "Ops")
	boardB := dashboardIn(w.b, t, q, opsB.ID, w.user, "Board")
	checkedAt := pgtype.Timestamptz{Time: time.Now(), Valid: true}

	if err := q.UpsertDashboardHealth(w.b, dbsqlc.UpsertDashboardHealthParams{DashboardID: boardB.ID, Version: 1, CheckedAt: checkedAt, Issues: []byte(`[{"kind":"query_failed"}]`)}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertDashboardHealth(w.a, dbsqlc.UpsertDashboardHealthParams{DashboardID: boardB.ID, Version: 1, CheckedAt: checkedAt, Issues: []byte(`[]`)}); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT health_issues->0->>'kind' FROM dashboards WHERE id = $1`, boardB.ID); got != "query_failed" {
		t.Errorf("workspace A's health write reached workspace B's dashboard, which now reads %q", got)
	}
	if err := q.RecordDashboardView(w.a, dbsqlc.RecordDashboardViewParams{UserID: w.user, DashboardID: boardB.ID}); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A recording a view of workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if err := q.RecordDashboardViewer(w.a, dbsqlc.RecordDashboardViewerParams{DashboardID: boardB.ID, UserID: w.user}); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A recording a viewer of workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	for _, in := range []struct {
		ws    string
		board pgtype.UUID
	}{{"a", boardA.ID}, {"b", boardB.ID}} {
		ctx := w.a
		if in.ws == "b" {
			ctx = w.b
		}
		if err := q.RecordDashboardView(ctx, dbsqlc.RecordDashboardViewParams{UserID: w.user, DashboardID: in.board}); err != nil {
			t.Fatalf("a view in workspace %s: %v", in.ws, err)
		}
		if err := q.RecordDashboardViewer(ctx, dbsqlc.RecordDashboardViewerParams{DashboardID: in.board, UserID: w.user}); err != nil {
			t.Fatalf("a viewer in workspace %s: %v", in.ws, err)
		}
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboards WHERE workspace_id = $1 AND id = $2 AND health_checked_at IS NOT NULL`, w.bID, boardB.ID); n != 1 {
		t.Errorf("workspace B's dashboard has %d health records, want 1", n)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM dashboards WHERE id = $1 AND health_checked_at IS NOT NULL`, boardB.ID); n != 0 {
		t.Errorf("workspace A sees %d health records of workspace B's dashboard", n)
	}
	for _, table := range []string{"dashboard_views"} {
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM `+table+` WHERE workspace_id = $1 AND dashboard_id = $2`, w.bID, boardB.ID); n != 1 {
			t.Errorf("%s has %d rows for workspace B's dashboard in workspace B, want 1", table, n)
		}
		if n := w.countIn(w.a, t, `SELECT count(*) FROM `+table+` WHERE dashboard_id = $1`, boardB.ID); n != 0 {
			t.Errorf("workspace A sees %d rows of %s for workspace B's dashboard", n, table)
		}
	}

	since := pgtype.Date{Time: time.Now().AddDate(0, 0, -1), Valid: true}
	if n, err := q.CountDashboardViews(w.a, dbsqlc.CountDashboardViewsParams{DashboardID: boardB.ID, ViewsSince: since}); err != nil || n != 0 {
		t.Errorf("workspace A counts %d views of workspace B's dashboard, %v", n, err)
	}
	if n, err := q.CountDashboardViews(w.b, dbsqlc.CountDashboardViewsParams{DashboardID: boardB.ID, ViewsSince: since}); err != nil || n != 1 {
		t.Errorf("workspace B counts %d views of its dashboard, %v, want 1", n, err)
	}
	if viewers, err := q.ListDashboardViewers(w.a, dbsqlc.ListDashboardViewersParams{DashboardID: boardB.ID, WindowSeconds: 3600}); err != nil || len(viewers) != 0 {
		t.Errorf("workspace A lists %d viewers of workspace B's dashboard, %v", len(viewers), err)
	}
	raw.Exec(t, `INSERT INTO dashboard_views (workspace_id, user_id, dashboard_id, day) VALUES ($1, $2, $3, current_date - 5)`, w.aID, w.user, boardA.ID)
	raw.Exec(t, `INSERT INTO dashboard_views (workspace_id, user_id, dashboard_id, day) VALUES ($1, $2, $3, current_date - 5)`, w.bID, w.user, boardB.ID)
	if n, err := q.PruneDashboardViewDays(w.a, pgtype.Date{Time: time.Now().AddDate(0, 0, 1), Valid: true}); err != nil || n != 1 {
		t.Errorf("workspace A pruned %d view days, %v, want only its own older 1 and not its latest", n, err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboard_views WHERE workspace_id = $1`, w.bID); n != 2 {
		t.Errorf("pruning from workspace A left workspace B with %d view days, want 2", n)
	}

	if failing := w.countIn(w.b, t, `SELECT count(*) FROM dashboard_health_status WHERE query_failed`); failing != 1 {
		t.Errorf("workspace B's health view lists %d failing dashboards, want 1", failing)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM dashboard_health_status WHERE checked_version IS NOT NULL`); n != 0 {
		t.Errorf("workspace A's health view shows %d checks of workspace B", n)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM dashboard_health_status WHERE last_viewed_at IS NOT NULL`); n != 1 {
		t.Errorf("workspace A's health view shows %d viewed dashboards, want its own 1", n)
	}

	raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, boardB.ID)
	for _, table := range []string{"dashboard_views"} {
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM `+table+` WHERE workspace_id = $1`, w.bID); n != 0 {
			t.Errorf("deleting the dashboard left %d rows in %s", n, table)
		}
	}
}
