package studio

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

type fakeRuns struct {
	mu      sync.Mutex
	onStart func(revisions.AgentScope)
	by      []auth.Principal
	started []revisions.StartRequest
	scopes  []revisions.AgentScope
	failure error
	listed  []revisions.CustomAgentRun
}

func (f *fakeRuns) Start(ctx context.Context, by auth.Principal, req revisions.StartRequest) (revisions.Started, error) {
	if f.failure != nil {
		return revisions.Started{}, f.failure
	}
	agent, _ := revisions.AgentScopeOf(ctx)
	if f.onStart != nil {
		f.onStart(agent)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.by = append(f.by, by)
	f.started = append(f.started, req)
	f.scopes = append(f.scopes, agent)
	var id pgtype.UUID
	_ = id.Scan("0190a5c0-0000-7000-8000-000000000001")
	return revisions.Started{Run: revisions.Run{ID: id, State: string(revisions.StateQueued)}}, nil
}

func (f *fakeRuns) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func (f *fakeRuns) CustomAgentRuns(context.Context, string, int) ([]revisions.CustomAgentRun, error) {
	return f.listed, nil
}

func TestRunNowStartsAnInvestigationAsTheOwnerWithTheAgentsLimits(t *testing.T) {
	e := newEnv(t)
	model, effort, costCap := "fast", "low", 2.5
	open := foldertest.Open(t, e.d, "Shared")
	agent := e.create("Ed", Input{
		Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"loki"}, FolderIDs: []pgtype.UUID{open},
		Tools: []string{"query_range"}, Model: &model, Effort: &effort, CostCapUSD: LimitOf(&costCap),
	})

	started, err := e.service.RunNow(t.Context(), e.users["Ada"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	if started.RunID == "" || len(e.runs.started) != 1 {
		t.Fatalf("started %+v, requests %d", started, len(e.runs.started))
	}
	req := e.runs.started[0]
	if e.runs.by[0].ID != e.users["Ed"].ID {
		t.Errorf("run started as %q, want the owner", e.runs.by[0].ID)
	}
	if *req.Kind != revisions.KindInvestigate || *req.Prompt != "Watch checkout." || *req.ObservationID != agent.ObservationID {
		t.Errorf("request %+v, want an investigation of the agent's observation with its instructions", req)
	}
	if got := *req.DatasourceUIDs; len(got) != 1 || got[0] != "loki" || *req.Model != "fast" || *req.Effort != "low" {
		t.Errorf("request scope or choice wrong: %+v", req)
	}
	want := revisions.AgentScope{ID: agent.ID, Name: "Checkout", Tools: []string{"query_range"}, FolderIDs: []string{open.String()}, CostCapUSD: 2.5}
	if got := e.runs.scopes[0]; got.ID != want.ID || got.Name != want.Name || got.CostCapUSD != want.CostCapUSD || len(got.Tools) != 1 || len(got.FolderIDs) != 1 {
		t.Errorf("agent scope %+v, want %+v", got, want)
	}
	events := e.d.AuditEvents(t, "custom_agent.run")
	if len(events) != 1 || events[0].TargetID != agent.ID || events[0].Data["run_id"] != started.RunID {
		t.Errorf("audit %+v, want one run event naming the run", events)
	}
}

func TestRunNowIsForTheOwnerAndAdminsInAnActiveAgent(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	if _, err := e.service.RunNow(t.Context(), e.users["Eve"], e.id(agent)); err == nil {
		t.Error("another editor ran it")
	}
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Errorf("owner: %v", err)
	}
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	_, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent))
	var refusal *lifecycle.Refusal
	if err == nil || !errors.As(err, &refusal) && !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("a paused agent ran: %v", err)
	}
	if len(e.runs.started) != 1 {
		t.Errorf("%d runs started, want only the owner's", len(e.runs.started))
	}
}

func TestRunNowStopsAnAgentWhoseOwnerLostAccess(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", DatasourceUIDs: []string{"loki"}})
	e.hidden["loki"] = true

	_, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent))
	wantInvalid(t, err, CodeStopped)
	if len(e.runs.started) != 0 {
		t.Error("a run started for a stopped agent")
	}
	got, err := e.service.Get(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil || got.State != StateStoppedLostAccess {
		t.Fatalf("state %v %v, want stopped_lost_access", got.State, err)
	}
	if events := e.d.AuditEvents(t, "custom_agent.stop"); len(events) != 1 {
		t.Errorf("audit stop events %d, want 1", len(events))
	}
	e.hidden["loki"] = false
	if _, err := e.service.Resume(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Errorf("resume once access is back: %v", err)
	}
}

func TestRunNowMakesTheObservationAgainWhenItWasDeleted(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	var obs pgtype.UUID
	_ = obs.Scan(agent.ObservationID)
	if err := e.notes.Delete(t.Context(), e.users["Ed"], obs); err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(agent))
	if got.ObservationID == "" || got.ObservationID == agent.ObservationID || *e.runs.started[0].ObservationID != got.ObservationID {
		t.Errorf("observation %q (was %q), run used %q", got.ObservationID, agent.ObservationID, *e.runs.started[0].ObservationID)
	}
}

func TestAnObservationMadeAgainStaysInTheFolderOfTheDeletedOne(t *testing.T) {
	e := newEnv(t)
	shared := foldertest.Open(t, e.d, "Payments")
	in := basic("Checkout")
	in.ObservationFolderID = shared
	agent := e.create("Ed", in)
	remake := func(before string) string {
		t.Helper()
		var obs pgtype.UUID
		_ = obs.Scan(before)
		if err := e.notes.Delete(t.Context(), e.users["Ada"], obs); err != nil {
			t.Fatal(err)
		}
		if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
			t.Fatal(err)
		}
		return e.scalar(`SELECT observation_id::text FROM agents WHERE id = $1`, e.id(agent))
	}
	second := remake(agent.ObservationID)
	if second == agent.ObservationID || e.folderOf(second) != shared.String() {
		t.Errorf("the new observation is in %s, want %s", e.folderOf(second), shared)
	}
	e.scalar(`UPDATE folders SET admins_only = true WHERE id = $1 RETURNING id::text`, shared)
	if third := remake(second); third == second || e.folderOf(third) == shared.String() {
		t.Error("the new observation went to a folder that the owner can no longer use")
	}
}

func TestAStartRefusedByTheRunServiceReachesTheCaller(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	e.runs.failure = revisions.ErrForbidden
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); !errors.Is(err, revisions.ErrForbidden) {
		t.Errorf("error %v, want the run service's refusal", err)
	}
	if events := e.d.AuditEvents(t, "custom_agent.run"); len(events) != 0 {
		t.Errorf("%d run events for a run that did not start", len(events))
	}
}

func TestAdmitRefusesWhatCannotRunAndStopsALostOwner(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", DatasourceUIDs: []string{"loki"}})
	refused := func(err error) bool {
		var r *revisions.CustomAgentRefusal
		return errors.As(err, &r)
	}
	if err := e.admitOwn(agent.ID); err != nil {
		t.Fatalf("an active agent: %v", err)
	}
	e.lookup = errors.New("database busy")
	if err := e.admitOwn(agent.ID); err == nil || refused(err) {
		t.Errorf("a failed owner lookup: %v, want a retryable error", err)
	}
	e.lookup = nil

	e.hidden["loki"] = true
	if err := e.admitOwn(agent.ID); !refused(err) {
		t.Fatalf("lost access: %v", err)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(agent)); got.State != StateStoppedLostAccess {
		t.Errorf("state %v, want stopped_lost_access", got.State)
	}
	if err := e.admitOwn(agent.ID); !refused(err) {
		t.Errorf("a stopped agent: %v", err)
	}
	if err := e.admitOwn("not-a-uuid"); !refused(err) {
		t.Errorf("a bad id: %v", err)
	}

	gone := e.create("Eve", basic("Gone owner"))
	delete(e.known, e.users["Eve"].ID)
	if err := e.admitOwn(gone.ID); !refused(err) {
		t.Errorf("a missing owner: %v", err)
	}
	e.known[e.users["Eve"].ID] = e.users["Eve"]

	paused := e.create("Eve", basic("Paused one"))
	if _, err := e.service.Pause(t.Context(), e.users["Eve"], e.id(paused)); err != nil {
		t.Fatal(err)
	}
	if err := e.admitOwn(paused.ID); !refused(err) {
		t.Errorf("a paused agent: %v", err)
	}
	if err := e.service.Delete(t.Context(), e.users["Eve"], e.id(paused)); err != nil {
		t.Fatal(err)
	}
	if err := e.admitOwn(paused.ID); !refused(err) {
		t.Errorf("a deleted agent: %v", err)
	}
}

func TestGetShowsTheLastRunsToTheOwnerAndAdminsOnly(t *testing.T) {
	e := newEnv(t)
	e.runs.listed = []revisions.CustomAgentRun{{ID: "r1", State: revisions.StateSucceeded}}
	agent := e.create("Ed", basic("Checkout"))
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(agent)); len(got.Runs) != 1 || got.Runs[0].ID != "r1" {
		t.Errorf("owner sees %+v", got.Runs)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ada"], e.id(agent)); len(got.Runs) != 1 {
		t.Errorf("admin sees %+v", got.Runs)
	}
}

func TestAFailedOwnerLookupNeverStopsAnAgent(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", DatasourceUIDs: []string{"loki"}})
	id := e.id(agent)
	e.lookup = errors.New("database busy")

	if _, err := e.service.RunNow(t.Context(), e.users["Ada"], id); err == nil || errors.As(err, new(*InvalidInputError)) {
		t.Errorf("run now: %v, want the lookup error itself", err)
	}
	name := "Renamed"
	if _, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{DatasourceUIDs: &[]string{"tempo"}, Name: &name}); err == nil || errors.As(err, new(*InvalidInputError)) {
		t.Errorf("update: %v, want the lookup error itself", err)
	}
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.Resume(t.Context(), e.users["Ada"], id); err == nil || errors.As(err, new(*InvalidInputError)) {
		t.Errorf("resume: %v, want the lookup error itself", err)
	}
	e.lookup = nil
	got, err := e.service.Get(t.Context(), e.users["Ed"], id)
	if err != nil || got.State != StatePaused {
		t.Errorf("state %v %v, want paused: a lookup failure must not stop the agent", got.State, err)
	}
	if events := e.d.AuditEvents(t, "custom_agent.stop"); len(events) != 0 {
		t.Errorf("%d stop events after a lookup failure", len(events))
	}
}

func TestTwoRunsRacingToMakeTheObservationEndWithOneObservation(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	var gone pgtype.UUID
	_ = gone.Scan(agent.ObservationID)
	if err := e.notes.Delete(t.Context(), e.users["Ed"], gone); err != nil {
		t.Fatal(err)
	}
	before := e.scalar(`SELECT count(*)::text FROM live_observations`)

	var rival pgtype.UUID
	e.racing.beforeInsert = func() {
		e.racing.beforeInsert = nil
		made, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "Checkout"})
		if err != nil {
			t.Error(err)
			return
		}
		_ = rival.Scan(made.ID)
		if _, err := e.d.DB.Queries().SetCustomAgentObservation(t.Context(), dbsqlc.SetCustomAgentObservationParams{ID: e.id(agent), ObservationID: rival}); err != nil {
			t.Error(err)
		}
	}
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	if got := *e.runs.started[0].ObservationID; got != rival.String() {
		t.Errorf("run used observation %q, want the one the other run attached (%s)", got, rival)
	}
	if after := e.scalar(`SELECT count(*)::text FROM live_observations`); after != "1" || before != "0" {
		t.Errorf("observations before %s and after %s, want 0 then exactly the attached one", before, after)
	}
}

func TestStoppingFollowsTheMachineAndSkipsAnAgentThatIsAlreadyStopped(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	id := e.id(agent)
	row, err := e.service.store.get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		wantInvalid(t, e.service.stop(t.Context(), row, "it lost a folder", nil), CodeStopped)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], id); got.State != StateStoppedLostAccess {
		t.Errorf("state %v, want stopped_lost_access", got.State)
	}
	if events := e.d.AuditEvents(t, "custom_agent.stop"); len(events) != 1 {
		t.Errorf("%d stop events after stopping twice, want 1", len(events))
	}
}
