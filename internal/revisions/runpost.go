package revisions

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/conversations/place"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	PostWake    = "wake"
	PostSystem  = "system"
	PostMessage = "message"
)

type Post struct {
	ConversationID pgtype.UUID
	Kind           string
	AuthorKind     string
	AuthorID       pgtype.UUID
	AuthorName     string
	Body           string
	Refs           []byte
}

type postKey struct{}

func WithPost(ctx context.Context, post Post) context.Context {
	return context.WithValue(ctx, postKey{}, post)
}

func postFrom(ctx context.Context) (Post, bool) {
	post, ok := ctx.Value(postKey{}).(Post)
	return post, ok
}

func insertPost(ctx context.Context, q *dbsqlc.Queries, post Post, p newRun, origin string, requesterID pgtype.UUID) (message, thread pgtype.UUID, err error) {
	if message, err = writePost(ctx, q, post, p, requesterID); err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, err
	}
	at, err := place.For(place.Request{
		Kind: place.Kind(p.kind), Intent: place.Intent(p.intent), Origin: postOrigin(post, origin), Visibility: place.Shared,
		ChatID: post.ConversationID.String(), MessageID: message.String(),
	})
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("place the run: %w", err)
	}
	if at.Inline() {
		return message, pgtype.UUID{}, nil
	}
	return message, message, nil
}

func postOrigin(post Post, origin string) place.Origin {
	if post.Kind == PostSystem {
		return place.OriginSystem
	}
	return place.Origin(origin)
}

func writePost(ctx context.Context, q *dbsqlc.Queries, post Post, p newRun, requesterID pgtype.UUID) (pgtype.UUID, error) {
	id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	if post.Kind == PostMessage {
		asked := p
		asked.chat = post.ConversationID
		message, err := insertChatTurn(ctx, q, id, asked, requesterID)
		if err != nil {
			return pgtype.UUID{}, err
		}
		if err := q.TouchConversation(ctx, post.ConversationID); err != nil {
			return pgtype.UUID{}, fmt.Errorf("mark the conversation as changed: %w", err)
		}
		return message, nil
	}
	refs := post.Refs
	if len(refs) == 0 {
		refs = []byte("{}")
	}
	if err := q.InsertRunPost(ctx, dbsqlc.InsertRunPostParams{
		ID: id, ConversationID: post.ConversationID, Kind: post.Kind,
		AuthorKind: post.AuthorKind, AuthorID: post.AuthorID, AuthorName: post.AuthorName, Body: post.Body, Refs: refs,
	}); err != nil {
		return pgtype.UUID{}, fmt.Errorf("post the run's message: %w", err)
	}
	return id, nil
}
