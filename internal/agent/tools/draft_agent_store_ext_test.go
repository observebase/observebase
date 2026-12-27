package tools_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/studio"
)

func pointerTo[T any](v T) *T { return &v }

func runIDOf(t *testing.T, draft map[string]any) string {
	t.Helper()
	id, _ := draft["run_id"].(string)
	if id == "" {
		t.Fatalf("a draft without a run_id: %v", draft)
	}
	return id
}

func TestDraftAgentKeepsEachDraftOnAHiddenRunWithItsUsage(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	priced := called("submit_agent", agentSubmission(nil))
	priced.turn.Usage = tools.DraftUsage{InputTokens: 200, OutputTokens: 80}
	priced.cost = pointerTo(0.02)
	first := draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout"}, priced))
	runID := runIDOf(t, first)

	if n := w.count(`SELECT count(*) FROM runs WHERE id = $1 AND kind = 'draft' AND origin = 'system' AND state = 'succeeded' AND requested_by_id = $2
		AND (usage->>'model_calls')::int = 1 AND (usage->>'input_tokens')::int = 200 AND (usage->>'output_tokens')::int = 80 AND (usage->>'cost_usd')::float8 = 0.02`, runID, w.editor.ID); n != 1 {
		t.Errorf("%d draft runs match the drafting call and its priced usage, want 1", n)
	}
	if n := w.count(`SELECT count(*) FROM run_drafts WHERE run_id = $1 AND kind = 'agent' AND agent_id IS NULL AND body #>> '{agent,name}' = 'Checkout watcher'`, runID); n != 1 {
		t.Errorf("%d draft outputs hold the drafted agent, want 1", n)
	}
	if empty, ok := first["tell_user_ids"].([]any); !ok || len(empty) != 0 || first["model"] != nil || first["effort"] != nil {
		t.Errorf("a new draft carries tell %v, model %v and effort %v, want none", first["tell_user_ids"], first["model"], first["effort"])
	}

	second := draftOf(t, w.agentDraft(model, map[string]any{"request": "and cart", "previous": first}, called("submit_agent", agentSubmission(map[string]any{"instructions": "Watch checkout and cart."}))))
	if again := runIDOf(t, second); again == runID {
		t.Errorf("the revision reused run %s, want its own run", runID)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE kind = 'draft' AND id <> $1 AND (usage->>'model_calls')::int = 1 AND usage->>'cost_usd' IS NULL`, runID); n != 1 {
		t.Errorf("%d unpriced draft runs, want the revision's, never priced as zero", n)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE kind = 'draft'`); n != 2 {
		t.Errorf("%d draft runs, want 2", n)
	}

	if listed := w.ok(w.editor, "list_runs", map[string]any{}); strings.Contains(listed.raw, runID) {
		t.Errorf("list_runs shows the draft run: %s", listed.raw)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE intent <> 'suggest' AND origin <> 'system'`); n != 0 {
		t.Errorf("%d runs in the run lists after two drafts, want none", n)
	}
}

func TestDraftAgentKeepsWhoIsToldAndTheModelOfTheAgentItChanges(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "triggers": []any{onNewObservations}, "tell_user_ids": []string{w.admin.ID}, "model": "haiku", "effort": "low"}).str("id")

	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "spend less", "agent_id": id}, called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "triggers": []any{onNewObservations}}))))
	if got, _ := draft["tell_user_ids"].([]any); !slices.Equal(got, []any{w.admin.ID}) || draft["model"] != "haiku" || draft["effort"] != "low" {
		t.Errorf("a change starts from the agent's tell %v, model %v and effort %v", draft["tell_user_ids"], draft["model"], draft["effort"])
	}
	if fields, _ := changeOf(t, draft)["fields"].([]any); !slices.Equal(fields, []any{"budget"}) {
		t.Errorf("the change moves %v, want only the budget, since the model cannot pick tell and model", fields)
	}
}

func TestEditAgentDraftChangesTheStoredDraftAndChecksItLikeADrafted(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout"}, called("submit_agent", agentSubmission(nil))))
	runID := runIDOf(t, draft)
	ctx := as(t.Context(), w.editor)

	edited, err := w.reg.EditAgentDraft(ctx, runID, tools.AgentDraftEdit{
		Instructions: pointerTo(" Watch checkout and the cart. "), TellUserIDs: pointerTo([]string{w.admin.ID}),
		Model: pointerTo("haiku"), Effort: pointerTo("low"), CostCapUSD: studio.LimitOf(pointerTo(0.3)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if edited.RunID != runID || edited.Number != 2 || edited.Instructions != "Watch checkout and the cart." || !studio.SameLimit(edited.CostCapUSD.USD, pointerTo(0.3)) ||
		edited.EditedBy == nil || edited.EditedBy.ID != w.editor.ID || !slices.Equal(edited.TellUserIDs, []string{w.admin.ID}) ||
		edited.Model == nil || *edited.Model != "haiku" || edited.Effort == nil || *edited.Effort != "low" {
		t.Errorf("edited = %+v", edited)
	}
	if want := []string{"instructions", "tell", "model", "budget"}; !slices.Equal(edited.Changed, want) {
		t.Errorf("changed = %v, want %v", edited.Changed, want)
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE kind = 'draft'`); n != 1 {
		t.Errorf("%d draft runs after an edit, want the same one", n)
	}
	if n := w.count(`SELECT count(*) FROM run_drafts WHERE run_id = $1 AND kind = 'agent' AND body #>> '{agent,number}' = '2' AND body #>> '{agent,edited_by,id}' = $2`, runID, w.editor.ID); n != 1 {
		t.Errorf("%d stored drafts carry the edit, want 1", n)
	}

	next := draftOf(t, w.agentDraft(model, map[string]any{"request": "also the payments service", "previous": edited}, called("submit_agent", agentSubmission(map[string]any{"instructions": "Watch checkout and the cart.", "cost_cap_usd": 0.3}))))
	if got, _ := next["tell_user_ids"].([]any); !slices.Equal(got, []any{w.admin.ID}) || next["model"] != "haiku" {
		t.Errorf("a revision of an edited draft dropped tell %v or model %v", next["tell_user_ids"], next["model"])
	}
}

func TestEditAgentDraftRefusesWhatADraftWouldRefuseAndLeavesTheDraft(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	runID := runIDOf(t, draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout"}, called("submit_agent", agentSubmission(nil)))))
	ctx := as(t.Context(), w.editor)

	for name, edit := range map[string]tools.AgentDraftEdit{
		"a model that is not offered": {Model: pointerTo("no-such-model")},
		"a user who is not here":      {TellUserIDs: pointerTo([]string{"00000000-0000-0000-0000-0000000000aa"})},
		"a tell id that is not one":   {TellTeamIDs: pointerTo([]string{"nope"})},
		"a datasource that is gone":   {DatasourceUIDs: pointerTo([]string{"nope"})},
		"a name left empty":           {Name: pointerTo("  ")},
		"a budget of zero":            {CostCapUSD: studio.LimitOf(pointerTo(0.0))},
		"nothing to change":           {},
	} {
		if _, err := w.reg.EditAgentDraft(ctx, runID, edit); err == nil {
			t.Errorf("%s: edited", name)
		}
	}
	if n := w.count(`SELECT count(*) FROM run_drafts WHERE run_id = $1 AND body #>> '{agent,number}' = '1' AND body #>> '{agent,edited_by}' IS NULL`, runID); n != 1 {
		t.Errorf("the draft changed after refused edits")
	}

	if _, err := w.reg.EditAgentDraft(as(t.Context(), w.admin), runID, tools.AgentDraftEdit{Name: pointerTo("Mine now")}); !errors.Is(err, studio.ErrDraftNotFound) {
		t.Errorf("another user's edit: %v, want the draft not found", err)
	}
	if _, err := w.reg.EditAgentDraft(ctx, "00000000-0000-0000-0000-000000000001", tools.AgentDraftEdit{Name: pointerTo("x")}); !errors.Is(err, studio.ErrDraftNotFound) {
		t.Errorf("an unknown run: %v, want the draft not found", err)
	}
	if _, err := w.reg.EditAgentDraft(as(t.Context(), w.viewer), runID, tools.AgentDraftEdit{Name: pointerTo("x")}); err == nil {
		t.Errorf("a viewer edited a draft")
	}
}

func TestMergeAgentDraftByRunIdAppliesTheEditedDraftOnce(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "cost_cap_usd": 0.5, "monthly_cap_usd": 20, "triggers": []any{onNewObservations, everyHour}}).str("id")
	version := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id}).body["version"].(float64)
	draft := draftOf(t, w.agentDraft(model, map[string]any{"request": "stop the hourly run, spend less", "agent_id": id}, called("submit_agent", agentSubmission(map[string]any{"cost_cap_usd": 0.25, "triggers": []any{onNewObservations}}))))
	runID := runIDOf(t, draft)

	if _, err := w.reg.EditAgentDraft(as(t.Context(), w.editor), runID, tools.AgentDraftEdit{CostCapUSD: studio.LimitOf(pointerTo(0.2)), TellUserIDs: pointerTo([]string{w.admin.ID}), Model: pointerTo("haiku")}); err != nil {
		t.Fatal(err)
	}

	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id}), "invalid_request")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": runID, "draft": draft}), "invalid_request")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "draft": draft, "base_version": 1}), "invalid_request")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": runID, "base_version": 99}), "version_conflict")
	wantCode(t, w.call(w.admin, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": runID}), "not_found")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": "00000000-0000-0000-0000-000000000001"}), "not_found")
	other := w.customAgent(map[string]any{"name": "Other watcher"}).str("id")
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": other, "run_id": runID}), "invalid_request")
	newDraft := runIDOf(t, draftOf(t, w.agentDraft(model, map[string]any{"request": "watch the cart"}, called("submit_agent", agentSubmission(map[string]any{"name": "Cart watcher"})))))
	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": newDraft}), "invalid_request")

	merged := w.ok(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": runID, "base_version": version})
	if merged.body["version"] != version+1 || merged.body["cost_cap_usd"] != 0.2 || merged.body["model"] != "haiku" {
		t.Errorf("merged = %s, want version %v with the edited budget and model", merged.raw, version+1)
	}
	tell, _ := merged.body["tell"].(map[string]any)
	if users, _ := tell["users"].([]any); len(users) != 1 {
		t.Errorf("merged tell = %v, want the user the edit added", tell)
	}
	if kinds := w.triggerIDs(id); kinds["schedule"] != "" || kinds["event"] == "" {
		t.Errorf("triggers after the merge = %v, want the hourly run gone", kinds)
	}

	wantCode(t, w.call(w.editor, "merge_agent_draft", map[string]any{"agent_id": id, "run_id": runID}), "version_conflict")
	if _, err := w.reg.EditAgentDraft(as(t.Context(), w.editor), runID, tools.AgentDraftEdit{Name: pointerTo("Renamed")}); err == nil {
		t.Errorf("a dead draft was edited")
	} else {
		var invalid *studio.InvalidInputError
		if !errors.As(err, &invalid) || invalid.Code != studio.CodeVersionConflict {
			t.Errorf("editing a dead draft: %v, want version_conflict", err)
		}
	}
}

func TestStartAgentChangeKeepsTheAgentAsItIsAndLetsEveryFieldAndTriggerBeEditedWithoutAModel(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}, "triggers": []any{onNewObservations, everyHour}}).str("id")
	version := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id}).body["version"].(float64)
	ctx := as(t.Context(), w.editor)

	started, err := w.reg.StartAgentChange(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	draft := started.Draft
	if draft == nil || draft.RunID == "" || draft.Number != 1 || draft.Change == nil || len(draft.Change.Rows) != 0 || len(draft.Change.AddTriggers) != 0 || len(draft.Change.RemoveTriggers) != 0 ||
		draft.Change.FromVersion != int(version) || draft.Change.ToVersion != int(version)+1 || len(draft.Triggers) != 2 || draft.Name != "Checkout watcher" {
		t.Fatalf("started = %+v", started)
	}
	if len(model.asked) != 0 {
		t.Errorf("starting a change asked the model %d times", len(model.asked))
	}
	if n := w.count(`SELECT count(*) FROM runs WHERE kind = 'draft' AND id = $1`, draft.RunID); n != 1 {
		t.Errorf("%d draft runs for the started change, want 1", n)
	}

	var triggers []studio.TriggerRequest
	if err := json.Unmarshal([]byte(`[{"kind":"event","event":{"types":["observation.created"]}},{"kind":"schedule","schedule":{"interval_seconds":7200}}]`), &triggers); err != nil {
		t.Fatal(err)
	}
	edited, err := w.reg.EditAgentDraft(ctx, draft.RunID, tools.AgentDraftEdit{Triggers: &triggers, Name: pointerTo("Checkout guardian")})
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]int{}
	for _, row := range edited.Change.Rows {
		fields[row.Field+"/"+row.State]++
	}
	if len(edited.Change.Rows) != 3 || fields["name/changed"] != 1 || fields["trigger/added"] != 1 || fields["trigger/removed"] != 1 || len(edited.Backtests) == 0 {
		t.Errorf("rows after a hand edit = %+v, backtests = %+v", edited.Change.Rows, edited.Backtests)
	}

	applied, err := w.reg.ApplyAgentDraftRun(ctx, id, draft.RunID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if applied.Version != int(version)+1 || applied.Name != "Checkout guardian" {
		t.Errorf("applied = %+v", applied)
	}
	wantIn(t, w.ok(w.editor, "list_agent_versions", map[string]any{"id": id}), `"how":"edited"`, `"run_id":null`)
	if len(model.asked) != 0 {
		t.Errorf("editing and applying by hand asked the model %d times", len(model.asked))
	}

	if _, err := w.reg.StartAgentChange(as(t.Context(), w.viewer), id); err == nil {
		t.Errorf("a viewer started a change")
	}
	if _, err := w.reg.StartAgentChange(ctx, "nope"); !errors.Is(err, studio.ErrNotFound) {
		t.Errorf("an id that is not one: %v, want not found", err)
	}
}
