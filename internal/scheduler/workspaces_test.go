package scheduler

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func TestAJobRunsOnceInEachServedWorkspaceAndAFailureDoesNotSkipTheRest(t *testing.T) {
	t.Parallel()
	a, b, c := workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	var ran []uuid.UUID
	boom := errors.New("boom")
	job := PerWorkspace(workspace.NewServed(a, b, c), func(ctx context.Context) error {
		w, ok := workspace.From(ctx)
		if !ok {
			t.Fatal("the job ran without a workspace")
		}
		ran = append(ran, w.ID)
		if w.ID == b.ID {
			return boom
		}
		return nil
	})
	err := job(t.Context())
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want the failure of B", err)
	}
	seen := map[uuid.UUID]int{}
	for _, id := range ran {
		seen[id]++
	}
	if len(ran) != 3 || seen[a.ID] != 1 || seen[b.ID] != 1 || seen[c.ID] != 1 {
		t.Fatalf("ran %v, want each workspace once", ran)
	}
}

func TestAJobStopsBetweenWorkspacesWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	var calls int
	job := PerWorkspace(workspace.NewServed(workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}), func(context.Context) error {
		calls++
		cancel()
		return nil
	})
	if err := job(ctx); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("calls %d, err %v, want one call and the cancellation", calls, err)
	}
}

func TestASlowWorkspaceCannotStarveTheOnesAfterIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ws := []workspace.Workspace{{ID: uuid.New()}, {ID: uuid.New()}, {ID: uuid.New()}}
		var started []uuid.UUID
		job := PerWorkspace(workspace.NewServed(ws...), func(ctx context.Context) error {
			w, _ := workspace.From(ctx)
			started = append(started, w.ID)
			<-ctx.Done()
			return ctx.Err()
		})
		ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
		defer cancel()
		err := job(ctx)
		if !errors.Is(err, context.DeadlineExceeded) || len(started) != 3 {
			t.Fatalf("started %d of 3 workspaces, err %v", len(started), err)
		}
	})
}

func TestEachWorkspaceGetsAShareOfTheDeadlineAndTheStartRotates(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ws := []workspace.Workspace{{ID: uuid.New()}, {ID: uuid.New()}, {ID: uuid.New()}}
		var order []uuid.UUID
		var budgets []time.Duration
		job := PerWorkspace(workspace.NewServed(ws...), func(ctx context.Context) error {
			w, _ := workspace.From(ctx)
			order = append(order, w.ID)
			deadline, _ := ctx.Deadline()
			budgets = append(budgets, time.Until(deadline))
			return nil
		})
		ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
		defer cancel()
		for range 3 {
			if err := job(ctx); err != nil {
				t.Fatal(err)
			}
		}
		firsts := map[uuid.UUID]bool{order[0]: true, order[3]: true, order[6]: true}
		if len(firsts) != 3 {
			t.Errorf("the first workspace of three runs was %v, want each workspace first once", firsts)
		}
		if budgets[0] != 3*time.Minute || budgets[1] != 4*time.Minute+30*time.Second || budgets[2] != 9*time.Minute {
			t.Errorf("budgets %v, want the thirds of what is left: 3m, 4m30s, 9m", budgets[:3])
		}
	})
}

func TestOneWorkspaceKeepsTheWholeContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	want, _ := ctx.Deadline()
	job := PerWorkspace(workspace.NewServed(workspace.Default()), func(ctx context.Context) error {
		if got, _ := ctx.Deadline(); !got.Equal(want) {
			t.Errorf("deadline %v, want the job's own %v", got, want)
		}
		return nil
	})
	if err := job(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAJobWithNoServedWorkspaceDoesNothing(t *testing.T) {
	t.Parallel()
	job := PerWorkspace(workspace.NewServed(), func(context.Context) error {
		t.Error("the job ran without a workspace")
		return nil
	})
	if err := job(t.Context()); err != nil {
		t.Fatal(err)
	}
}
