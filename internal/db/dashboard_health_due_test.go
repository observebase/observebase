package db_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAHealthRecordIsDueByItsVersionItsIssuesAndItsAge(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	board := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	now := time.Now()
	due := func() bool {
		t.Helper()
		rows, err := q.DashboardsDueForHealth(w.a, dbsqlc.DashboardsDueForHealthParams{
			RunStarted:    pgtype.Timestamptz{Time: now.Add(time.Minute), Valid: true},
			CheckedBefore: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true},
			RowLimit:      10,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.ID == board.ID {
				return true
			}
		}
		return false
	}
	record := func(version int32, checkedAt time.Time, issues string) {
		t.Helper()
		if err := q.UpsertDashboardHealth(w.a, dbsqlc.UpsertDashboardHealthParams{DashboardID: board.ID, Version: version, CheckedAt: pgtype.Timestamptz{Time: checkedAt, Valid: true}, Issues: []byte(issues)}); err != nil {
			t.Fatal(err)
		}
	}
	if !due() {
		t.Error("a dashboard never checked is not due")
	}
	record(1, now, `[]`)
	if due() {
		t.Error("a dashboard checked now with no problems is due")
	}
	record(1, now, `[{"kind":"no_data"}]`)
	if due() {
		t.Error("a fresh no_data record is due")
	}
	record(1, now, `[{"kind":"query_failed"}]`)
	if !due() {
		t.Error("a fresh query_failed record is not due")
	}
	record(1, now.Add(-2*time.Hour), `[]`)
	if !due() {
		t.Error("a record older than the recheck age is not due")
	}
	record(0, now, `[]`)
	if !due() {
		t.Error("a record of an older version is not due")
	}
	raw.Exec(t, `DELETE FROM dashboards WHERE id = $1`, board.ID)
	record(1, now, `[]`)
}

func TestAHealthRecordIsStoredInTypedColumnsAndDueRowsComeOldestFirst(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	never := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Never")
	older := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Older")
	newer := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Newer")
	now := time.Now()
	for _, c := range []struct {
		id pgtype.UUID
		at time.Time
	}{{older.ID, now.Add(-3 * time.Hour)}, {newer.ID, now.Add(-2 * time.Hour)}} {
		if err := q.UpsertDashboardHealth(w.a, dbsqlc.UpsertDashboardHealthParams{DashboardID: c.id, Version: 1, CheckedAt: pgtype.Timestamptz{Time: c.at, Valid: true}, Skipped: "depends_on_viewer", Issues: []byte(`[{"kind":"no_data"}]`)}); err != nil {
			t.Fatal(err)
		}
	}
	var version int
	var checkedAt time.Time
	var skipped, issuesKind string
	if err := raw.SQLDB(t).QueryRowContext(t.Context(), `SELECT health_version, health_checked_at, health_skipped, health_issues->0->>'kind' FROM dashboards WHERE id = $1`, older.ID.String()).Scan(&version, &checkedAt, &skipped, &issuesKind); err != nil {
		t.Fatal(err)
	}
	if version != 1 || skipped != "depends_on_viewer" || issuesKind != "no_data" || !checkedAt.Equal(now.Add(-3*time.Hour).Truncate(time.Microsecond)) {
		t.Errorf("stored health = %d %v %q %q", version, checkedAt, skipped, issuesKind)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboards WHERE id = $1 AND health_version IS NULL AND health_checked_at IS NULL AND health_skipped = '' AND health_issues = '[]'`, never.ID); n != 1 {
		t.Error("a dashboard never checked does not hold an empty health record")
	}
	rows, err := q.DashboardsDueForHealth(w.a, dbsqlc.DashboardsDueForHealthParams{
		RunStarted:    pgtype.Timestamptz{Time: now, Valid: true},
		CheckedBefore: pgtype.Timestamptz{Time: now.Add(-150 * time.Minute), Valid: true},
		RowLimit:      10,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []pgtype.UUID
	for _, r := range rows {
		got = append(got, r.ID)
	}
	if want := []pgtype.UUID{never.ID, older.ID}; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("due rows = %v, want the unchecked dashboard then the older check", got)
	}
	if _, err := raw.SQLDB(t).ExecContext(t.Context(), `UPDATE dashboards SET health_version = 1 WHERE id = $1`, never.ID.String()); err == nil {
		t.Error("a health version without a checked time is accepted")
	}
}
