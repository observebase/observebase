package conversations_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) ended(t testing.TB, run pgtype.UUID) {
	t.Helper()
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		row, err := revisions.LoadRun(t.Context(), q, run)
		if err != nil {
			return err
		}
		return conversations.NewRuns().RunEnded(t.Context(), q, row)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (w *world) asked(t testing.TB, as string, board pgtype.UUID, body string) (thread string, run pgtype.UUID) {
	t.Helper()
	got := w.open(t, as, `{"target":"dashboard:`+board.String()+`","body":"`+body+`"}`)
	if got.Message.Run == nil {
		t.Fatalf("no run: %+v", got.Message)
	}
	return got.Thread.ID, id(t, got.Message.Run.ID)
}

func TestAMentionRunPostsOneServerWrittenReplyThatSaysHowItEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	w.saveVersion(t, ed, board, 1, "note", "other")

	for _, tc := range []struct {
		name, set, want string
		failed          bool
		output          string
	}{
		{"a saved version", `state = 'succeeded', committed_kind = 'version', committed_version = 2, committed_dashboard_id = dashboard_id, result_version = 2`, "Saved version 2 of this dashboard.", false, `'version', 'dashboard', $2::uuid, 2, '{}'`},
		{"a proposal that is gone", `state = 'succeeded', committed_kind = 'proposal'`, "Opened a proposal.", false, `'proposal', 'proposal', $2::uuid, NULL::integer, '{}'`},
		{"a draft", `state = 'succeeded', committed_kind = 'draft'`, `Changed, not saved: Added "p99 latency". ed can save it.`, false, `'draft', 'dashboard', $2::uuid, 1, '{"summary": "Added \"p99 latency\""}'`},
		{"a draft with no summary", `state = 'succeeded', committed_kind = 'draft'`, "Changed, not saved. ed can save it.", false, `'draft', 'dashboard', $2::uuid, 1, '{}'`},
		{"an answer that was not saved", `state = 'succeeded'`, "The run finished.", false, ""},
		{"nothing to show", `state = 'succeeded'`, "The run finished.", false, ""},
		{"a cancel", `state = 'canceled', failure_code = 'canceled'`, "The run was stopped before it finished.", false, ""},
		{"no agent claimed it", `state = 'failed', failure_code = 'agent_unavailable'`, "The agent did not pick this up in time.", true, ""},
		{"the agent gave up", `state = 'failed', failure_code = 'agent_failed', error = 'model text that is never shown'`, "The run failed: the agent reported that it could not finish.", true, ""},
		{"a stated reason", `state = 'failed', failure_code = 'internal', error = '  the query timed out...  '`, "The run failed: the query timed out...", true, ""},
		{"a reason with a stop", `state = 'failed', failure_code = 'internal', error = 'too slow.'`, "The run failed: too slow.", true, ""},
		{"no reason", `state = 'failed', failure_code = 'internal'`, "The run failed: the run did not finish.", true, ""},
		{"an answer only Admins may read", `state = 'succeeded', read_restricted = true`, "The run ended. Its answer read data only Admins can query, such as the audit trail, and users who are not Admins read this thread, so it is not shown here; only whoever asked and Admins read it, in the run.", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread, run := w.asked(t, "ed", board, "@observer "+tc.name)
			w.exec(t, `UPDATE runs SET `+tc.set+`, finished_at = now() WHERE id = $1`, run)
			if tc.output != "" {
				w.exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, ref_version, body)
					SELECT workspace_id, id, 1, `+tc.output+` FROM runs WHERE id = $1`, run, board)
			}

			w.ended(t, run)
			w.ended(t, run)

			got := w.text(t, `SELECT string_agg(concat_ws('|', m.body, r.state = 'failed'), ',') FROM messages m JOIN runs r ON r.id = m.run_id WHERE m.thread_id = $1 AND m.run_id = $2`, thread, run)
			if want := tc.want + map[bool]string{true: "|t", false: "|f"}[tc.failed]; got != want {
				t.Errorf("reply = %q, want %q", got, want)
			}
			if n := w.count(t, `SELECT count(*) FROM runs WHERE id = $1 AND thread_replied_at IS NOT NULL`, run); n != 1 {
				t.Errorf("the run is not marked replied")
			}
		})
	}
}

func TestASearchsReplySaysWhetherAnythingMatched(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")

	for _, tc := range []struct{ name, snapshot, want string }{
		{"empty logs", `{"histogram": [{"at": "2026-12-01T00:00:00Z", "count": 0}], "patterns": [], "lines": []}`, "Nothing matched."},
		{"counted logs", `{"histogram": [{"at": "2026-12-01T00:00:00Z", "count": 3}], "patterns": [], "lines": []}`, "Here is what matched."},
		{"no traces", `{"traces": []}`, "Nothing matched."},
		{"traces", `{"traces": [{"id": "t1"}]}`, "Here is what matched."},
		{"series", `{"series": [{"name": "up", "points": []}]}`, "Here is what matched."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread, run := w.asked(t, "ed", board, "@observer "+tc.name)
			w.exec(t, `UPDATE runs SET kind = 'search', state = 'succeeded', finished_at = now() WHERE id = $1`, run)
			w.exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, body)
				SELECT workspace_id, id, 1, 'result', jsonb_build_object('snapshot', $2::jsonb) FROM runs WHERE id = $1`, run, tc.snapshot)

			w.ended(t, run)

			if got := w.text(t, `SELECT m.body FROM messages m WHERE m.thread_id = $1 AND m.run_id = $2 AND m.kind = 'run'`, thread, run); got != tc.want {
				t.Errorf("reply = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestASavedVersionsReplySaysWhatTheVersionHolds(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	w.saveVersion(t, ed, board, 1, "note", "other")
	w.saveVersion(t, ed, board, 2, "note", "other")

	for _, tc := range []struct {
		name, summary, want string
		version             int
	}{
		{"a new dashboard", `Built the dashboard with 2 panels: "Orders" and "Errors".`, `Built the dashboard with 2 panels: "Orders" and "Errors".`, 1},
		{"a revision", `Added "p99 latency".`, `Saved version 2: Added "p99 latency".`, 2},
		{"a blank summary", " ", "Saved version 3 of this dashboard.", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread, run := w.asked(t, "ed", board, "@observer "+tc.name)
			w.exec(t, `UPDATE runs SET state = 'succeeded', committed_kind = 'version', committed_version = $2, committed_dashboard_id = dashboard_id, result_version = $2, finished_at = now() WHERE id = $1`, run, tc.version)
			w.exec(t, `UPDATE dashboard_versions SET run_id = $1, summary = $2 WHERE dashboard_id = $3 AND version = $4`, run, tc.summary, board, tc.version)

			w.ended(t, run)

			if got := w.text(t, `SELECT m.body FROM messages m WHERE m.thread_id = $1 AND m.run_id = $2 AND m.kind = 'run'`, thread, run); got != tc.want {
				t.Errorf("reply = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestARunReplyIsWrittenByItsAgentAndNeverReopensAResolvedThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer why")
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/resolve", ""), http.StatusOK)
	w.exec(t, `UPDATE runs SET state = 'canceled', failure_code = 'canceled' WHERE id = $1`, run)

	w.ended(t, run)

	p := w.list(t, "ed", "target=dashboard:"+board.String())
	if len(p.Messages) != 2 || !strings.Contains(string(p.Threads[0]), `"status":"resolved"`) {
		t.Fatalf("page = %+v %s", p.Messages, p.Threads[0])
	}
	reply := p.Messages[1]
	if reply.Actor.RunID == nil || *reply.Actor.RunID != run.String() || reply.CanEdit || reply.CanDelete != false {
		t.Errorf("builtin reply = %+v", reply)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.replied' AND target_id = $1`, thread); n != 1 {
		t.Errorf("thread.replied = %d", n)
	}
	wantError(t, w.api.do(t, "ed", "PATCH", "/api/v1/messages/"+reply.ID, `{"body":"edited"}`), http.StatusForbidden, "not_author", "")
	w.user(t, "ad", auth.RoleAdmin)
	wantStatus(t, w.api.do(t, "ad", "DELETE", "/api/v1/messages/"+reply.ID, ""), http.StatusNoContent)

	w2 := newWorld(t, false)
	ed2 := w2.user(t, "ed", auth.RoleEditor)
	board2 := w2.dashboard(t, ed2, w2.general, "Checkout")
	pager := w2.runner(t, "pager")
	thread2, run2 := w2.asked(t, "ed", board2, "@[P](service_account:"+pager.String()+") look")
	w2.exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run2)
	w2.ended(t, run2)
	if got := w2.text(t, `SELECT concat_ws('|', author_kind, author_name, author_id::text) FROM messages WHERE thread_id = $1 AND run_id IS NOT NULL`, thread2); got != "service_account|pager|"+pager.String() {
		t.Errorf("service account reply author = %q", got)
	}
	p2 := w2.list(t, "ed", "target=dashboard:"+board2.String())
	if got := p2.Messages[1].Actor; got.RunID == nil || *got.RunID != run2.String() || got.Agent == nil || got.Agent.Kind != "service_account" || got.Agent.Name != "pager" {
		t.Errorf("a service account's reply = %+v", got)
	}
}

func TestARunWithoutAThreadOrWhoseThreadIsGoneRepliesNowhere(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	plain := w.uuid(t, `INSERT INTO runs (workspace_id, dashboard_id, kind, intent, input, base_version, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'revise', 'apply', '{"prompt": "x"}', 1, 'user', $2, 'ed', 'user') RETURNING id`, board, ed.ID)
	w.exec(t, `UPDATE runs SET state = 'canceled', failure_code = 'canceled' WHERE id = $1`, plain)
	w.ended(t, plain)

	thread, run := w.asked(t, "ed", board, "@observer why")
	w.exec(t, `UPDATE runs SET state = 'canceled', failure_code = 'canceled' WHERE id = $1`, run)
	wantStatus(t, w.api.do(t, "ed", "DELETE", "/api/v1/messages/"+thread, ""), http.StatusNoContent)
	w.ended(t, run)

	if n := w.count(t, `SELECT count(*) FROM messages WHERE kind IN ('message', 'run')`); n != 0 {
		t.Errorf("messages = %d, want none", n)
	}
}

func TestAnAnsweredRunShowsItsAnswerToTheReadersTheRunReadShowsItTo(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer why")
	w.exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
	if _, _, err := w.answers.Save(ctxAs(t, ed), ed, answers.SaveInput{AgentRequestID: run, AskDashboardID: board, Title: "Cache", Markdown: "The cache is cold.", From: from, To: to, SuggestedChange: "Add a cache panel"}); err != nil {
		t.Fatal(err)
	}

	w.ended(t, run)

	if body := w.text(t, `SELECT body FROM messages WHERE thread_id = $1 AND run_id = $2`, thread, run); body != "Answered." {
		t.Errorf("reply = %q", body)
	}
	for _, as := range []string{"ed", "co"} {
		p := w.list(t, as, "target=dashboard:"+board.String())
		a := p.Messages[1].Answer
		if a == nil || !strings.Contains(string(a.Finding), `"title":"Cache"`) {
			t.Errorf("%s answer = %+v", as, a)
		}
	}
}

func TestARunWhoseReplyIsOwedIsRetriedAndAbandonedAfterItsWindow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	_, owed := w.asked(t, "ed", board, "@observer owed")
	_, replied := w.asked(t, "ed", board, "@observer replied")
	_, late := w.asked(t, "ed", board, "@observer late")
	w.exec(t, `UPDATE runs SET state = 'failed', failure_code = 'internal', finished_at = now() WHERE id = ANY($1)`, []pgtype.UUID{owed, replied})
	w.exec(t, `UPDATE runs SET state = 'failed', failure_code = 'internal', finished_at = now() - interval '25 hours' WHERE id = $1`, late)
	w.ended(t, replied)

	runs := conversations.NewRuns()
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		due, err := runs.RetryReplies(t.Context(), q)
		if err != nil || len(due) != 1 || due[0].ID != owed {
			t.Errorf("due = %v, %v", due, err)
		}
		abandoned, err := runs.AbandonReplies(t.Context(), q)
		if err != nil || abandoned != 1 {
			t.Errorf("abandoned = %d, %v", abandoned, err)
		}
		if abandoned, err = runs.AbandonReplies(t.Context(), q); err != nil || abandoned != 0 {
			t.Errorf("abandoned again = %d, %v", abandoned, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM runs WHERE id = $1 AND thread_reply_abandoned_at IS NOT NULL`, late); n != 1 {
		t.Errorf("the late run is not marked abandoned")
	}
}

func TestAChatOpenedByAServiceAccountIsOwnedByItsAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	pager := w.runner(t, "pager")
	chat := pgtype.UUID{Bytes: [16]byte{7}, Valid: true}
	err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return conversations.NewRuns().OpenChat(t.Context(), q, revisions.ChatOpening{ID: chat, OwnerKind: string(auth.KindServiceAccount), OwnerID: pager})
	})
	if err != nil {
		t.Fatal(err)
	}
	owner := w.text(t, `SELECT coalesce((SELECT a.name FROM conversations c JOIN agents a ON a.id = c.owner_id WHERE c.id = $1 AND c.owner_kind = 'agent' AND a.service_account_id = $2), 'none')`, chat, pager)
	if owner != "pager" {
		t.Errorf("the chat's conversation is owned by %s, want the pager's agent", owner)
	}
}
