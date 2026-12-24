package transcript

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type Bookmark struct {
	Agent        string `json:"agent,omitempty"`
	Conversation string `json:"conversation,omitempty"`
	Xid          uint64 `json:"xid"`
	Seq          int64  `json:"seq"`
}

type BookmarkWrites interface {
	MoveAgentBookmark(ctx context.Context, arg dbsqlc.MoveAgentBookmarkParams) error
	MoveConversationBookmark(ctx context.Context, arg dbsqlc.MoveConversationBookmarkParams) error
}

func bookmarkAt(src Source, kind string, at activity.Position) *Bookmark {
	b := Bookmark{Xid: at.Xid(), Seq: at.Seq()}
	switch {
	case kind == KindObserver && src.ConversationID.Valid:
		b.Conversation = uuidText(src.ConversationID)
	case kind != KindObserver && src.AgentID.Valid:
		b.Agent = uuidText(src.AgentID)
	default:
		return nil
	}
	return &b
}

func MoveBookmark(ctx context.Context, q BookmarkWrites, b Bookmark) error {
	xid := pgtype.Uint64{Uint64: b.Xid, Valid: true}
	if b.Conversation != "" {
		id, err := db.ParseUUID(b.Conversation)
		if err == nil {
			err = q.MoveConversationBookmark(ctx, dbsqlc.MoveConversationBookmarkParams{SeenXid: xid, SeenSeq: b.Seq, ID: id})
		}
		if err != nil {
			return fmt.Errorf("move the chat's bookmark: %w", err)
		}
		return nil
	}
	id, err := db.ParseUUID(b.Agent)
	if err == nil {
		err = q.MoveAgentBookmark(ctx, dbsqlc.MoveAgentBookmarkParams{SeenXid: xid, SeenSeq: b.Seq, ID: id})
	}
	if err != nil {
		return fmt.Errorf("move the agent's bookmark: %w", err)
	}
	return nil
}
