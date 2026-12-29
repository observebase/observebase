package revisions

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) asks(run Run) {
	w.t.Helper()
	question := Question{Label: "Region", Question: "Which region?", Options: []QuestionOption{{Label: "eu-west", Description: "Ireland"}, {Label: "us-east", Description: "Virginia"}}}
	if err := w.svc.AskPerson(w.t.Context(), run.ID, int(run.ClaimEpoch), []Question{question}, nil); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) startsDue(want int, when string) {
	w.t.Helper()
	if n, err := w.svc.StartDueQueuedTurns(w.t.Context()); err != nil || n != want {
		w.t.Fatalf("%s: %d queued turns started, %v; want %d", when, n, err, want)
	}
}

func TestATurnQueuedBeforeAQuestionStartsOnceTheRunThatAskedEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(t *testing.T, w *world, by auth.Principal, run pgtype.UUID){
		"answered and finished": func(t *testing.T, w *world, by auth.Principal, run pgtype.UUID) {
			if _, err := w.svc.AnswerQuestions(t.Context(), run, by, []QuestionAnswer{{DecideForMe: true}}); err != nil {
				t.Fatal(err)
			}
			w.startsDue(0, "behind the answered run")
			w.endNext(t)
		},
		"stopped": func(t *testing.T, w *world, by auth.Principal, run pgtype.UUID) {
			if _, err := w.svc.Cancel(t.Context(), run, by); err != nil {
				t.Fatal(err)
			}
		},
		"expired": func(t *testing.T, w *world, _ auth.Principal, run pgtype.UUID) {
			w.d.Exec(t, `UPDATE run_questions SET expires_at = now() - interval '1 second' WHERE run_id = $1`, run)
			w.sweep()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
			asking := w.claim(builtin).Row
			w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare to last week"}, http.StatusOK)
			w.asks(asking)
			w.startsDue(0, "beside the open question")

			end(t, w, ada, asking.ID)
			w.startsDue(1, "after the run ended")
			if n, _ := w.startedTurns(w.d.SQLDB(t), chat); n != 1 {
				t.Errorf("%d runs of the queued turn, want 1", n)
			}
		})
	}
}

func TestAWaitingRunHoldsOnlyTheQueueOfItsOwnPlace(t *testing.T) {
	t.Parallel()
	for _, asker := range []string{"the chat", "the thread"} {
		t.Run(asker+" asks", func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
			w.endNext(t)
			root := w.start(ada, map[string]any{"prompt": "And carts?", "chat_id": chat})["id"].(string)
			w.endNext(t)
			inThread := w.start(ada, map[string]any{"prompt": "And payments?", "chat_id": chat, "thread_id": root})["id"].(string)
			inChat := w.start(ada, map[string]any{"prompt": "What is an SLO?", "chat_id": chat})["id"].(string)
			held := map[string]Run{}
			for range 2 {
				claimed := w.claim(builtin)
				held[claimed.Request.ID] = claimed.Row
			}
			path := "/chats/" + chat + "/queued-turn"
			w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Next in the chat"}, http.StatusOK)
			w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Next in the thread", "thread_id": root}, http.StatusOK)

			asking, ending, left := held[inChat], held[inThread], "Next in the chat"
			if asker == "the thread" {
				asking, ending, left = held[inThread], held[inChat], "Next in the thread"
			}
			w.asks(asking)
			w.end(ending)
			w.startsDue(1, "after the run beside the question ended")
			var waiting string
			var due bool
			if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT body, due_at IS NOT NULL FROM messages WHERE conversation_id = $1 AND state = 'queued'`, chat).Scan(&waiting, &due); err != nil {
				t.Fatal(err)
			}
			if waiting != left || due {
				t.Errorf("still queued: %q, due %v; want %q, not due", waiting, due, left)
			}
		})
	}
}

func TestATurnQueuedInTheThreadOfTheFirstMessageLeavesTheOneQueuedInTheChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat, root := first["chat_id"].(string), first["id"].(string)
	if root != chat {
		t.Fatalf("the first message %s does not share the id of its chat %s", root, chat)
	}
	path := "/chats/" + chat + "/queued-turn"
	for range 2 {
		w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Next in the chat"}, http.StatusOK)
		w.want(ada, http.MethodPut, path, map[string]any{"prompt": "Next in the thread", "thread_id": root}, http.StatusOK)
	}
	w.endNext(t)
	w.startsDue(2, "after the first run ended")
	for prompt, place := range map[string]string{"Next in the chat": "", "Next in the thread": root} {
		var thread string
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT coalesce(r.thread_id::text, '') FROM runs r LEFT JOIN messages m ON m.id = r.message_id WHERE r.conversation_id = $1 AND coalesce(r.input ->> 'prompt', m.body) = $2`, chat, prompt).Scan(&thread); err != nil {
			t.Fatalf("the run of %q: %v", prompt, err)
		}
		if thread != place {
			t.Errorf("%q runs in thread %q, want %q", prompt, thread, place)
		}
	}
}
