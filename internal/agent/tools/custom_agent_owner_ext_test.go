package tools_test

import (
	"errors"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

func TestAnOwnerBelowEditorMayOnlyViewAndPauseTheirAgentFromMCP(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	otherEditor := w.user("erin", auth.RoleEditor)
	as := func(role auth.Role) auth.Principal {
		owner := w.editor
		owner.Role = role
		return owner
	}
	everyDay := map[string]any{"kind": "schedule", "schedule": map[string]any{"interval_seconds": 86400}}
	with := func(fields, extra map[string]any) map[string]any {
		out := copyOf(fields)
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	type target struct {
		id, trigger string
		draft       map[string]any
	}
	calls := []struct {
		tool    string
		changes bool
		drafted bool
		paused  bool
		input   func(target) map[string]any
	}{
		{tool: "get_custom_agent", input: func(a target) map[string]any { return map[string]any{"id": a.id} }},
		{tool: "list_agent_triggers", input: func(a target) map[string]any { return map[string]any{"id": a.id} }},
		{tool: "pause_custom_agent", input: func(a target) map[string]any { return map[string]any{"id": a.id} }},
		{tool: "update_custom_agent", changes: true, input: func(a target) map[string]any { return map[string]any{"id": a.id, "name": "Renamed " + a.id} }},
		{tool: "resume_custom_agent", changes: true, paused: true, input: func(a target) map[string]any { return map[string]any{"id": a.id} }},
		{tool: "run_custom_agent", changes: true, input: func(a target) map[string]any { return map[string]any{"id": a.id} }},
		{tool: "create_agent_trigger", changes: true, input: func(a target) map[string]any { return with(everyDay, map[string]any{"id": a.id}) }},
		{tool: "backtest_agent_trigger", changes: true, input: func(a target) map[string]any { return with(everyDay, map[string]any{"id": a.id}) }},
		{tool: "update_agent_trigger", changes: true, input: func(a target) map[string]any {
			return map[string]any{"id": a.id, "trigger_id": a.trigger, "state": "paused"}
		}},
		{tool: "merge_agent_draft", changes: true, drafted: true, input: func(a target) map[string]any {
			return map[string]any{"agent_id": a.id, "draft": a.draft}
		}},
	}
	for _, caller := range []struct {
		name   string
		who    auth.Principal
		pauses bool
		all    bool
	}{
		{"the owner as an Editor", as(auth.RoleEditor), true, true},
		{"the owner as a Commenter", as(auth.RoleCommenter), true, false},
		{"the owner as a Viewer", as(auth.RoleViewer), true, false},
		{"an Admin", w.admin, true, true},
		{"another Editor", otherEditor, false, false},
	} {
		for _, c := range calls {
			name := caller.name + " calls " + c.tool
			made := w.customAgent(map[string]any{"name": name, "datasource_uids": []string{"prom"}, "triggers": []any{everyHour}})
			w.db.Exec(t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, w.general, made.str("observation_id"))
			on := target{id: made.str("id")}
			on.trigger = w.triggerIDs(on.id)["schedule"]
			if c.drafted {
				submitted := agentSubmission(map[string]any{"name": name, "cost_cap_usd": 0.25, "triggers": []any{everyHour}})
				on.draft = draftOf(t, w.agentDraft(model, map[string]any{"request": "spend less", "agent_id": on.id}, called("submit_agent", submitted)))
			}
			if c.paused {
				w.ok(w.admin, "pause_custom_agent", map[string]any{"id": on.id})
			}
			got := w.call(caller.who, c.tool, c.input(on))
			allowed := caller.all || !c.changes && (caller.pauses || c.tool != "pause_custom_agent")
			switch {
			case allowed && got.IsError:
				t.Errorf("%s: %s, want it allowed", name, got.raw)
			case !allowed && (!got.IsError || got.code() != "forbidden_role"):
				t.Errorf("%s: %s, want forbidden_role", name, got.raw)
			}
		}
	}

	id := w.customAgent(map[string]any{"name": "Not drafted"}).str("id")
	wantCode(t, w.call(as(auth.RoleViewer), "draft_agent", map[string]any{"request": "spend less", "agent_id": id}), "forbidden_role")
}

func TestNoRunOfAnAgentStartsWhileItsOwnerIsBelowEditor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.customAgent(map[string]any{"datasource_uids": []string{"prom"}}).str("id")
	earlier := w.ok(w.editor, "run_custom_agent", map[string]any{"id": id}).str("run_id")
	w.db.Exec(t, `UPDATE runs SET state = 'failed', failure_code = 'provider_error', finished_at = now() WHERE id = $1::uuid`, earlier)

	become := func(role auth.Role) auth.Principal {
		w.db.Exec(t, `UPDATE workspace_members SET role = $1 WHERE user_id = $2::uuid`, string(role), w.editor.ID)
		owner := w.editor
		owner.Role = role
		return owner
	}
	owner := become(auth.RoleCommenter)
	wantCode(t, w.call(owner, "run_custom_agent", map[string]any{"id": id}), "forbidden_role")
	wantCode(t, w.call(w.admin, "run_custom_agent", map[string]any{"id": id}), "owner_below_editor")
	if _, err := w.runs.Retry(t.Context(), mustID(t, earlier), owner); !errors.Is(err, revisions.ErrForbidden) {
		t.Errorf("the owner's retry of an earlier run: %v, want forbidden", err)
	}
	if _, err := w.runs.Resume(t.Context(), mustID(t, earlier), owner, ""); !errors.Is(err, revisions.ErrForbidden) {
		t.Errorf("the owner's resume of an earlier run: %v, want forbidden", err)
	}

	owner = become(auth.RoleEditor)
	w.ok(owner, "run_custom_agent", map[string]any{"id": id})
}
