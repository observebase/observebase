package revisions

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type guardFunc func(ctx context.Context, agent AgentScope, by auth.Principal) error

func (f guardFunc) Admit(ctx context.Context, agent AgentScope, by auth.Principal) error {
	return f(ctx, agent, by)
}

func (guardFunc) RunEnded(context.Context, *dbsqlc.Queries, Run) error { return nil }

func (w *world) startAgentRun(by auth.Principal, obs pgtype.UUID, agent AgentScope) Started {
	w.t.Helper()
	prompt, kind, observation := "Watch checkout for errors.", KindInvestigate, obs.String()
	started, err := w.svc.Start(WithAgent(w.t.Context(), agent), by, StartRequest{Prompt: &prompt, Kind: &kind, ObservationID: &observation})
	if err != nil {
		w.t.Fatal(err)
	}
	return started
}

func (w *world) customAgent(owner auth.Principal, name string) string {
	w.t.Helper()
	var id string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'watch', 2, 'custom') RETURNING id`, name, mustUUID(w.t, owner.ID)).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func TestACustomAgentRunCarriesItsLimitsFromTheQueueToTheClaimAndTheRunView(t *testing.T) {
	t.Parallel()
	var asked []string
	fake := &observationsFake{open: func(in RunObservationOpen) (pgtype.UUID, error) { return in.ObservationID, nil }}
	w := newWorld(t, WithObservations(fake))
	w.svc.CustomAgentsWith(guardFunc(func(_ context.Context, agent AgentScope, by auth.Principal) error {
		asked = append(asked, agent.ID+" for "+by.Name)
		return nil
	}))
	ed := w.user("Ed", auth.RoleEditor)
	obs := w.observation(pgtype.UUID{}, ed)
	watcher, idle := w.customAgent(ed, "Checkout watcher"), w.customAgent(ed, "Idle")
	agent := AgentScope{ID: watcher, Name: "Checkout watcher", Tools: []string{"query_range"}, FolderIDs: []string{"6f1b2f2e-0000-4000-8000-000000000001"}, CostCapUSD: 2}

	started := w.startAgentRun(ed, obs, agent)
	claimed := w.claim(builtin)
	if claimed.Request.ID != started.ID.String() || !reflect.DeepEqual(claimed.Request.CustomAgent, &agent) {
		t.Errorf("claimed custom agent %+v, want %+v", claimed.Request.CustomAgent, agent)
	}
	if !reflect.DeepEqual(asked, []string{watcher + " for Ed"}) {
		t.Errorf("the guard was asked about %v at claim, want the watcher once for its requester", asked)
	}
	scope, _ := w.get(ed, started.ID.String())["scope"].(map[string]any)
	if got, _ := scope["custom_agent"].(map[string]any); got["id"] != watcher || got["name"] != "Checkout watcher" {
		t.Errorf("the run's scope shows %v, want the agent it ran for", scope)
	}
	runs, err := w.svc.CustomAgentRuns(t.Context(), watcher, 5)
	if err != nil || len(runs) != 1 || runs[0].ID != started.ID.String() || runs[0].State != StateRunning {
		t.Errorf("runs of the agent: %+v %v", runs, err)
	}
	if other, err := w.svc.CustomAgentRuns(t.Context(), idle, 5); err != nil || len(other) != 0 {
		t.Errorf("runs of another agent: %+v %v", other, err)
	}
}

func TestTheGuardIsToldWhenAClaimedRunHasAlreadyWorked(t *testing.T) {
	t.Parallel()
	var started []bool
	fake := &observationsFake{open: func(in RunObservationOpen) (pgtype.UUID, error) { return in.ObservationID, nil }}
	w := newWorld(t, WithObservations(fake))
	w.svc.CustomAgentsWith(guardFunc(func(_ context.Context, agent AgentScope, _ auth.Principal) error {
		started = append(started, agent.Started)
		return nil
	}))
	ed := w.user("Ed", auth.RoleEditor)
	w.startAgentRun(ed, w.observation(pgtype.UUID{}, ed), AgentScope{ID: w.customAgent(ed, "a"), Name: "a"})

	first := w.claim(builtin).Row
	if err := w.svc.Release(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	second := w.claim(builtin).Row
	if n, err := w.d.Queries().StoreRunSession(t.Context(), dbsqlc.StoreRunSessionParams{ID: second.ID, State: []byte(`{"live":{"model_calls":1}}`), Attempt: second.Attempts, ClaimEpoch: second.ClaimEpoch}); err != nil || n != 1 {
		t.Fatalf("store the session: %d %v", n, err)
	}
	if err := w.svc.Release(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	w.claim(builtin)
	if want := []bool{false, false, true}; !reflect.DeepEqual(started, want) {
		t.Errorf("the guard was told %v, want %v: a run has started once it kept a session", started, want)
	}
}

func TestAClaimEndsTheRunOfACustomAgentThatMayNoLongerRun(t *testing.T) {
	t.Parallel()
	verdict := &CustomAgentRefusal{Message: "its owner can no longer read datasource loki"}
	var err error = verdict
	fake := &observationsFake{open: func(in RunObservationOpen) (pgtype.UUID, error) { return in.ObservationID, nil }}
	w := newWorld(t, WithObservations(fake))
	w.svc.CustomAgentsWith(guardFunc(func(context.Context, AgentScope, auth.Principal) error { return err }))
	ed := w.user("Ed", auth.RoleEditor)
	obs := w.observation(pgtype.UUID{}, ed)
	agent := w.customAgent(ed, "a")

	refused := w.startAgentRun(ed, obs, AgentScope{ID: agent, Name: "a"})
	w.noClaim(builtin)
	got := w.get(ed, refused.ID.String())
	if got["state"] != "failed" || got["failure_code"] != string(FailureRequesterForbidden) || got["error"] != verdict.Message {
		t.Errorf("a refused custom agent run = %v", got)
	}

	err = errors.New("agent store at 10.0.0.9 down")
	pending := w.startAgentRun(ed, obs, AgentScope{ID: agent, Name: "a"})
	w.noClaim(builtin)
	if row := w.row(pending.ID.String()); row.State != "queued" || row.CheckFailures != 1 {
		t.Errorf("a failed check left the run %s with %d check failures, want queued with 1", row.State, row.CheckFailures)
	}
	err = nil
	if again := w.claim(builtin); again.Request.ID != pending.ID.String() {
		t.Errorf("claimed %s, want the run that waited", again.Request.ID)
	}
}
