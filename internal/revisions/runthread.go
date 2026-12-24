package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type namedThreadKey struct{}

func namedThread(ctx context.Context) priorThread {
	thread, _ := ctx.Value(namedThreadKey{}).(priorThread)
	return thread
}

func (s *Service) inNamedThread(ctx context.Context, req *StartRequest) (context.Context, error) {
	if req.ThreadID == nil {
		return ctx, nil
	}
	id, err := uuidField("thread_id", req.ThreadID)
	if err != nil {
		return ctx, err
	}
	if req.NewChat != nil && *req.NewChat {
		return ctx, refused("thread_id needs a chat that already exists; leave out new_chat")
	}
	chat, err := s.chatOfThread(ctx, id)
	if err != nil {
		return ctx, err
	}
	if req.ChatID != nil {
		given, err := uuidField("chat_id", req.ChatID)
		if err != nil {
			return ctx, err
		}
		if given != chat {
			return ctx, refused("thread_id is not a thread of chat_id")
		}
	}
	chatID := chat.String()
	req.ChatID = &chatID
	return context.WithValue(ctx, namedThreadKey{}, priorThread{id: id, chat: chat}), nil
}

func (s *Service) chatOfThread(ctx context.Context, thread pgtype.UUID) (pgtype.UUID, error) {
	chat, err := s.db.Queries().GetChatThreadRoot(ctx, thread)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, refused("thread_id must be the id of a top-level message in a chat")
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read the thread's chat: %w", err)
	}
	return chat, nil
}

func (s *Service) threadOfChat(ctx context.Context, chat pgtype.UUID, raw *string) (pgtype.UUID, error) {
	thread, err := uuidField("thread_id", raw)
	if err != nil || !thread.Valid {
		return pgtype.UUID{}, err
	}
	home, err := s.chatOfThread(ctx, thread)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if home != chat {
		return pgtype.UUID{}, refused("thread_id is not a thread of this chat")
	}
	return thread, nil
}

func (s *Service) queuedThread(ctx context.Context, by auth.Principal, chat pgtype.UUID, raw *string) (pgtype.UUID, error) {
	if raw == nil {
		return pgtype.UUID{}, nil
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("chat owner id: %w", err)
	}
	q := s.db.Queries()
	if _, err := q.GetOwnChatForQueue(ctx, dbsqlc.GetOwnChatForQueueParams{ID: chat, OwnerKind: string(by.Kind), OwnerID: ownerID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, chatRefusal(ctx, q, by, chat)
		}
		return pgtype.UUID{}, fmt.Errorf("get chat to queue in: %w", err)
	}
	return s.threadOfChat(ctx, chat, raw)
}
