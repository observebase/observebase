package draftbudget

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func spend(ctx context.Context, d *dbtest.Database, principalKey string) (allowed bool, resetsIn time.Duration, err error) {
	return Spend(ctx, d.Queries(), principalKey)
}

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestAPrincipalSpendsSixtyDraftsAnHourAndThenWaitsForTheNextWindow(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	for i := range MaxPerWindow {
		allowed, resetsIn, err := spend(t.Context(), d, "user:ada")
		if err != nil || !allowed || resetsIn != 0 {
			t.Fatalf("call %d = %v, %v, %v", i+1, allowed, resetsIn, err)
		}
	}
	allowed, resetsIn, err := spend(t.Context(), d, "user:ada")
	if err != nil || allowed {
		t.Fatalf("call 61 = %v, %v", allowed, err)
	}
	if resetsIn <= 0 || resetsIn > Window {
		t.Errorf("resetsIn = %v, want within the window", resetsIn)
	}
	if allowed, _, err := spend(t.Context(), d, "user:grace"); err != nil || !allowed {
		t.Errorf("another principal = %v, %v, want its own budget", allowed, err)
	}
}

func TestAnEarlierWindowIsDroppedAtTheNextSpend(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	old := time.Now().UTC().Truncate(Window).Add(-Window)
	d.Exec(t, `INSERT INTO draft_query_spend (principal_key, window_start, calls, workspace_id) VALUES ('user:ada', $1, $2, $3)`, old, MaxPerWindow, workspace.DefaultID)
	if allowed, _, err := spend(t.Context(), d, "user:ada"); err != nil || !allowed {
		t.Fatalf("spend = %v, %v", allowed, err)
	}
	var windows, calls int
	if err := d.SQLDB(t).QueryRow(`SELECT count(*), sum(calls) FROM draft_query_spend WHERE principal_key = 'user:ada'`).Scan(&windows, &calls); err != nil {
		t.Fatal(err)
	}
	if windows != 1 || calls != 1 {
		t.Errorf("windows = %d, calls = %d, want one fresh window with one call", windows, calls)
	}
}

func TestASpendFailsWhenTheDatabaseIsGone(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Close()
	if allowed, _, err := spend(t.Context(), d, "user:ada"); err == nil || allowed {
		t.Errorf("spend = %v, %v, want an error", allowed, err)
	}
}

func TestTwoWorkspacesNeverShareAPrincipalsBudget(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	inANewWorkspace := func() context.Context {
		w := workspace.Workspace{ID: uuid.New()}
		d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'W')`, w.ID, "w-"+w.ID.String()[:8])
		return workspace.With(t.Context(), w)
	}
	a, b := inANewWorkspace(), inANewWorkspace()
	for range MaxPerWindow {
		if allowed, _, err := spend(a, d, "user:ada"); err != nil || !allowed {
			t.Fatalf("spend in A = %v, %v", allowed, err)
		}
	}
	if allowed, _, err := spend(a, d, "user:ada"); err != nil || allowed {
		t.Fatalf("A spent past its budget: %v, %v", allowed, err)
	}
	if allowed, _, err := spend(b, d, "user:ada"); err != nil || !allowed {
		t.Fatalf("A's spending reached B: %v, %v", allowed, err)
	}
}

func TestASpendIsKeptUnderTheWorkspaceAndTheBarePrincipalKey(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	ctx := workspace.With(t.Context(), workspace.Default())
	if allowed, _, err := spend(ctx, d, "user:ada"); err != nil || !allowed {
		t.Fatalf("spend = %v, %v", allowed, err)
	}
	var calls int
	if err := d.SQLDB(t).QueryRow(`SELECT calls FROM draft_query_spend WHERE principal_key = 'user:ada' AND workspace_id = $1`, workspace.DefaultID).Scan(&calls); err != nil || calls != 1 {
		t.Fatalf("calls = %d, err = %v, want the one row of the default workspace", calls, err)
	}
}
