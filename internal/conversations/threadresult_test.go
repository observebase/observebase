package conversations_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) startedThread(t *testing.T, by auth.Principal, parent pgtype.UUID, title string) pgtype.UUID {
	t.Helper()
	thread := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, refs)
		SELECT workspace_id, conversation_id, 'agent', $2, 'Observer', 'Find out why ' || $3::text, jsonb_build_object('started', jsonb_build_object('title', $3::text, 'run_id', id, 'message_id', message_id))
		FROM runs WHERE id = $1 RETURNING id`, parent, by.ID, title)
	w.exec(t, `INSERT INTO runs (id, workspace_id, conversation_id, message_id, thread_id, parent_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin)
		SELECT $2, workspace_id, conversation_id, $2, $2, id, 'ask', 'ask', '{}', requested_by_kind, requested_by_id, requested_by_name, origin FROM runs WHERE id = $1`, parent, thread)
	return thread
}

func (w *world) succeed(t *testing.T, run pgtype.UUID, by auth.Principal, title, cause string) {
	t.Helper()
	w.saveAnswer(t, run, by, title, cause)
	w.exec(t, `UPDATE runs SET state = 'succeeded', committed_kind = 'finding', finished_at = now() WHERE id = $1`, run)
	w.ended(t, run)
}

func (w *world) results(t *testing.T, thread pgtype.UUID) string {
	t.Helper()
	return w.text(t, `SELECT coalesce(string_agg(concat_ws('|', refs #>> '{result,title}', body), '; '), '') FROM messages WHERE thread_id IS NULL AND refs #>> '{result,thread_id}' = $1::uuid::text`, thread)
}

func TestAnEndedThreadPutsItsOneLineResultInThePrivateChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	parent := w.chatAsk(t, ed, nil, nil)

	answered := w.startedThread(t, ed, parent, "Checkout errors")
	w.succeed(t, answered, ed, "Cache is cold", "The cache was flushed")
	w.ended(t, answered)
	if got := w.results(t, answered); got != "Checkout errors|Model prose that stays out of the digest." {
		t.Errorf("an answered thread left %q", got)
	}

	failed := w.startedThread(t, ed, parent, "Payments latency")
	w.exec(t, `UPDATE runs SET state = 'failed', failure_code = 'agent_failed', error = 'model text', finished_at = now() WHERE id = $1`, failed)
	w.ended(t, failed)
	if got := w.results(t, failed); got != "Payments latency|The run failed: the agent reported that it could not finish." {
		t.Errorf("a failed thread left %q", got)
	}

	stopped := w.startedThread(t, ed, parent, "Search")
	w.exec(t, `UPDATE runs SET state = 'canceled', failure_code = 'canceled', finished_at = now() WHERE id = $1`, stopped)
	w.ended(t, stopped)
	if got := w.results(t, stopped); got != "" {
		t.Errorf("a stopped thread left %q, want nothing", got)
	}
}

func TestAThreadsResultKeepsItsWholeFirstLineAndItsMarks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	thread := w.startedThread(t, ed, w.chatAsk(t, ed, nil, nil), "Most errors")
	w.saveAnswer(t, thread, ed, "Most errors", "")
	line := "**payment** fails most. " + strings.Repeat("It lost its database. ", 20) + "It is down."
	w.exec(t, `UPDATE answers SET markdown = $2 WHERE run_id = $1`, thread, line+"\n\nMore.")
	w.exec(t, `UPDATE runs SET state = 'succeeded', committed_kind = 'finding', finished_at = now() WHERE id = $1`, thread)
	w.ended(t, thread)
	if got := w.results(t, thread); got != "Most errors|"+line {
		t.Errorf("a long first line was left as %q", got)
	}
}

func TestAResultKeptWithAdminsDoesNotShowItsLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	thread := w.startedThread(t, ed, w.chatAsk(t, ed, nil, nil), "Audit")
	w.exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, thread)
	w.succeed(t, thread, ed, "Payroll leak", "Admin only")
	if got := w.results(t, thread); !strings.HasPrefix(got, "Audit|The answer read data only Admins can query") || strings.Contains(got, "Model prose") {
		t.Errorf("a restricted thread left %q", got)
	}
	if d := w.digestOf(t, thread.String()); d.Answer == nil || d.Answer.FirstLine != "" {
		t.Errorf("digest answer = %+v", d.Answer)
	}
}

func TestAReRunReplacesTheResultAndAReplyDoesNot(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	thread := w.startedThread(t, ed, w.chatAsk(t, ed, nil, nil), "Checkout errors")
	w.succeed(t, thread, ed, "Cache is cold", "")
	inThread := func(rerunOf any) pgtype.UUID {
		message := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body)
			SELECT workspace_id, conversation_id, id, 'user', $2, 'ed', 'And now?' FROM messages WHERE id = $1 RETURNING id`, thread, ed.ID)
		return w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, rerun_of, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, finished_at)
			SELECT workspace_id, conversation_id, $2, thread_id, $3::uuid, 'ask', 'ask', '{}', requested_by_kind, requested_by_id, requested_by_name, origin, 'canceled', now() FROM runs WHERE id = $1 RETURNING id`, thread, message, rerunOf)
	}
	w.ended(t, inThread(nil))
	if got := w.results(t, thread); got != "Checkout errors|Model prose that stays out of the digest." {
		t.Errorf("after a reply the result is %q", got)
	}
	w.ended(t, inThread(thread))
	if got := w.results(t, thread); got != "Checkout errors|Model prose that stays out of the digest." {
		t.Errorf("after a stopped re-run the result is %q", got)
	}
	failed := inThread(thread)
	w.exec(t, `UPDATE runs SET state = 'failed', failure_code = 'agent_failed' WHERE id = $1`, failed)
	w.ended(t, failed)
	if got := w.results(t, thread); got != "Checkout errors|The run failed: the agent reported that it could not finish." {
		t.Errorf("after a failed re-run the result is %q", got)
	}
}

func TestAChatListsTheThreadsOfAMessageAndNotTheirOpeners(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	parent := w.chatAsk(t, ed, nil, nil)
	done, running := w.startedThread(t, ed, parent, "Checkout errors"), w.startedThread(t, ed, parent, "Payments latency")
	w.exec(t, `UPDATE runs SET usage = '{"cost_usd": 0.25}' WHERE id = $1`, done)
	w.succeed(t, done, ed, "Cache is cold", "")
	w.exec(t, `UPDATE runs SET state = 'running', lease_until = now() + interval '1 minute', started_at = now() WHERE id = $1`, running)
	w.exec(t, `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = $2, resolved_by_name = 'ed' WHERE id = $1`, done, ed.ID)
	w.exec(t, `INSERT INTO run_events (workspace_id, run_id, seq, kind, tool, status, data) SELECT workspace_id, id, 1, 'step', 'measure', 'ok', '{"message": "Measured p99"}' FROM runs WHERE id = $1`, running)

	page, err := w.svc.ChatMessages(ctxAs(t, ed), ed, w.uuid(t, `SELECT conversation_id FROM runs WHERE id = $1`, parent), 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 2 || page.Total == nil || *page.Total != 2 {
		t.Fatalf("messages = %+v, want the question and one result", page.Messages)
	}
	result, question := page.Messages[0], page.Messages[1]
	if result.Result == nil || result.Result.ThreadID != done.String() || result.Result.Title != "Checkout errors" || result.Run == nil || result.Run.State != "succeeded" {
		t.Errorf("result = %+v", result)
	}
	if len(question.Threads) != 2 {
		t.Fatalf("threads = %+v", question.Threads)
	}
	first, second := question.Threads[0], question.Threads[1]
	if first.Title != "Checkout errors" || first.CostUSD == nil || *first.CostUSD != 0.25 || first.Result == "" || first.Step != "" || first.FinishedAt == nil {
		t.Errorf("the ended thread = %+v", first)
	}
	if first.ResolvedAt == nil || second.ResolvedAt != nil {
		t.Errorf("the threads are resolved at %v and %v, want only the first", first.ResolvedAt, second.ResolvedAt)
	}
	if first.ParentID != parent.String() || second.ParentID != parent.String() {
		t.Errorf("the threads name %s and %s as the run that started them, want %s", first.ParentID, second.ParentID, parent)
	}
	if second.State != "running" || second.Step != "Measured p99" || second.Request != "Find out why Payments latency" || second.Result != "" || second.CostUSD != nil {
		t.Errorf("the running thread = %+v", second)
	}
}

func TestAnAnswerListsTheThreadOfAFollowUpThatStillRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	asked := w.chatAsk(t, ed, nil, nil)
	w.succeed(t, asked, ed, "Cache is cold", "")
	answer := w.uuid(t, `SELECT id FROM messages WHERE run_id = $1 AND kind = 'run'`, asked)
	reply := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body)
		SELECT workspace_id, conversation_id, id, 'user', $2, 'ed', 'Since when?' FROM messages WHERE id = $1 RETURNING id`, answer, ed.ID)
	w.exec(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, lease_until, started_at)
		SELECT workspace_id, conversation_id, $2, $3, 'ask', 'ask', '{}', requested_by_kind, requested_by_id, requested_by_name, origin, 'running', now() + interval '1 minute', now() FROM runs WHERE id = $1`, asked, reply, answer)

	page, err := w.svc.ChatMessages(ctxAs(t, ed), ed, w.uuid(t, `SELECT conversation_id FROM runs WHERE id = $1`, asked), 50, "")
	if err != nil {
		t.Fatal(err)
	}
	if threads := page.Messages[0].Threads; len(threads) != 1 || threads[0].ThreadID != answer.String() || threads[0].State != "running" {
		t.Errorf("the answer's threads = %+v, want its own with a running run", threads)
	}
}

func TestAReplyThatOpensAnEmptyThreadCarriesItUntilSomeoneWritesInIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	run := w.chatAsk(t, ed, nil, nil)
	w.exec(t, `UPDATE runs SET input = '{"reply_thread_title": "Cart checks"}' WHERE id = $1`, run)
	w.succeed(t, run, ed, "Opened a thread", "")
	page, err := w.svc.ChatMessages(ctxAs(t, ed), ed, w.uuid(t, `SELECT conversation_id FROM runs WHERE id = $1`, run), 50, "")
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("messages = %+v, %v", page.Messages, err)
	}
	reply, question := page.Messages[0], page.Messages[1]
	if reply.Thread == nil || reply.Thread.Digest == nil || reply.Thread.Digest.Title != "Cart checks" || reply.Thread.Digest.Run != nil || reply.Thread.Replies != 0 {
		t.Errorf("the reply carries the thread %+v", reply.Thread)
	}
	if question.Thread != nil || len(question.Threads) != 0 {
		t.Errorf("the question carries the thread %+v, %+v", question.Thread, question.Threads)
	}
}
