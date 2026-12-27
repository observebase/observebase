package stream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	mineChat  = "0190a0a0-0000-7000-8000-0000000000c1"
	otherChat = "0190a0a0-0000-7000-8000-0000000000c2"
)

type readableChats struct {
	mu      sync.Mutex
	ownedBy map[string]string
	feeds   map[string]revisions.AgentFeed
	err     error
}

func (r *readableChats) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

func (r *readableChats) CanReadChat(_ context.Context, by auth.Principal, id pgtype.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if owner, ok := r.ownedBy[id.String()]; !ok || owner != by.ID {
		return revisions.ErrChatNotFound
	}
	return nil
}

func (r *readableChats) AgentFeed(_ context.Context, by auth.Principal, _ pgtype.UUID) (revisions.AgentFeed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.feeds[by.ID], nil
}

func (r *readableChats) showFeed(by auth.Principal, feed revisions.AgentFeed) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.feeds[by.ID] = feed
}

func (e *env) chatStream(owned *readableChats, configure func(*ChatHandler)) *httptest.Server {
	h := NewChatHandler(e.broker, e.users, owned, e.logger)
	configure(h)
	return e.serve(h)
}

func (e *env) notifyChat(ev events.Event) {
	e.t.Helper()
	if err := events.Notify(inDefault, e.d.Queries(), 0, &ev); err != nil {
		e.t.Fatal(err)
	}
}

func TestAChatStreamForwardsOnlyItsOwnChatsEventsUntilTheServerStops(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie := e.user("eddie", auth.RoleEditor)
	owned := &readableChats{ownedBy: map[string]string{mineChat: eddie.ID, otherChat: eddie.ID}}
	srv := e.chatStream(owned, func(*ChatHandler) {})

	s := open(t, srv, "eddie", "/api/v1/chats/"+mineChat+"/events")
	if s.resp.StatusCode != http.StatusOK || s.retry != "3000" || s.resp.Header.Get("Content-Type") != "text/event-stream" ||
		s.resp.Header.Get("Cache-Control") != "no-store" || s.resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("open = %d %v", s.resp.StatusCode, s.resp.Header)
	}
	if f := s.expect("ready"); len(f.data) != 1 || f.data["chat_id"] != mineChat {
		t.Errorf("ready = %v", f.data)
	}

	e.notifyChat(events.Event{Type: events.TypeChatMessage, ChatID: otherChat, MessageID: "m0"})
	e.notifyChat(events.Event{Type: events.TypeChatMessage, ChatID: mineChat, MessageID: "m1", ThreadID: "t1"})
	if f := s.expect(events.TypeChatMessage); f.data["chat_id"] != mineChat || f.data["message_id"] != "m1" || f.data["thread_id"] != "t1" || f.data["dashboard_id"] != nil {
		t.Errorf("message event = %v", f.data)
	}
	e.notifyChat(events.Event{Type: events.TypeThreadDigest, ChatID: mineChat, ThreadID: "t1"})
	if f := s.expect(events.TypeThreadDigest); f.data["chat_id"] != mineChat || f.data["thread_id"] != "t1" || f.data["message_id"] != nil {
		t.Errorf("digest event = %v", f.data)
	}

	e.d.Exec(t, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE query LIKE 'LISTEN%' AND datname = current_database() AND pid <> pg_backend_pid()`)
	if f := s.expect(events.TypeResync); len(f.data) != 1 || f.data["chat_id"] != mineChat {
		t.Errorf("resync = %v, want only the chat id", f.data)
	}

	e.broker.Close()
	if f := s.expect("closed"); f.data["reason"] != "stopping" {
		t.Errorf("closed = %v", f.data)
	}
	s.ends()
	if r := open(t, srv, "eddie", "/api/v1/chats/"+mineChat+"/events"); r.resp.StatusCode != http.StatusServiceUnavailable || r.body["code"] != "shutting_down" {
		t.Errorf("after close = %d %v", r.resp.StatusCode, r.body)
	}
}

func TestAChatStreamOpensOnlyForAReadableChatWithinItsSlots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie := e.user("eddie", auth.RoleEditor)
	nina := e.user("nina", auth.RoleEditor)
	e.user("olga", auth.RoleEditor)
	owned := &readableChats{ownedBy: map[string]string{mineChat: eddie.ID, otherChat: nina.ID}}
	var h *ChatHandler
	srv := e.chatStream(owned, func(built *ChatHandler) { h, built.slots = built, newSlots(1, 2) })
	path := "/api/v1/chats/" + mineChat + "/events"

	for _, tc := range []struct {
		id   string
		code int
		want string
	}{
		{"chat", http.StatusBadRequest, "invalid_request"},
		{strings.ReplaceAll(mineChat, "-", ""), http.StatusBadRequest, "invalid_request"},
		{otherChat, http.StatusNotFound, "not_found"},
		{"00000000-0000-0000-0000-000000000001", http.StatusNotFound, "not_found"},
	} {
		if r := open(t, srv, "eddie", "/api/v1/chats/"+tc.id+"/events"); r.resp.StatusCode != tc.code || r.body["code"] != tc.want {
			t.Errorf("%s = %d %v", tc.id, r.resp.StatusCode, r.body)
		}
	}

	open(t, srv, "eddie", path).expect("ready")
	if r := open(t, srv, "eddie", path); r.resp.StatusCode != http.StatusTooManyRequests || r.body["code"] != "too_many_streams" || r.body["reason"] != "per_caller" {
		t.Errorf("second stream = %d %v", r.resp.StatusCode, r.body)
	}
	open(t, srv, "nina", "/api/v1/chats/"+otherChat+"/events").expect("ready")
	if r := open(t, srv, "olga", path); r.resp.StatusCode != http.StatusServiceUnavailable || r.body["reason"] != "server_capacity" {
		t.Errorf("third stream = %d %v", r.resp.StatusCode, r.body)
	}
	if got := h.Open(); got != 2 {
		t.Errorf("open streams = %d, want the two that were let in", got)
	}

	owned.fail(errors.New("dial tcp db.internal: secret refused"))
	failing := e.chatStream(owned, func(*ChatHandler) {})
	if r := open(t, failing, "eddie", path); r.resp.StatusCode != http.StatusInternalServerError || r.body["code"] != "internal" {
		t.Errorf("failing read = %d %v", r.resp.StatusCode, r.body)
	}
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "read chat for event stream"), "chat_stream_failed", "secret refused")
}

func TestAChatStreamReChecksItsCallerAtEachPing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	eddie := e.user("eddie", auth.RoleEditor)
	owned := &readableChats{ownedBy: map[string]string{mineChat: eddie.ID}}
	pinged := e.chatStream(owned, func(h *ChatHandler) { h.pingInterval = 5 * time.Millisecond })
	path := "/api/v1/chats/" + mineChat + "/events"

	e.users.set("gone", eddie)
	s := open(t, pinged, "gone", path)
	s.expect("ready")
	e.users.drop("gone")
	if f := s.expect("closed"); f.data["reason"] != "access_lost" {
		t.Errorf("signed out = %v", f.data)
	}

	s = open(t, pinged, "eddie", path)
	s.expect("ready")
	e.users.fail(errors.New("session store down"))
	if f := s.expect("closed"); f.data["reason"] != "check_failed" {
		t.Errorf("failing checks = %v", f.data)
	}
	e.twoFailedChecks("re-check event stream credentials")
	e.users.fail(nil)

	s = open(t, pinged, "eddie", path)
	s.expect("ready")
	owned.mu.Lock()
	delete(owned.ownedBy, mineChat)
	owned.mu.Unlock()
	if f := s.expect("closed"); f.data["reason"] != "access_lost" {
		t.Errorf("chat archived = %v", f.data)
	}

	owned.mu.Lock()
	owned.ownedBy[mineChat] = eddie.ID
	owned.mu.Unlock()
	s = open(t, pinged, "eddie", path)
	s.expect("ready")
	owned.fail(errors.New("levels: access detail"))
	if f := s.expect("closed"); f.data["reason"] != "check_failed" {
		t.Errorf("failing access checks = %v", f.data)
	}
	e.twoFailedChecks("re-check event stream chat access", "stream_access_check_failed")
	owned.fail(nil)

	s = open(t, e.chatStream(owned, func(h *ChatHandler) { h.lifetime = 5 * time.Millisecond }), "eddie", path)
	s.expect("ready")
	if f := s.expect("closed"); f.data["reason"] != "lifetime" {
		t.Errorf("lifetime = %v", f.data)
	}
}
