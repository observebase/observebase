package conversations_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) endedByTheSwitch(t *testing.T, run pgtype.UUID) {
	t.Helper()
	if got := w.replyOf(t, run.String()); got != "failed|withdrawn|" {
		t.Errorf("the run is %s, want failed with its question withdrawn", got)
	}
	if got := w.text(t, `SELECT coalesce(failure_code, '') || '|' || coalesce(error, '') FROM runs WHERE id = $1`, run); got != string(revisions.FailureAgentOff)+"|the built-in agent was turned off before the run finished" {
		t.Errorf("the run failed with %s", got)
	}
}

func TestTurningTheBuiltInAgentOffEndsTheRunsThatWaitForAnAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.mailServer(t)
	chat, _ := w.privateChat(t, ed)
	run := id(t, w.postTo(t, "ed", chat, `{"body":"Why is checkout slow?"}`, http.StatusCreated).Run.ID)
	w.runAsks(t, run)
	if len(w.inbox(t, ed)) != 1 || w.waitingEmails(t, ed) != 1 {
		t.Fatal("the question is not in the inbox with an email waiting")
	}

	w.agentOff.Store(true)
	if err := w.db.InTxWithSavepoints(t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		return w.queue.RefuseUnheldBuiltIn(t.Context(), q, savepoint)
	}); err != nil {
		t.Fatal(err)
	}
	w.endedByTheSwitch(t, run)
	for _, item := range w.inbox(t, ed) {
		if item.Reason == activity.ReasonQuestion {
			t.Errorf("the withdrawn question is in the inbox: %+v", item)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM notifications`); n != 0 {
		t.Errorf("%d emails are left for the withdrawn question", n)
	}
}

func TestAnAnswerWhileTheBuiltInAgentIsOffIsRefusedAndEndsTheRun(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, revisions.ErrUnavailable) {
			t.Errorf("the refusal = %v, want %v", err, revisions.ErrUnavailable)
		}
	}
	for name, tc := range map[string]struct {
		kind   string
		answer func(t *testing.T, w *world, by auth.Principal, chat string, run pgtype.UUID)
	}{
		"with the card": {"ask", func(t *testing.T, w *world, by auth.Principal, _ string, run pgtype.UUID) {
			_, err := w.queue.AnswerQuestions(ctxAs(t, by), run, by, []revisions.QuestionAnswer{{DecideForMe: true}})
			refused(t, err)
		}},
		"with Conclude": {"investigate", func(t *testing.T, w *world, by auth.Principal, _ string, run pgtype.UUID) {
			_, err := w.queue.Conclude(ctxAs(t, by), run, by)
			refused(t, err)
		}},
		"with a message": {"ask", func(t *testing.T, w *world, _ auth.Principal, chat string, _ pgtype.UUID) {
			posted := w.postTo(t, "ed", chat, `{"body":"eu-west"}`, http.StatusCreated)
			if posted.Run != nil || posted.delivery() != "no_run" || posted.RunRefusal == nil || posted.RunRefusal.Code != "no_responder" {
				t.Errorf("posted = %+v, want it saved without a run", posted)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, true)
			ed := w.user(t, "ed", auth.RoleEditor)
			chat, _ := w.privateChat(t, ed)
			run := id(t, w.postTo(t, "ed", chat, `{"body":"Why is checkout slow?","kind":"`+tc.kind+`"}`, http.StatusCreated).Run.ID)
			w.runAsks(t, run)
			w.agentOff.Store(true)
			tc.answer(t, w, ed, chat, run)
			w.endedByTheSwitch(t, run)
		})
	}
}

func TestAReplyInACommentThreadWhileTheBuiltInAgentIsOffIsRefusedAndEndsTheRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ada", auth.RoleEditor)
	w.user(t, "bob", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
	w.runAsks(t, run)
	w.agentOff.Store(true)

	w.reply(t, "bob", thread, `{"body":"I think us-east"}`)
	if got := w.replyOf(t, run.String()); got != "input_required|open|" {
		t.Fatalf("after a reply of someone else the run is %s", got)
	}
	got := w.reply(t, "ada", thread, `{"body":"us-east"}`)
	if got.Message.Run != nil || got.Message.RunRefusal == nil || got.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("the reply = %+v, want it saved with a refusal", got.Message)
	}
	w.endedByTheSwitch(t, run)
}

func TestAnAnswerWhileTheBuiltInAgentIsUnavailableIsRefusedAndTheQuestionStaysOpen(t *testing.T) {
	t.Parallel()
	unavailable := map[string]func(w *world, down bool){
		"no model is offered":         func(w *world, down bool) { w.noModel.Store(down) },
		"the settings cannot be read": func(w *world, down bool) { w.unread.Store(down) },
	}
	answers := map[string]struct {
		kind   string
		answer func(t *testing.T, w *world, by auth.Principal, chat string, run pgtype.UUID) error
	}{
		"with the card": {"ask", func(t *testing.T, w *world, by auth.Principal, _ string, run pgtype.UUID) error {
			_, err := w.queue.AnswerQuestions(ctxAs(t, by), run, by, []revisions.QuestionAnswer{{DecideForMe: true}})
			return err
		}},
		"with Conclude": {"investigate", func(t *testing.T, w *world, by auth.Principal, _ string, run pgtype.UUID) error {
			_, err := w.queue.Conclude(ctxAs(t, by), run, by)
			return err
		}},
		"with a message": {"ask", func(t *testing.T, w *world, by auth.Principal, chat string, _ pgtype.UUID) error {
			_, err := w.asks.Post(ctxAs(t, by), by, conversations.PostInput{ChatID: id(t, chat), Body: "eu-west"})
			return err
		}},
	}
	for why, set := range unavailable {
		for how, tc := range answers {
			t.Run(why+", "+how, func(t *testing.T) {
				t.Parallel()
				w := newWorld(t, true)
				ed := w.user(t, "ed", auth.RoleEditor)
				chat, _ := w.privateChat(t, ed)
				run := id(t, w.postTo(t, "ed", chat, `{"body":"Why is checkout slow?","kind":"`+tc.kind+`"}`, http.StatusCreated).Run.ID)
				w.runAsks(t, run)
				messages := w.count(t, `SELECT count(*) FROM messages`)

				set(w, true)
				if err := tc.answer(t, w, ed, chat, run); !errors.Is(err, revisions.ErrUnavailable) {
					t.Errorf("the refusal = %v, want %v", err, revisions.ErrUnavailable)
				}
				if got := w.replyOf(t, run.String()); got != "input_required|open|" {
					t.Fatalf("after the refusal the run is %s", got)
				}
				if n := w.count(t, `SELECT count(*) FROM messages`); n != messages {
					t.Errorf("the refused answer left %d messages, want %d", n, messages)
				}

				set(w, false)
				if err := tc.answer(t, w, ed, chat, run); err != nil {
					t.Fatalf("the same answer once the agent is back: %v", err)
				}
				if state := w.text(t, `SELECT state FROM runs WHERE id = $1`, run); state != "queued" {
					t.Errorf("the answered run is %s", state)
				}
			})
		}
	}
}

func TestAReplyInACommentThreadWhileTheBuiltInAgentIsUnavailableLeavesTheQuestionOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ada", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
	w.runAsks(t, run)

	w.noModel.Store(true)
	got := w.reply(t, "ada", thread, `{"body":"us-east"}`)
	if got.Message.Run != nil || got.Message.RunRefusal == nil || got.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("the reply = %+v, want it saved with a refusal", got.Message)
	}
	if got := w.replyOf(t, run.String()); got != "input_required|open|" {
		t.Fatalf("after the refusal the run is %s", got)
	}

	w.noModel.Store(false)
	w.reply(t, "ada", thread, `{"body":"us-east"}`)
	if got := w.replyOf(t, run.String()); got != "queued|answered|us-east" {
		t.Errorf("after the reply once the agent is back the run is %s", got)
	}
}
