package contract

import (
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func (s *stack) threadContextOf(c claimed) string {
	s.t.Helper()
	got := s.mustTool(s.harness, "get_run_brief", map[string]any{"run_id": c.runID, "attempt": c.attempt, "claim_epoch": c.epoch})
	brief, _ := got["brief"].(map[string]any)
	request, _ := brief["request"].(map[string]any)
	text, _ := request["thread_context"].(string)
	if text == "" {
		s.t.Fatalf("the brief of run %s has no thread_context: %v", c.runID, request)
	}
	if stored := s.one(`SELECT NOT input ? 'thread_context' FROM runs WHERE id = $1`, c.runID); stored != true {
		s.t.Errorf("run %s stored its thread_context", c.runID)
	}
	return text
}

func (s *stack) waitForRunMessage(run string) {
	s.t.Helper()
	waitFor(s.t, "the run's message", 20*time.Second, func() bool {
		return s.one(`SELECT count(*) > 0 FROM messages WHERE run_id = $1 AND kind = 'run'`, run) == true
	})
}

func TestAFollowUpInAChatSeesTheAnswerOfTheTurnBefore(t *testing.T) {
	for _, tc := range []struct {
		name string
		ask  map[string]any
		top  bool
	}{
		{"an investigation answered in its thread", map[string]any{"kind": "investigate", "prompt": "Why is checkout slow?"}, false},
		{"an ask answered inline", map[string]any{"prompt": "Why is checkout slow?"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := boot(t, dbtest.New(t))
			ada := s.member("Ada", "editor")
			first := runOf(s.want(ada, "POST", "/runs", tc.ask, 202))
			c := s.claimBuiltIn(first["id"].(string))
			s.answer(s.harness, c, map[string]any{"title": "Checkout waits on payments", "markdown": "The payment call is slow."})
			s.waitForRunMessage(first["id"].(string))
			if top := s.one(`SELECT bool_and(thread_id IS NULL) FROM messages WHERE run_id = $1 AND kind = 'run'`, first["id"]); top != tc.top {
				t.Errorf("the answer's message is in the main chat: %v, want %v", top, tc.top)
			}

			next := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": tc.ask["kind"], "prompt": "and the cart?", "chat_id": first["chat_id"]}, 202))
			text := s.threadContextOf(s.claimBuiltIn(next["id"].(string)))
			for _, want := range []string{"Why is checkout slow?", "The payment call is slow."} {
				if !strings.Contains(text, want) {
					t.Errorf("the second turn's thread context lacks %q:\n%s", want, text)
				}
			}
		})
	}
}

func TestAReplyInAThreadSeesTheMessagesBeforeIt(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	opened := w.openThread(w.ada, "dashboard:"+dash, "@observer what changed in checkout today?", "").json(t)
	thread, run := id(opened, "thread", "id"), id(opened, "message", "run", "id")
	w.answer(w.harness, w.claimBuiltIn(run), map[string]any{"title": "Nothing changed today", "markdown": "No version or datasource changed today."})
	w.waitForRunMessage(run)

	again := w.replyTo(w.ada, thread, "and since when?", "").json(t)
	text := w.threadContextOf(w.claimBuiltIn(id(again, "message", "run", "id")))
	if !strings.Contains(text, "what changed in checkout today?") {
		t.Errorf("the reply's thread context lacks the opening message:\n%s", text)
	}
}

func TestAMentionInAPanelThreadSeesTheComment(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	opened := w.want(w.ada, "POST", "/threads", map[string]any{"target": "dashboard:" + dash, "version": 1, "panel_id": "notes", "body": "Checkout looks slow here", "to": "everyone"}, 201)
	reply := w.replyTo(w.bea, id(opened, "thread", "id"), "@observer why is it slow?", "").json(t)
	text := w.threadContextOf(w.claimBuiltIn(id(reply, "message", "run", "id")))
	if !strings.Contains(text, "Checkout looks slow here") {
		t.Errorf("the mention's thread context lacks the panel comment:\n%s", text)
	}
}
