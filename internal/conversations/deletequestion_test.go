package conversations_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
)

func TestDeletingAnOpenQuestionStopsTheRunThatAskedIt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		root    bool
		replies int
	}{
		{"with its thread", true, 0},
		{"alone", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, true)
			ada, root := w.user(t, "ada", auth.RoleEditor), w.user(t, "root", auth.RoleAdmin)
			w.mailServer(t)
			board := w.dashboard(t, ada, w.general, "Checkout")
			thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
			_, other := w.asked(t, "ada", board, "@observer what changed?")
			w.runAsks(t, run)
			w.runAsks(t, other)
			if w.waitingEmails(t, ada) != 2 {
				t.Fatal("the questions send no email")
			}

			deleted := thread
			if !tc.root {
				deleted = w.text(t, `SELECT message_id::text FROM run_questions WHERE run_id = $1`, run)
			}
			wantStatus(t, w.api.do(t, "root", http.MethodDelete, "/api/v1/messages/"+deleted, ""), http.StatusNoContent)

			if got := w.text(t, `SELECT r.state || '|' || coalesce(r.canceled_by_id::text, '') || '|' || q.state FROM runs r JOIN run_questions q ON q.run_id = r.id WHERE r.id = $1`, run); got != "canceled|"+root.ID+"|withdrawn" {
				t.Errorf("the run whose question is deleted = %s", got)
			}
			if got := w.text(t, `SELECT r.state || '|' || q.state FROM runs r JOIN run_questions q ON q.run_id = r.id WHERE r.id = $1`, other); got != "input_required|open" {
				t.Errorf("the run of the other thread = %s", got)
			}
			questions := 0
			for _, item := range w.inbox(t, ada) {
				if item.Reason == activity.ReasonQuestion {
					questions++
				}
			}
			if questions != 1 || w.waitingEmails(t, ada) != 1 {
				t.Errorf("the person asked has %d questions and %d emails, want those of the other thread", questions, w.waitingEmails(t, ada))
			}
			if n := w.count(t, `SELECT count(*) FROM messages WHERE body = 'The run was stopped before it finished.'`); n != tc.replies {
				t.Errorf("the stopped run posts %d replies, want %d", n, tc.replies)
			}
		})
	}
}

func TestARefusedDeleteLeavesTheRunWaiting(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ada", auth.RoleEditor)
	w.user(t, "bob", auth.RoleEditor)
	w.user(t, "root", auth.RoleAdmin)
	board := w.dashboard(t, ada, w.general, "Checkout")
	thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
	w.runAsks(t, run)
	waits := func(when string) {
		t.Helper()
		if n := w.count(t, `SELECT count(*) FROM runs r JOIN run_questions q ON q.run_id = r.id JOIN messages m ON m.id = q.message_id WHERE r.id = $1 AND r.state = 'input_required' AND q.state = 'open' AND m.thread_id = $2::uuid`, run, thread); n != 1 {
			t.Errorf("%s, the run no longer waits in its thread", when)
		}
	}
	path := "/api/v1/messages/" + thread

	if rec := w.api.do(t, "bob", http.MethodDelete, path, ""); rec.Code != http.StatusForbidden {
		t.Errorf("someone else deletes the thread: %d", rec.Code)
	}
	waits("after a delete that is not allowed")

	changing, err := w.db.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = changing.Rollback() }()
	if _, err := changing.ExecContext(t.Context(), `SELECT id FROM runs WHERE id = $1 FOR UPDATE`, run.String()); err != nil {
		t.Fatal(err)
	}
	if rec := w.api.do(t, "root", http.MethodDelete, path, ""); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "the agent's run is stopping") {
		t.Errorf("a delete while the run is being changed = %d %s", rec.Code, rec.Body)
	}
	waits("after a delete while the run is being changed")
	if err := changing.Rollback(); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, w.api.do(t, "root", http.MethodDelete, path, ""), http.StatusNoContent)
}
