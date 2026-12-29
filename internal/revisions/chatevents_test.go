package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
)

func (w *world) heardEvents() <-chan map[string]any {
	w.t.Helper()
	heard := make(chan map[string]any, 64)
	listening := make(chan struct{})
	ctx, cancel := context.WithCancel(w.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.d.Listen(ctx, events.Channel, func() { close(listening) }, func(payload string) {
			var event map[string]any
			if json.Unmarshal([]byte(payload), &event) == nil {
				heard <- event
			}
		})
	}()
	w.t.Cleanup(func() {
		cancel()
		<-done
	})
	<-listening
	return heard
}

func chatEventsOf(t *testing.T, heard <-chan map[string]any, want int) []map[string]any {
	t.Helper()
	var got []map[string]any
	timeout := time.After(15 * time.Second)
	for len(got) < want {
		select {
		case event := <-heard:
			if event["chat_id"] != nil {
				got = append(got, event)
			}
		case <-timeout:
			t.Fatalf("heard %d chat events %v, want %d", len(got), got, want)
		}
	}
	return got
}

func TestAnInlineTurnTellsItsChatsStreamAndAThreadTurnAlsoTheThreadsDigest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	heard := w.heardEvents()

	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat, turn := first["chat_id"].(string), first["id"].(string)
	got := chatEventsOf(t, heard, 1)
	if got[0]["type"] != events.TypeChatMessage || got[0]["chat_id"] != chat || got[0]["message_id"] != turn || got[0]["thread_id"] != nil {
		t.Errorf("first turn event = %v", got[0])
	}
	if _, leaked := got[0]["body"]; leaked {
		t.Errorf("the event carries the message: %v", got[0])
	}

	asked := w.start(ada, map[string]any{"prompt": "And payments?", "thread_id": turn})
	got = chatEventsOf(t, heard, 2)
	if got[0]["type"] != events.TypeChatMessage || got[0]["message_id"] != asked["id"] || got[0]["thread_id"] != turn {
		t.Errorf("thread turn message event = %v", got[0])
	}
	if got[1]["type"] != events.TypeThreadDigest || got[1]["chat_id"] != chat || got[1]["thread_id"] != turn {
		t.Errorf("thread digest event = %v", got[1])
	}
}

func TestOnlyAChatsOwnerOrAnAdminMayStreamIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	chat := mustUUID(t, w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string))

	for name, who := range map[string]auth.Principal{"owner": ada, "admin": root} {
		if err := w.svc.CanReadChat(t.Context(), who, chat); err != nil {
			t.Errorf("%s: CanReadChat = %v", name, err)
		}
	}
	if err := w.svc.CanReadChat(t.Context(), grace, chat); !errors.Is(err, ErrChatNotFound) {
		t.Errorf("another user: CanReadChat = %v, want ErrChatNotFound", err)
	}
	w.want(ada, http.MethodPost, "/chats/"+chat.String()+"/archive", nil, http.StatusNoContent)
	if err := w.svc.CanReadChat(t.Context(), ada, chat); err != nil {
		t.Errorf("owner of an archived chat: CanReadChat = %v", err)
	}
	if err := w.svc.CanReadChat(t.Context(), root, chat); !errors.Is(err, ErrChatNotFound) {
		t.Errorf("admin of an archived chat: CanReadChat = %v, want ErrChatNotFound", err)
	}
}
