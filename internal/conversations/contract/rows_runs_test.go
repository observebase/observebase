package contract

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

var checkoutAnswer = map[string]any{"title": "Checkout waits on payments", "markdown": "Most of the checkout time is the payment call."}

func TestAnInvestigationFromAChatWithoutAnObservationStaysPrivateUntilSaved(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada, bea := s.member("Ada", "editor"), s.member("Bea", "editor")
	s.want(ada, "POST", "/folders", map[string]any{"title": "Payments"}, 201)
	run := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "investigate", "prompt": "Why did checkout slow down at 09:00?"}, 202))
	if run["investigation"] != true || run["observation_id"] != nil {
		t.Fatalf("the investigation started with observation %v", run["observation_id"])
	}
	c := s.claimBuiltIn(run["id"].(string))
	s.answer(s.harness, c, checkoutAnswer)
	done := s.run(ada, run["id"].(string))["request"].(map[string]any)
	if done["state"] != "succeeded" || done["observation_id"] != nil {
		t.Fatalf("the investigation ended %v in observation %v", done["state"], done["observation_id"])
	}
	if r := s.as(bea, "GET", "/runs/"+run["id"].(string), nil); r.status != 404 {
		t.Errorf("another user reads the private investigation: %s", statusText(r))
	}
	for _, p := range []user{ada, bea} {
		if n := num(s.want(p, "GET", "/observations", nil, 200)["total_count"]); n != 0 {
			t.Errorf("%s lists %d observations before the save", p.name, n)
		}
	}
	saved := s.as(ada, "POST", "/runs/"+run["id"].(string)+"/observation", nil)
	if saved.status != 201 {
		t.Fatalf("saving the investigation = %s", statusText(saved))
	}
	if n := num(s.want(ada, "GET", "/observations", nil, 200)["total_count"]); n != 1 {
		t.Errorf("the requester lists %d observations after the save", n)
	}
}

func TestABuiltInRevisionEndsInADraftThatItsRequesterSaves(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	_, dash := s.folderAndDashboard(ada, "Checkout")
	run := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "revise", "prompt": "Add a second notes panel", "dashboard_id": dash}, 202))
	c := s.claimBuiltIn(run["id"].(string))
	panel := map[string]any{"id": "more", "type": "text", "title": "More notes", "gridPos": map[string]any{"x": 12, "y": 0, "w": 12, "h": 6}, "content": "More checkout notes"}
	saved := s.tool(c.token, "update_panels", map[string]any{"summary": "Add more notes", "upsert": []any{panel}})
	if saved.isError {
		t.Fatalf("update_panels: %s (tools %v)", saved.text, s.toolNames(c.token))
	}
	args := map[string]any{"run_id": c.runID, "attempt": c.attempt, "claim_epoch": c.epoch, "outcome": "succeeded", "commit": true}
	s.mustTool(s.harness, "finish_run", args)
	done := s.run(ada, run["id"].(string))["request"].(map[string]any)
	draft, _ := done["draft"].(map[string]any)
	if done["result_kind"] != "draft" || done["proposal_id"] != nil || draft == nil || draft["state"] != "open" {
		t.Fatalf("the revision ended as %v with proposal %v and draft %v (state %v)", done["result_kind"], done["proposal_id"], done["draft"], done["state"])
	}
	if v := s.one(`SELECT latest_version FROM dashboards WHERE id = $1`, dash); v != int64(1) {
		t.Errorf("the revision saved version %v instead of keeping a draft", v)
	}
	if shown, _ := s.want(ada, "GET", "/dashboards/"+dash, nil, 200)["draft"].(map[string]any); shown == nil || shown["run_id"] != run["id"] || shown["can_save"] != "version" {
		t.Errorf("the dashboard shows its requester the draft %v", shown)
	}
	if kept := s.as(ada, "POST", "/runs/"+run["id"].(string)+"/build/save", nil); kept.status != 201 {
		t.Fatalf("saving the draft = %s", statusText(kept))
	}
	if v := s.one(`SELECT latest_version FROM dashboards WHERE id = $1`, dash); v != int64(2) {
		t.Errorf("the saved draft left the dashboard at version %v", v)
	}
	if after := s.run(ada, run["id"].(string))["request"].(map[string]any); after["result_kind"] != "version" {
		t.Errorf("the saved draft reads as %v", after["result_kind"])
	}
}

func TestACustomAgentStopsWakingOnceItsMonthlyBudgetIsSpent(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	folder := s.want(ada, "POST", "/folders", map[string]any{"title": "Payments"}, 201)["id"].(string)
	agent := s.want(ada, "POST", "/custom-agents", map[string]any{"name": "Checkout watcher", "instructions": "Watch checkout.", "folder_ids": []string{folder}, "monthly_cap_usd": 5, "cost_cap_usd": 1}, 201)
	if agent["monthly_cap_usd"] != float64(5) || agent["cost_cap_usd"] != float64(1) {
		t.Errorf("the agent keeps caps %v and %v", agent["monthly_cap_usd"], agent["cost_cap_usd"])
	}
	agentID := agent["id"].(string)
	woke := s.want(ada, "POST", "/custom-agents/"+agentID+"/run", nil, 202)
	c := s.claimBuiltIn(woke["run_id"].(string))
	s.mustTool(s.harness, "report_run", map[string]any{"run_id": c.runID, "attempt": c.attempt, "claim_epoch": c.epoch, "usage": map[string]any{"provider": "replay", "model": "replay", "input_tokens": 10, "output_tokens": 10, "cost_usd": 6}})
	s.finish(s.harness, c, "failed", "over budget")
	spent := s.as(ada, "POST", "/custom-agents/"+agentID+"/run", nil)
	if spent.status != 409 || spent.json(t)["code"] != "custom_agent_budget_spent" {
		t.Errorf("Run now after spending 6 of a 5 dollar month = %s", statusText(spent))
	}
}
