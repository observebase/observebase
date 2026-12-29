package stream

import (
	"context"

	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/revisions"
)

type feedStream struct {
	broker *events.Broker
	feed   revisions.AgentFeed
	sub    *events.Subscription
}

func (f *feedStream) follow(ctx context.Context, now revisions.AgentFeed) (changed bool, err error) {
	if now.ID != f.feed.ID {
		var sub *events.Subscription
		if now.ID.Valid {
			if sub, err = f.broker.SubscribeChat(ctx, now.ID.String()); err != nil {
				return false, err
			}
		}
		f.close()
		f.sub = sub
	}
	changed = now.ID != f.feed.ID || now.ShowsResults != f.feed.ShowsResults
	f.feed = now
	return changed, nil
}

func (f *feedStream) frame(ev events.Event) (events.Event, bool) {
	switch {
	case ev.Type == events.TypeResync:
		return events.Event{}, false
	case f.feed.ShowsResults:
		return ev, true
	case ev.Type == events.TypeThreadDigest:
		return automatedRunChanged(ev.ChatID, ev.ThreadID), true
	case ev.Type == events.TypeChatMessage && (ev.ThreadID == "" || ev.ThreadID == ev.MessageID):
		return automatedRunChanged(ev.ChatID, ev.MessageID), true
	}
	return events.Event{}, false
}

func automatedRunChanged(chat, message string) events.Event {
	return events.Event{Type: events.TypeChatMessage, ChatID: chat, MessageID: message}
}

func (f *feedStream) events() <-chan events.Event {
	if f.sub == nil {
		return nil
	}
	return f.sub.Events()
}

func (f *feedStream) done() <-chan struct{} {
	if f.sub == nil {
		return nil
	}
	return f.sub.Done()
}

func (f *feedStream) close() {
	if f.sub != nil {
		f.sub.Close()
	}
}
