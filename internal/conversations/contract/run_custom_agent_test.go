package contract

import (
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/tctest"
)

func TestACustomAgentRunAnswersInAThreadUnderItsWakeOrRunNowMessage(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	w := bootScene(t)
	agent := id(w.want(w.ada, "POST", "/custom-agents", map[string]any{
		"name": "Checkout watcher", "instructions": "Watch checkout latency.", "folder_ids": []string{w.folder},
	}, 201), "id")
	placed := func(run any) string {
		t.Helper()
		got, _ := w.one(`SELECT concat_ws('|', c.subject_kind, c.visibility, c.agent_id::text = $2, m.kind, m.author_name, m.body, r.thread_id = m.id, m.thread_id IS NULL)
			FROM runs r JOIN messages m ON m.id = r.message_id AND m.conversation_id = r.conversation_id JOIN conversations c ON c.id = r.conversation_id
			WHERE r.id = $1`, run, agent).(string)
		return got
	}

	if got := w.one(`SELECT count(*)::text FROM conversations c WHERE c.subject_kind = 'agent' AND c.visibility = 'shared' AND c.agent_id = $1`, agent); got != "1" {
		t.Errorf("a new agent has %v shared chats, want 1", got)
	}
	started := w.want(w.ada, "POST", "/custom-agents/"+agent+"/run", nil, 202)
	ran := id(started, "run_id")
	if got := w.one(`SELECT concat_ws('|', r.conversation_id, r.thread_id) FROM runs r WHERE r.id = $1`, ran); got != started["chat_id"].(string)+"|"+started["thread_id"].(string) {
		t.Errorf("Run now answered chat %v and thread %v, want %v", started["chat_id"], started["thread_id"], got)
	}
	if got := placed(ran); got != "agent|shared|t|system|Ada|Run now by Ada|t|t" {
		t.Errorf("Run now is placed %s, want a thread under a system message by Ada in the agent's shared chat", got)
	}
	c := w.claimBuiltIn(ran)
	w.finish(w.harness, c, "failed", "The model gave up")
	if got := w.one(`SELECT concat_ws('|', count(*), min(m.kind), min(r.body), min(r.digest #>> '{run,state}')) FROM messages m JOIN runs x ON x.id = m.run_id JOIN messages r ON r.id = x.thread_id WHERE m.run_id = $1 AND m.thread_id = x.thread_id`, ran); got != "1|run|Run now by Ada|failed" {
		t.Errorf("the ended run left %v, want one run message in its thread and the digest on the root", got)
	}
	retried := runOf(w.want(w.ada, "POST", "/runs/"+ran+"/retry", nil, 202))
	if got, want := w.one(`SELECT concat_ws('|', r.conversation_id, r.message_id, r.thread_id) FROM runs r WHERE r.id = $1`, retried["id"]), w.one(`SELECT concat_ws('|', r.conversation_id, r.message_id, r.thread_id) FROM runs r WHERE r.id = $1`, ran); got != want {
		t.Errorf("the retry answers at %v, want the thread of the run it repeats, %v", got, want)
	}

	w.want(w.ada, "POST", "/custom-agents/"+agent+"/triggers", map[string]any{"kind": "event", "event": map[string]any{"types": []string{"dashboard.created"}, "folder_id": w.folder}}, 201)
	w.dashboard(w.bea, "First")
	w.dashboard(w.bea, "Second")
	w.evaluateTriggersNow()
	var woke map[string]any
	for _, wake := range itemsOf(w.want(w.ada, "GET", "/custom-agents/"+agent+"/wakes", nil, 200), "wakes") {
		if wake["outcome"] == "woke" {
			woke = wake
		}
	}
	if woke == nil {
		t.Fatal("no wake woke the agent")
	}
	if got := w.one(`SELECT r.thread_id::text FROM runs r WHERE r.id = $1`, woke["run_id"]); got != woke["thread_id"] {
		t.Errorf("the wake lists thread %v, want its run's thread %v", woke["thread_id"], got)
	}
	if got := placed(woke["run_id"]); got != "agent|shared|t|wake|Checkout watcher|"+woke["summary"].(string)+"|t|t" {
		t.Errorf("a woken run is placed %s, want a thread under a wake message with the firing's summary", got)
	}
	if got := w.one(`SELECT concat_ws('|', f.message_id = r.message_id, m.refs #>> '{wake,firing_id}' = f.id::text, m.refs #>> '{wake,trigger_kind}')
		FROM agent_trigger_firings f JOIN runs r ON r.id = f.run_id JOIN messages m ON m.id = r.message_id WHERE f.id = $1`, woke["id"]); got != "t|t|event" {
		t.Errorf("the firing and its wake message link as %v, want each naming the other", got)
	}
	if got := w.one(`SELECT count(*)::text FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.subject_kind = 'agent' AND c.agent_id = $1 AND m.thread_id IS NULL`, agent); got != "2" {
		t.Errorf("the agent's chat holds %v messages, want 2: a refused wake posts nothing", got)
	}

	sharedChatOf := func(run any) any {
		t.Helper()
		return runOf(w.want(w.ada, "GET", "/runs/"+run.(string), nil, 200))["shared_chat"]
	}
	for _, run := range []struct {
		id     any
		thread any
	}{{ran, started["thread_id"]}, {woke["run_id"], woke["thread_id"]}} {
		want := map[string]any{"id": started["chat_id"], "thread_id": run.thread, "custom_agent_id": agent}
		if got := sharedChatOf(run.id); !reflect.DeepEqual(got, want) {
			t.Errorf("the run %v names its place as %v, want the agent's chat and thread %v", run.id, got, want)
		}
	}
	w.want(w.ada, "DELETE", "/custom-agents/"+agent, nil, 204)
	kept := map[string]any{"id": started["chat_id"], "thread_id": started["thread_id"], "custom_agent_id": agent}
	if got := sharedChatOf(ran); !reflect.DeepEqual(got, kept) {
		t.Errorf("a run of a deleted agent names its place as %v, want its kept chat and thread %v", got, kept)
	}
}

func TestAWokenRunTellsItsListOnlyWhenItEndsWithAFindingThatReportsSomething(t *testing.T) {
	tctest.LeaveToTheFullRun(t)
	w := bootScene(t)
	agent := id(w.want(w.ada, "POST", "/custom-agents", map[string]any{
		"name": "Checkout watcher", "instructions": "Watch checkout latency.", "folder_ids": []string{w.folder}, "tell_user_ids": []string{w.ada.id},
	}, 201), "id")
	w.want(w.ada, "POST", "/custom-agents/"+agent+"/triggers", map[string]any{"kind": "event", "cooldown_seconds": 0, "event": map[string]any{"types": []string{"dashboard.created"}, "folder_id": w.folder}}, 201)
	wokenRun := func(dashboard string) string {
		t.Helper()
		created := w.dashboard(w.bea, dashboard)
		w.evaluateTriggersNow()
		for _, wake := range itemsOf(w.want(w.ada, "GET", "/custom-agents/"+agent+"/wakes", nil, 200), "wakes") {
			if wake["outcome"] == "woke" && strings.HasSuffix(wake["summary"].(string), created) {
				return wake["run_id"].(string)
			}
		}
		t.Fatalf("no wake woke the agent for %s", dashboard)
		return ""
	}
	told := func() []map[string]any {
		t.Helper()
		var out []map[string]any
		for _, item := range itemsOf(w.inbox(w.ada, ""), "items") {
			if item["reason"] == "custom_agent_wake" || item["reason"] == "custom_agent_finding" {
				out = append(out, item)
			}
		}
		return out
	}

	healthy := wokenRun("First")
	if got := told(); len(got) != 0 {
		t.Fatalf("Ada was told %v about a run that has not ended, want nothing", got)
	}
	w.answer(w.harness, w.claimBuiltIn(healthy), map[string]any{"title": "Checkout is fine", "markdown": "Latency is within its usual range.", "no_incident": true})
	if got := told(); len(got) != 0 {
		t.Fatalf("Ada was told %v about a run that found nothing wrong, want nothing", got)
	}

	found := wokenRun("Second")
	w.answer(w.harness, w.claimBuiltIn(found), map[string]any{"title": "Checkout errors doubled", "markdown": "Errors doubled after the deploy."})
	got := told()
	if len(got) != 1 || got[0]["type"] != "custom_agent.found" || got[0]["reason"] != "custom_agent_finding" || got[0]["excerpt"] != "Checkout errors doubled" {
		t.Fatalf("Ada was told %v, want one custom_agent_finding item with the finding's title", got)
	}
	data, _ := got[0]["data"].(map[string]any)
	if want := w.one(`SELECT concat_ws('|', conversation_id, thread_id) FROM runs WHERE id = $1`, found); data["run_id"] != found || data["chat_id"].(string)+"|"+data["thread_id"].(string) != want {
		t.Errorf("the item's data %v, want the run and the chat and thread it answered in, %v", data, want)
	}
}
