package revisions

import (
	"context"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
)

func notifyPlaced(ctx context.Context, q *dbsqlc.Queries, at runPlace) error {
	if !at.conversation.Valid || !at.message.Valid {
		return nil
	}
	chat := at.conversation.String()
	message := events.Event{Type: events.TypeChatMessage, ChatID: chat, MessageID: at.message.String()}
	inThread := at.thread.Valid && at.thread != at.message
	if at.thread.Valid {
		message.ThreadID = at.thread.String()
	}
	if err := events.Notify(ctx, q, 0, &message); err != nil {
		return err
	}
	if !inThread {
		return nil
	}
	return events.Notify(ctx, q, 0, &events.Event{Type: events.TypeThreadDigest, ChatID: chat, ThreadID: at.thread.String()})
}
