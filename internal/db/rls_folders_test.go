package db_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func folderIn(ctx context.Context, t *testing.T, q *dbsqlc.Queries, title string) dbsqlc.Folder {
	t.Helper()
	row, err := q.CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: title})
	if err != nil {
		t.Fatalf("create folder %s: %v", title, err)
	}
	return row
}

func savedSearchIn(ctx context.Context, d *db.DB, folder, creator pgtype.UUID) error {
	_, err := db.ScopedPool(d).Exec(ctx, `INSERT INTO saved_searches (kind, title, datasource_uid, query, time_from, time_to, folder_id, created_by_kind, created_by_id, created_by_name)
		VALUES ('logs', 'Errors', 'logs', '{}', 'now-1h', 'now', $1, 'user', $2, 'Ada')`, folder, creator)
	return err
}

func TestFoldersOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()

	opsA := folderIn(w.a, t, q, "Ops")
	opsB := folderIn(w.b, t, q, "Ops")
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM folders WHERE id = $1`, opsB.ID); got != w.bID {
		t.Errorf("a folder created in workspace B landed in %s", got)
	}
	if _, err := q.CreateFolder(w.b, dbsqlc.CreateFolderParams{Title: "ops"}); sqlState(err) != "23505" {
		t.Errorf("a title repeated inside one workspace = %v, want a unique violation", err)
	}
	if id, err := q.FolderByTitle(w.a, "ops"); err != nil || id != opsA.ID {
		t.Errorf("workspace A finds title ops as %v, %v, want its own", id, err)
	}
	if _, err := q.GetFolder(w.a, opsB.ID); err == nil {
		t.Error("workspace A reads workspace B's folder")
	}
	if n := w.countIn(w.b, t, `SELECT count(*) FROM folders WHERE general`); n != 0 {
		t.Errorf("workspace B sees %d General folders before one is made for it", n)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM folders WHERE general`); n != 1 {
		t.Errorf("workspace A sees %d General folders, want 1", n)
	}
	general := func(ctx context.Context) error {
		_, err := db.ScopedPool(raw.DB).Exec(ctx, `INSERT INTO folders (title, general) VALUES ('General', true)`)
		return err
	}
	if err := general(w.a); sqlState(err) != "23505" {
		t.Errorf("a second General folder in workspace A = %v, want a unique violation", err)
	}
	if err := general(w.b); err != nil {
		t.Errorf("workspace B makes its General folder: %v", err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM folders WHERE id = general_folder_id()`); got != workspace.DefaultID {
		t.Errorf("general_folder_id() on the owner path picked the General of %s, want the default workspace's", got)
	}
	var inB string
	if err := db.ScopedPool(raw.DB).QueryRow(w.b, `SELECT workspace_id::text FROM folders WHERE id = general_folder_id()`).Scan(&inB); err != nil || inB != w.bID {
		t.Errorf("general_folder_id() in workspace B = %q, %v, want B's own", inB, err)
	}
}

func TestEachUserHasOnePersonalFolderForEachWorkspaceTheyBelongTo(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	pool := db.ScopedPool(raw.DB)
	personal := func(ctx context.Context) error {
		_, err := pool.Exec(ctx, `INSERT INTO folders (title, personal, owner_id, created_by_kind, created_by_id, created_by_name) VALUES ('My Dashboards', true, $1, 'user', $1, 'Ada')`, w.user)
		return err
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM folders WHERE owner_id = $1`, w.user); got != w.aID {
		t.Errorf("a user who joined the first workspace got their personal folder in %s", got)
	}
	if err := personal(w.a); sqlState(err) != "23505" {
		t.Errorf("a second personal folder in workspace A = %v, want a unique violation", err)
	}
	if err := personal(w.b); err != nil {
		t.Errorf("the same user's personal folder in workspace B: %v", err)
	}

	alone := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups) VALUES ('test', 'bo', 'bo@example.com', 'Bo', '{}') RETURNING id::text`)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM folders WHERE owner_id = $1`, alone); n != 0 {
		t.Errorf("a user who belongs to no workspace has %d personal folders", n)
	}
	if _, err := pool.Exec(w.b, `INSERT INTO workspace_members (user_id, role) VALUES ($1, 'editor')`, alone); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM folders WHERE owner_id = $1`, alone); got != w.bID {
		t.Errorf("a user who joined workspace B got their personal folder in %s", got)
	}
	if _, err := pool.Exec(w.b, `UPDATE workspace_members SET role = 'viewer' WHERE user_id = $1`, alone); err != nil {
		t.Fatal(err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM folders WHERE owner_id = $1`, alone); n != 1 {
		t.Errorf("a user has %d personal folders after a role change, want 1", n)
	}
}

func TestFolderPermissionsAndSavedSearchesFollowTheirFolderWithinOneWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	opsB := folderIn(w.b, t, q, "Ops")
	grant := func(ctx context.Context) error {
		return q.InsertFolderPermission(ctx, dbsqlc.InsertFolderPermissionParams{FolderID: opsB.ID, UserID: w.user, Level: "view"})
	}

	if err := grant(w.a); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A granting on workspace B's folder = %v, want a foreign key refusal", err)
	}
	if err := grant(w.b); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM folder_permissions WHERE folder_id = $1`, opsB.ID); got != w.bID {
		t.Errorf("a grant made in workspace B landed in %s", got)
	}
	if err := savedSearchIn(w.a, raw.DB, opsB.ID, w.user); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A saving a search into workspace B's folder = %v, want a foreign key refusal", err)
	}
	if err := savedSearchIn(w.b, raw.DB, opsB.ID, w.user); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM saved_searches WHERE folder_id = $1`, opsB.ID); got != w.bID {
		t.Errorf("a saved search made in workspace B landed in %s", got)
	}
	if n, err := q.DeleteFolderIfEmpty(w.b, opsB.ID); err != nil || n != 0 {
		t.Errorf("a folder holding a saved search was deleted: %d, %v", n, err)
	}
	raw.Exec(t, `DELETE FROM saved_searches WHERE folder_id = $1`, opsB.ID)
	raw.Exec(t, `DELETE FROM folders WHERE id = $1`, opsB.ID)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM folder_permissions WHERE folder_id = $1`, opsB.ID); n != 0 {
		t.Errorf("deleting a folder left %d grants", n)
	}
}

func TestRemovingAUserClearsTheirPersonalFoldersInEveryWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	pool := db.ScopedPool(raw.DB)
	user := pgUUID(t, rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name, groups, deactivated_at) VALUES ('test', 'dee', 'dee@example.com', 'Dee', '{}', now()) RETURNING id::text`))
	raw.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, w.aID, user)
	if _, err := pool.Exec(w.b, `INSERT INTO folders (title, personal, owner_id, created_by_kind, created_by_id, created_by_name) VALUES ('My Dashboards', true, $1, 'user', $1, 'Dee')`, user); err != nil {
		t.Fatal(err)
	}
	for _, in := range []struct {
		ctx context.Context
		id  string
	}{{w.a, w.aID}, {w.b, w.bID}} {
		folder := rawScalar[string](t, raw, `SELECT id::text FROM folders WHERE owner_id = $1 AND workspace_id = $2`, user, in.id)
		if err := savedSearchIn(in.ctx, raw.DB, pgUUID(t, folder), user); err != nil {
			t.Fatal(err)
		}
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM saved_searches WHERE created_by_id = $1`, user); n != 2 {
		t.Fatalf("seeded %d saved searches, want one in each workspace", n)
	}

	if _, err := raw.Queries().RemoveDeactivatedUser(w.a, user); sqlState(err) != "23001" {
		t.Errorf("removing the user through one workspace's statement = %v, want the other workspace's contents to refuse it", err)
	}
	err := raw.InOwnerTx(w.a, func(q *dbsqlc.Queries) error {
		_, err := q.RemoveDeactivatedUser(w.a, user)
		return err
	})
	if err != nil {
		t.Fatalf("removing the user on the owner path: %v", err)
	}
	for _, table := range []string{"folders WHERE owner_id", "saved_searches WHERE created_by_id"} {
		if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM `+table+` = $1`, user); n != 0 {
			t.Errorf("%s: %d rows survive the removal", table, n)
		}
	}
}
