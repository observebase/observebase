package tools_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) customAgent(extra map[string]any) out {
	w.t.Helper()
	input := map[string]any{"name": "Checkout watcher", "instructions": "Watch checkout for errors.", "tools": []string{"list_dashboards", "query_range"}}
	for k, v := range extra {
		input[k] = v
	}
	return w.ok(w.editor, "create_custom_agent", input)
}

func TestCustomAgentsAreManagedFromMCP(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	created := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}})
	id := created.str("id")
	if created.str("state") != "active" || created.str("observation_id") == "" || id == "" {
		t.Fatalf("create_custom_agent = %s", created.raw)
	}
	if w.count(`SELECT count(*) FROM observations WHERE id = $1`, created.str("observation_id")) != 1 {
		t.Errorf("the agent has no observation: %s", created.raw)
	}

	wantCode(t, w.call(w.viewer, "create_custom_agent", map[string]any{"name": "Nope", "instructions": "x"}), "forbidden_role")
	wantCode(t, w.call(w.editor, "create_custom_agent", map[string]any{"name": "Bad tool", "instructions": "x", "tools": []string{"create_dashboard"}}), "tool_not_allowed")
	wantCode(t, w.call(w.editor, "create_custom_agent", map[string]any{"name": "checkout WATCHER", "instructions": "x"}), "custom_agent_name_taken")

	listed := w.ok(w.editor, "list_custom_agents", nil)
	if len(listed.list("custom_agents")) != 1 {
		t.Errorf("list_custom_agents = %s", listed.raw)
	}
	wantTotalCount(t, listed, 1)
	got := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id})
	wantIn(t, got, "Checkout watcher", "list_dashboards")

	wantCode(t, w.call(w.viewer, "pause_custom_agent", map[string]any{"id": id}), "not_found")
	updated := w.ok(w.editor, "update_custom_agent", map[string]any{"id": id, "instructions": "Watch checkout and cart."})
	wantIn(t, updated, "Watch checkout and cart.")
	wantCode(t, w.call(w.editor, "update_custom_agent", map[string]any{"id": id}), "invalid_request")

	paused := w.ok(w.editor, "pause_custom_agent", map[string]any{"id": id})
	if paused.str("state") != "paused" {
		t.Errorf("pause_custom_agent = %s", paused.raw)
	}
	wantCode(t, w.call(w.editor, "run_custom_agent", map[string]any{"id": id}), "invalid_transition")
	wantCode(t, w.call(w.editor, "pause_custom_agent", map[string]any{"id": id}), "invalid_transition")
	resumed := w.ok(w.editor, "resume_custom_agent", map[string]any{"id": id})
	if resumed.str("state") != "active" {
		t.Errorf("resume_custom_agent = %s", resumed.raw)
	}
	wantCode(t, w.call(w.editor, "get_custom_agent", map[string]any{"id": "not-a-uuid"}), "invalid_request")
}

func TestARunOfACustomAgentKeepsItsFindingInTheAgentsObservation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	created := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}})
	started := w.ok(w.editor, "run_custom_agent", map[string]any{"id": created.str("id")})
	runID := started.str("run_id")
	if runID == "" {
		t.Fatalf("run_custom_agent = %s", started.raw)
	}

	row, err := revisions.LoadRun(w.t.Context(), w.db.Queries(), mustID(t, runID))
	if err != nil {
		t.Fatal(err)
	}
	run, err := tools.RunFor(revisions.RequestOf(row))
	if err != nil {
		t.Fatal(err)
	}
	if run.CustomAgent != created.str("id") || run.Mode != tools.ModeInvestigate {
		t.Fatalf("run = %+v", run)
	}

	finding := map[string]any{"title": "Checkout errors", "markdown": "Checkout returns 500s.", "evidence": []any{rawJSON(upPanel)}, "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z"}
	w.okIn(w.editor, run, "save_answer", finding)
	if n := w.count(`SELECT count(*) FROM observations WHERE id = $1`, created.str("observation_id")); n != 1 {
		t.Fatalf("observation count %d", n)
	}
	wantCode(t, w.callIn(w.editor, run, "query_instant", map[string]any{"datasource": "prom", "query": "vector(1)"}), tools.CodeToolNotAllowed)
	for _, tl := range w.reg.List() {
		if tl.Name == "run_custom_agent" && tl.OfferedInRun(run) {
			t.Error("a run is offered run_custom_agent")
		}
	}
}

func TestACustomAgentsMonthlyBudgetIsSetAndRaisedFromMCP(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	created := w.customAgent(map[string]any{"name": "Budgeted", "monthly_cap_usd": 30})
	wantIn(t, created, `"monthly_cap_usd":30`, `"spent_this_month_usd":0`)
	id := created.str("id")

	wantCode(t, w.call(w.editor, "update_custom_agent", map[string]any{"id": id, "cost_cap_usd": 31}), "invalid_custom_agent")
	raised := w.ok(w.editor, "update_custom_agent", map[string]any{"id": id, "monthly_cap_usd": 60, "cost_cap_usd": 31})
	wantIn(t, raised, `"monthly_cap_usd":60`)
}

func TestTriggersOfACustomAgentAreManagedFromMCP(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.customAgent(map[string]any{"name": "Triggered"}).str("id")

	empty := w.ok(w.editor, "list_agent_triggers", map[string]any{"id": id})
	if len(empty.list("triggers")) != 0 {
		t.Fatalf("list_agent_triggers = %s", empty.raw)
	}

	draft := map[string]any{"id": id, "kind": "schedule", "schedule": map[string]any{"interval_seconds": 3600}}
	wantIn(t, w.ok(w.editor, "backtest_agent_trigger", draft), `"would_wake":168`)
	wantCode(t, w.call(w.editor, "backtest_agent_trigger", map[string]any{"id": "nope", "kind": "schedule"}), "invalid_request")
	wantCode(t, w.call(w.viewer, "backtest_agent_trigger", draft), "not_found")

	unsaved := map[string]any{"kind": "schedule", "schedule": map[string]any{"interval_seconds": 3600}, "cost_cap_usd": 2.0}
	wantIn(t, w.ok(w.editor, "backtest_agent_trigger", unsaved), `"would_wake":168`, `"upper_bound_spend_usd":336`)
	wantCode(t, w.call(w.editor, "backtest_agent_trigger", map[string]any{"id": id, "kind": "schedule", "schedule": map[string]any{"interval_seconds": 3600}, "cost_cap_usd": 2.0}), "invalid_request")
	if got := w.call(w.viewer, "backtest_agent_trigger", unsaved); got.code() == "" {
		t.Errorf("a viewer backtested a trigger of an unsaved agent: %s", got.raw)
	}

	created := w.ok(w.editor, "create_agent_trigger", draft)
	triggerID := created.str("id")
	if triggerID == "" || created.str("kind") != "schedule" {
		t.Fatalf("create_agent_trigger = %s", created.raw)
	}
	wantCode(t, w.call(w.editor, "create_agent_trigger", map[string]any{"id": "nope", "kind": "schedule"}), "invalid_request")
	wantCode(t, w.call(w.editor, "create_agent_trigger", map[string]any{"id": id, "kind": "schedule", "schedule": map[string]any{"interval_seconds": 5}}), "invalid_trigger")

	listed := w.ok(w.editor, "list_agent_triggers", map[string]any{"id": id})
	if len(listed.list("triggers")) != 1 {
		t.Fatalf("list_agent_triggers = %s", listed.raw)
	}
	wantCode(t, w.call(w.editor, "list_agent_triggers", map[string]any{"id": "nope"}), "invalid_request")

	paused := w.ok(w.editor, "update_agent_trigger", map[string]any{"id": id, "trigger_id": triggerID, "state": "paused"})
	if paused.str("state") != "paused" {
		t.Fatalf("update_agent_trigger = %s", paused.raw)
	}
	wantCode(t, w.call(w.editor, "update_agent_trigger", map[string]any{"id": id, "trigger_id": triggerID}), "invalid_request")
	wantCode(t, w.call(w.editor, "update_agent_trigger", map[string]any{"id": id, "trigger_id": "nope", "state": "active"}), "invalid_request")
	wantCode(t, w.call(w.editor, "update_agent_trigger", map[string]any{"id": "nope", "trigger_id": triggerID, "state": "active"}), "invalid_request")

	wakes := w.ok(w.editor, "list_agent_wakes", map[string]any{"id": id, "trigger_id": triggerID, "limit": 5})
	if len(wakes.list("wakes")) != 0 {
		t.Fatalf("list_agent_wakes = %s", wakes.raw)
	}
	wantCode(t, w.call(w.editor, "list_agent_wakes", map[string]any{"id": id, "trigger_id": "nope"}), "invalid_request")
	wantCode(t, w.call(w.editor, "list_agent_wakes", map[string]any{"id": id, "limit": 500}), "invalid_request")
	wantCode(t, w.call(w.editor, "list_agent_wakes", map[string]any{"id": "nope"}), "invalid_request")
}

func TestARealProviderRefusesATriggerCreatedActiveFromMCP(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil, func(d *tools.Deps, _ *datasource.Registry) { d.CustomAgents.TriggersStartPaused = true })
	id := w.customAgent(map[string]any{"name": "Real"}).str("id")

	got := w.call(w.editor, "create_agent_trigger", map[string]any{"id": id, "kind": "schedule", "schedule": map[string]any{"interval_seconds": 60}, "state": "active"})
	wantCode(t, got, "invalid_trigger")
	wantIn(t, got, "update")
	created := w.ok(w.editor, "create_agent_trigger", map[string]any{"id": id, "kind": "schedule", "schedule": map[string]any{"interval_seconds": 60}})
	if created.str("state") != "paused" {
		t.Errorf("create_agent_trigger = %s, want it paused", created.raw)
	}
}

func TestACustomAgentIsCreatedWithItsTriggersFromMCP(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	every := map[string]any{"kind": "schedule", "schedule": map[string]any{"interval_seconds": 3600}}
	created := w.customAgent(map[string]any{"name": "With triggers", "triggers": []any{every}})
	listed := w.ok(w.editor, "list_agent_triggers", map[string]any{"id": created.str("id")})
	if len(listed.list("triggers")) != 1 {
		t.Fatalf("list_agent_triggers = %s", listed.raw)
	}

	tooFast := map[string]any{"kind": "schedule", "schedule": map[string]any{"interval_seconds": 5}}
	wantCode(t, w.call(w.editor, "create_custom_agent", map[string]any{"name": "Refused", "instructions": "x", "triggers": []any{every, tooFast}}), "invalid_trigger")
	if n := w.count(`SELECT count(*) FROM agents WHERE name = 'Refused'`); n != 0 {
		t.Errorf("%d agents saved with a refused trigger, want none", n)
	}
}

func TestCreateCustomAgentRefusesAProtocolSoNoMCPToolAddsAnA2AAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	for _, input := range []map[string]any{
		{"name": "Triage", "instructions": "x", "protocol": "a2a"},
		{"name": "Triage", "instructions": "x", "protocol": "a2a", "card_url": "https://triage.example.com"},
	} {
		wantCode(t, w.call(w.admin, "create_custom_agent", input), "invalid_request")
	}
	if n := w.count(`SELECT count(*) FROM agents WHERE protocol = 'a2a' OR name = 'Triage'`); n != 0 {
		t.Errorf("%d agents saved", n)
	}
}

func TestNoMCPToolChangesPausesOrResumesAnA2AAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.ok(w.admin, "create_custom_agent", map[string]any{"name": "Triage", "instructions": "x"}).body["id"]
	w.exec(`UPDATE agents SET kind = 'a2a', builtin = false, protocol = 'a2a', card_url = 'https://triage.example.com', endpoint_url = 'https://triage.example.com/a2a' WHERE id = $1`, id)

	wantCode(t, w.call(w.admin, "update_custom_agent", map[string]any{"id": id, "name": "Renamed"}), "a2a_agent_admin_only")
	wantCode(t, w.call(w.admin, "pause_custom_agent", map[string]any{"id": id}), "a2a_agent_admin_only")
	w.exec(`UPDATE agents SET state = 'paused' WHERE id = $1`, id)
	wantCode(t, w.call(w.admin, "resume_custom_agent", map[string]any{"id": id}), "a2a_agent_admin_only")
	if n := w.count(`SELECT count(*) FROM agents WHERE id = $1 AND name = 'Triage' AND state = 'paused'`, id); n != 1 {
		t.Error("an MCP tool changed the A2A agent")
	}
	wantCode(t, w.call(w.viewer, "pause_custom_agent", map[string]any{"id": id}), "not_found")
}

func TestNoMCPToolAddsChangesOrSwitchesAnA2AAgentsTrigger(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.ok(w.admin, "create_custom_agent", map[string]any{"name": "Triage", "instructions": "x"}).body["id"]
	schedule := map[string]any{"id": id, "kind": "schedule", "schedule": map[string]any{"interval_seconds": 3600}}
	triggerID := w.ok(w.admin, "create_agent_trigger", schedule).str("id")
	w.exec(`UPDATE agents SET kind = 'a2a', builtin = false, protocol = 'a2a', card_url = 'https://triage.example.com', endpoint_url = 'https://triage.example.com/a2a' WHERE id = $1`, id)

	wantCode(t, w.call(w.admin, "create_agent_trigger", schedule), "a2a_agent_admin_only")
	wantCode(t, w.call(w.admin, "update_agent_trigger", map[string]any{"id": id, "trigger_id": triggerID, "state": "paused"}), "a2a_agent_admin_only")
	wantCode(t, w.call(w.admin, "update_agent_trigger", map[string]any{"id": id, "trigger_id": triggerID, "cooldown_seconds": 600}), "a2a_agent_admin_only")
	if n := w.count(`SELECT count(*) FROM agent_triggers WHERE agent_id = $1 AND state = 'active' AND cooldown_seconds <> 600`, id); n != 1 {
		t.Error("an MCP tool changed an A2A agent's triggers")
	}
	if listed := w.ok(w.admin, "list_agent_triggers", map[string]any{"id": id}); len(listed.list("triggers")) != 1 {
		t.Errorf("list_agent_triggers = %s", listed.raw)
	}
}

func TestTheVersionsOfACustomAgentAreListedFromMCP(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.customAgent(map[string]any{"name": "Versioned"}).str("id")

	if got := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id}); len(got.list("versions")) != 1 {
		t.Fatalf("list_agent_versions of a new agent = %s, want only version 1", got.raw)
	}
	w.ok(w.editor, "update_custom_agent", map[string]any{"id": id, "instructions": "Watch payments."})
	w.ok(w.editor, "update_custom_agent", map[string]any{"id": id, "tools": []any{"query_range"}})
	w.ok(w.editor, "pause_custom_agent", map[string]any{"id": id})

	all := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id})
	if len(all.list("versions")) != 3 {
		t.Fatalf("list_agent_versions = %s, want three versions and no entry for the pause", all.raw)
	}
	wantIn(t, all, `"version":3`, `"version":2`, `"version":1`, `"total_count":3`, `"instructions":"Watch payments."`)

	first := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id, "limit": 1})
	if len(first.list("versions")) != 1 || first.str("next_cursor") == "" {
		t.Fatalf("a page of one = %s, want a next cursor", first.raw)
	}
	rest := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id, "limit": 1, "cursor": first.str("next_cursor")})
	wantIn(t, rest, `"version":2`)

	wantCode(t, w.call(w.viewer, "list_agent_versions", map[string]any{"id": id}), "not_found")
	wantCode(t, w.call(w.editor, "list_agent_versions", map[string]any{"id": "nope"}), "invalid_request")
	wantCode(t, w.call(w.editor, "list_agent_versions", map[string]any{"id": id, "limit": 500}), "invalid_request")
	wantCode(t, w.call(w.editor, "list_agent_versions", map[string]any{"id": id, "cursor": "!!"}), "invalid_request")
}

func TestAVeryLongVersionIsClippedInsteadOfRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.customAgent(map[string]any{"name": "Long", "instructions": strings.Repeat("あ", 4000)}).str("id")
	w.ok(w.editor, "update_custom_agent", map[string]any{"id": id, "instructions": strings.Repeat("い", 4000)})
	w.ok(w.editor, "update_custom_agent", map[string]any{"id": id, "tools": []any{"query_range"}})

	clipped := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id, "limit": 1})
	wantIn(t, clipped, `"version":3`)
	if strings.Contains(clipped.raw, `"instructions"`) || strings.Contains(clipped.raw, `"truncated"`) {
		t.Errorf("a version that changed only the tools keeps %d bytes of instructions: %.200s", len(clipped.raw), clipped.raw)
	}

	long := w.ok(w.editor, "list_agent_versions", map[string]any{"id": id, "limit": 1, "cursor": clipped.str("next_cursor")})
	versions := long.list("versions")
	if len(versions) != 1 {
		t.Fatalf("list_agent_versions = %.300s, want the long version, clipped", long.raw)
	}
	changed := versions[0].(map[string]any)
	if changed["truncated"] != true {
		t.Errorf("the long version is not marked truncated: %.300s", long.raw)
	}
	for _, side := range []string{"before", "after"} {
		text, _ := changed[side].(map[string]any)["instructions"].(string)
		if text == "" || len([]rune(text)) >= 4000 {
			t.Errorf("%s instructions hold %d runes, want a clipped, non-empty text", side, len([]rune(text)))
		}
		if _, kept := changed[side].(map[string]any)["tools"]; kept {
			t.Errorf("%s keeps tools, which did not change", side)
		}
	}
	if len(long.raw) > 16<<10 {
		t.Errorf("the answer is %d bytes", len(long.raw))
	}
}

func TestWithTheBuiltInAgentOffRunCustomAgentRefusesABuiltInAgentAndNotAnA2AAgent(t *testing.T) {
	t.Parallel()
	var off atomic.Bool
	w := newWorld(t, nil, func(d *tools.Deps, _ *datasource.Registry) {
		d.CustomAgents.BuiltIn = func(context.Context) bool { return !off.Load() }
	})
	local := w.ok(w.editor, "create_custom_agent", map[string]any{"name": "Checkout watcher", "instructions": "x"}).str("id")
	remote := w.ok(w.admin, "create_custom_agent", map[string]any{"name": "Triage", "instructions": "x"}).str("id")
	w.exec(`UPDATE agents SET kind = 'a2a', builtin = false, protocol = 'a2a', card_url = 'https://triage.example.com', endpoint_url = 'https://triage.example.com/a2a' WHERE id = $1`, remote)
	off.Store(true)

	wantCode(t, w.call(w.editor, "run_custom_agent", map[string]any{"id": local}), "builtin_agent_off")
	if got := w.call(w.admin, "run_custom_agent", map[string]any{"id": remote}); got.IsError && got.code() == "builtin_agent_off" {
		t.Errorf("run_custom_agent refused an A2A agent as if it were the built-in one: %s", got.raw)
	}
	wantIn(t, w.ok(w.editor, "get_custom_agent", map[string]any{"id": local}), "paused_admin", "builtin_agent_off")
	if got := w.ok(w.admin, "get_custom_agent", map[string]any{"id": remote}); got.str("state") != "active" {
		t.Errorf("an A2A agent reads %s, want active", got.raw)
	}
}
