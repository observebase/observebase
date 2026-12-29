package contract

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAPrivateChatAnswersQuestionsInlineAndLongWorkInAThread(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	_, dashboard := s.folderAndDashboard(ada, "Checkout")
	place := func(id any) string {
		t.Helper()
		got, _ := s.one(`SELECT concat_ws('|', r.message_id = r.id, CASE r.thread_id WHEN r.id THEN 'own thread' ELSE coalesce(r.thread_id::text, 'inline') END, m.thread_id IS NULL) FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = $1`, id).(string)
		return got
	}
	ask := runOf(s.want(ada, "POST", "/runs", map[string]any{"prompt": "What does the error panel show?", "dashboard_id": dashboard}, 202))
	if got := place(ask["id"]); got != "t|inline|t" {
		t.Errorf("an ask in a private chat is placed %s, want inline at its own message", got)
	}
	investigation := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "investigate", "prompt": "Why did checkout slow down?"}, 202))
	if got := place(investigation["id"]); got != "t|own thread|t" {
		t.Errorf("an investigation is placed %s, want in a thread at its own message", got)
	}
	revise := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "revise", "prompt": "Add a latency panel", "dashboard_id": dashboard}, 202))
	if got := place(revise["id"]); got != "t|own thread|t" {
		t.Errorf("a revise is placed %s, want in a thread at its own message", got)
	}
}

func TestARetryAfterItsChatIsArchivedAnswersInItsOwnThreadInTheNewChat(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	run := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "investigate", "prompt": "Why did checkout slow down?"}, 202))
	c := s.claimBuiltIn(run["id"].(string))
	s.finish(s.harness, c, "failed", "The model gave up")
	s.want(ada, "POST", "/chats/"+run["chat_id"].(string)+"/archive", nil, 204)
	retried := runOf(s.want(ada, "POST", "/runs/"+run["id"].(string)+"/retry", nil, 202))
	if retried["chat_id"] == run["chat_id"] {
		t.Fatalf("the retry answered in the archived chat %v", run["chat_id"])
	}
	if got := s.one(`SELECT concat_ws('|', r.thread_id = r.id, m.thread_id IS NULL) FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = $1`, retried["id"]); got != "t|t" {
		t.Errorf("the retry answers in %v, want in a thread at its own message", got)
	}
}

func TestARepeatOfAnInlineRunThatGotRepliesLandsInItsThread(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	run := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "investigate", "prompt": "Why did checkout slow down?"}, 202))
	chat, root := run["chat_id"].(string), run["id"].(string)
	c := s.claimBuiltIn(root)
	s.answer(s.harness, c, map[string]any{"title": "Checkout waits on payments", "markdown": "The payment call is slow."})
	s.want(ada, "POST", "/chats/"+chat+"/messages", map[string]any{"body": "Is it every region?", "thread_id": root}, 201)
	placed := func(id any) string {
		t.Helper()
		got, _ := s.one(`SELECT concat_ws('|', coalesce(r.thread_id::text, 'inline'), coalesce(m.thread_id::text, 'top')) FROM runs r JOIN messages m ON m.id = r.message_id WHERE r.id = $1`, id).(string)
		return got
	}
	rerun := runOf(s.want(ada, "POST", "/runs/"+root+"/rerun", map[string]any{"time_zone": "Europe/Paris"}, 202))
	if got := placed(rerun["id"]); got != root+"|"+root {
		t.Errorf("a re-run of a run whose message became a thread is placed %s, want in thread %s", got, root)
	}
	if rerun["chat_id"] != chat {
		t.Errorf("the re-run answers in chat %v, want %v", rerun["chat_id"], chat)
	}
}

func TestARetryOfAnInlineRunThatGotRepliesLandsInItsThread(t *testing.T) {
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	run := runOf(s.want(ada, "POST", "/runs", map[string]any{"kind": "investigate", "prompt": "Why did checkout slow down?"}, 202))
	chat, root := run["chat_id"].(string), run["id"].(string)
	c := s.claimBuiltIn(root)
	s.finish(s.harness, c, "failed", "The model gave up")
	s.want(ada, "POST", "/chats/"+chat+"/messages", map[string]any{"body": "Try again with eu-west", "thread_id": root}, 201)
	retried := runOf(s.want(ada, "POST", "/runs/"+root+"/retry", nil, 202))
	if got := s.one(`SELECT coalesce(r.thread_id::text, 'inline') FROM runs r WHERE r.id = $1`, retried["id"]); got != root {
		t.Errorf("a retry of a run whose message became a thread is placed in %v, want thread %s", got, root)
	}
}
