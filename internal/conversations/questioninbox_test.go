package conversations_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) waitUntilReadersSeeTheNewestEvent(t *testing.T) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for w.count(t, `SELECT count(*) FROM activity WHERE xid >= log_position(pg_snapshot_xmin(pg_current_snapshot()))`) != 0 {
		select {
		case <-deadline:
			t.Fatal("the newest event stays hidden")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (w *world) inbox(t *testing.T, who auth.Principal) []activity.InboxItem {
	t.Helper()
	w.waitUntilReadersSeeTheNewestEvent(t)
	page, err := activity.NewStore(w.db.DB, w.access).Inbox(ctxAs(t, who), who, activity.ViewForYou, activity.TriageOpen, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if page.UnreadCount != len(page.Items) {
		t.Errorf("%d unread of %d items", page.UnreadCount, len(page.Items))
	}
	return page.Items
}

func (w *world) mailServer(t *testing.T) {
	t.Helper()
	w.exec(t, `INSERT INTO mail_servers (workspace_id, host, port, security, from_address, updated_by_name) VALUES (`+workspaceLiteral+`, 'smtp.example.com', 587, 'starttls', 'alerts@example.com', 'Ada')`)
}

func (w *world) waitingEmails(t *testing.T, who auth.Principal) int {
	t.Helper()
	return w.count(t, `SELECT count(*) FROM notifications WHERE kind = 'question' AND state = 'waiting' AND next_attempt_at > now() + interval '4 minutes' AND user_id = $1`, who.ID)
}

func TestAQuestionStaysInTheInboxOfThePersonAskedUntilItIsSettled(t *testing.T) {
	t.Parallel()
	for name, settle := range map[string]func(t *testing.T, w *world, run pgtype.UUID, by auth.Principal) error{
		"answered": func(t *testing.T, w *world, run pgtype.UUID, by auth.Principal) error {
			_, err := w.queue.AnswerQuestions(ctxAs(t, by), run, by, []revisions.QuestionAnswer{{DecideForMe: true}})
			return err
		},
		"withdrawn": func(t *testing.T, w *world, run pgtype.UUID, by auth.Principal) error {
			_, err := w.queue.Cancel(ctxAs(t, by), run, by)
			return err
		},
		"expired": func(t *testing.T, w *world, run pgtype.UUID, _ auth.Principal) error {
			w.exec(t, `UPDATE run_questions SET expires_at = now() - interval '1 second' WHERE run_id = $1`, run)
			return w.queue.Sweep(t.Context())
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, true)
			ed, root := w.user(t, "ed", auth.RoleEditor), w.user(t, "root", auth.RoleAdmin)
			w.mailServer(t)
			chat, _ := w.privateChat(t, ed)
			posted := w.postTo(t, "ed", chat, `{"body":"Why is checkout slow?"}`, http.StatusCreated)
			run := id(t, posted.Run.ID)
			w.runAsks(t, run)

			items := w.inbox(t, ed)
			if len(items) != 1 || items[0].Reason != activity.ReasonQuestion || items[0].Excerpt != "Which region?" || items[0].Question != "Why is checkout slow?" || items[0].ChatID != chat || items[0].ThreadID != "" {
				t.Fatalf("the inbox of the person asked = %+v", items)
			}
			if others := w.inbox(t, root); len(others) != 0 {
				t.Errorf("an Admin's inbox = %+v", others)
			}
			if w.waitingEmails(t, ed) != 1 || w.count(t, `SELECT count(*) FROM notifications`) != 1 {
				t.Error("the person asked gets no email, or someone else does")
			}

			if err := settle(t, w, run, ed); err != nil {
				t.Fatal(err)
			}
			if got := w.text(t, `SELECT state FROM run_questions WHERE run_id = $1`, run); got != name {
				t.Fatalf("the question is %s", got)
			}
			for _, item := range w.inbox(t, ed) {
				if item.Reason == activity.ReasonQuestion {
					t.Errorf("a settled question is in the inbox: %+v", item)
				}
			}
			if n := w.count(t, `SELECT count(*) FROM notifications`); n != 0 {
				t.Errorf("%d emails are left for a settled question", n)
			}
		})
	}
}

func TestAQuestionInADiscussionIsOneItemForThePersonAskedAndAReplyForTheOthers(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada, bob := w.user(t, "ada", auth.RoleEditor), w.user(t, "bob", auth.RoleEditor)
	board := w.dashboard(t, ada, w.general, "Checkout")
	thread, run := w.asked(t, "ada", board, "@observer why is it slow?")
	w.reply(t, "bob", thread, `{"body":"I wonder too"}`)
	w.exec(t, `DELETE FROM activity WHERE type = 'thread.replied'`)
	w.runAsks(t, run)

	items := w.inbox(t, ada)
	if len(items) != 1 || items[0].Reason != activity.ReasonQuestion || items[0].Excerpt != "Which region?" || items[0].TargetTitle != "Checkout" {
		t.Errorf("ada's inbox = %+v", items)
	}
	if items := w.inbox(t, bob); len(items) != 1 || items[0].Reason != activity.ReasonReply {
		t.Errorf("bob's inbox = %+v", items)
	}
	if _, err := w.queue.AnswerQuestions(ctxAs(t, ada), run, ada, []revisions.QuestionAnswer{{DecideForMe: true}}); err != nil {
		t.Fatal(err)
	}
	if items := w.inbox(t, ada); len(items) != 0 {
		t.Errorf("after the answer ada's inbox = %+v", items)
	}
}

func TestARunThatReadAdminOnlyDataAsksInAPrivateChatButNotInADiscussion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	root := w.user(t, "root", auth.RoleAdmin)
	w.user(t, "bob", auth.RoleViewer)
	board := w.dashboard(t, root, w.general, "Checkout")
	_, shared := w.asked(t, "root", board, "@observer who changed the roles?")
	w.exec(t, `UPDATE runs SET read_restricted = true, state = 'running', attempt = 1, claim_epoch = 1, started_at = now(), lease_until = now() + interval '1 minute' WHERE id = $1`, shared)
	secretOption := []revisions.Question{{Label: "User", Question: "Which user?", Options: []revisions.QuestionOption{
		{Label: "payroll-admin", Description: "Changed 4 roles"}, {Label: "Someone else", Description: "Name them"},
	}}}
	if err := w.queue.AskPerson(t.Context(), shared, 1, secretOption, nil); !errors.Is(err, revisions.ErrAskLeaksAnswer) {
		t.Errorf("a question whose options come from Admin-only data = %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE body LIKE '%payroll-admin%'`) + w.count(t, `SELECT count(*) FROM run_questions`); n != 0 {
		t.Errorf("%d rows hold the refused question", n)
	}

	chat, _ := w.privateChat(t, root)
	posted := w.postTo(t, "root", chat, `{"body":"Who changed the roles?"}`, http.StatusCreated)
	private := id(t, posted.Run.ID)
	w.exec(t, `UPDATE runs SET read_restricted = true WHERE id = $1`, private)
	w.runAsks(t, private)
	if items := w.inbox(t, root); len(items) != 1 || items[0].Excerpt != "Which region?" {
		t.Errorf("root's inbox = %+v", items)
	}
}

func TestAMemberWhoCannotViewTheAgentsObservationIsAskedAndAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	root := w.user(t, "Root", auth.RoleAdmin)
	vic := w.user(t, "Vic", auth.RoleViewer)
	agent, _ := w.customAgent(t, "Watcher", root, w.observation(t, root, w.restricted(t, "Platform", "sre"), "Watcher"))
	chat := w.ownAgentChat(t, "Vic", agent)
	first := w.postTo(t, "Vic", chat, `{"body":"What moved overnight?"}`, http.StatusCreated)
	w.runAsks(t, id(t, first.Run.ID))

	items := w.inbox(t, vic)
	if len(items) != 1 || items[0].Reason != activity.ReasonQuestion || items[0].Excerpt != "Which region?" || items[0].ChatID != chat || items[0].TargetTitle != "" {
		t.Errorf("Vic's inbox = %+v", items)
	}
	if latest := w.chatMessages(t, "Vic", chat, "")[0]; latest.Question == nil || !latest.Question.CanAnswer {
		t.Fatalf("the question in Vic's chat = %+v", latest)
	}
	answer := w.postTo(t, "Vic", chat, `{"body":"us-east"}`, http.StatusCreated)
	if answer.Run == nil || answer.Run.ID != first.Run.ID || w.replyOf(t, first.Run.ID) != "queued|answered|us-east" {
		t.Errorf("Vic's answer = %+v, the run is %s", answer, w.replyOf(t, first.Run.ID))
	}
	if items := w.inbox(t, vic); len(items) != 0 {
		t.Errorf("after the answer Vic's inbox = %+v", items)
	}
}

func TestTheQuestionOfARunAPersonCannotReadIsNotInTheirChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	root, vic := w.user(t, "Root", auth.RoleAdmin), w.user(t, "Vic", auth.RoleViewer)
	a := w.watched(t, root, w.restricted(t, "Platform", "sre"))
	message, run := a.scheduled(t, 1)
	w.exec(t, `INSERT INTO run_questions (workspace_id, run_id, message_id, questions, expires_at) VALUES (`+workspaceLiteral+`, $1, $2, '[{"label":"Region","question":"Which region?","options":[],"multiple":false}]', now() + interval '7 days')`, run, message)
	for who, by := range map[string]auth.Principal{"Root": root, "Vic": vic} {
		shown := w.chatMessages(t, who, a.chatOf(t, by), "")
		if len(shown) != 1 || (shown[0].Question != nil) != (who == "Root") {
			t.Errorf("%s sees %+v", who, shown)
		}
	}
}
