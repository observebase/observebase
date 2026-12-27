package stream

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/revisions"
)

const feedChat = "0190a0a0-0000-7000-8000-0000000000c3"

func feedOf(t *testing.T, shows bool) revisions.AgentFeed {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(feedChat); err != nil {
		t.Fatal(err)
	}
	return revisions.AgentFeed{ID: id, ShowsResults: shows}
}

func TestAScheduledRunReachesTwoOpenChats(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie, nina := e.user("eddie", auth.RoleEditor), e.user("nina", auth.RoleEditor)
	chats := &readableChats{
		ownedBy: map[string]string{mineChat: eddie.ID, otherChat: nina.ID},
		feeds:   map[string]revisions.AgentFeed{eddie.ID: feedOf(t, true), nina.ID: feedOf(t, true)},
	}
	srv := e.chatStream(chats, func(*ChatHandler) {})
	first := open(t, srv, "eddie", "/api/v1/chats/"+mineChat+"/events")
	second := open(t, srv, "nina", "/api/v1/chats/"+otherChat+"/events")
	first.expect("ready")
	second.expect("ready")

	e.notifyChat(events.Event{Type: events.TypeChatMessage, ChatID: feedChat, MessageID: "run", ThreadID: "run"})
	for name, s := range map[string]*sse{"eddie": first, "nina": second} {
		if f := s.expect(events.TypeChatMessage); f.data["message_id"] != "run" || f.data["chat_id"] != feedChat {
			t.Errorf("%s got %v", name, f.data)
		}
	}
}

func TestAStreamTellsAReaderWithoutTheResultOnlyThatTheRunChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie := e.user("eddie", auth.RoleEditor)
	chats := &readableChats{ownedBy: map[string]string{mineChat: eddie.ID}, feeds: map[string]revisions.AgentFeed{eddie.ID: feedOf(t, false)}}
	s := open(t, e.chatStream(chats, func(*ChatHandler) {}), "eddie", "/api/v1/chats/"+mineChat+"/events")
	s.expect("ready")

	e.notifyChat(events.Event{Type: events.TypeChatMessage, ChatID: feedChat, MessageID: "answer", ThreadID: "run"})
	e.notifyChat(events.Event{Type: events.TypeThreadDigest, ChatID: feedChat, ThreadID: "run"})
	if f := s.expect(events.TypeChatMessage); f.data["message_id"] != "run" || f.data["thread_id"] != nil {
		t.Errorf("got %v, want the run's own message and no thread", f.data)
	}
}

func TestAStreamStartsAndStopsShowingResultsAtAPing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie := e.user("eddie", auth.RoleEditor)
	chats := &readableChats{ownedBy: map[string]string{mineChat: eddie.ID}, feeds: map[string]revisions.AgentFeed{}}
	s := open(t, e.chatStream(chats, func(h *ChatHandler) { h.pingInterval = 5 * time.Millisecond }), "eddie", "/api/v1/chats/"+mineChat+"/events")
	s.expect("ready")

	chats.showFeed(eddie, feedOf(t, true))
	if f := s.expect(events.TypeResync); f.data["chat_id"] != mineChat {
		t.Errorf("a first run gave %v", f.data)
	}
	e.notifyChat(events.Event{Type: events.TypeThreadDigest, ChatID: feedChat, ThreadID: "run"})
	s.expect(events.TypeThreadDigest)

	chats.showFeed(eddie, feedOf(t, false))
	s.expect(events.TypeResync)
	e.notifyChat(events.Event{Type: events.TypeThreadDigest, ChatID: feedChat, ThreadID: "run"})
	if f := s.expect(events.TypeChatMessage); f.data["message_id"] != "run" {
		t.Errorf("after access was lost got %v", f.data)
	}
}
