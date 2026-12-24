package contract

import (
	"bufio"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func inboxReasons(items []map[string]any) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for _, item := range items {
		reason, _ := item["reason"].(string)
		out[reason] = append(out[reason], item)
	}
	return out
}

func (w *scene) inbox(p user, query string) map[string]any {
	w.t.Helper()
	return w.want(p, "GET", "/inbox"+query, nil, 200)
}

func seqOf(item map[string]any) string { return itoa(num(item["seq"])) }

func TestTheInboxExplainsEachItemAndKeepsReadAndDoneState(t *testing.T) {
	inBothModes(t, func(t *testing.T, mode agentMode) {
		w := bootSceneIn(t, mode)
		wantItems := 2
		if mode == agentOn {
			wantItems = 3
		}
		dash := w.dashboard(w.ada, "Checkout")
		target := "dashboard:" + dash

		opened := w.openThread(w.bea, target, "@[Ada](user:"+w.ada.id+") can you check this panel?", "everyone")
		if opened.status != 201 {
			t.Fatalf("mention thread = %s", statusText(opened))
		}
		thread := id(opened.json(t), "thread", "id")
		w.want(w.ada, "POST", "/threads/"+thread+"/messages", map[string]any{"body": "On it.", "to": "everyone"}, 201)
		proposed := w.as(w.dee, "POST", "/dashboards/"+dash+"/versions", map[string]any{"spec": textDashboard("Checkout latency"), "summary": "Rename", "parent_version": 1, "propose_if_needed": true})
		if proposed.status >= 300 {
			t.Fatalf("proposal = %s", statusText(proposed))
		}
		mention := w.openThread(w.ada, target, "@observer why is it slow?", "").json(t)
		if mode == agentOn {
			w.finish(w.harness, w.claimBuiltIn(id(mention, "message", "run", "id")), "failed", "the datasource did not answer")
		} else if refusal := pathOf(mention, "message", "run_refusal", "code"); refusal != "agent_unavailable" {
			t.Fatalf("a mention of the agent with it off = %v, want run_refusal agent_unavailable", mention)
		}

		var forYou map[string]any
		waitFor(t, "the inbox items", 20*time.Second, func() bool {
			forYou = w.inbox(w.ada, "")
			got := inboxReasons(itemsOf(forYou, "items"))
			return len(got["mention"]) == 1 && len(got["proposal"]) == 1 && len(got["run_failed"]) == wantItems-2
		})
		items := itemsOf(forYou, "items")
		if got := inboxReasons(items); len(items) != wantItems || len(got["reply"]) != 0 {
			t.Errorf("Ada's inbox holds reasons %v, want %d items: a mention, a proposal and a run_failed item when the agent is on", keysOf(got), wantItems)
		}
		for _, item := range items {
			if item["unread"] != true || item["state"] != "unread" {
				t.Errorf("item %v is %v/%v before any read, want unread", item["reason"], item["unread"], item["state"])
			}
		}
		if forYou["unread_count"] != float64(wantItems) {
			t.Errorf("unread_count = %v, want %d", forYou["unread_count"], wantItems)
		}
		if got := inboxReasons(itemsOf(w.inbox(w.bea, ""), "items")); len(got["reply"]) != 1 {
			t.Errorf("Bea's inbox holds reasons %v, want the reply to her thread", keysOf(got))
		}

		onlyReasons := func(query string, allowed ...string) {
			t.Helper()
			for _, item := range itemsOf(w.inbox(w.ada, query), "items") {
				if !oneOf(allowed, item["reason"]) {
					t.Errorf("view %s holds a %v item, want only %v", query, item["reason"], allowed)
				}
			}
		}
		onlyReasons("?view=proposals", "proposal", "proposal_closed")
		onlyReasons("?view=mentions", "mention", "reply")
		if got := len(inboxReasons(itemsOf(w.inbox(w.ada, "?view=proposals"), "items"))["proposal"]); got != 1 {
			t.Errorf("the proposals view holds %d proposal items, want 1", got)
		}
		if got := len(inboxReasons(itemsOf(w.inbox(w.ada, "?view=mentions"), "items"))["mention"]); got != 1 {
			t.Errorf("the mentions view holds %d mention items, want 1", got)
		}
		everything := itemsOf(w.inbox(w.ada, "?view=everything"), "items")
		if len(everything) <= len(items) || len(inboxReasons(everything)[""]) == 0 {
			t.Errorf("the everything view holds %d items with %d unexplained, want more than %d and some unexplained", len(everything), len(inboxReasons(everything)[""]), len(items))
		}

		newest := 0
		for _, item := range items {
			newest = max(newest, num(item["seq"]))
		}
		w.want(w.ada, "POST", "/inbox/read", map[string]any{"seq": newest}, 204)
		after := w.inbox(w.ada, "")
		if after["unread_count"] != float64(0) {
			t.Errorf("unread_count after reading = %v, want 0", after["unread_count"])
		}
		for _, item := range itemsOf(after, "items") {
			if item["state"] != "read" {
				t.Errorf("item %v is %v after the inbox was read, want read", item["reason"], item["state"])
			}
		}

		if mode == agentOn {
			failed := inboxReasons(items)["run_failed"][0]
			w.want(w.ada, "PUT", "/inbox/items/"+seqOf(failed), map[string]any{"unread": true}, 204)
			if got := w.inbox(w.ada, ""); got["unread_count"] != float64(1) || len(itemsOf(w.inbox(w.ada, "?filter=unread"), "items")) != 1 {
				t.Errorf("after marking the run_failed item unread, unread_count = %v, want 1 and one item in filter=unread", got["unread_count"])
			}
			w.want(w.ada, "PUT", "/inbox/items/"+seqOf(failed), map[string]any{"done": true}, 204)
			open := itemsOf(w.inbox(w.ada, ""), "items")
			done := itemsOf(w.inbox(w.ada, "?filter=done"), "items")
			if len(open) != 2 || len(done) != 1 || seqOf(done[0]) != seqOf(failed) || done[0]["state"] != "done" || done[0]["reason"] != "run_failed" {
				t.Errorf("after marking done: %d open items and done list %v, want 2 and the run_failed item", len(open), done)
			}
			if got := w.inbox(w.ada, ""); got["unread_count"] != float64(0) || len(itemsOf(w.inbox(w.ada, "?filter=unread"), "items")) != 0 {
				t.Errorf("a done item still counts as unread: %v", got["unread_count"])
			}
			w.want(w.ada, "POST", "/inbox/read", map[string]any{"seq": newest}, 204)
			if got := itemsOf(w.inbox(w.ada, "?filter=done"), "items"); len(got) != 1 {
				t.Errorf("reading the inbox again left %d done items, want the one marked done", len(got))
			}
			w.want(w.ada, "PUT", "/inbox/items/"+seqOf(failed), map[string]any{"done": false}, 204)
			if got := itemsOf(w.inbox(w.ada, ""), "items"); len(got) != 3 {
				t.Errorf("after undoing done the open list holds %d items, want 3", len(got))
			}
		}
		if r := w.as(w.ada, "POST", "/inbox/read", map[string]any{"seq": 999999999}); r.status != 422 || r.json(t)["code"] != "unknown_seq" {
			t.Errorf("reading up to an unknown seq = %s, want 422 unknown_seq", statusText(r))
		}
	})
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func oneOf(allowed []string, v any) bool {
	s, _ := v.(string)
	return slices.Contains(allowed, s)
}

type sseEvent struct{ name, data string }

type sseStream struct {
	events chan sseEvent
}

func (s *stack) stream(p user, path string) *sseStream {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/api/v1"+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header = p.header(s)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := (&http.Client{}).Do(req) //nolint:bodyclose // the reading goroutine closes it when the stream ends
	if err != nil {
		s.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		s.t.Fatalf("stream %s = %d", path, resp.StatusCode)
	}
	st := &sseStream{events: make(chan sseEvent, 256)}
	go func() {
		defer func() { _ = resp.Body.Close() }()
		sc := bufio.NewScanner(resp.Body)
		var name string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				select {
				case st.events <- sseEvent{name: name, data: strings.TrimPrefix(line, "data: ")}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return st
}

func (st *sseStream) next(t *testing.T, within time.Duration, want func(sseEvent) bool) sseEvent {
	t.Helper()
	deadline := time.After(within)
	for {
		select {
		case e := <-st.events:
			if want(e) {
				return e
			}
		case <-deadline:
			t.Fatalf("the wanted event did not arrive within %s", within)
		}
	}
}

func named(name string) func(sseEvent) bool {
	return func(e sseEvent) bool { return e.name == name }
}

func TestOpenPagesReceiveLiveUpdatesOfThreadsAndChats(t *testing.T) {
	inBothModes(t, openPagesReceiveLiveUpdates)
}

func openPagesReceiveLiveUpdates(t *testing.T, mode agentMode) {
	w := bootSceneIn(t, mode)
	dash := w.dashboard(w.ada, "Checkout")
	page := w.stream(w.ada, "/dashboards/"+dash+"/events")
	feed := w.stream(w.ada, "/activity/stream")
	page.next(t, 10*time.Second, named("ready"))
	feed.next(t, 10*time.Second, named("ready"))

	const secret = "swordfish-body-text"
	opened := w.openThread(w.bea, "dashboard:"+dash, secret, "everyone")
	if opened.status != 201 {
		t.Fatalf("thread = %s", statusText(opened))
	}
	thread := id(opened.json(t), "thread", "id")
	created := page.next(t, 15*time.Second, named("comment.created"))
	if strings.Contains(created.data, secret) || !strings.Contains(created.data, dash) {
		t.Errorf("comment.created = %s, want the dashboard and never the message text", created.data)
	}
	w.want(w.bea, "POST", "/threads/"+thread+"/messages", map[string]any{"body": secret + " again", "to": "everyone"}, 201)
	page.next(t, 15*time.Second, func(e sseEvent) bool { return e.name == "comment.created" && strings.Contains(e.data, "parent_id") })
	w.want(w.bea, "POST", "/threads/"+thread+"/resolve", nil, 200)
	page.next(t, 15*time.Second, named("comment.updated"))
	feed.next(t, 15*time.Second, func(e sseEvent) bool {
		return e.name == "activity" && strings.Contains(e.data, "thread.opened") && !strings.Contains(e.data, secret)
	})

	if mode == agentOff {
		return
	}
	ask := w.want(w.ada, "POST", "/runs", map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dash}, 202)
	run := id(ask, "request", "id")
	feed.next(t, 15*time.Second, func(e sseEvent) bool {
		return e.name == "activity" && strings.Contains(e.data, "run.queued") && strings.Contains(e.data, run)
	})
	w.answer(w.harness, w.claimBuiltIn(run), map[string]any{"title": "Slow", "markdown": "Slow."})
	feed.next(t, 20*time.Second, func(e sseEvent) bool {
		return e.name == "activity" && strings.Contains(e.data, "run.succeeded") && strings.Contains(e.data, run)
	})
}

func TestAuditActionsOfConversationsStillRecordAndFilter(t *testing.T) {
	inBothModes(t, auditActionsOfConversationsRecordAndFilter)
}

func auditActionsOfConversationsRecordAndFilter(t *testing.T, mode agentMode) {
	w := bootSceneIn(t, mode)
	dash := w.dashboard(w.ada, "Checkout")
	thread := id(w.openThread(w.bea, "dashboard:"+dash, "Are these notes current?", "everyone").json(t), "thread", "id")
	w.want(w.ada, "POST", "/threads/"+thread+"/messages", map[string]any{"body": "Yes.", "to": "everyone"}, 201)
	w.want(w.ada, "POST", "/threads/"+thread+"/resolve", nil, 200)
	grantID, _ := w.oauthToken(w.ada, "Cursor")
	w.openThread(w.ada, "dashboard:"+dash, "@[Cursor](mcp:"+grantID+") check the payment errors", "")
	wantActions := map[string][]string{
		"comment": nil,
		"thread":  {"thread.open", "thread.message", "thread.resolve"},
		"run":     {"run.queue"},
	}
	if mode == agentOn {
		ask := w.want(w.ada, "POST", "/runs", map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dash}, 202)
		w.answer(w.harness, w.claimBuiltIn(id(ask, "request", "id")), map[string]any{"title": "Slow", "markdown": "Slow."})
		agent := id(w.want(w.ada, "POST", "/custom-agents", map[string]any{"name": "Checkout watcher", "instructions": "Watch checkout latency."}, 201), "id")
		w.want(w.ada, "POST", "/custom-agents/"+agent+"/pause", nil, 200)
		wantActions["chat"] = []string{"chat.create", "chat.turn"}
		wantActions["run"] = []string{"run.queue", "run.start", "run.finish"}
		wantActions["custom_agent"] = []string{"custom_agent.create", "custom_agent.pause"}
	}
	for family, want := range wantActions {
		var got []string
		waitFor(t, family+" audit events", 30*time.Second, func() bool {
			r := w.as(w.cy, "GET", "/audit/events?q="+url.QueryEscape("action:"+family+".*"), nil)
			if r.status != 200 {
				t.Fatalf("audit filter %s.* = %s", family, statusText(r))
			}
			got = got[:0]
			for _, e := range itemsOf(r.json(t), "events") {
				action := e["action"].(string)
				if !strings.HasPrefix(action, family+".") || e["outcome"] != "success" {
					t.Errorf("filter %s.* returned %s with outcome %v", family, action, e["outcome"])
				}
				got = append(got, action)
			}
			for _, action := range want {
				if !slices.Contains(got, action) {
					return false
				}
			}
			return true
		})
	}
}
