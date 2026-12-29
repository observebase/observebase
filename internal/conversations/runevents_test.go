package conversations_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/revisions"
)

const lastHeard = "last heard"

type heardChatEvent struct {
	Workspace string `json:"workspace"`
	Type      string `json:"type"`
	ChatID    string `json:"chat_id"`
	ThreadID  string `json:"thread_id"`
	MessageID string `json:"message_id"`
}

func (w *world) chatEventsDuring(t *testing.T, act func()) []heardChatEvent {
	t.Helper()
	payloads := make(chan string, 64)
	listening := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.db.Listen(ctx, events.Channel, func() { close(listening) }, func(payload string) { payloads <- payload })
	}()
	defer func() {
		cancel()
		<-done
	}()
	<-listening

	act()
	if err := events.Notify(t.Context(), w.db.Queries(), 0, &events.Event{Type: lastHeard, ChatID: lastHeard}); err != nil {
		t.Fatal(err)
	}

	var heard []heardChatEvent
	timeout := time.After(15 * time.Second)
	for {
		select {
		case payload := <-payloads:
			var named struct {
				ChatID string `json:"chat_id"`
			}
			if err := json.Unmarshal([]byte(payload), &named); err != nil {
				t.Fatal(err)
			}
			if named.ChatID == "" {
				continue
			}
			if named.ChatID == lastHeard {
				return heard
			}
			var event heardChatEvent
			onlyIDs := json.NewDecoder(bytes.NewReader([]byte(payload)))
			onlyIDs.DisallowUnknownFields()
			if err := onlyIDs.Decode(&event); err != nil {
				t.Fatalf("a chat event carries more than its ids: %s", payload)
			}
			event.Workspace = ""
			heard = append(heard, event)
		case <-timeout:
			t.Fatal("the notifications never arrived")
		}
	}
}

func (w *world) cancelRun(t *testing.T, run pgtype.UUID) {
	t.Helper()
	if got := w.observebase.do(t, "ed", http.MethodPost, "/api/v1/runs/"+run.String()+"/cancel", ""); got.Code >= http.StatusMultipleChoices {
		t.Fatalf("cancel: %d %s", got.Code, got.Body)
	}
}

func (w *world) answerOf(t *testing.T, run pgtype.UUID) string {
	t.Helper()
	return w.text(t, `SELECT id::text FROM messages WHERE run_id = $1 AND kind = 'run'`, run)
}

func wantChatEvents(t *testing.T, got []heardChatEvent, want ...heardChatEvent) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("chat events = %+v, want %+v", got, want)
	}
}

func TestARunsEndTellsItsChatsStreamOnceItCommits(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	start := func(t *testing.T, req revisions.StartRequest) revisions.Run {
		t.Helper()
		run, err := w.queue.Start(ctxAs(t, ed), ed, req)
		if err != nil {
			t.Fatal(err)
		}
		return run.Run
	}
	first := start(t, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	chat := first.ChatID.String()

	t.Run("an end that rolls back", func(t *testing.T) {
		rolledBack := errors.New("rolled back")
		wantChatEvents(t, w.chatEventsDuring(t, func() {
			err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
				if err := conversations.NewRuns().RunEnded(t.Context(), q, first); err != nil {
					return err
				}
				return rolledBack
			})
			if !errors.Is(err, rolledBack) {
				t.Fatal(err)
			}
		}))
	})

	t.Run("an answer inline in a chat", func(t *testing.T) {
		got := w.chatEventsDuring(t, func() { w.cancelRun(t, first.ID) })
		wantChatEvents(t, got, heardChatEvent{Type: events.TypeChatMessage, ChatID: chat, MessageID: w.answerOf(t, first.ID)})
	})

	t.Run("a re-run that rewrites that answer", func(t *testing.T) {
		rec := w.observebase.do(t, "ed", http.MethodPost, "/api/v1/runs/"+first.ID.String()+"/rerun", `{"effort":"high"}`)
		if rec.Code >= http.StatusMultipleChoices {
			t.Fatalf("rerun: %d %s", rec.Code, rec.Body)
		}
		again := w.uuid(t, `SELECT id FROM runs WHERE rerun_of = $1`, first.ID)
		got := w.chatEventsDuring(t, func() { w.cancelRun(t, again) })
		wantChatEvents(t, got, heardChatEvent{Type: events.TypeChatMessage, ChatID: chat, MessageID: w.answerOf(t, first.ID)})
	})

	t.Run("an answer in a chat's thread", func(t *testing.T) {
		thread := first.MessageID.String()
		asked := start(t, revisions.StartRequest{Prompt: new("And payments?"), ThreadID: new(thread)})
		got := w.chatEventsDuring(t, func() { w.cancelRun(t, asked.ID) })
		wantChatEvents(t, got,
			heardChatEvent{Type: events.TypeChatMessage, ChatID: chat, ThreadID: thread, MessageID: w.answerOf(t, asked.ID)},
			heardChatEvent{Type: events.TypeThreadDigest, ChatID: chat, ThreadID: thread})
	})

	t.Run("a reply in a dashboard's thread", func(t *testing.T) {
		board := w.dashboard(t, ed, w.general, "Checkout")
		thread, run := w.asked(t, "ed", board, "@observer why")
		shared := w.text(t, `SELECT conversation_id::text FROM messages WHERE id = $1`, thread)
		got := w.chatEventsDuring(t, func() { w.cancelRun(t, run) })
		wantChatEvents(t, got,
			heardChatEvent{Type: events.TypeChatMessage, ChatID: shared, ThreadID: thread, MessageID: w.answerOf(t, run)},
			heardChatEvent{Type: events.TypeThreadDigest, ChatID: shared, ThreadID: thread})
	})
}

func TestAQuestionAskedInAChatsThreadTellsItsStream(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleAdmin)
	parked := w.parkedInPrivateChat(t, ada, "Triage")
	chat, thread := parked.chat.String(), parked.thread.String()

	got := w.chatEventsDuring(t, func() {
		err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			run, err := revisions.LoadRun(t.Context(), q, parked.run)
			if err != nil {
				return err
			}
			_, err = conversations.NewRuns().AgentAsked(t.Context(), q, run, "Which cluster?")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	question := w.text(t, `SELECT id::text FROM messages WHERE thread_id = $1 AND body = 'Which cluster?'`, parked.thread)
	wantChatEvents(t, got,
		heardChatEvent{Type: events.TypeChatMessage, ChatID: chat, ThreadID: thread, MessageID: question},
		heardChatEvent{Type: events.TypeThreadDigest, ChatID: chat, ThreadID: thread})
}
