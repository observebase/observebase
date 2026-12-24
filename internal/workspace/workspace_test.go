package workspace_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.MainOnDemand(m))
}

func TestTheContextCarriesTheWorkspaceItWasGiven(t *testing.T) {
	t.Parallel()
	if _, ok := workspace.From(t.Context()); ok {
		t.Error("a bare context has a workspace")
	}
	w := workspace.Default()
	if w.ID.String() != workspace.DefaultID {
		t.Errorf("Default = %v, want %s", w, workspace.DefaultID)
	}
	got, ok := workspace.From(workspace.With(t.Context(), w))
	if !ok || got != w {
		t.Errorf("From = %v %v, want %v", got, ok, w)
	}
	if got, ok := workspace.From(workspace.With(t.Context(), workspace.Workspace{})); ok {
		t.Errorf("the zero workspace counts as one: %v", got)
	}
}

func TestLogLinesNameTheWorkspaceOfTheirContextOnly(t *testing.T) {
	t.Parallel()
	inner, logs := logtest.New()
	logger := slog.New(workspace.LogHandler(inner.Handler())).With(slog.String("component", "test")).WithGroup("detail")
	w := workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}
	ctx := workspace.With(t.Context(), w)
	logger.InfoContext(ctx, "in the workspace", slog.Int("n", 1))
	logger.InfoContext(context.Background(), "outside any workspace")
	logger.InfoContext(workspace.With(t.Context(), workspace.Workspace{}), "in the zero workspace")
	logger.Info("without a context")

	in := logs.Find(t, "in the workspace")
	detail, _ := in["detail"].(map[string]any)
	if in["workspace_id"] != workspace.DefaultID || in["component"] != "test" || detail["n"] != float64(1) || detail["workspace_id"] != nil {
		t.Errorf("a line in the workspace = %v", in)
	}
	for _, msg := range []string{"outside any workspace", "in the zero workspace", "without a context"} {
		if record := logs.Find(t, msg); record["detail"] != nil || record["workspace_id"] != nil {
			t.Errorf("%q named a workspace: %v", msg, record)
		}
	}
}

func TestTheDefaultWorkspaceIsTheOneTheMigrationCreated(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	w, err := workspace.LoadDefault(t.Context(), d.Queries())
	if err != nil || w.ID.String() != workspace.DefaultID {
		t.Fatalf("LoadDefault = %v, %v", w, err)
	}
	var slug, name, state string
	var rows int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT slug, name, state, (SELECT count(*) FROM workspaces) FROM workspaces WHERE id = $1`, workspace.DefaultID).Scan(&slug, &name, &state, &rows); err != nil {
		t.Fatal(err)
	}
	if slug != "default" || name != "Default" || state != "active" || rows != 1 {
		t.Errorf("the first workspace = %s %s %s, %d rows", slug, name, state, rows)
	}

	d.Exec(t, `DELETE FROM agents`)
	d.Exec(t, `DELETE FROM folders`)
	d.Exec(t, `DELETE FROM workspaces`)
	if _, err := workspace.LoadDefault(t.Context(), d.Queries()); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("LoadDefault without the row = %v, want no rows", err)
	}
}
