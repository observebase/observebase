package conversations_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

type heldCancels struct{ canceled atomic.Int32 }

func (h *heldCancels) CancelHeldTask(context.Context, revisions.Run) { h.canceled.Add(1) }

type askedThread struct {
	thread, run string
}

func (w *world) parkedInThread(t *testing.T, as, target string, triage string) askedThread {
	t.Helper()
	first := w.open(t, as, `{`+target+`,"body":"@[Triage](agent:`+triage+`) look"}`)
	if first.Message.Run == nil || first.Message.Run.AssignedKind != "a2a" {
		t.Fatalf("first = %+v", first.Message)
	}
	w.exec(t, `UPDATE runs SET state = 'input_required', attempt = 1, claim_epoch = 1 WHERE id = $1`, id(t, first.Message.Run.ID))
	return askedThread{thread: first.Thread.ID, run: first.Message.Run.ID}
}

func TestAReplyInACommentThreadWhileItsA2AAgentAsksResumesTheSameRun(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"dashboard", "observation"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, true)
			ada := w.user(t, "ada", auth.RoleAdmin)
			w.user(t, "bob", auth.RoleEditor)
			board := w.dashboard(t, ada, w.general, "Checkout")
			target, listed := `"target":"dashboard:`+board.String()+`"`, "target=dashboard:"+board.String()
			if kind == "observation" {
				o, err := w.obs.Create(ctxAs(t, ada), ada, observations.CreateInput{FolderID: w.general, Title: "Outage", Blocks: []observations.BlockInput{
					{Kind: observations.KindText, Body: json.RawMessage(`{"markdown":"checkout failed"}`)},
				}})
				if err != nil {
					t.Fatal(err)
				}
				target = `"target":"observation:` + o.ID + `","block_id":"` + o.Blocks[0].ID + `","anchor":{"kind":"text","pos":{"x":0.5,"y":0.5},"quote":"checkout"}`
				listed = "target=observation:" + o.ID
			}
			triage := w.a2aAgent(t, ada, "Triage")
			gate := &switchableA2A{}
			gate.may.Store(true)
			gate.active.Store(true)
			gate.only.Store(ada.ID)
			w.svc.A2AAgentsWith(gate)
			w.queue.A2ARunnersWith(gate)
			asked := w.parkedInThread(t, "ada", target, triage.String())

			if !w.asking(t, "ada", listed) || w.asking(t, "bob", listed) {
				t.Errorf("asking: ada %v, bob %v; want only the user who may run the agent to be told the thread asks", w.asking(t, "ada", listed), w.asking(t, "bob", listed))
			}
			bobs := w.reply(t, "bob", asked.thread, `{"body":"eu-west"}`)
			if bobs.Message.Run != nil || bobs.Message.RunRefusal == nil || bobs.Message.RunRefusal.Code != "agent_not_yours" {
				t.Errorf("bob's reply = %+v", bobs.Message)
			}
			if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, id(t, asked.run)); state != "input_required" {
				t.Fatalf("after a reply from someone who may not run the agent the run is %s", state)
			}

			w.exec(t, `UPDATE runs SET cancel_requested_at = now() WHERE id = $1`, id(t, asked.run))
			wantError(t, w.api.do(t, "ada", http.MethodPost, "/api/v1/threads/"+asked.thread+"/messages", `{"body":"too late"}`),
				http.StatusUnprocessableEntity, "chat_not_postable", "the agent's run is stopping")
			if n := w.count(t, `SELECT count(*) FROM messages WHERE body = 'too late'`); n != 0 || w.count(t, `SELECT count(*) FROM runs`) != 1 {
				t.Fatalf("a reply to a run that is stopping left %d messages and %d runs", n, w.count(t, `SELECT count(*) FROM runs`))
			}
			w.exec(t, `UPDATE runs SET cancel_requested_at = NULL WHERE id = $1`, id(t, asked.run))

			answer := w.reply(t, "ada", asked.thread, `{"body":"eu-west"}`)
			if answer.To != "agent" || answer.Message.Run == nil || answer.Message.Run.ID != asked.run || answer.Message.Run.Status != "queued" || answer.Message.RunRefusal != nil {
				t.Fatalf("the answer = %+v", answer.Message)
			}
			for _, c := range []struct{ query, want string }{
				{`SELECT state FROM runs WHERE id = $1`, "queued"},
				{`SELECT attempt::text FROM runs WHERE id = $1`, "0"},
				{`SELECT session -> 'reply' ->> 'text' FROM runs WHERE id = $1`, "eu-west"},
				{`SELECT session -> 'reply' ->> 'message_id' FROM runs WHERE id = $1`, answer.Message.ID},
			} {
				if got := w.text(t, c.query, id(t, asked.run)); got != c.want {
					t.Errorf("%s = %q, want %q", c.query, got, c.want)
				}
			}
			if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
				t.Errorf("runs after the answer = %d, want the resumed one only", n)
			}

			next := w.reply(t, "ada", asked.thread, `{"body":"and since when?"}`)
			if next.Message.Run == nil || next.Message.Run.ID == asked.run {
				t.Errorf("a reply while nothing was asked = %+v, want a new run", next.Message)
			}
		})
	}
}

func TestTwoRepliesInACommentThreadWhileItsA2AAgentAsksResumeItOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "ada", auth.RoleAdmin)
	gate := &switchableA2A{}
	gate.may.Store(true)
	gate.active.Store(true)
	w.svc.A2AAgentsWith(gate)
	w.queue.A2ARunnersWith(gate)
	triage := w.a2aAgent(t, ada, "Triage")
	asked := w.parkedInThread(t, "ada", `"target":"dashboard:`+w.dashboard(t, ada, w.general, "Checkout").String()+`"`, triage.String())

	var answers [2]opened
	var done sync.WaitGroup
	for i, text := range []string{"eu-west", "us-east"} {
		done.Add(1)
		go func() {
			defer done.Done()
			rec := w.api.do(t, "ada", http.MethodPost, "/api/v1/threads/"+asked.thread+"/messages", `{"body":"`+text+`"}`)
			if rec.Code != http.StatusCreated {
				t.Errorf("reply %d = %d %s", i, rec.Code, rec.Body)
				return
			}
			answers[i] = decode[opened](t, rec)
		}()
	}
	done.Wait()

	resumed := 0
	for _, a := range answers {
		if a.Message.Run != nil && a.Message.Run.ID == asked.run {
			resumed++
		}
	}
	if resumed != 1 {
		t.Errorf("%d replies resumed the waiting run, want exactly one", resumed)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 2 {
		t.Errorf("runs = %d, want the resumed one and one new ask", n)
	}
}

func TestAReplyAndACancelOfAWaitingRunInACommentThreadEndTheRunOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "ada", auth.RoleAdmin)
	gate := &switchableA2A{}
	gate.may.Store(true)
	gate.active.Store(true)
	w.svc.A2AAgentsWith(gate)
	w.queue.A2ARunnersWith(gate)
	triage := w.a2aAgent(t, ada, "Triage")
	held := &heldCancels{}
	w.queue.HeldTasksWith(held)
	asked := w.parkedInThread(t, "ada", `"target":"dashboard:`+w.dashboard(t, ada, w.general, "Checkout").String()+`"`, triage.String())

	var done sync.WaitGroup
	done.Add(2)
	go func() {
		defer done.Done()
		rec := w.api.do(t, "ada", http.MethodPost, "/api/v1/threads/"+asked.thread+"/messages", `{"body":"eu-west"}`)
		if rec.Code != http.StatusCreated && (rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "chat_not_postable")) {
			t.Errorf("reply = %d %s, want it taken or refused as the run stopping", rec.Code, rec.Body)
		}
	}()
	go func() {
		defer done.Done()
		if _, err := w.queue.Cancel(t.Context(), id(t, asked.run), ada); err != nil {
			t.Errorf("cancel: %v", err)
		}
	}()
	done.Wait()

	if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, id(t, asked.run)); state != "canceled" {
		t.Errorf("the waiting run is %s, want canceled", state)
	}
	if n := held.canceled.Load(); n != 1 {
		t.Errorf("the agent was told to cancel its task %d times, want once", n)
	}
}

func (w *world) asking(t *testing.T, as, query string) bool {
	t.Helper()
	listed := w.list(t, as, query)
	if len(listed.Threads) != 1 {
		t.Fatalf("threads = %d, want 1", len(listed.Threads))
	}
	var thread struct {
		Agent *struct {
			Asking bool `json:"asking"`
		} `json:"agent"`
	}
	if err := json.Unmarshal(listed.Threads[0], &thread); err != nil {
		t.Fatal(err)
	}
	return thread.Agent != nil && thread.Agent.Asking
}
