package contract

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAThreadMessageAsksWhoTheRecipientRuleSays(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	target := "dashboard:" + dash
	bea := "@[Bea](user:" + w.bea.id + ") can you check?"
	stranger := "@[Bot](mcp:66666666-6666-4666-8666-666666666666)"

	type step struct {
		name, body, to string
		want           string
		run            string
		agent          string
		off            bool
	}
	steps := []step{
		{name: "the same agent twice is one agent", body: "@observer @observer why?", want: "agent", run: "builtin", agent: "builtin"},
		{name: "the sticky agent runs on a plain reply", body: "and the second one?", want: "agent", run: "builtin", agent: "builtin"},
		{name: "everyone with a thread agent turns it off", body: "fyi", to: "everyone", want: "everyone", agent: "builtin", off: true},
		{name: "agent off means no run", body: "just a note", want: "everyone", agent: "builtin", off: true},
		{name: "a handle inside a word does not wake an agent that is off", body: "mail ops@observer.example", want: "everyone", agent: "builtin", off: true},
		{name: "to agent clears agent off", body: "why?", to: "agent", want: "agent", run: "builtin", agent: "builtin"},
		{name: "a user mentioned means no run", body: bea, want: "everyone", agent: "builtin"},
	}
	opened := w.openThread(w.ada, target, steps[0].body, steps[0].to)
	if opened.status != 201 {
		t.Fatalf("open %s", statusText(opened))
	}
	first := opened.json(t)
	thread := id(first, "thread", "id")
	check := func(s step, got map[string]any) {
		t.Helper()
		if pathOf(got, "to") != s.want {
			t.Errorf("%s: to = %v, want %s", s.name, pathOf(got, "to"), s.want)
		}
		run := pathOf(got, "message", "run", "assigned_kind")
		switch {
		case s.run == "" && run != nil, s.run != "" && run != s.run:
			t.Errorf("%s: run = %v, want %q", s.name, run, s.run)
		}
		if refusal := pathOf(got, "message", "run_refusal"); refusal != nil {
			t.Errorf("%s: run_refusal = %v", s.name, refusal)
		}
		if kind := pathOf(got, "thread", "agent", "kind"); kind != s.agent && (kind != nil || s.agent != "") {
			t.Errorf("%s: thread agent = %v, want %q", s.name, kind, s.agent)
		}
		if pathOf(got, "thread", "agent_off") != s.off {
			t.Errorf("%s: agent_off = %v, want %v", s.name, pathOf(got, "thread", "agent_off"), s.off)
		}
	}
	check(steps[0], first)
	for _, s := range steps[1:] {
		r := w.replyTo(w.ada, thread, s.body, s.to)
		if r.status != 201 {
			t.Fatalf("%s: %s", s.name, statusText(r))
		}
		check(s, r.json(t))
	}

	tooMany := w.replyTo(w.ada, thread, "@observer and "+stranger, "")
	if tooMany.status != 422 || tooMany.json(t)["code"] != "too_many_agents" {
		t.Errorf("two agents = %s, want 422 too_many_agents", statusText(tooMany))
	}
	tooManyOpen := w.openThread(w.ada, target, "@observer and "+stranger, "everyone")
	if tooManyOpen.status != 422 || tooManyOpen.json(t)["code"] != "too_many_agents" {
		t.Errorf("two agents to everyone = %s, want 422 too_many_agents", statusText(tooManyOpen))
	}

	fresh := []step{
		{name: "everyone with no thread agent changes nothing", body: "fyi", to: "everyone", want: "everyone"},
		{name: "no agent and no mention means no run", body: "just a note", want: "everyone"},
		{name: "a user mentioned with no thread agent", body: bea, want: "everyone"},
		{name: "to agent with no thread agent uses the built-in agent", body: "why?", to: "agent", want: "agent", run: "builtin", agent: "builtin"},
	}
	for _, s := range fresh {
		r := w.openThread(w.ada, target, s.body, s.to)
		if r.status != 201 {
			t.Fatalf("%s: %s", s.name, statusText(r))
		}
		check(s, r.json(t))
	}
	if n := len(itemsOf(w.dashboardThreads(w.ada, dash), "threads")); n != 5 {
		t.Errorf("threads on the dashboard = %d, want 5 (the refused asks left none)", n)
	}
}

func TestAMentionRunRepliesOnceAndNeverResolvesItsThread(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	opened := w.openThread(w.ada, "dashboard:"+dash, "@observer what changed in checkout today?", "").json(t)
	thread := id(opened, "thread", "id")
	run := id(opened, "message", "run", "id")

	c := w.claimBuiltIn(run)
	w.answer(w.harness, c, map[string]any{"title": "Nothing changed today", "markdown": "No version or datasource changed today."})
	repliesOf := func(run string) []map[string]any {
		var out []map[string]any
		for _, m := range itemsOf(w.dashboardThreads(w.ada, dash), "messages") {
			if pathOf(m, "actor", "run_id") == run {
				out = append(out, m)
			}
		}
		return out
	}
	waitFor(t, "the run's reply", 20*time.Second, func() bool { return len(repliesOf(run)) > 0 })
	answered := repliesOf(run)
	if len(answered) != 1 || answered[0]["body"] != "Answered." {
		t.Fatalf("replies of the answered run = %v, want one saying Answered.", answered)
	}
	if status := pathOf(w.dashboardThreads(w.ada, dash), "threads"); status == nil {
		t.Fatal("no threads")
	}
	if got := itemsOf(w.dashboardThreads(w.ada, dash), "threads")[0]["status"]; got != "open" {
		t.Errorf("thread status after the run's reply = %v, want open", got)
	}

	w.want(w.ada, "POST", "/threads/"+thread+"/resolve", nil, 200)
	again := w.replyTo(w.ada, thread, "@observer and now?", "").json(t)
	failedRun := id(again, "message", "run", "id")
	w.want(w.ada, "POST", "/threads/"+thread+"/reopen", nil, 200)
	failedClaim := w.claimBuiltIn(failedRun)
	w.finish(w.harness, failedClaim, "failed", "the datasource did not answer")
	waitFor(t, "the failed run's reply", 20*time.Second, func() bool { return len(repliesOf(failedRun)) > 0 })
	failed := repliesOf(failedRun)
	if len(failed) != 1 || !strings.HasPrefix(failed[0]["body"].(string), "The run failed: ") {
		t.Fatalf("replies of the failed run = %v, want one saying The run failed", failed)
	}
	failedMessage := failed[0]["id"].(string)
	if got := w.one(`SELECT r.state FROM messages m JOIN runs r ON r.id = m.run_id WHERE m.id = $1`, failedMessage); got != "failed" {
		t.Errorf("run state of the failed reply = %v, want failed", got)
	}
	if got := w.one(`SELECT count(*) FROM messages m JOIN runs r ON r.id = m.run_id WHERE m.run_id = $1 AND r.state = 'failed'`, run); got != int64(0) {
		t.Errorf("answered replies of a failed run = %v, want 0", got)
	}
	if got := w.one(`SELECT count(*) FROM messages WHERE kind = 'run' AND run_id IN ($1, $2)`, run, failedRun); got != int64(2) {
		t.Errorf("server-written replies = %v, want one per run", got)
	}

	inbox := w.want(w.ada, "GET", "/inbox?view=everything", nil, 200)
	var failedItems, failedReplyItems int
	for _, item := range itemsOf(inbox, "items") {
		if item["reason"] == "run_failed" && pathOf(item, "target", "id") == failedRun {
			failedItems++
		}
		if item["reason"] == "reply" && pathOf(item, "data", "message_id") == failedMessage {
			failedReplyItems++
		}
	}
	if failedItems != 1 || failedReplyItems != 0 {
		t.Errorf("inbox holds %d run_failed items and %d reply items for the failed run's reply, want 1 and 0", failedItems, failedReplyItems)
	}
	if got := itemsOf(w.dashboardThreads(w.ada, dash), "threads")[0]["status"]; got != "open" {
		t.Errorf("thread status after the failed run's reply = %v, want open", got)
	}
}

func TestADeleteNeverDeadlocksWithThreadWrites(t *testing.T) {
	inBothModes(t, func(t *testing.T, mode agentMode) {
		w := bootSceneIn(t, mode)
		const rounds, writers = 6, 4
		for round := range rounds {
			dash := w.dashboard(w.ada, "Checkout "+itoa(round))
			seed := id(w.openThread(w.ada, "dashboard:"+dash, "first", "everyone").json(t), "thread", "id")
			var mu sync.Mutex
			var statuses []string
			record := func(what string, r reply) {
				mu.Lock()
				defer mu.Unlock()
				statuses = append(statuses, what+" "+itoa(r.status))
				if r.status != http.StatusCreated && r.status != http.StatusNotFound && r.status != http.StatusNoContent {
					t.Errorf("round %d: %s = %s", round, what, statusText(r))
				}
			}
			var wg sync.WaitGroup
			for range writers {
				wg.Add(2)
				go func() {
					defer wg.Done()
					record("open", w.openThread(w.bea, "dashboard:"+dash, "racing", "everyone"))
				}()
				go func() {
					defer wg.Done()
					record("reply", w.replyTo(w.bea, seed, "racing", "everyone"))
				}()
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(round) * 3 * time.Millisecond)
				record("delete", w.as(w.ada, "DELETE", "/dashboards/"+dash, nil))
			}()
			wg.Wait()
			if got := w.as(w.ada, "GET", "/dashboards/"+dash, nil).status; got != http.StatusNotFound {
				t.Errorf("round %d: the deleted dashboard answers %d, want 404 (%v)", round, got, statuses)
			}
		}
	})
}

func TestAnObservationKeepsOnePageDiscussion(t *testing.T) {
	inBothModes(t, func(t *testing.T, mode agentMode) {
		w := bootSceneIn(t, mode)
		observation := w.observation(w.ada, "Checkout latency in eu-west")
		target := "observation:" + observation
		pageThreads := func(obs string) int {
			n := 0
			for _, th := range itemsOf(w.want(w.bea, "GET", "/threads?target=observation:"+obs, nil, 200), "threads") {
				if th["block_id"] == nil {
					n++
				}
			}
			return n
		}

		first := w.openThread(w.bea, target, "Who is looking at this?", "everyone")
		second := w.openThread(w.ada, target, "I am.", "everyone")
		if first.status != 201 || second.status != 201 {
			t.Fatalf("page threads answered %d and %d, want 201 and 201", first.status, second.status)
		}
		firstThread, secondThread := id(first.json(t), "thread", "id"), id(second.json(t), "thread", "id")
		if firstThread != secondThread || id(second.json(t), "message", "thread_id") != firstThread {
			t.Errorf("the second page thread opened %s, want a reply in %s", secondThread, firstThread)
		}
		if n := pageThreads(observation); n != 1 {
			t.Errorf("page threads after two opens = %d, want 1", n)
		}

		racing := w.observation(w.ada, "Checkout errors in us-east")
		answers := make([]reply, 4)
		var wg sync.WaitGroup
		for i := range answers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p := w.bea
				if i%2 == 1 {
					p = w.ada
				}
				answers[i] = w.openThread(p, "observation:"+racing, "racing "+itoa(i), "everyone")
			}()
		}
		wg.Wait()
		threadIDs := map[string]bool{}
		for i, r := range answers {
			if r.status != 201 {
				t.Fatalf("racing open %d = %s", i, statusText(r))
			}
			threadIDs[id(r.json(t), "thread", "id")] = true
		}
		if len(threadIDs) != 1 || pageThreads(racing) != 1 {
			t.Errorf("racing opens made %d threads and %d page threads, want 1 and 1", len(threadIDs), pageThreads(racing))
		}
		if n := len(itemsOf(w.want(w.bea, "GET", "/threads?target=observation:"+racing, nil, 200), "messages")); n != len(answers) {
			t.Errorf("messages in the page thread = %d, want %d", n, len(answers))
		}
	})
}
