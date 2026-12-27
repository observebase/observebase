package conversations_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) agentAsks(t *testing.T, run pgtype.UUID, question string) {
	t.Helper()
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		row, err := revisions.LoadRun(t.Context(), q, run)
		if err != nil {
			return err
		}
		_, err = conversations.NewRuns().AgentAsked(t.Context(), q, row, question)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAnAgentsQuestionInACommentThreadIsOneReplyForEachClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	pager := w.runner(t, "pager")
	thread, run := w.asked(t, "ed", board, "@[P](service_account:"+pager.String()+") look")

	w.agentAsks(t, run, "Which region?")
	w.agentAsks(t, run, "Which region?")
	if got := w.text(t, `SELECT string_agg(concat_ws('|', author_kind, author_name, body), ',') FROM messages WHERE thread_id = $1`, thread); got != "service_account|pager|Which region?" {
		t.Errorf("the thread holds %q, want the agent's question once", got)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.replied' AND target_id = $1`, thread); n != 1 {
		t.Errorf("thread.replied = %d, want 1", n)
	}

	w.exec(t, `UPDATE runs SET claim_epoch = claim_epoch + 1 WHERE id = $1`, run)
	w.agentAsks(t, run, "Which region?")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1`, thread); n != 2 {
		t.Errorf("the next claim's question left %d messages, want 2", n)
	}
}

func TestAnAgentsQuestionInAPrivateChatIsWrittenOnceAndCutToItsLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	question := strings.Repeat("\u00e9", 4001)

	w.agentAsks(t, p.run, question)
	w.agentAsks(t, p.run, question)
	const asked = ` FROM messages WHERE thread_id = $1 AND body <> 'Which region?'`
	if n := w.count(t, `SELECT count(*)`+asked, p.thread); n != 1 {
		t.Fatalf("the thread holds %d copies of the question, want 1", n)
	}
	if got := w.text(t, `SELECT concat_ws('|', author_kind, author_name, char_length(body))`+asked, p.thread); got != "agent|Triage|4000" {
		t.Errorf("the question = %q", got)
	}
	if !strings.HasPrefix(w.text(t, `SELECT body`+asked, p.thread), "\u00e9") {
		t.Error("the question does not start as the agent wrote it")
	}
}

func TestAnAgentsQuestionOutsideAThreadIsWrittenOnceInTheMainChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	p := w.parkedInPrivateChat(t, ada, "Triage")
	w.exec(t, `UPDATE runs SET thread_id = NULL WHERE id = $1`, p.run)
	w.agentAsks(t, p.run, "Which cluster?")
	w.agentAsks(t, p.run, "Which cluster?")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE conversation_id = $1 AND thread_id IS NULL AND body = 'Which cluster?'`, p.chat); n != 1 {
		t.Errorf("the main chat holds %d copies of the question, want 1", n)
	}
}
