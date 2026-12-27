package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/revisions"
)

const RefusalNoResponder = "no_responder"

var noResponderRefusal = RunRefusal{Code: RefusalNoResponder, Message: "no agent answers this chat; connect an agent or pick one you already connected, then send again; the message was saved without a run"}

func (a *Asks) postWithoutRun(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, in PostInput) (Posted, error) {
	if in.Kind != nil || in.Model != nil || in.Effort != nil {
		return Posted{}, fieldNotAllowed("kind, model and effort choose how a run answers, and no run answers this message; leave them out or connect an agent")
	}
	if err := a.queue.CheckChatAsk(ctx, by, chat.DashboardID, chat.ObservationID); err != nil {
		return Posted{}, &StartFailure{Err: err}
	}
	chatID := chat.ID
	body, err := revisions.CheckPrompt("prompt", in.Body)
	if err != nil {
		return Posted{}, &StartFailure{Err: &revisions.StartError{Message: err.Error(), Cause: err}}
	}
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Posted{}, fmt.Errorf("chat owner id: %w", err)
	}
	var posted Posted
	err = a.service.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := revisions.WriteInChat(ctx, q, dbsqlc.TouchChatParams{ID: chatID, OwnerKind: string(by.Kind), OwnerID: ownerID}); err != nil {
			return &StartFailure{Err: ownerRefusal(ctx, q, by, chatID, err)}
		}
		root, err := privateThreadRoot(ctx, q, chatID, in.ThreadID)
		if err != nil {
			return err
		}
		posted, err = storeUnansweredTurn(ctx, q, by, chatID, root, body, in.ClientID)
		return err
	})
	posted.ContextDropped = len(in.Context)
	return posted, err
}

func ownerRefusal(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chatID pgtype.UUID, cause error) error {
	if !errors.Is(cause, pgx.ErrNoRows) {
		return fmt.Errorf("touch chat: %w", cause)
	}
	if !by.Superuser() {
		return revisions.ErrChatNotFound
	}
	row, err := q.GetChat(ctx, dbsqlc.GetChatParams{ID: chatID})
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && row.ArchivedAt.Valid:
		return revisions.ErrChatNotFound
	case err != nil:
		return fmt.Errorf("get chat: %w", err)
	}
	return revisions.ErrChatReadOnly
}

func privateThreadRoot(ctx context.Context, q *dbsqlc.Queries, chatID, thread pgtype.UUID) (pgtype.UUID, error) {
	if !thread.Valid {
		return pgtype.UUID{}, nil
	}
	root, err := q.GetThreadRootInChat(ctx, dbsqlc.GetThreadRootInChatParams{MessageID: thread, ConversationID: chatID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("check the thread: %w", err)
	}
	if !root.Valid {
		return pgtype.UUID{}, &InvalidInputError{Code: CodeWrongThread, Message: "thread_id is not a thread of this chat"}
	}
	return root, nil
}

func storeUnansweredTurn(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chatID, root pgtype.UUID, body string, clientID pgtype.UUID) (Posted, error) {
	author, err := actorOf(ctx, by).Columns()
	if err != nil {
		return Posted{}, err
	}
	client := pgtype.Text{String: clientID.String(), Valid: clientID.Valid}
	if clientID.Valid {
		if posted, found, err := replayedTurn(ctx, q, chatID, author, client); err != nil || found {
			return posted, err
		}
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return Posted{}, fmt.Errorf("stamp message: %w", err)
	}
	refs, err := json.Marshal(map[string]any{"run_refusal": map[string]string{"code": noResponderRefusal.Code, "message": noResponderRefusal.Message}})
	if err != nil {
		return Posted{}, fmt.Errorf("encode the refusal: %w", err)
	}
	if _, err := q.InsertThreadMessage(ctx, dbsqlc.InsertThreadMessageParams{
		ID: stamp.ID, ConversationID: chatID, ThreadID: root,
		AuthorKind: author.Kind, AuthorID: author.ID, AuthorName: author.Name, Origin: author.Origin, OriginClient: author.Client,
		Body: body, Refs: refs, ClientID: client, CreatedAt: stamp.At,
	}); err != nil {
		return Posted{}, fmt.Errorf("store the message: %w", err)
	}
	if err := q.TouchThread(ctx, dbsqlc.TouchThreadParams{At: stamp.At, RootID: root, ConversationID: chatID}); err != nil {
		return Posted{}, fmt.Errorf("touch conversation: %w", err)
	}
	if err := notifyStored(ctx, q, chatID, stamp.ID, root); err != nil {
		return Posted{}, err
	}
	return unansweredPosted(chatID, stamp.ID, root, false), nil
}

func replayedTurn(ctx context.Context, q *dbsqlc.Queries, chatID pgtype.UUID, author actor.Columns, client pgtype.Text) (Posted, bool, error) {
	row, err := q.GetChatMessageByClient(ctx, dbsqlc.GetChatMessageByClientParams{ConversationID: chatID, AuthorKind: author.Kind, AuthorID: author.ID, ClientID: client.String})
	if errors.Is(err, pgx.ErrNoRows) {
		return Posted{}, false, nil
	}
	if err != nil {
		return Posted{}, false, fmt.Errorf("read the message of a client_id: %w", err)
	}
	return unansweredPosted(chatID, row.ID, row.ThreadID, true), true, nil
}

func unansweredPosted(chatID, message, thread pgtype.UUID, replayed bool) Posted {
	out := Posted{
		ChatID:    chatID.String(),
		MessageID: message.String(),
		To:        ToAgent,
		Refusal:   &RunRefusal{Code: noResponderRefusal.Code, Message: noResponderRefusal.Message},
		Replayed:  replayed,
		Delivery:  DeliveryNoRun,
	}
	if thread.Valid {
		out.ThreadID = thread.String()
	}
	return out
}

func notifyStored(ctx context.Context, q *dbsqlc.Queries, chatID, message, root pgtype.UUID) error {
	live := events.Event{Type: events.TypeChatMessage, ChatID: chatID.String(), MessageID: message.String()}
	if root.Valid {
		live.ThreadID = root.String()
	}
	if err := events.Notify(ctx, q, 0, &live); err != nil {
		return err
	}
	if !root.Valid {
		return nil
	}
	return events.Notify(ctx, q, 0, &events.Event{Type: events.TypeThreadDigest, ChatID: chatID.String(), ThreadID: root.String()})
}
