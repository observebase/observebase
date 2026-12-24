package contract

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/tctest"
)

func TestTheClaimProtocolFencesRunsAndKeepsTheBuiltInAgentOffExternalRuns(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	inBothModes(t, theClaimProtocolFencesRuns)
}

func theClaimProtocolFencesRuns(t *testing.T, mode agentMode) {
	w := bootSceneIn(t, mode)
	dash := w.dashboard(w.ada, "Checkout")
	grantID, grant := w.oauthToken(w.ada, "Cursor")
	_, otherGrant := w.oauthToken(w.bea, "Other")

	external := id(w.openThread(w.ada, "dashboard:"+dash, "@[Cursor](mcp:"+grantID+") check the payment errors", "").json(t), "message", "run", "id")
	if mode == agentOn {
		own := id(w.openThread(w.ada, "dashboard:"+dash, "@observer what is slow?", "").json(t), "message", "run", "id")
		c := w.claimBuiltIn(own)
		if leftover := w.mustTool(w.harness, "claim_run", map[string]any{"wait_seconds": 0}); leftover["run"] != nil {
			t.Errorf("the built-in agent took a second run: %v", leftover)
		}
		if got := w.one(`SELECT state FROM runs WHERE id = $1`, external); got != "queued" {
			t.Errorf("the run assigned to a grant is %v after the built-in agent claimed, want queued", got)
		}
		w.answer(w.harness, c, map[string]any{"title": "Slow", "markdown": "Slow."})
	}

	held := w.claimAs(grant, external)
	if lease := num(held.offer["lease_seconds"]); lease != 60 {
		t.Errorf("lease_seconds = %d, want 60", lease)
	}
	if held.epoch < 1 || held.attempt < 1 {
		t.Errorf("claim_epoch %d and attempt %d, want both at least 1", held.epoch, held.attempt)
	}
	report := func(token string, attempt, epoch int) toolResult {
		return w.tool(token, "report_run", map[string]any{"run_id": held.runID, "attempt": attempt, "claim_epoch": epoch, "note": "Reading"})
	}
	notYours := map[string]toolResult{
		"a stale attempt":      report(grant, held.attempt+1, held.epoch),
		"a stale claim_epoch":  report(grant, held.attempt, held.epoch+1),
		"another user's grant": report(otherGrant, held.attempt, held.epoch),
	}
	if mode == agentOn {
		notYours["the built-in agent"] = report(w.harness, held.attempt, held.epoch)
	}
	for name, r := range notYours {
		if !r.isError || r.value["code"] != "not_your_run" {
			t.Errorf("%s reported on the run: %s, want not_your_run", name, r.text)
		}
	}
	if r := report(grant, held.attempt, held.epoch); r.isError {
		t.Errorf("the holder's own report failed: %s", r.text)
	}

	released := w.mustTool(grant, "release_run", map[string]any{"run_id": held.runID, "attempt": held.attempt, "claim_epoch": held.epoch})
	if released["state"] != "queued" {
		t.Errorf("a released run is %v, want queued", released["state"])
	}
	again := w.claimAs(grant, external)
	if again.epoch <= held.epoch {
		t.Errorf("claim_epoch after a release = %d, want more than %d", again.epoch, held.epoch)
	}
	if r := report(grant, held.attempt, held.epoch); !r.isError || r.value["code"] != "not_your_run" {
		t.Errorf("the old claim_epoch still reported after a new claim: %s", r.text)
	}

	account := w.want(w.cy, "POST", "/service-accounts", map[string]any{"name": "pager", "role": "editor"}, 201)
	accountID := id(account, "id")
	key := id(w.want(w.cy, "POST", "/service-accounts/"+accountID+"/keys", map[string]any{"name": "pager key"}, 201), "token")
	if r := w.tool(key, "claim_run", map[string]any{"wait_seconds": 0}); !r.isError || r.value["code"] != "not_a_worker" {
		t.Errorf("a service account that takes no runs claimed: %s, want not_a_worker", r.text)
	}
	w.want(w.cy, "PATCH", "/service-accounts/"+accountID, map[string]any{"takes_runs": true}, 200)
	if r := w.tool(key, "claim_run", map[string]any{"wait_seconds": 0}); r.isError {
		t.Errorf("a service account that takes runs was refused: %s", r.text)
	}

	var wg sync.WaitGroup
	waiting := make([]map[string]any, 2)
	for i := range waiting {
		wg.Add(1)
		go func() {
			defer wg.Done()
			waiting[i] = w.mustTool(otherGrant, "claim_run", map[string]any{"wait_seconds": 6})
		}()
		time.Sleep(700 * time.Millisecond)
	}
	started := time.Now()
	third := w.mustTool(otherGrant, "claim_run", map[string]any{"wait_seconds": 5})
	if num(third["retry_after_seconds"]) <= 0 || third["run"] != nil || time.Since(started) > 2*time.Second {
		t.Errorf("the third waiting claim answered %v after %s, want at once no run and a positive retry_after_seconds", third, time.Since(started))
	}
	wg.Wait()
	for i, offer := range waiting {
		if offer["run"] != nil || offer["retry_after_seconds"] != nil {
			t.Errorf("waiting claim %d answered %v, want it to wait out its time with no run", i, offer)
		}
	}
}

func (w *scene) triggerJobFinished() any {
	w.t.Helper()
	for _, j := range itemsOf(w.want(w.cy, "GET", "/jobs", nil, 200), "jobs") {
		if j["name"] == "custom_agent_triggers" {
			return j["last_finished_at"]
		}
	}
	w.t.Fatal("no custom_agent_triggers job")
	return nil
}

func (w *scene) evaluateTriggersNow() {
	w.t.Helper()
	before := w.triggerJobFinished()
	w.exec(`UPDATE jobs SET next_run_at = now() WHERE name = 'custom_agent_triggers'`)
	waitFor(w.t, "the trigger job to run", 40*time.Second, func() bool { return w.triggerJobFinished() != before })
}

func TestACustomAgentRefusesAWakeItsBrakesForbidAndListsEveryWake(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	w := bootScene(t)
	agent := id(w.want(w.ada, "POST", "/custom-agents", map[string]any{
		"name": "Checkout watcher", "instructions": "Watch checkout latency.", "folder_ids": []string{w.folder}, "tell_user_ids": []string{w.ada.id},
	}, 201), "id")

	w.want(w.ada, "POST", "/custom-agents/"+agent+"/pause", nil, 200)
	refused := w.as(w.ada, "POST", "/custom-agents/"+agent+"/run", nil)
	body := refused.json(t)
	if refused.status != 409 || body["code"] != "invalid_transition" || body["state"] != "paused" || !strings.Contains(body["reason"].(string), "paused") {
		t.Errorf("Run now on a paused agent = %s, want 409 invalid_transition naming its state and reason", statusText(refused))
	}
	w.want(w.ada, "POST", "/custom-agents/"+agent+"/resume", nil, 200)

	w.want(w.ada, "POST", "/custom-agents/"+agent+"/triggers", map[string]any{"kind": "event", "event": map[string]any{"types": []string{"dashboard.created"}, "folder_id": w.folder}}, 201)
	first, second := w.dashboard(w.bea, "First"), w.dashboard(w.bea, "Second")
	w.evaluateTriggersNow()

	wakes := itemsOf(w.want(w.ada, "GET", "/custom-agents/"+agent+"/wakes", nil, 200), "wakes")
	byOutcome := map[string]map[string]any{}
	for _, wake := range wakes {
		byOutcome[wake["outcome"].(string)] = wake
	}
	woke, cooled := byOutcome["woke"], byOutcome["refused"]
	if len(wakes) != 2 || woke == nil || cooled == nil {
		t.Fatalf("wakes = %v, want one woke and one refused", wakes)
	}
	if woke["run_id"] == nil || !strings.HasSuffix(woke["summary"].(string), first) {
		t.Errorf("the wake that woke = %v, want its run and the first dashboard", woke)
	}
	if cooled["reason"] != "cooldown" || cooled["run_id"] != nil || !strings.HasSuffix(cooled["summary"].(string), second) || cooled["reason_text"] == nil {
		t.Errorf("the refused wake = %v, want a cooldown refusal of the second dashboard", cooled)
	}

	w.want(w.ada, "POST", "/custom-agents/"+agent+"/pause", nil, 200)
	w.want(w.ada, "POST", "/custom-agents/"+agent+"/triggers", map[string]any{"kind": "event", "event": map[string]any{"types": []string{"dashboard.created"}, "folder_id": w.folder}}, 201)
	third := w.dashboard(w.bea, "Third")
	w.evaluateTriggersNow()
	var pausedWake map[string]any
	for _, wake := range itemsOf(w.want(w.ada, "GET", "/custom-agents/"+agent+"/wakes", nil, 200), "wakes") {
		if wake["reason"] == "paused" {
			pausedWake = wake
		}
	}
	if pausedWake == nil || pausedWake["outcome"] != "refused" || pausedWake["run_id"] != nil || !strings.HasSuffix(pausedWake["summary"].(string), third) || pausedWake["reason_text"] != "the agent is paused" {
		t.Errorf("the wake of a paused agent = %v, want a refusal saying the agent is paused", pausedWake)
	}

	told := map[string]bool{}
	for _, item := range itemsOf(w.want(w.ada, "GET", "/inbox", nil, 200), "items") {
		if item["reason"] == "custom_agent_wake" {
			told[item["type"].(string)] = true
		}
	}
	if told["custom_agent.woke"] || !told["custom_agent.wake_refused"] {
		t.Errorf("the Tell list's inbox holds %v, want a wake_refused item and no item for the wake that woke the agent", told)
	}
}

func TestAWorkspaceThatTurnsTheBuiltInAgentOffRefusesItsQueuedRunsAndTheClaimSkipsIt(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	queued := id(w.openThread(w.ada, "dashboard:"+dash, "@observer what is slow?", "").json(t), "message", "run", "id")
	if got := w.one(`SELECT state FROM runs WHERE id = $1`, queued); got != "queued" {
		t.Fatalf("the run is %v before the switch, want queued", got)
	}

	cancelled := id(w.openThread(w.ada, "dashboard:"+dash, "@observer and this one?", "").json(t), "message", "run", "id")
	w.exec(`UPDATE runs SET cancel_requested_at = clock_timestamp() WHERE id = $1`, cancelled)

	w.want(w.cy, "PATCH", "/workspace/settings", map[string]any{"settings": map[string]any{"builtin_agent": "off"}}, 200)
	if state, code := w.one(`SELECT state FROM runs WHERE id = $1`, cancelled), w.one(`SELECT failure_code FROM runs WHERE id = $1`, cancelled); state != "canceled" || code != "canceled" {
		t.Errorf("the queued run whose cancel was requested is %v with failure %v, want canceled like the sweep ends it", state, code)
	}
	if leftover := w.mustTool(w.harness, "claim_run", map[string]any{"wait_seconds": 0}); leftover["run"] != nil {
		t.Errorf("the built-in agent claimed a run of a workspace that turned it off: %v", leftover)
	}
	if state, code := w.one(`SELECT state FROM runs WHERE id = $1`, queued), w.one(`SELECT failure_code FROM runs WHERE id = $1`, queued); state != "failed" || code != "agent_off" {
		t.Errorf("the queued run is %v with failure %v, want failed with agent_off", state, code)
	}

	w.exec(`UPDATE runs SET state = 'queued', error = NULL, failure_code = NULL WHERE id = $1`, queued)
	if leftover := w.mustTool(w.harness, "claim_run", map[string]any{"wait_seconds": 0}); leftover["run"] != nil {
		t.Errorf("the built-in agent claimed a queued run of a workspace that has it off: %v", leftover)
	}
	w.exec(`UPDATE runs SET state = 'failed', error = 'x', failure_code = 'agent_off' WHERE id = $1`, queued)

	w.want(w.cy, "PATCH", "/workspace/settings", map[string]any{"settings": map[string]any{"builtin_agent": "on"}}, 200)
	if leftover := w.mustTool(w.harness, "claim_run", map[string]any{"wait_seconds": 0}); leftover["run"] != nil {
		t.Errorf("a refused run came back when the agent was turned on again: %v", leftover)
	}
	again := id(w.openThread(w.ada, "dashboard:"+dash, "@observer and now?", "").json(t), "message", "run", "id")
	w.answer(w.harness, w.claimBuiltIn(again), map[string]any{"title": "Slow", "markdown": "Slow."})
}
