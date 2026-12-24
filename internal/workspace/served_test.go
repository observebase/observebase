package workspace_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestAPayloadIsAdmittedOnlyForAServedWorkspace(t *testing.T) {
	t.Parallel()
	logger, logs := logtest.New()
	other := workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed(workspace.Default(), other)
	for field, want := range map[string]bool{
		other.ID.String():   true,
		workspace.DefaultID: true,
		uuid.NewString():    false,
		"not-a-uuid":        false,
		uuid.Nil.String():   false,
		"":                  false,
	} {
		ctx, ok := served.Admit(t.Context(), logger, "c", field)
		if ok != want {
			t.Errorf("Admit(%q) = %v, want %v", field, ok, want)
		}
		if _, has := workspace.From(ctx); has != want {
			t.Errorf("Admit(%q) put a workspace on the context: %v", field, has)
		}
	}
	if len(logs.Records(t)) != 4 {
		t.Errorf("logged %d dropped payloads, want 4", len(logs.Records(t)))
	}
}

func TestKeyedStateIsPerWorkspace(t *testing.T) {
	t.Parallel()
	state := workspace.NewKeyed(func() *int { return new(int) })
	a := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	b := workspace.With(t.Context(), workspace.Workspace{ID: uuid.New()})
	*state.For(a)++
	again := state.For(a)
	if again != state.For(a) || again == state.For(b) || state.For(t.Context()) == again {
		t.Fatal("one workspace shares its state with another, or loses its own")
	}
	if *state.For(a) != 1 || *state.For(b) != 0 {
		t.Errorf("a=%d b=%d, want 1 and 0", *state.For(a), *state.For(b))
	}
	seen := 0
	state.Each(func(*int) { seen++ })
	if seen != 3 {
		t.Errorf("Each visited %d, want 3", seen)
	}
}

func TestAServedSetGrowsAndShrinksWhileTheServerRuns(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed(workspace.Default())
	if served.Serves(other) || served.Slug(workspace.Default()) != "" {
		t.Fatal("a new set serves only what it was given, with no slug yet")
	}
	served.Serve(other, "payments")
	served.Serve(workspace.Default(), "default")
	if !served.Serves(other) || served.Slug(other) != "payments" || served.Slug(workspace.Default()) != "default" || len(served.All()) != 2 {
		t.Fatalf("after Serve: %v, slug %q", served.All(), served.Slug(other))
	}
	served.Retire(other)
	served.Retire(other)
	if served.Serves(other) || served.Slug(other) != "" || len(served.All()) != 1 {
		t.Errorf("after Retire: %v", served.All())
	}
}

func TestAServedSetListsInTheOrderItWasGivenThenTheRestByID(t *testing.T) {
	t.Parallel()
	ids := []uuid.UUID{uuid.MustParse("00000000-0000-0000-0000-00000000000a"), uuid.MustParse("00000000-0000-0000-0000-00000000000b"), uuid.MustParse("00000000-0000-0000-0000-00000000000c"), uuid.MustParse("00000000-0000-0000-0000-00000000000d")}
	a, b, c, d := workspace.Workspace{ID: ids[0]}, workspace.Workspace{ID: ids[1]}, workspace.Workspace{ID: ids[2]}, workspace.Workspace{ID: ids[3]}
	served := workspace.NewServed(a, b, c, d)
	if got := served.All(); !slices.Equal(got, []workspace.Workspace{a, b, c, d}) {
		t.Errorf("unordered = %v, want by id", got)
	}
	served.Order([]workspace.Workspace{c, {ID: uuid.New()}, a})
	if got := served.All(); !slices.Equal(got, []workspace.Workspace{c, a, b, d}) {
		t.Errorf("ordered = %v, want c and a in the given order, then b and d by id", got)
	}
}

func TestASlugFindsOnlyAServedWorkspace(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed(workspace.Default())
	served.Serve(other, "payments")
	if got, ok := served.BySlug("payments"); !ok || got != other {
		t.Errorf("BySlug(payments) = %v %v", got, ok)
	}
	if _, ok := served.BySlug(""); ok {
		t.Error("an empty slug found a workspace without one")
	}
	served.Serve(other, "billing")
	if _, ok := served.BySlug("payments"); ok {
		t.Error("a renamed workspace is still found by its old slug")
	}
	if got, ok := served.BySlug("billing"); !ok || got != other {
		t.Errorf("BySlug(billing) = %v %v", got, ok)
	}
	served.Retire(other)
	if _, ok := served.BySlug("billing"); ok {
		t.Error("a retired workspace is still found by its slug")
	}
}

func TestEachRunsALoopPerServedWorkspaceAndFollowsChanges(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		other := workspace.Workspace{ID: uuid.New()}
		served := workspace.NewServed(workspace.Default())
		var mu sync.Mutex
		live := map[uuid.UUID]int{}
		started := map[uuid.UUID]int{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			served.Each(ctx, func(ctx context.Context) {
				w, _ := workspace.From(ctx)
				mu.Lock()
				live[w.ID]++
				started[w.ID]++
				mu.Unlock()
				<-ctx.Done()
				mu.Lock()
				live[w.ID]--
				mu.Unlock()
			})
		}()
		count := func(m map[uuid.UUID]int, w workspace.Workspace) int {
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			return m[w.ID]
		}
		if count(live, workspace.Default()) != 1 || count(live, other) != 0 {
			t.Fatal("Each did not start one loop for the served workspace only")
		}
		served.Serve(other, "payments")
		served.Serve(other, "payments")
		if count(live, other) != 1 || count(started, other) != 1 {
			t.Fatal("a served workspace did not get exactly one loop")
		}
		served.Retire(other)
		if count(live, other) != 0 || count(live, workspace.Default()) != 1 {
			t.Fatal("retiring a workspace did not stop its loop alone")
		}
		cancel()
		<-done
		if count(live, workspace.Default()) != 0 {
			t.Error("Each returned before its loops stopped")
		}
	})
}
