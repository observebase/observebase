package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func dashboardIn(ctx context.Context, t *testing.T, q *dbsqlc.Queries, folder, by pgtype.UUID, title string) dbsqlc.Dashboard {
	t.Helper()
	row, err := q.CreateDashboard(ctx, dbsqlc.CreateDashboardParams{Title: title, CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada", CreatedVia: "direct", Tags: []string{}, FolderID: folder})
	if err != nil {
		t.Fatalf("create dashboard %s: %v", title, err)
	}
	if _, err := q.InsertDashboardVersion(ctx, dbsqlc.InsertDashboardVersionParams{DashboardID: row.ID, Version: 1, Spec: []byte(`{}`), Summary: "first", AuthorKind: "user", AuthorID: by, AuthorName: "Ada"}); err != nil {
		t.Fatalf("version of %s: %v", title, err)
	}
	return row
}

func importOf(ctx context.Context, q *dbsqlc.Queries, dashboard, by pgtype.UUID, uid string) error {
	_, err := q.InsertImport(ctx, dbsqlc.InsertImportParams{
		DashboardID: dashboard, Version: 1, Source: "grafana", ImporterVersion: 1,
		Mapping: []byte("{}"), Summary: []byte("{}"), Datasources: []byte("[]"), Report: []byte("{}"),
		Title: "Imported", CreatedByKind: "user", CreatedByID: by, CreatedByName: "Ada", GrafanaUid: uid,
	})
	return err
}

func TestDashboardsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	opsA := folderIn(w.a, t, q, "Ops")
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	opsB := folderIn(w.b, t, q, "Ops")

	cpuA := dashboardIn(w.a, t, q, opsA.ID, w.user, "CPU")
	cpuB := dashboardIn(w.b, t, q, opsB.ID, w.user, "CPU")
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM dashboards WHERE id = $1`, cpuB.ID); got != w.bID {
		t.Errorf("a dashboard created in workspace B landed in %s", got)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM dashboard_versions WHERE dashboard_id = $1`, cpuB.ID); got != w.bID {
		t.Errorf("a version saved in workspace B landed in %s", got)
	}
	if _, err := q.GetDashboard(w.a, cpuB.ID); err == nil {
		t.Error("workspace A reads workspace B's dashboard")
	}
	if _, err := q.GetDashboard(w.a, cpuA.ID); err != nil {
		t.Errorf("workspace A reads its own dashboard: %v", err)
	}
	if n, err := q.DeleteDashboard(w.a, cpuB.ID); err != nil || n != 0 {
		t.Errorf("workspace A deleted %d of workspace B's dashboards, %v", n, err)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM dashboards`); n != 1 {
		t.Errorf("workspace A sees %d dashboards, want its own 1", n)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM dashboard_health_status`); n != 1 {
		t.Errorf("workspace A's health view lists %d dashboards, want its own 1", n)
	}

	if _, err := q.CreateDashboard(w.a, dbsqlc.CreateDashboardParams{Title: "Stray", CreatedByKind: "user", CreatedByID: w.user, CreatedByName: "Ada", CreatedVia: "direct", Tags: []string{}, FolderID: opsB.ID}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a dashboard of workspace A in workspace B's folder = %v, want a foreign key refusal", err)
	}
	if _, err := q.InsertDashboardVersion(w.a, dbsqlc.InsertDashboardVersionParams{DashboardID: cpuB.ID, Version: 2, Spec: []byte(`{}`), Summary: "stray", AuthorKind: "user", AuthorID: w.user, AuthorName: "Ada"}); sqlState(err) != foreignKeyViolation {
		t.Errorf("a version from workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if _, err := q.InsertAnnotation(w.a, dbsqlc.InsertAnnotationParams{DashboardID: cpuB.ID, TimeFrom: now, Text: "stray", Tags: []string{}}); sqlState(err) != foreignKeyViolation {
		t.Errorf("an annotation from workspace A on workspace B's dashboard = %v, want a foreign key refusal", err)
	}
	if found, err := q.StarDashboard(w.a, dbsqlc.StarDashboardParams{UserID: w.user, DashboardID: cpuB.ID}); err != nil || found {
		t.Errorf("a star from workspace A on workspace B's dashboard = %v, %v, want none found", found, err)
	}
	if err := importOf(w.a, q, cpuB.ID, w.user, "stray"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("an import from workspace A on workspace B's dashboard = %v, want no row to record it on", err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM dashboards WHERE id = $1 AND import IS NOT NULL`, cpuB.ID); n != 0 {
		t.Errorf("workspace B's dashboard carries an import written from workspace A")
	}

	annotation, err := q.InsertAnnotation(w.b, dbsqlc.InsertAnnotationParams{DashboardID: cpuB.ID, TimeFrom: now, Text: "deploy", Tags: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM annotations WHERE id = $1`, annotation.ID); got != w.bID {
		t.Errorf("an annotation made in workspace B landed in %s", got)
	}
	if _, err := q.GetAnnotation(w.a, annotation.ID); err == nil {
		t.Error("workspace A reads workspace B's annotation")
	}
	if found, err := q.StarDashboard(w.b, dbsqlc.StarDashboardParams{UserID: w.user, DashboardID: cpuB.ID}); err != nil || !found {
		t.Errorf("workspace B stars its own dashboard: %v, %v", found, err)
	}

	if _, err := q.DeleteDashboard(w.b, cpuB.ID); err != nil {
		t.Fatal(err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM user_bookmarks WHERE kind = 'star' AND workspace_id = $1`, w.bID); n != 0 {
		t.Errorf("deleting the dashboard left %d stars", n)
	}
	for _, table := range []string{"dashboard_versions", "annotations"} {
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM `+table+` WHERE workspace_id = $1`, w.bID); n != 0 {
			t.Errorf("deleting the dashboard left %d rows in %s", n, table)
		}
	}
}

func TestEachWorkspaceKeepsItsOwnImportsProvisioningAndStarterImport(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	boardA := dashboardIn(w.a, t, q, pgtype.UUID{}, w.user, "Board")
	opsB := folderIn(w.b, t, q, "Ops")
	boardB := dashboardIn(w.b, t, q, opsB.ID, w.user, "Board")

	for _, in := range []struct {
		ctx   context.Context
		board pgtype.UUID
	}{{w.a, boardA.ID}, {w.b, boardB.ID}} {
		if err := importOf(in.ctx, q, in.board, w.user, "same-uid"); err != nil {
			t.Fatalf("the same Grafana uid in a second workspace: %v", err)
		}
		if err := q.UpsertAppliedDashboard(in.ctx, dbsqlc.UpsertAppliedDashboardParams{Path: "a.json", DashboardID: in.board, ContentSha256: pgtype.Text{String: "one", Valid: true}, AppliedByID: w.user}); err != nil {
			t.Fatalf("the same applied path in a second workspace: %v", err)
		}
		if err := q.UpsertProvisionedDashboard(in.ctx, dbsqlc.UpsertProvisionedDashboardParams{Path: "a.json", DashboardID: in.board, ContentSha256: pgtype.Text{String: "one", Valid: true}, FolderTitle: pgtype.Text{String: "Ops", Valid: true}}); err != nil {
			t.Fatalf("the same provisioned path in a second workspace: %v", err)
		}
		if err := q.UpsertProvisionError(in.ctx, dbsqlc.UpsertProvisionErrorParams{Path: "bad.json", Message: "one"}); err != nil {
			t.Fatalf("the same failing path in a second workspace: %v", err)
		}
		if err := q.AddStarterImportKey(in.ctx, dbsqlc.AddStarterImportKeyParams{Key: "starter_import", Value: `{"folder_id": "` + in.board.String() + `", "keys": []}`}); err != nil {
			t.Fatalf("the same starter import key in a second workspace: %v", err)
		}
	}
	if err := importOf(w.a, q, boardA.ID, w.user, "other-uid"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a second import of one dashboard in a workspace = %v, want it refused", err)
	}

	if err := q.UpsertProvisionedDashboard(w.b, dbsqlc.UpsertProvisionedDashboardParams{Path: "a.json", DashboardID: boardB.ID, ContentSha256: pgtype.Text{String: "two", Valid: true}, FolderTitle: pgtype.Text{String: "Ops", Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertProvisionError(w.b, dbsqlc.UpsertProvisionErrorParams{Path: "bad.json", Message: "two"}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertAppliedDashboard(w.b, dbsqlc.UpsertAppliedDashboardParams{Path: "a.json", DashboardID: boardB.ID, ContentSha256: pgtype.Text{String: "two", Valid: true}, AppliedByID: w.user}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"provisioned", "applied"} {
		if got := rawScalar[string](t, raw, `SELECT content_sha256 FROM provisioned_files WHERE kind = $1 AND workspace_id = $2`, kind, w.aID); got != "one" {
			t.Errorf("an upsert in workspace B changed workspace A's %s row to %s", kind, got)
		}
		if got := rawScalar[string](t, raw, `SELECT content_sha256 FROM provisioned_files WHERE kind = $1 AND workspace_id = $2`, kind, w.bID); got != "two" {
			t.Errorf("workspace B's %s row = %s, want its own upsert", kind, got)
		}
	}
	if got := rawScalar[string](t, raw, `SELECT last_error FROM provisioned_files WHERE kind = 'error' AND workspace_id = $1`, w.aID); got != "one" {
		t.Errorf("an upsert in workspace B changed workspace A's provision error to %s", got)
	}
	for _, in := range []struct {
		id    string
		board pgtype.UUID
	}{{w.aID, boardA.ID}, {w.bID, boardB.ID}} {
		if got := rawScalar[string](t, raw, `SELECT value FROM workspace_settings WHERE key = 'starter_import' AND workspace_id = $1`, in.id); got != `{"folder_id": "`+in.board.String()+`", "keys": []}` {
			t.Errorf("workspace %s's starter import = %s, want its own", in.id, got)
		}
	}
	if got, err := q.DashboardByGrafanaUID(w.b, "same-uid"); err != nil || got.DashboardID != boardB.ID {
		t.Errorf("workspace B finds uid same-uid on %v, %v, want its own dashboard", got.DashboardID, err)
	}
	if errs, err := q.ListProvisionErrors(w.a); err != nil || len(errs) != 1 || errs[0].Message != "one" {
		t.Errorf("workspace A lists provision errors %v, %v, want only its own", errs, err)
	}
	if rows, err := q.ListProvisionedDashboards(w.b); err != nil || len(rows) != 1 || rows[0].DashboardID != boardB.ID {
		t.Errorf("workspace B lists provisioned dashboards %v, %v, want only its own", rows, err)
	}
	laterB := dashboardIn(w.b, t, q, opsB.ID, w.user, "Later")
	if err := q.UpsertAppliedDashboard(w.a, dbsqlc.UpsertAppliedDashboardParams{Path: "b.json", DashboardID: laterB.ID, ContentSha256: pgtype.Text{String: "x", Valid: true}, AppliedByID: w.user}); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A applying a file to workspace B's dashboard = %v, want a foreign key refusal", err)
	}
}
