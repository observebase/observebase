package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestOwnerBatchesRunUntilABatchComesBackShortAndSumTheRows(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email) VALUES ('test', 'ada', 'ada@example.com') RETURNING id::text`)
	for range 3 {
		raw.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256(gen_random_uuid()::text::bytea), $1, now() - interval '1 hour')`, user)
	}
	raw.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256(gen_random_uuid()::text::bytea), $1, now() + interval '1 hour')`, user)

	removed, err := raw.InOwnerBatches(t.Context(), 2, func(q *dbsqlc.Queries) (int64, error) {
		return q.PruneExpiredSessions(t.Context())
	})
	if err != nil || removed != 3 {
		t.Fatalf("removed %d, %v, want 3", removed, err)
	}
	if left := rawScalar[int](t, raw, `SELECT count(*) FROM sessions`); left != 1 {
		t.Errorf("%d sessions left, want the live one", left)
	}
}

func TestOwnerBatchesKeepGoingWhileABatchIsFullAndStopOnAnError(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	sizes := []int64{5, 5, 2}
	calls := 0
	total, err := raw.InOwnerBatches(t.Context(), 5, func(*dbsqlc.Queries) (int64, error) {
		calls++
		return sizes[calls-1], nil
	})
	if err != nil || total != 12 || calls != 3 {
		t.Fatalf("total %d in %d calls, %v, want 12 in 3", total, calls, err)
	}

	boom := errors.New("boom")
	calls = 0
	total, err = raw.InOwnerBatches(t.Context(), 5, func(*dbsqlc.Queries) (int64, error) {
		calls++
		if calls == 2 {
			return 0, boom
		}
		return 5, nil
	})
	if !errors.Is(err, boom) || total != 5 {
		t.Errorf("total %d, %v, want 5 and boom", total, err)
	}
}

func TestOwnerBatchesDoNothingWhenTheirContextIsAlreadyCanceled(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls := 0
	total, err := raw.InOwnerBatches(ctx, 5, func(*dbsqlc.Queries) (int64, error) {
		calls++
		return 5, nil
	})
	if !errors.Is(err, context.Canceled) || total != 0 || calls != 0 {
		t.Errorf("total %d in %d calls, %v, want nothing and context.Canceled", total, calls, err)
	}
}

func TestWorkspaceTablesListsEveryTableWithAWorkspaceChildrenBeforeParents(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	tables, err := raw.WorkspaceTables(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"folders", "dashboards", "runs"} {
		if !slices.Contains(tables, want) {
			t.Errorf("%s is missing from %v", want, tables)
		}
	}
	for _, shared := range []string{"users", "workspaces", "sessions"} {
		if slices.Contains(tables, shared) {
			t.Errorf("%s has no workspace and must not be listed", shared)
		}
	}
	if slices.Index(tables, "dashboards") > slices.Index(tables, "folders") {
		t.Errorf("dashboards must come before the folders they restrict: %v", tables)
	}
	seen := map[string]bool{}
	for _, table := range tables {
		if seen[table] {
			t.Errorf("%s is listed twice", table)
		}
		seen[table] = true
	}
}

func TestDeletingWorkspaceRowsRemovesOnlyThatWorkspacesRowsUpToTheLimit(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	a, b := rawScalar[string](t, raw, `INSERT INTO workspaces (id, slug, name) VALUES (gen_random_uuid(), 'rows-a', 'a') RETURNING id::text`), rawScalar[string](t, raw, `INSERT INTO workspaces (id, slug, name) VALUES (gen_random_uuid(), 'rows-b', 'b') RETURNING id::text`)
	for _, w := range []string{a, a, a, b} {
		raw.Exec(t, `INSERT INTO folders (workspace_id, title) VALUES ($1, gen_random_uuid()::text)`, w)
	}
	n, err := raw.DeleteWorkspaceRows(t.Context(), "folders", uuid.MustParse(a), 2)
	if err != nil || n != 2 {
		t.Fatalf("deleted %d, %v, want 2", n, err)
	}
	n, err = raw.DeleteWorkspaceRows(t.Context(), "folders", uuid.MustParse(a), 2)
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, %v, want 1", n, err)
	}
	if left := rawScalar[int](t, raw, `SELECT count(*) FROM folders WHERE workspace_id = $1`, b); left != 1 {
		t.Errorf("%d rows of the other workspace left, want 1", left)
	}
}

func TestErrorsNameTheStepAndTheMigrationSetThatFailed(t *testing.T) {
	t.Parallel()
	cause := errors.New("denied")
	app := &db.AppRoleError{Step: "create the role", Err: cause}
	if got := app.Error(); got != "create the role: denied" || !errors.Is(app, cause) {
		t.Errorf("AppRoleError = %q, wraps cause %v", got, errors.Is(app, cause))
	}
	set := &db.SetMigrationError{Prefix: "ee_", Err: cause}
	if got := set.Error(); got != `apply the migrations of the set "ee_": denied` || !errors.Is(set, cause) {
		t.Errorf("SetMigrationError = %q, wraps cause %v", got, errors.Is(set, cause))
	}
}

func TestATransactionReadsRowsFromItsFirstAndFollowingStatements(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "")
	ctx, _ := inWorkspace(t, raw)
	var first, second int
	err := d.InTx(ctx, func(q *dbsqlc.Queries) error {
		folder, err := q.CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: "listed"})
		if err != nil {
			return err
		}
		ids := []pgtype.UUID{folder.ID}
		rows, err := q.ListFolderDetails(ctx, ids)
		if err != nil {
			return err
		}
		first = len(rows)
		rows, err = q.ListFolderDetails(ctx, ids)
		second = len(rows)
		return err
	})
	if err != nil || first != 1 || second != 1 {
		t.Fatalf("rows %d and %d, %v, want 1 and 1", first, second, err)
	}

	err = d.InTx(ctx, func(q *dbsqlc.Queries) error {
		rows, err := q.ListFolderDetails(ctx, nil)
		if len(rows) != 0 {
			t.Errorf("first statement of a transaction read %d rows, want 0", len(rows))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
