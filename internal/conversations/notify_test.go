package conversations_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/events"
)

func TestCommentEventStaysUnderNotifyLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	longName := strings.Repeat("𝓝", 2000)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.exec(t, `UPDATE users SET name = $1 WHERE id = $2`, longName, ed.ID)
	ed.Name = longName
	w.api.as("ed", ed)
	board := w.dashboard(t, ed, w.general, "Checkout")
	obs := w.observation(t, ed, w.general, "Outage")

	var mu sync.Mutex
	var payloads []string
	got := make(chan struct{}, 64)
	listening := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.db.Listen(ctx, events.Channel, func() { close(listening) }, func(payload string) {
			mu.Lock()
			payloads = append(payloads, payload)
			mu.Unlock()
			got <- struct{}{}
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
	<-listening

	longest := strings.Repeat("😀", 4000)
	if len(longest) <= 8000 {
		t.Fatalf("the comment is %d bytes; it must be over the limit to prove anything", len(longest))
	}
	mention := "@[" + strings.Repeat("𝓜", 300) + "](user:" + ed.ID + ") "
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","panel_id":"note","body":"`+longest+`"}`)
	reply := w.reply(t, "ed", th.Thread.ID, `{"body":"`+mention+strings.Repeat("😀", 3600)+`"}`)
	wantStatus(t, w.api.do(t, "ed", "PATCH", "/api/v1/messages/"+reply.Message.ID, `{"body":"`+strings.Repeat("🙂", 4000)+`"}`), http.StatusOK)
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/resolve", ""), http.StatusOK)
	wantStatus(t, w.api.do(t, "ed", "DELETE", "/api/v1/messages/"+reply.Message.ID, ""), http.StatusNoContent)
	w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"`+longest+`"}`)
	const want = 7

	timeout := time.After(30 * time.Second)
	for range want {
		select {
		case <-got:
		case <-timeout:
			mu.Lock()
			t.Fatalf("got %d notifications, want %d", len(payloads), want)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	live := 0
	for _, p := range payloads {
		if len(p) >= 8000 {
			t.Errorf("a %d-byte notification is over the pg_notify limit", len(p))
		}
		if strings.ContainsAny(p, "😀🙂") {
			t.Errorf("a notification carries comment text: %.200s", p)
		}
		if strings.Contains(p, `"comment_id"`) {
			live++
		}
	}
	if live != 5 {
		t.Errorf("live comment events = %d of %d, want 5", live, len(payloads))
	}
}
