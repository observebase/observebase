package runsession

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/events"
)

func TestTheFirstAdminOnlyReadTellsTheRunsReadersOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.claimed(w.user("Ada"), investigate("Why?"))

	heard, listening := make(chan string, 16), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.d.Listen(ctx, events.Channel, func() { close(listening) }, func(payload string) { heard <- payload })
	}()
	t.Cleanup(func() { cancel(); <-done })
	<-listening

	for range 2 {
		if err := w.svc.markReadRestricted(t.Context(), req); err != nil {
			t.Fatal(err)
		}
	}
	w.d.Exec(t, `SELECT pg_notify($1, 'end')`, events.Channel)
	var got []string
	for {
		select {
		case payload := <-heard:
			if payload != "end" {
				got = append(got, payload)
				continue
			}
			if len(got) != 1 || !strings.Contains(got[0], `"type":"run.changed","run_id":"`+req.ID) {
				t.Errorf("heard %q, want one change of the run", got)
			}
			return
		case <-time.After(15 * time.Second):
			t.Fatal("heard nothing")
		}
	}
}
