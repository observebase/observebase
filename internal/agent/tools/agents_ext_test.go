package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestListAgentsListsEveryKindTheKeyCanSeeAndFilters(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.customAgent(nil)

	listed := w.ok(w.editor, "list_agents", nil)
	kinds := map[string]int{}
	for _, a := range listed.list("agents") {
		kinds[a.(map[string]any)["kind"].(string)]++
	}
	if kinds["builtin"] != 1 || kinds["custom"] != 1 {
		t.Errorf("list_agents = %s, want Observer and the custom agent", listed.raw)
	}
	wantTotalCount(t, listed, 2)

	saved := w.ok(w.editor, "list_agents", map[string]any{"kind": "custom", "state": "active"})
	wantTotalCount(t, saved, 1)
	if got := saved.list("agents")[0].(map[string]any); got["name"] != "Checkout watcher" || got["owner"] == nil {
		t.Errorf("list_agents kind=custom = %s", saved.raw)
	}
	summary := w.ok(w.viewer, "list_agents", map[string]any{"kind": "custom"})
	wantTotalCount(t, summary, 1)
	if _, sent := summary.list("agents")[0].(map[string]any)["monthly_cap_usd"]; sent {
		t.Errorf("a key that cannot view the observation reads the budget: %s", summary.raw)
	}
	named := w.ok(w.editor, "list_agents", map[string]any{"q": " WATCHER "})
	if wantTotalCount(t, named, 1); named.list("agents")[0].(map[string]any)["name"] != "Checkout watcher" {
		t.Errorf("list_agents q=watcher = %s", named.raw)
	}

	paged := w.ok(w.editor, "list_agents", map[string]any{"limit": 1})
	if len(paged.list("agents")) != 1 || paged.body["next_cursor"] == nil {
		t.Fatalf("limit 1 = %s", paged.raw)
	}
	next := w.ok(w.editor, "list_agents", map[string]any{"limit": 1, "cursor": paged.body["next_cursor"]})
	if len(next.list("agents")) != 1 || next.body["next_cursor"] != nil {
		t.Errorf("second page = %s", next.raw)
	}
}

func TestListAgentsRefusesWhatItCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	for _, in := range []map[string]any{{"kind": "robot"}, {"state": "asleep"}, {"owner": "ada"}, {"cursor": "%%"}, {"limit": 0}, {"q": "  "}, {"q": ""}} {
		wantCode(t, w.call(w.editor, "list_agents", in), "invalid_request")
	}
}

func TestADeletedCustomAgentLeavesTheToolListsAndReadsAsDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.customAgent(nil).str("id")
	w.exec(`UPDATE agents SET deleted_at = clock_timestamp() WHERE id = $1`, id)

	wantTotalCount(t, w.ok(w.editor, "list_agents", map[string]any{"kind": "custom"}), 0)
	wantTotalCount(t, w.ok(w.editor, "list_custom_agents", nil), 0)
	if got := w.ok(w.editor, "get_custom_agent", map[string]any{"id": id}); got.str("deleted_at") == "" || len(got.list("allowed_actions")) != 0 {
		t.Errorf("get_custom_agent = %s, want it read as deleted with nothing allowed", got.raw)
	}
	wantCode(t, w.call(w.editor, "pause_custom_agent", map[string]any{"id": id}), "not_found")
	wantCode(t, w.call(w.editor, "run_custom_agent", map[string]any{"id": id}), "not_found")
	wantCode(t, w.call(w.editor, "update_custom_agent", map[string]any{"id": id, "instructions": "x"}), "not_found")
}

func TestSetAgentRunWaitFollowsWhoManagesTheAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	account := w.text(`INSERT INTO service_accounts (name, takes_runs, role, workspace_id) VALUES ('runner', true, 'admin', '00000000-0000-0000-0000-000000000001') RETURNING id::text`)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: account, Name: "runner", Role: auth.RoleAdmin}
	w.ok(key, "start_run", map[string]any{"prompt": "why is cart slow"})
	agent := w.text(`SELECT id::text FROM agents WHERE service_account_id = $1`, account)
	remote := w.ok(w.admin, "create_custom_agent", map[string]any{"name": "Triage", "instructions": "x"}).str("id")
	w.exec(`UPDATE agents SET kind = 'a2a', builtin = false, protocol = 'a2a', card_url = 'https://triage.example.com', endpoint_url = 'https://triage.example.com/a2a' WHERE id = $1`, remote)

	set := w.ok(w.admin, "set_agent_run_wait", map[string]any{"id": agent, "run_wait_hours": 48})
	if set.str("id") != agent || set.body["run_wait_hours"] != 48.0 {
		t.Errorf("set_agent_run_wait = %s", set.raw)
	}
	if got := w.recorded(as(t.Context(), w.admin), "set_agent_run_wait", map[string]any{"id": agent, "run_wait_hours": 48}); !slices.Equal(got, []string{"agent.update"}) {
		t.Errorf("set_agent_run_wait recorded %v, want one agent.update", got)
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.update' AND target_kind = 'agent' AND target_id = $1 AND tool = 'set_agent_run_wait'`, agent); n != 2 {
		t.Errorf("%d events name the agent and the tool after two changes, want 2", n)
	}
	listed := w.ok(w.admin, "list_agents", map[string]any{"kind": "service_account"}).list("agents")
	if len(listed) != 1 || listed[0].(map[string]any)["run_wait_hours"] != 48.0 {
		t.Errorf("list_agents = %v, want the wait of 48 hours", listed)
	}

	for _, tc := range []struct {
		as    auth.Principal
		input map[string]any
		code  string
	}{
		{key, map[string]any{"id": agent, "run_wait_hours": 24}, "user_session_required"},
		{w.editor, map[string]any{"id": agent, "run_wait_hours": 24}, "not_found"},
		{w.admin, map[string]any{"id": remote, "run_wait_hours": 24}, "not_found"},
		{w.admin, map[string]any{"id": agent, "run_wait_hours": 169}, "invalid_request"},
		{w.admin, map[string]any{"id": agent}, "invalid_request"},
		{w.admin, map[string]any{"id": "runner", "run_wait_hours": 24}, "invalid_request"},
		{w.admin, map[string]any{"id": agent, "hours": 24}, "invalid_request"},
	} {
		wantCode(t, w.call(tc.as, "set_agent_run_wait", tc.input), tc.code)
	}
	if refused := w.call(w.admin, "set_agent_run_wait", map[string]any{"id": remote, "run_wait_hours": 24}); !strings.Contains(refused.raw, "A2A agent's wait is changed only by an Admin") {
		t.Errorf("the refusal of an A2A agent = %s, want it to say who changes it", refused.raw)
	}
	if n := w.count(`SELECT count(*) FROM agents WHERE run_wait_hours = 48`); n != 1 {
		t.Errorf("%d agents wait 48 hours after the refusals, want 1", n)
	}
}
