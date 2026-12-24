package db_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestTheLastViewedTimeOfADashboardMovesWithEachRecordedViewAndIsReadByTheHealthView(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	lastViewed := func() *time.Time {
		t.Helper()
		var at *time.Time
		if err := raw.SQLDB(t).QueryRowContext(t.Context(), `SELECT last_viewed_at FROM dashboards WHERE id = $1`, board.ID.String()).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if lastViewed() != nil {
		t.Fatal("a dashboard nobody opened has a last viewed time")
	}
	if err := q.RecordDashboardView(w.a, dbsqlc.RecordDashboardViewParams{UserID: w.user, DashboardID: board.ID}); err != nil {
		t.Fatal(err)
	}
	first := lastViewed()
	if first == nil || time.Since(*first) > time.Minute {
		t.Fatalf("last viewed after a view = %v, want now", first)
	}
	raw.Exec(t, `UPDATE dashboards SET last_viewed_at = now() - interval '3 days' WHERE id = $1`, board.ID)
	raw.Exec(t, `UPDATE dashboard_views SET last_viewed_at = now() - interval '11 minutes' WHERE dashboard_id = $1`, board.ID)
	if err := q.RecordDashboardView(w.a, dbsqlc.RecordDashboardViewParams{UserID: w.user, DashboardID: board.ID}); err != nil {
		t.Fatal(err)
	}
	if moved := lastViewed(); moved == nil || time.Since(*moved) > time.Minute {
		t.Errorf("last viewed after a later view = %v, want now", moved)
	}

	raw.Exec(t, `UPDATE dashboards SET last_viewed_at = now() - interval '3 days' WHERE id = $1`, board.ID)
	if err := q.RecordDashboardView(w.a, dbsqlc.RecordDashboardViewParams{UserID: w.user, DashboardID: board.ID}); err != nil {
		t.Fatal(err)
	}
	if kept := lastViewed(); kept == nil || time.Since(*kept) < 2*24*time.Hour {
		t.Errorf("a view inside the quiet minutes moved last viewed to %v, want it left alone", kept)
	}
	if err := q.RecordDashboardViewer(w.a, dbsqlc.RecordDashboardViewerParams{DashboardID: board.ID, UserID: w.user}); err != nil {
		t.Fatal(err)
	}
	if beat := lastViewed(); beat == nil || time.Since(*beat) > time.Minute {
		t.Errorf("a viewer report left last viewed at %v, want now", beat)
	}
	raw.Exec(t, `UPDATE dashboards SET last_viewed_at = now() - interval '5 minutes' WHERE id = $1`, board.ID)
	if err := q.RecordDashboardViewer(w.a, dbsqlc.RecordDashboardViewerParams{DashboardID: board.ID, UserID: w.user}); err != nil {
		t.Fatal(err)
	}
	if beat := lastViewed(); beat == nil || time.Since(*beat) < 4*time.Minute {
		t.Errorf("a viewer report within ten minutes rewrote the dashboard row, last viewed %v", beat)
	}

	tx, err := raw.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(t.Context(), `SELECT set_config('observebase.workspace_id', $1, true)`, w.aID); err != nil {
		t.Fatal(err)
	}
	var fromView, fromColumn time.Time
	if err := tx.QueryRowContext(t.Context(), `SELECT s.last_viewed_at, d.last_viewed_at FROM dashboard_health_status s JOIN dashboards d ON d.id = s.id WHERE s.id = $1`, board.ID.String()).Scan(&fromView, &fromColumn); err != nil {
		t.Fatal(err)
	}
	if !fromView.Equal(fromColumn) {
		t.Errorf("the health view reads last viewed %v, want the dashboard's %v", fromView, fromColumn)
	}
}

func TestAViewCountsOncePerUserAndDayAndOnlyAfterTenQuietMinutes(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	view := func() {
		t.Helper()
		if err := q.RecordDashboardView(w.a, dbsqlc.RecordDashboardViewParams{UserID: w.user, DashboardID: board.ID}); err != nil {
			t.Fatal(err)
		}
	}
	rows := func() (rows, views int) {
		t.Helper()
		return rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboard_views WHERE dashboard_id = $1`, board.ID),
			rawScalar[int](t, raw, `SELECT coalesce(sum(views), 0)::int FROM dashboard_views WHERE dashboard_id = $1`, board.ID)
	}
	view()
	view()
	if r, v := rows(); r != 1 || v != 1 {
		t.Errorf("two quick views leave %d rows and %d views, want 1 and 1", r, v)
	}
	raw.Exec(t, `UPDATE dashboard_views SET last_viewed_at = now() - interval '11 minutes' WHERE dashboard_id = $1`, board.ID)
	view()
	if r, v := rows(); r != 1 || v != 2 {
		t.Errorf("a view after 11 quiet minutes leaves %d rows and %d views, want 1 and 2", r, v)
	}
	if err := q.RecordDashboardViewer(w.a, dbsqlc.RecordDashboardViewerParams{DashboardID: board.ID, UserID: w.user}); err != nil {
		t.Fatal(err)
	}
	if r, v := rows(); r != 1 || v != 2 {
		t.Errorf("a viewer report leaves %d rows and %d views, want it to touch only the time", r, v)
	}
	viewers, err := q.ListDashboardViewers(w.a, dbsqlc.ListDashboardViewersParams{DashboardID: board.ID, WindowSeconds: 45})
	if err != nil || len(viewers) != 1 {
		t.Errorf("recent viewers = %d, %v, want 1", len(viewers), err)
	}
	raw.Exec(t, `UPDATE dashboard_views SET last_viewed_at = now() - interval '2 minutes' WHERE dashboard_id = $1`, board.ID)
	if viewers, err := q.ListDashboardViewers(w.a, dbsqlc.ListDashboardViewersParams{DashboardID: board.ID, WindowSeconds: 45}); err != nil || len(viewers) != 0 {
		t.Errorf("a user last seen 2 minutes ago is among %d recent viewers, %v", len(viewers), err)
	}
}

func TestPruningViewDaysKeepsEachUsersNewestRow(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	raw.Exec(t, `INSERT INTO dashboard_views (workspace_id, user_id, dashboard_id, day) VALUES ($1, $2, $3, current_date - 200), ($1, $2, $3, current_date - 150), ($1, $2, $3, current_date - 1)`, w.aID, w.user, board.ID)
	keptSince := pgtype.Date{Time: time.Now().AddDate(0, 0, -90), Valid: true}
	if n, err := q.PruneDashboardViewDays(w.a, keptSince); err != nil || n != 2 {
		t.Fatalf("pruned %d rows, %v, want the 2 older than 90 days", n, err)
	}
	raw.Exec(t, `DELETE FROM dashboard_views WHERE dashboard_id = $1 AND day = current_date - 1`, board.ID)
	raw.Exec(t, `INSERT INTO dashboard_views (workspace_id, user_id, dashboard_id, day) VALUES ($1, $2, $3, current_date - 120)`, w.aID, w.user, board.ID)
	if n, err := q.PruneDashboardViewDays(w.a, keptSince); err != nil || n != 0 {
		t.Errorf("pruned %d rows, %v, want a user's only row kept so the last viewed time survives", n, err)
	}
}
