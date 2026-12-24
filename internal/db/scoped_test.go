package db_test

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

const currentWorkspace = `SELECT coalesce(current_setting('observebase.workspace_id', true), '')`

var execModes = []string{"", "cache_describe", "describe_exec", "exec", "simple_protocol"}

func oneConnection(t *testing.T, mode string) (*dbtest.Database, *db.DB) {
	t.Helper()
	d := dbtest.New(t)
	u, err := url.Parse(d.URL())
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("pool_max_conns", "1")
	if mode != "" {
		q.Set("default_query_exec_mode", mode)
	}
	u.RawQuery = q.Encode()
	scoped := open(t, db.Config{URL: u.String(), DirectURL: d.URL()})
	if err := scoped.EnsureAppRole(t.Context()); err != nil {
		t.Fatal(err)
	}
	return d, scoped
}

func inWorkspace(t *testing.T, raw *dbtest.Database) (context.Context, string) {
	t.Helper()
	w := workspace.Workspace{ID: uuid.New()}
	raw.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'scoped')`, w.ID, "s-"+w.ID.String())
	return workspace.With(t.Context(), w), w.ID.String()
}

func settingOnTheConnection(t *testing.T, d *db.DB) string {
	t.Helper()
	var got string
	if err := db.BarePool(d).QueryRow(t.Context(), currentWorkspace).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func addSeenWorkspace(t *testing.T, d *dbtest.Database) {
	t.Helper()
	d.Exec(t, `ALTER TABLE folders ADD COLUMN seen_workspace text DEFAULT current_setting('observebase.workspace_id', true)`)
}

func seenWorkspaces(t *testing.T, d *dbtest.Database) map[string]string {
	t.Helper()
	rows, err := d.SQLDB(t).QueryContext(t.Context(), `SELECT title, coalesce(seen_workspace, '') FROM folders WHERE title LIKE 'ws-%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]string{}
	for rows.Next() {
		var title, w string
		if err := rows.Scan(&title, &w); err != nil {
			t.Fatal(err)
		}
		seen[title] = w
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return seen
}

func TestEveryStatementRunsInTheWorkspaceOfItsContextAndLeavesNoSettingBehind(t *testing.T) {
	t.Parallel()
	for _, mode := range execModes {
		t.Run("mode="+mode, func(t *testing.T) {
			t.Parallel()
			raw, d := oneConnection(t, mode)
			addSeenWorkspace(t, raw)
			scoped := db.ScopedPool(d)

			first, firstID := inWorkspace(t, raw)
			var got string
			if err := scoped.QueryRow(first, currentWorkspace).Scan(&got); err != nil || got != firstID {
				t.Fatalf("QueryRow saw %q, %v, want %s", got, err, firstID)
			}
			if leaked := settingOnTheConnection(t, d); leaked != "" {
				t.Fatalf("the connection kept %q after the statement", leaked)
			}

			second, secondID := inWorkspace(t, raw)
			rows, err := scoped.Query(second, currentWorkspace+` FROM generate_series(1, 3)`)
			if err != nil {
				t.Fatal(err)
			}
			seen, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil || len(seen) != 3 || seen[0] != secondID || seen[2] != secondID {
				t.Fatalf("Query saw %v, %v, want three rows of %s", seen, err, secondID)
			}

			third, thirdID := inWorkspace(t, raw)
			tag, err := scoped.Exec(third, `INSERT INTO folders (title) VALUES ('ws-exec')`)
			if err != nil || tag.RowsAffected() != 1 {
				t.Fatalf("Exec = %v, %v", tag, err)
			}
			if _, err := d.Queries().CreateFolder(first, dbsqlc.CreateFolderParams{Title: "ws-queries"}); err != nil {
				t.Fatal(err)
			}
			if got := seenWorkspaces(t, raw); got["ws-exec"] != thirdID || got["ws-queries"] != firstID {
				t.Errorf("rows were written in %v, want ws-exec in %s and ws-queries in %s", got, thirdID, firstID)
			}
			if leaked := settingOnTheConnection(t, d); leaked != "" {
				t.Errorf("the connection kept %q", leaked)
			}
		})
	}
}

func TestScopedResultsAreReadWholeOrClosedEarlyAndFreeTheConnection(t *testing.T) {
	t.Parallel()
	for _, mode := range execModes {
		t.Run("mode="+mode, func(t *testing.T) {
			t.Parallel()
			raw, d := oneConnection(t, mode)
			scoped := db.ScopedPool(d)
			ctx, _ := inWorkspace(t, raw)

			rows, err := scoped.Query(ctx, `SELECT g FROM generate_series(1, 1000) g`)
			if err != nil {
				t.Fatal(err)
			}
			numbers, err := pgx.CollectRows(rows, pgx.RowTo[int32])
			if err != nil || len(numbers) != 1000 || numbers[999] != 1000 {
				t.Fatalf("read %d rows, %v", len(numbers), err)
			}

			rows, err = scoped.Query(ctx, `SELECT g FROM generate_series(1, 1000) g`)
			if err != nil {
				t.Fatal(err)
			}
			if !rows.Next() {
				t.Fatalf("no first row: %v", rows.Err())
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				t.Fatalf("closing early = %v", err)
			}

			var n int
			if err := scoped.QueryRow(ctx, `SELECT 1 WHERE false`).Scan(&n); !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("an empty QueryRow = %v, want no rows", err)
			}
			if err := scoped.QueryRow(ctx, `SELECT 7`).Scan(&n); err != nil || n != 7 {
				t.Fatalf("the single connection is still held: %d, %v", n, err)
			}
		})
	}
}

func TestScopedStatementsFailWithThePostgresErrorTheyFailedWith(t *testing.T) {
	t.Parallel()
	for _, mode := range execModes {
		t.Run("mode="+mode, func(t *testing.T) {
			t.Parallel()
			raw, d := oneConnection(t, mode)
			scoped := db.ScopedPool(d)
			ctx, _ := inWorkspace(t, raw)
			if _, err := d.Queries().CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: "ws-twice"}); err != nil {
				t.Fatal(err)
			}

			_, err := d.Queries().CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: "ws-twice"})
			if db.ViolatedUnique(err) == "" {
				t.Errorf("a duplicate through QueryRow = %v, want a unique violation", err)
			}
			_, err = scoped.Exec(ctx, `INSERT INTO folders (title) VALUES ('ws-twice')`)
			if db.ViolatedUnique(err) == "" {
				t.Errorf("a duplicate through Exec = %v, want a unique violation", err)
			}
			var pgErr *pgconn.PgError
			rows, err := scoped.Query(ctx, `SELECT 1 / (g - 2) FROM generate_series(1, 3) g`)
			if err == nil {
				for rows.Next() {
				}
				err = rows.Err()
				rows.Close()
			}
			if !errors.As(err, &pgErr) || pgErr.Code != "22012" {
				t.Errorf("a failing row through Query = %v, want division_by_zero", err)
			}
			_, err = scoped.Exec(ctx, `SELECT no_such_column`)
			if !errors.As(err, &pgErr) || pgErr.Code != "42703" {
				t.Errorf("a bad statement = %v, want undefined_column", err)
			}
			var n int
			if err := scoped.QueryRow(ctx, `SELECT 1`).Scan(&n); err != nil {
				t.Fatalf("the connection is unusable after the errors: %v", err)
			}
		})
	}
}

func TestATransactionRunsInItsWorkspaceThroughoutAndAroundSavepoints(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"", "simple_protocol"} {
		t.Run("mode="+mode, func(t *testing.T) {
			t.Parallel()
			raw, d := oneConnection(t, mode)
			addSeenWorkspace(t, raw)
			ctx, id := inWorkspace(t, raw)
			create := func(q *dbsqlc.Queries, title string) error {
				_, err := q.CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: title})
				return err
			}
			err := d.InTxWithSavepoints(ctx, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
				if err := savepoint(func(sq *dbsqlc.Queries) error {
					if err := create(sq, "ws-rolled-back"); err != nil {
						return err
					}
					return errors.New("undo")
				}); err == nil {
					return errors.New("the savepoint did not fail")
				}
				if err := create(q, "ws-after-rollback"); err != nil {
					return err
				}
				if err := savepoint(func(sq *dbsqlc.Queries) error { return create(sq, "ws-in-savepoint") }); err != nil {
					return err
				}
				return create(q, "ws-last")
			})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"ws-after-rollback": id, "ws-in-savepoint": id, "ws-last": id}
			if got := seenWorkspaces(t, raw); len(got) != len(want) || got["ws-after-rollback"] != id || got["ws-in-savepoint"] != id || got["ws-last"] != id {
				t.Errorf("committed %v, want %v", got, want)
			}

			other, otherID := inWorkspace(t, raw)
			if err := d.InTxWithSavepoints(other, func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
				if err := savepoint(func(sq *dbsqlc.Queries) error {
					_, err := sq.CreateFolder(other, dbsqlc.CreateFolderParams{Title: "ws-first"})
					return err
				}); err != nil {
					return err
				}
				_, err := q.CreateFolder(other, dbsqlc.CreateFolderParams{Title: "ws-second"})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if got := seenWorkspaces(t, raw); got["ws-first"] != otherID || got["ws-second"] != otherID {
				t.Errorf("a transaction opening with a savepoint wrote %v, want both in %s", got, otherID)
			}
			if leaked := settingOnTheConnection(t, d); leaked != "" {
				t.Errorf("the connection kept %q after the transaction", leaked)
			}
		})
	}
}

func TestATransactionKeepsItsWorkspaceAfterAFirstStatementThatNeverReachedPostgres(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "")
	addSeenWorkspace(t, raw)
	ctx, id := inWorkspace(t, raw)
	done, cancel := context.WithCancel(ctx)
	cancel()
	err := d.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.CreateFolder(done, dbsqlc.CreateFolderParams{Title: "ws-never-sent"}); err == nil {
			return errors.New("a statement on a cancelled context was sent")
		}
		_, err := q.CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: "ws-after-client-error"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := seenWorkspaces(t, raw); got["ws-after-client-error"] != id {
		t.Errorf("the statement after a client-side failure ran in %q, want %s", got["ws-after-client-error"], id)
	}
}

func TestReadWithinAndCopyRunInTheWorkspace(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "")
	ctx, id := inWorkspace(t, raw)
	var got string
	if err := d.ReadWithin(ctx, time.Minute, func(r db.Rows) error {
		rows, err := r.Query(ctx, currentWorkspace)
		if err != nil {
			return err
		}
		got, err = pgx.CollectExactlyOneRow(rows, pgx.RowTo[string])
		return err
	}); err != nil || got != id {
		t.Fatalf("ReadWithin saw %q, %v, want %s", got, err, id)
	}

	if leaked := settingOnTheConnection(t, d); leaked != "" {
		t.Errorf("the connection kept %q after the read", leaked)
	}
}

func TestAContextWithoutAWorkspaceIsRefusedBeforeAnythingRuns(t *testing.T) {
	t.Parallel()
	raw, d := oneConnection(t, "")
	addSeenWorkspace(t, raw)
	ctx := t.Context()
	scoped := db.ScopedPool(d)
	_, queryErr := scoped.Query(ctx, `INSERT INTO folders (title) VALUES ('ws-query') RETURNING id`)
	_, execErr := scoped.Exec(ctx, `INSERT INTO folders (title) VALUES ('ws-exec')`)
	_, createErr := d.Queries().CreateFolder(ctx, dbsqlc.CreateFolderParams{Title: "ws-row"})
	ran := false
	txErr := d.InTx(ctx, func(*dbsqlc.Queries) error { ran = true; return nil })
	savepointErr := d.InTxWithSavepoints(ctx, func(*dbsqlc.Queries, db.Savepoint) error { ran = true; return nil })
	readErr := d.ReadWithin(ctx, time.Minute, func(db.Rows) error { ran = true; return nil })
	for name, err := range map[string]error{"Query": queryErr, "Exec": execErr, "QueryRow": createErr, "InTx": txErr, "InTxWithSavepoints": savepointErr, "ReadWithin": readErr} {
		if !errors.Is(err, db.ErrNoWorkspace) {
			t.Errorf("%s without a workspace = %v, want ErrNoWorkspace", name, err)
		}
	}
	if ran {
		t.Error("a callback ran without a workspace")
	}
	if got := seenWorkspaces(t, raw); len(got) != 0 {
		t.Errorf("rows were written without a workspace: %v", got)
	}
	if err := d.InTx(workspace.With(ctx, workspace.Default()), func(*dbsqlc.Queries) error { return nil }); err != nil {
		t.Errorf("a named workspace = %v", err)
	}
}
