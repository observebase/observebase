package conversations_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/digest"
)

func (w *world) digestOf(t *testing.T, thread string) digest.Digest {
	t.Helper()
	raw := w.text(t, `SELECT coalesce(m.digest::text, '') FROM messages m WHERE m.id = $1`, thread)
	if raw == "" {
		t.Fatalf("thread %s has no digest", thread)
	}
	var got digest.Digest
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("digest %s: %v", raw, err)
	}
	return got
}

func (w *world) saveAnswer(t *testing.T, run pgtype.UUID, by auth.Principal, title, cause string) string {
	t.Helper()
	finding := uuid.NewString()
	w.exec(t, `INSERT INTO answers (workspace_id, id, answer_id, run_id, title, markdown, root_cause_summary, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		SELECT workspace_id, $2::uuid, id, id, $3::text, 'Model prose that stays out of the digest.', $4::text, now() - interval '1 hour', now(), 'user', $5::uuid, $6::text
		FROM runs WHERE id = $1`, run, finding, title, cause, by.ID, by.Name)
	return finding
}

func TestAnEndedMentionRunLeavesOneRunMessageAndItsThreadStaysResolved(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer why")
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/resolve", ""), http.StatusOK)
	w.exec(t, `UPDATE runs SET state = 'canceled', failure_code = 'canceled', finished_at = now() WHERE id = $1`, run)

	w.ended(t, run)
	w.ended(t, run)

	if got := w.text(t, `SELECT concat_ws('|', count(*), min(m.body), bool_and(m.thread_id = r.thread_id)) FROM messages m JOIN runs r ON r.id = m.run_id WHERE m.run_id = $1 AND m.kind = 'run'`, run); got != "1|The run was stopped before it finished.|t" {
		t.Errorf("run messages = %q", got)
	}
	if got := w.text(t, `SELECT (resolved_at IS NOT NULL)::text FROM messages m JOIN runs r ON r.thread_id = m.id WHERE r.id = $1`, run); got != "true" {
		t.Errorf("the thread was reopened by its run's message")
	}
	if d := w.digestOf(t, thread); !d.Resolved || d.Run == nil || d.Run.State != "canceled" {
		t.Errorf("digest = %+v", d)
	}
}

func TestResolvingAndReopeningAThreadKeepsItsDigestInStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer why")
	w.exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, run)
	w.ended(t, run)
	if w.digestOf(t, thread).Resolved {
		t.Fatal("a new digest reads resolved")
	}

	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/resolve", ""), http.StatusOK)
	if !w.digestOf(t, thread).Resolved {
		t.Error("resolving left the digest open")
	}
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/reopen", ""), http.StatusOK)
	if w.digestOf(t, thread).Resolved {
		t.Error("reopening left the digest resolved")
	}
}

func TestADigestHoldsOnlyWhatTheRunSavedAndNeverModelText(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	proposal := w.proposal(t, ed, board)

	for _, tc := range []struct {
		name   string
		set    string
		before func(run pgtype.UUID) string
		check  func(t *testing.T, d digest.Digest, finding string)
	}{
		{"an answer", `state = 'succeeded'`, func(run pgtype.UUID) string {
			return w.saveAnswer(t, run, ed, "Cache is cold", "The cache was flushed")
		},
			func(t *testing.T, d digest.Digest, finding string) {
				if d.Answer == nil || d.Answer.Title != "Cache is cold" || d.Answer.LeadingCause != "The cache was flushed" || d.Proposal != nil {
					t.Errorf("answer = %+v proposal = %+v", d.Answer, d.Proposal)
				}
				if len(d.Links) != 1 || d.Links[0].Kind != "answer" || d.Links[0].ID != finding {
					t.Errorf("links = %+v", d.Links)
				}
			}},
		{"a proposal", `state = 'succeeded'`, func(run pgtype.UUID) string {
			w.exec(t, `UPDATE proposals SET run_id = $2 WHERE id = $1`, proposal, run)
			w.exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, ref_kind, ref_id, body) SELECT workspace_id, id, 1, 'proposal', 'proposal', $2::uuid, '{}' FROM runs WHERE id = $1`, run, proposal)
			w.exec(t, `UPDATE runs SET committed_kind = 'proposal' WHERE id = $1`, run)
			return ""
		}, func(t *testing.T, d digest.Digest, _ string) {
			if want := w.text(t, `SELECT title FROM proposals WHERE id = $1`, proposal); d.Proposal == nil || d.Proposal.Title != want || d.Answer != nil {
				t.Errorf("proposal = %+v answer = %+v, want title %q", d.Proposal, d.Answer, want)
			}
		}},
		{"a failure with model text", `state = 'failed', failure_code = 'internal', error = 'model text that is never shown'`, func(pgtype.UUID) string { return "" },
			func(t *testing.T, d digest.Digest, _ string) {
				raw, _ := json.Marshal(d)
				if d.Run == nil || d.Run.State != "failed" || d.Answer != nil || d.Proposal != nil || strings.Contains(string(raw), "model text") {
					t.Errorf("digest = %s", raw)
				}
			}},
		{"an answer only Admins may read", `state = 'succeeded', read_restricted = true`, func(run pgtype.UUID) string { return w.saveAnswer(t, run, ed, "Payroll leak", "Admin only") },
			func(t *testing.T, d digest.Digest, _ string) {
				if d.Answer == nil || d.Answer.Title != "" || d.Answer.LeadingCause != "" || len(d.Links) != 0 {
					t.Errorf("answer = %+v links = %+v", d.Answer, d.Links)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread, run := w.asked(t, "ed", board, "@observer "+strings.Repeat("x", 300))
			finding := tc.before(run)
			w.exec(t, `UPDATE runs SET `+tc.set+`, finished_at = now() WHERE id = $1`, run)

			w.ended(t, run)

			d := w.digestOf(t, thread)
			if d.V != digest.Version || d.Run == nil || d.Run.ID != run.String() || len([]rune(d.Root)) > digest.MaxText {
				t.Errorf("digest = %+v", d)
			}
			tc.check(t, d, finding)
		})
	}
}

func TestARunPlacedUnderAMessageOnlyThreadLeavesOneRunMessageAndTheDigest(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, _ := w.asked(t, "ed", board, "@observer why")
	conversation := w.text(t, `SELECT conversation_id::text FROM messages WHERE id = $1`, thread)
	wake := w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'wake', 'agent', gen_random_uuid(), 'Latency watcher', 'Latency rule fired',
			jsonb_build_object('objects', jsonb_build_array(jsonb_build_object('kind', 'panel', 'id', 'note', 'parent_id', $2::text)))) RETURNING id`, conversation, board.String())
	run := w.uuid(t, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, finished_at)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $2, 'investigate', 'ask', '{}', 'user', $3, 'ed', 'agent', 'succeeded', now()) RETURNING id`, conversation, wake, ed.ID)

	w.ended(t, run)
	w.ended(t, run)

	if got := w.text(t, `SELECT concat_ws('|', count(*), min(m.kind), bool_and(m.thread_id = $2::uuid)) FROM messages m WHERE m.run_id = $1`, run, wake); got != "1|run|t" {
		t.Errorf("run messages = %q", got)
	}
	got := w.text(t, `SELECT digest::text FROM messages WHERE id = $1`, wake)
	var d digest.Digest
	if err := json.Unmarshal([]byte(got), &d); err != nil {
		t.Fatalf("digest %s: %v", got, err)
	}
	if d.Root != "Latency rule fired" || d.Run == nil || d.Run.State != "succeeded" || len(d.Refs) != 1 || d.Refs[0] != (digest.Ref{Kind: "panel", ID: "note", Parent: board.String()}) {
		t.Errorf("digest = %s", got)
	}
}
