package studio

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/httpapi"
)

func (e *env) version(agent Agent) int {
	e.t.Helper()
	got, err := e.service.Get(e.t.Context(), e.users["Ada"], e.id(agent))
	if err != nil {
		e.t.Fatal(err)
	}
	return got.Version
}

func (e *env) versions(as string, agent Agent, page httpapi.PageRequest) VersionListing {
	e.t.Helper()
	got, err := e.service.Versions(e.t.Context(), e.users[as], e.id(agent), page)
	if err != nil {
		e.t.Fatalf("versions: %v", err)
	}
	return got
}

func (e *env) userID(name string) pgtype.UUID {
	e.t.Helper()
	var id pgtype.UUID
	if err := id.Scan(e.users[name].ID); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestEachDefinitionChangeRaisesTheVersionOnce(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	if got := e.version(agent); got != 1 {
		t.Fatalf("a new agent is at version %d, want 1", got)
	}
	shared := foldertest.Open(t, e.d, "Shared")
	str := func(s string) *string { return &s }
	num := func(n float64) *float64 { return &n }
	for name, patch := range map[string]Patch{
		"name":            {Name: str("Checkout 2")},
		"instructions":    {Instructions: str("Watch payments instead.")},
		"datasource_uids": {DatasourceUIDs: &[]string{"loki"}},
		"folder_ids":      {FolderIDs: &[]pgtype.UUID{shared}},
		"tools":           {Tools: &[]string{"query_range"}},
		"tell_user_ids":   {TellUserIDs: &[]pgtype.UUID{e.userID("Ada")}},
		"model":           {Model: str("small")},
		"effort":          {Effort: str("high")},
		"cost_cap_usd":    {CostCapUSD: LimitOf(num(2))},
		"monthly_cap_usd": {MonthlyCapUSD: LimitOf(num(60))},
	} {
		before := e.version(agent)
		events := len(e.d.AuditEvents(t, "custom_agent.update"))
		if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), patch); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := e.version(agent); got != before+1 {
			t.Errorf("%s: version %d, want %d", name, got, before+1)
		}
		if got := len(e.d.AuditEvents(t, "custom_agent.update")); got != events+1 {
			t.Errorf("%s: %d update events, want %d", name, got, events+1)
		}
	}
}

func TestAnUpdateThatChangesNothingKeepsTheVersion(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	same := agent.Instructions
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &same}); err != nil {
		t.Fatal(err)
	}
	if got := e.version(agent); got != 1 {
		t.Errorf("version %d after an update that changed nothing, want 1", got)
	}
	if n := len(e.d.AuditEvents(t, "custom_agent.update")); n != 0 {
		t.Errorf("%d update events, want none", n)
	}
}

func TestPauseResumeAndTriggerSwitchesLeaveTheVersion(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	id := e.id(agent)
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.Resume(t.Context(), e.users["Ed"], id); err != nil {
		t.Fatal(err)
	}
	made := e.trigger("Ed", agent, schedule(60))
	if got := e.version(agent); got != 2 {
		t.Fatalf("version %d after adding a trigger, want 2", got)
	}
	for _, state := range []string{TriggerPaused, TriggerActive} {
		if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], id, mustUUID(t, made.ID), TriggerPatch{State: &state}); err != nil {
			t.Fatalf("switch to %s: %v", state, err)
		}
	}
	if got := e.version(agent); got != 2 {
		t.Errorf("version %d after pause, resume and two trigger switches, want 2", got)
	}
	if n := len(e.d.AuditEvents(t, "custom_agent.update")); n != 1 {
		t.Errorf("%d update events, want only the one for the added trigger", n)
	}
}

func TestAddingAndRemovingATriggerEachRaiseTheVersionOnce(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	made := e.trigger("Ed", agent, schedule(60))
	if err := e.service.DeleteTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, made.ID)); err != nil {
		t.Fatal(err)
	}
	if got := e.version(agent); got != 3 {
		t.Errorf("version %d after adding and removing a trigger, want 3", got)
	}
	listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})
	if listing.Total != 3 || len(listing.Versions) != 3 {
		t.Fatalf("versions %+v, want three", listing)
	}
	removed, added := listing.Versions[0], listing.Versions[1]
	if removed.Version != 3 || len(removed.Before.Triggers) != 1 || len(removed.After.Triggers) != 0 {
		t.Errorf("removal %+v: want version 3, one trigger before and none after", removed)
	}
	if added.Version != 2 || len(added.Before.Triggers) != 0 || len(added.After.Triggers) != 1 || added.After.Triggers[0].ID != made.ID {
		t.Errorf("addition %+v: want version 2, none before and the trigger after", added)
	}
	if len(added.Changed) != 1 || added.Changed[0] != "triggers" {
		t.Errorf("addition changed %v, want [triggers]", added.Changed)
	}
}

func TestEditingATriggersFilterOrCooldownRaisesTheVersionOnce(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	made := e.trigger("Ed", agent, schedule(60))
	id := mustUUID(t, made.ID)
	cooldown := 600
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), id, TriggerPatch{CooldownSeconds: &cooldown}); err != nil {
		t.Fatal(err)
	}
	if got := e.version(agent); got != 3 {
		t.Fatalf("version %d after a cooldown edit, want 3", got)
	}
	newest := e.versions("Ed", agent, httpapi.PageRequest{Limit: 1}).Versions[0]
	if len(newest.After.Triggers) != 1 || newest.After.Triggers[0].CooldownSeconds != cooldown || newest.Before.Triggers[0].CooldownSeconds != 0 {
		t.Errorf("newest version %+v, want the cooldown moved from 0 to %d", newest, cooldown)
	}
	if n := len(e.d.AuditEvents(t, "custom_agent.update")); n != 2 {
		t.Errorf("%d update events, want one for the added trigger and one for the edit", n)
	}
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), id, TriggerPatch{Schedule: &ScheduleFilter{IntervalSeconds: 300}}); err != nil {
		t.Fatal(err)
	}
	if got := e.version(agent); got != 4 {
		t.Errorf("version %d after a filter edit, want 4", got)
	}
}

func TestATriggerEditThatChangesNothingKeepsTheVersion(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	made := e.trigger("Ed", agent, schedule(60))
	same := made.CooldownSeconds
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, made.ID), TriggerPatch{CooldownSeconds: &same}); err != nil {
		t.Fatal(err)
	}
	if got := e.version(agent); got != 2 {
		t.Errorf("version %d after a trigger edit that changed nothing, want 2", got)
	}
	rule := e.trigger("Ed", agent, ruleInput("checkout", 0.05))
	event := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated, activity.TypeObservationUpdated))
	for name, patch := range map[string]TriggerPatch{
		"rule":  {Rule: rule.Rule},
		"event": {Event: event.Event},
	} {
		id := rule.ID
		if name == "event" {
			id = event.ID
		}
		if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, id), patch); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := e.version(agent); got != 4 {
			t.Errorf("version %d after patching the %s trigger with its own filter, want 4", got, name)
		}
	}
}

func TestTheAuditRowHoldsTheWholeDefinitionBeforeAndAfter(t *testing.T) {
	e := newTriggerEnv(t)
	in := withTriggers(basic("Checkout"), schedule(300))
	in.DatasourceUIDs = []string{"loki"}
	agent := e.create("Ed", in)
	instructions := "Watch payments instead."
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &instructions}); err != nil {
		t.Fatal(err)
	}
	events := e.d.AuditEvents(t, "custom_agent.update")
	if len(events) != 1 {
		t.Fatalf("%d update events, want 1", len(events))
	}
	data := events[0].Data
	before, after := data["before"].(map[string]any), data["after"].(map[string]any)
	if before["instructions"] != agent.Instructions || after["instructions"] != instructions {
		t.Errorf("instructions before %q, after %q", before["instructions"], after["instructions"])
	}
	for _, side := range []map[string]any{before, after} {
		if side["name"] != "Checkout" || len(side["datasource_uids"].([]any)) != 1 || len(side["triggers"].([]any)) != 1 || side["cost_cap_usd"] != nil || side["monthly_cap_usd"] != DefaultMonthlyCapUSD {
			t.Errorf("definition %v is not whole", side)
		}
	}
	if data["version"] != 2.0 || len(data["changed"].([]any)) != 1 || data["from_name"] != "Checkout" {
		t.Errorf("event data %v", data)
	}
}

func TestVersionsPageNewestFirstWithTheirTotal(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	for _, text := range []string{"one", "two", "three"} {
		if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &text}); err != nil {
			t.Fatal(err)
		}
	}
	first := e.versions("Ed", agent, httpapi.PageRequest{Limit: 2})
	if first.Total != 4 || len(first.Versions) != 2 || first.Versions[0].Version != 4 || first.Versions[1].Version != 3 {
		t.Fatalf("first page %+v, want versions 4 and 3 of 4", first)
	}
	body := VersionsJSONOf(first)
	if body.NextCursor == nil || body.TotalCount != 4 {
		t.Fatalf("page %+v, want a next cursor and a total of 4", body.Page)
	}
	second := e.versions("Ed", agent, httpapi.PageRequest{Limit: 2, Cursor: *body.NextCursor})
	if len(second.Versions) != 2 || second.Versions[0].Version != 2 || second.Versions[0].After.Instructions != "one" || second.Versions[1].Version != 1 {
		t.Errorf("second page %+v, want the first change and the creation", second)
	}
	byOffset := e.versions("Ed", agent, httpapi.PageRequest{Limit: 1, Offset: 1})
	if len(byOffset.Versions) != 1 || byOffset.Versions[0].Version != 3 {
		t.Errorf("offset page %+v, want version 3", byOffset)
	}
	if _, err := e.service.Versions(t.Context(), e.users["Ed"], e.id(agent), httpapi.PageRequest{Limit: 2, Cursor: "!!"}); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("a bad cursor: %v", err)
	}
}

func TestVersionsAreForWhoeverCanSeeTheAgent(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	text := "Changed."
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &text}); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"Eve", "Vic"} {
		if _, err := e.service.Versions(t.Context(), e.users[who], e.id(agent), httpapi.PageRequest{Limit: 10}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v, want not found", who, err)
		}
	}
	for _, who := range []string{"Ed", "Ada"} {
		if got := e.versions(who, agent, httpapi.PageRequest{Limit: 10}); got.Total != 2 {
			t.Errorf("%s sees %d versions, want 2", who, got.Total)
		}
	}
	shared := foldertest.Open(t, e.d, "Shared")
	e.d.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, shared, agent.ObservationID)
	if got := e.versions("Vic", agent, httpapi.PageRequest{Limit: 10}); got.Total != 2 {
		t.Errorf("a viewer of the agent's observation sees %d versions, want 2", got.Total)
	}
	var unknown pgtype.UUID
	_ = unknown.Scan("11111111-1111-4111-8111-111111111111")
	if _, err := e.service.Versions(t.Context(), e.users["Ada"], unknown, httpapi.PageRequest{Limit: 10}); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown agent: %v", err)
	}
}

func TestAFieldEditAndATriggerEditAreVersionsMadeByHand(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	instructions := "Watch payments instead."
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &instructions}); err != nil {
		t.Fatal(err)
	}
	e.trigger("Ed", agent, schedule(60))
	listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})
	if len(listing.Versions) != 3 {
		t.Fatalf("%d versions, want 3", len(listing.Versions))
	}
	for _, v := range VersionsJSONOf(listing).Versions[:2] {
		if v.How == nil || *v.How != "edited" || v.RunID != nil {
			t.Errorf("version %v was made %v from run %v, want edited by hand from no run", v.Version, v.How, v.RunID)
		}
	}
}

func TestAnAppliedChangeNamesTheRunThatDraftedItToWhoeverOwnsThatDraft(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	run := e.record("Ed", &agent, `{"agent":{"number":1}}`)
	instructions := "Watch payments instead."
	if _, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &instructions}, RunID: run}); err != nil {
		t.Fatal(err)
	}
	later := "Watch refunds instead."
	if _, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 2, Patch: Patch{Instructions: &later}}); err != nil {
		t.Fatal(err)
	}
	mine := VersionsJSONOf(e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})).Versions
	if len(mine) != 3 {
		t.Fatalf("%d versions, want 3", len(mine))
	}
	if mine[0].How == nil || *mine[0].How != "asked_observer" || mine[0].RunID != nil {
		t.Errorf("a change applied with no run is %v from run %v, want asked_observer from none", mine[0].How, mine[0].RunID)
	}
	if mine[1].How == nil || *mine[1].How != "asked_observer" || mine[1].RunID == nil || *mine[1].RunID != run {
		t.Errorf("a change applied from a run is %v from run %v, want asked_observer from %s", mine[1].How, mine[1].RunID, run)
	}
	others := VersionsJSONOf(e.versions("Ada", agent, httpapi.PageRequest{Limit: 10})).Versions
	if others[1].How == nil || *others[1].How != "asked_observer" || others[1].RunID != nil {
		t.Errorf("another reader sees %v from run %v, want asked_observer and no run they cannot open", others[1].How, others[1].RunID)
	}
}

func TestAChangeAppliedFromADraftNoModelWroteIsMadeByHandWithNoRun(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	run, err := e.service.RecordDraft(t.Context(), e.users["Ed"], NewDraft{AgentID: e.id(agent), BaseVersion: agent.Version, Body: json.RawMessage(`{"agent":{"number":1}}`)})
	if err != nil {
		t.Fatal(err)
	}
	instructions := "Watch payments instead."
	if _, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), Change{BaseVersion: 1, Patch: Patch{Instructions: &instructions}, RunID: run}); err != nil {
		t.Fatal(err)
	}
	latest := VersionsJSONOf(e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})).Versions[0]
	if latest.How == nil || *latest.How != "edited" || latest.RunID != nil {
		t.Errorf("a change from a draft started by hand is %v from run %v, want edited by hand from no run", latest.How, latest.RunID)
	}
}

func TestTheVersionsRouteAnswersWhoCanSeeTheAgent(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"Watch it"}`), http.StatusCreated)
	id := created["id"].(string)
	if created["version"] != 1.0 {
		t.Errorf("created at version %v, want 1", created["version"])
	}
	decodeBody(t, e.do("Ed", http.MethodPatch, "/custom-agents/"+id, `{"instructions":"Watch it closely"}`), http.StatusOK)
	if got := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id, ""), http.StatusOK); got["version"] != 2.0 {
		t.Errorf("agent at version %v, want 2", got["version"])
	}

	page := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id+"/versions?limit=1", ""), http.StatusOK)
	versions := page["versions"].([]any)
	if len(versions) != 1 || page["total_count"] != 2.0 || page["next_cursor"] == nil {
		t.Fatalf("page %v", page)
	}
	latest := versions[0].(map[string]any)
	after := latest["after"].(map[string]any)
	if latest["version"] != 2.0 || after["instructions"] != "Watch it closely" || latest["before"].(map[string]any)["instructions"] != "Watch it" {
		t.Errorf("version %v", latest)
	}
	decodeBody(t, e.do("Ada", http.MethodGet, "/custom-agents/"+id+"/versions", ""), http.StatusOK)
	decodeBody(t, e.do("Eve", http.MethodGet, "/custom-agents/"+id+"/versions", ""), http.StatusNotFound)
	decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id+"/versions?limit=0", ""), http.StatusBadRequest)
	decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id+"/versions?cursor=!!", ""), http.StatusBadRequest)
}

func (e *env) updateTogether(agent Agent, patches ...Patch) {
	e.t.Helper()
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, len(patches))
	for i, p := range patches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = e.service.Update(e.t.Context(), e.users["Ed"], e.id(agent), p)
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			e.t.Fatalf("concurrent update %d: %v", i, err)
		}
	}
}

func TestConcurrentEditsOfDifferentFieldsAreBothKept(t *testing.T) {
	e := newEnv(t)
	for round := range 8 {
		agent := e.create("Ed", basic("Checkout "+string(rune('a'+round))))
		instructions, model := "Watch payments instead.", "small"
		e.updateTogether(agent, Patch{Instructions: &instructions}, Patch{Model: &model})

		got, err := e.service.Get(t.Context(), e.users["Ed"], e.id(agent))
		if err != nil {
			t.Fatal(err)
		}
		if got.Instructions != instructions || got.Model == nil || *got.Model != model || got.Version != 3 {
			t.Fatalf("round %d: agent %q model %v at version %d, want both edits at version 3", round, got.Instructions, got.Model, got.Version)
		}
		listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})
		if listing.Total != 3 {
			t.Fatalf("round %d: %d versions, want 3", round, listing.Total)
		}
		second, first := listing.Versions[0], listing.Versions[1]
		if len(first.Changed) != 1 || len(second.Changed) != 1 || first.Changed[0] == second.Changed[0] {
			t.Fatalf("round %d: versions changed %v then %v, want one different field each", round, first.Changed, second.Changed)
		}
		if !reflect.DeepEqual(*second.Before, first.After) {
			t.Fatalf("round %d: version 3 starts from %+v, not from the end of version 2 %+v", round, *second.Before, first.After)
		}
	}
}

func TestAnIdenticalConcurrentEditRecordsOneVersion(t *testing.T) {
	e := newEnv(t)
	for round := range 8 {
		agent := e.create("Ed", basic("Checkout "+string(rune('a'+round))))
		instructions := "Watch payments instead."
		e.updateTogether(agent, Patch{Instructions: &instructions}, Patch{Instructions: &instructions})
		if got := e.version(agent); got != 2 {
			t.Fatalf("round %d: version %d, want 2", round, got)
		}
		if listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10}); listing.Total != 2 {
			t.Fatalf("round %d: %d versions, want 2", round, listing.Total)
		}
	}
}

func TestCreatingAnAgentWritesVersionOneWithItsAuthorAndTriggers(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", withTriggers(basic("Checkout"), schedule(300)))
	listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})
	if listing.Total != 1 || len(listing.Versions) != 1 {
		t.Fatalf("versions %+v, want only version 1", listing)
	}
	v := listing.Versions[0]
	if v.Version != 1 || v.Before != nil || len(v.Changed) != 0 || v.How != "" || v.RestoredFrom != nil {
		t.Errorf("version 1 is %+v, want no before, no changed fields and no how", v)
	}
	if v.Actor.Kind != "user" || v.Actor.ID != e.users["Ed"].ID || v.Actor.Name != e.users["Ed"].Name {
		t.Errorf("version 1 was made by %+v, want Ed", v.Actor)
	}
	if v.After.Name != "Checkout" || v.After.Instructions != agent.Instructions || len(v.After.Triggers) != 1 {
		t.Errorf("version 1 holds %+v, want the created definition with its trigger", v.After)
	}
}

func TestAnUpdateWritesTheNextVersionByItsEditor(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	instructions := "Watch payments instead."
	if _, err := e.service.Update(t.Context(), e.users["Ada"], e.id(agent), Patch{Instructions: &instructions}); err != nil {
		t.Fatal(err)
	}
	got, err := e.service.Version(t.Context(), e.users["Ed"], e.id(agent), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Actor.ID != e.users["Ada"].ID || got.After.Instructions != instructions || got.Before == nil || got.Before.Instructions != agent.Instructions || got.How != howEdited {
		t.Errorf("version 2 is %+v, want Ada's edit from the created instructions", got)
	}
	if _, err := e.service.Version(t.Context(), e.users["Ed"], e.id(agent), 3); !errors.Is(err, ErrVersionNotFound) {
		t.Errorf("a version the agent never had: %v", err)
	}
}

func TestAnotherWorkspacesAgentHasNoVersionsHere(t *testing.T) {
	e := newEnv(t)
	other := dbtest.SeedWorkspace(t, e.d)
	foreign := e.scalar(`SELECT agent_id::text FROM custom_agent_versions WHERE workspace_id = $1`, other)
	id, err := db.ParseUUID(foreign)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.Versions(t.Context(), e.users["Ada"], id, httpapi.PageRequest{Limit: 10}); !errors.Is(err, ErrNotFound) {
		t.Errorf("listing another workspace's versions: %v", err)
	}
	if _, err := e.service.Version(t.Context(), e.users["Ada"], id, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("reading another workspace's version: %v", err)
	}
	if _, err := e.service.Revert(t.Context(), e.users["Ada"], id, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("reverting another workspace's agent: %v", err)
	}
}

func TestDeletingAnAgentKeepsItsVersions(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM custom_agent_versions WHERE agent_id = $1::uuid`, agent.ID); got != "1" {
		t.Errorf("%s versions left after the agent was deleted, want 1", got)
	}
}

func TestRevertRestoresAnEarlierDefinitionAsANewVersion(t *testing.T) {
	e := newTriggerEnv(t)
	in := withTriggers(basic("Checkout"), schedule(300))
	in.DatasourceUIDs = []string{"loki"}
	agent := e.create("Ed", in)
	id := e.id(agent)
	name, instructions, model := "Payments", "Watch payments instead.", "small"
	if _, err := e.service.Update(t.Context(), e.users["Ed"], id, Patch{Name: &name, Instructions: &instructions, Model: &model, DatasourceUIDs: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	e.trigger("Ed", agent, schedule(60))
	for _, tr := range e.triggersOf(agent) {
		if tr.Schedule.IntervalSeconds == 300 {
			if err := e.service.DeleteTrigger(t.Context(), e.users["Ed"], id, mustUUID(t, tr.ID)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := e.version(agent); got != 4 {
		t.Fatalf("agent at version %d before the revert, want 4", got)
	}

	back, err := e.service.Revert(t.Context(), e.users["Ed"], id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if back.Version != 5 || back.Name != "Checkout" || back.Instructions != agent.Instructions || back.Model != nil || !reflect.DeepEqual(back.DatasourceUIDs, []string{"loki"}) {
		t.Errorf("reverted agent %+v, want version 5 holding version 1's fields", back)
	}
	triggers := e.triggersOf(agent)
	if len(triggers) != 1 || triggers[0].Schedule == nil || triggers[0].Schedule.IntervalSeconds != 300 {
		t.Errorf("triggers %+v, want only the original schedule", triggers)
	}

	listing := e.versions("Ed", agent, httpapi.PageRequest{Limit: 10})
	latest := listing.Versions[0]
	if listing.Total != 5 || latest.Version != 5 || latest.RestoredFrom == nil || *latest.RestoredFrom != 1 || latest.How != howEdited {
		t.Fatalf("latest version %+v of %d, want 5 restored from 1, edited", latest, listing.Total)
	}
	first := listing.Versions[4]
	if latest.After.Name != first.After.Name || latest.After.Instructions != first.After.Instructions ||
		!reflect.DeepEqual(latest.After.DatasourceUIDs, first.After.DatasourceUIDs) || latest.After.Model != nil ||
		len(latest.After.Triggers) != 1 || latest.After.Triggers[0].CooldownSeconds != first.After.Triggers[0].CooldownSeconds {
		t.Errorf("version 5 holds %+v, want version 1's definition %+v", latest.After, first.After)
	}
	if got := len(e.d.AuditEvents(t, "custom_agent.update")); got != 4 {
		t.Errorf("%d update events, want one for each of versions 2 to 5", got)
	}
}

func TestRevertToTheDefinitionTheAgentHasAnswersNothingChanged(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	if _, err := e.service.Revert(t.Context(), e.users["Ed"], e.id(agent), 1); !errors.Is(err, ErrVersionIsCurrent) {
		t.Errorf("revert to the present definition: %v", err)
	}
	if got := e.version(agent); got != 1 {
		t.Errorf("version %d after a refused revert, want 1", got)
	}
}

func TestRevertFollowsWhoMayUpdateTheAgent(t *testing.T) {
	e := newEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	text := "Changed."
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{Instructions: &text}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.service.Revert(t.Context(), e.users["Eve"], e.id(agent), 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("a user who cannot see the agent: %v, want not found", err)
	}
	shared := foldertest.Open(t, e.d, "Shared")
	e.d.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, shared, agent.ObservationID)
	if _, err := e.service.Revert(t.Context(), e.users["Vic"], e.id(agent), 1); err == nil {
		t.Error("a viewer of the agent reverted it")
	}
	if got := e.version(agent); got != 2 {
		t.Errorf("version %d after refused reverts, want 2", got)
	}
	if _, err := e.service.Revert(t.Context(), e.users["Ada"], e.id(agent), 1); err != nil {
		t.Errorf("an Admin reverting: %v", err)
	}
}

func TestTheRevertRouteAnswersTheRestoredAgent(t *testing.T) {
	e := newEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"Watch it"}`), http.StatusCreated)
	id := created["id"].(string)
	decodeBody(t, e.do("Ed", http.MethodPatch, "/custom-agents/"+id, `{"instructions":"Watch it closely"}`), http.StatusOK)

	one := decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id+"/versions/1", ""), http.StatusOK)
	if one["version"] != 1.0 || one["before"] != nil || one["after"].(map[string]any)["instructions"] != "Watch it" {
		t.Errorf("version 1 %v", one)
	}
	decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id+"/versions/9", ""), http.StatusNotFound)
	decodeBody(t, e.do("Ed", http.MethodGet, "/custom-agents/"+id+"/versions/0", ""), http.StatusBadRequest)
	decodeBody(t, e.do("Eve", http.MethodGet, "/custom-agents/"+id+"/versions/1", ""), http.StatusNotFound)

	decodeBody(t, e.do("Eve", http.MethodPost, "/custom-agents/"+id+"/versions/1/revert", ""), http.StatusNotFound)
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/versions/9/revert", ""), http.StatusNotFound)
	back := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/versions/1/revert", ""), http.StatusOK)
	if back["version"] != 3.0 || back["instructions"] != "Watch it" {
		t.Errorf("reverted agent %v, want version 3 with the first instructions", back)
	}
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+id+"/versions/3/revert", ""), http.StatusBadRequest)
}
