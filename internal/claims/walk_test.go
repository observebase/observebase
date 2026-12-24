package claims

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

func TestAWalkSkipsAFailingWorkspaceAndFailsOnlyWhenEveryOneFails(t *testing.T) {
	t.Parallel()
	a, b, c := workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}, workspace.Workspace{ID: uuid.New()}
	ins := []context.Context{workspace.With(t.Context(), a), workspace.With(t.Context(), b), workspace.With(t.Context(), c)}
	down := errors.New("down")
	try := func(failing map[workspace.Workspace]bool, holder workspace.Workspace) func(context.Context) (string, bool, error) {
		return func(in context.Context) (string, bool, error) {
			w, _ := workspace.From(in)
			if failing[w] {
				return "", false, down
			}
			return w.ID.String(), w == holder, nil
		}
	}
	logger := slog.New(slog.DiscardHandler)

	walk := firstFound(logger, "test", ins, try(map[workspace.Workspace]bool{a: true}, b))
	if got, _ := workspace.From(walk.in); !walk.found || got != b || walk.value != b.ID.String() || len(walk.failures) != 1 {
		t.Errorf("a walk past a failing workspace = %+v, want b found after one failure", walk)
	}
	walk = firstFound(logger, "test", ins, try(map[workspace.Workspace]bool{a: true}, workspace.Workspace{}))
	if walk.found || walk.everyStepFailed(len(ins)) || !errors.Is(walk.err(), down) {
		t.Errorf("a walk with one failure and no hit = %+v, want not found and not every step failed", walk)
	}
	walk = firstFound(logger, "test", ins, try(map[workspace.Workspace]bool{a: true, b: true, c: true}, b))
	if walk.found || !walk.everyStepFailed(len(ins)) || len(walk.failures) != 3 {
		t.Errorf("a walk where every workspace fails = %+v, want every step failed", walk)
	}
	if empty := firstFound(logger, "test", nil, try(nil, a)); empty.found || empty.everyStepFailed(0) {
		t.Errorf("a walk over nothing = %+v", empty)
	}
}

func TestAClaimedRunIsLookedUpFirstInTheWorkspaceItWasClaimedIn(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t)
	ada := w.user("Ada")
	inB := workspace.With(t.Context(), w.b)
	runB := w.askIn(inB, ada, "In workspace B")
	me := w.svc.BuiltIn()
	onBareMCP := workspace.With(t.Context(), workspace.Nowhere())
	offer, err := w.svc.Claim(onBareMCP, me, 0)
	if err != nil || offer.Run == nil || offer.Run.ID != runB {
		t.Fatalf("claim = %+v, %v, want B's run", offer.Run, err)
	}
	id, err := db.ParseUUID(runB)
	if err != nil {
		t.Fatal(err)
	}
	places := w.svc.placesOf(onBareMCP, me, id)
	if first, _ := workspace.From(places[0]); len(places) != 2 || first != w.b {
		t.Errorf("B's run is looked up first in %v of %d places, want B", first.ID, len(places))
	}
	before := w.svc.nextWorkspace.Load()
	if _, _, err := w.svc.ClaimedRun(onBareMCP, me, runB, offer.Run.Attempt, offer.Run.ClaimEpoch); err != nil {
		t.Fatal(err)
	}
	if after := w.svc.nextWorkspace.Load(); after != before {
		t.Errorf("a claimed run lookup moved the claim rotation from %d to %d", before, after)
	}

	fresh := New(Config{DB: w.d.DB, Runs: w.runs, Listen: w.d.Listen, Served: workspace.NewServed(workspace.Default(), w.b), Links: w.svc.links, InstanceID: "server-1", Logger: slog.New(slog.DiscardHandler)})
	if first, _ := workspace.From(fresh.placesOf(onBareMCP, me, id)[0]); first != workspace.Default() {
		t.Errorf("a server that never claimed the run starts its lookup in %v, want the served order", first.ID)
	}
	inRun, _, err := fresh.ClaimedRun(onBareMCP, me, runB, offer.Run.Attempt, offer.Run.ClaimEpoch)
	if got, _ := workspace.From(inRun); err != nil || got != w.b {
		t.Errorf("a server that never claimed the run finds it in %v, %v, want B", got.ID, err)
	}
	if first, _ := workspace.From(fresh.placesOf(onBareMCP, me, id)[0]); first != w.b {
		t.Errorf("after finding it, that server looks first in %v, want B", first.ID)
	}

	account := Claimer{Kind: revisions.AssignServiceAccount, ID: uuid.NewString()}
	if places := w.svc.placesOf(inB, account, id); len(places) != 1 || places[0] != inB {
		t.Errorf("an account's lookup walks %d places, want only the request's workspace", len(places))
	}
}
