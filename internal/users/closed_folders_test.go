package users

import (
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/workspace"
)

func TestRemovingTheOnlyUserAFolderListsLeavesItToAdminsInEveryWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat, sam := e.user("pat", auth.RoleEditor), e.user("sam", auth.RoleEditor)
	home, payments := workspace.Default().ID, dbtest.AddWorkspace(t, e.d, "payments")
	grant := func(ws any, title, column, to string) {
		e.d.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ($1, $2) ON CONFLICT DO NOTHING`, ws, title)
		e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, `+column+`, level) SELECT workspace_id, id, $3, 'edit' FROM folders WHERE workspace_id = $1 AND title = $2`, ws, title, to)
	}
	grant(home, "Only pat", "user_id", pat.ID)
	grant(payments, "Only pat there", "user_id", pat.ID)
	grant(home, "Pat and sam", "user_id", pat.ID)
	grant(home, "Pat and sam", "user_id", sam.ID)
	grant(home, "Pat and a team", "user_id", pat.ID)
	grant(home, "Pat and a team", "group_name", "sre")
	e.d.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ($1, 'Open')`, home)

	e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", "")
	if code, _ := e.do(root, http.MethodDelete, "/api/v1/users/"+pat.ID, ""); code != http.StatusNoContent {
		t.Fatalf("remove = %d", code)
	}

	if got := e.one(`SELECT string_agg(title, ', ' ORDER BY title) FROM folders WHERE admins_only`); got != "Only pat, Only pat there" {
		t.Errorf("folders only Admins can read = %q", got)
	}
	if got := e.one(`SELECT string_agg(f.title, ', ' ORDER BY f.title) FROM folders f WHERE NOT f.general AND NOT f.personal AND NOT f.admins_only AND NOT EXISTS (SELECT 1 FROM folder_permissions p WHERE p.folder_id = f.id)`); got != "Open" {
		t.Errorf("folders open to everyone = %q, want only the one that was open before", got)
	}
	recorded := `SELECT coalesce(string_agg(concat(target_name, ' ', data->'removed'->0->>'name', ' ', data->>'admins_only_before', '>', data->>'admins_only', ' ', data->>'count_after'), ','), '') FROM audit_events WHERE action = 'folder.permissions_change' AND workspace_id = $1`
	if got := e.one(recorded, home); got != "Only pat pat false>true 0" {
		t.Errorf("recorded at home = %q", got)
	}
	if got := e.one(recorded, payments); got != "Only pat there pat false>true 0" {
		t.Errorf("recorded in the other workspace = %q", got)
	}
}

func TestRemovingBothUsersAFolderListsAtTheSameTimeLeavesItToAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pat, sam := e.user("pat", auth.RoleEditor), e.user("sam", auth.RoleEditor)
	folder := e.one(`INSERT INTO folders (workspace_id, title) VALUES ($1, 'Pat and sam') RETURNING id::text`, workspace.Default().ID)
	remove := func(p auth.Principal, beforeCommit func()) error {
		return e.d.InOwnerTx(t.Context(), func(q *dbsqlc.Queries) error {
			var id pgtype.UUID
			if err := id.Scan(p.ID); err != nil {
				return err
			}
			if err := folders.CloseListingOnly(t.Context(), q, id); err != nil {
				return err
			}
			if _, err := q.RemoveDeactivatedUser(t.Context(), id); err != nil {
				return err
			}
			beforeCommit()
			return nil
		})
	}
	for _, p := range []auth.Principal{pat, sam} {
		e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, p.ID)
		e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ($1, $2, $3, 'edit')`, workspace.Default().ID, folder, p.ID)
	}
	second := make(chan error, 1)
	if err := remove(pat, func() {
		go func() { second <- remove(sam, func() {}) }()
		select {
		case err := <-second:
			t.Errorf("the second removal ended (%v) while the first still held the folder", err)
			second <- err
		case <-time.After(300 * time.Millisecond):
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT admins_only::text FROM folders WHERE id = $1`, folder); got != "true" {
		t.Error("the folder is open to everyone after both users it listed were removed at the same time")
	}
}
