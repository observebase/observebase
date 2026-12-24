package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (a *Asks) answerAgent(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, agent dbsqlc.Agent, in PostInput) (Posted, error) {
	var posted Posted
	err := a.service.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := subject.Lock(ctx, q, subject.Place{Conversation: chat.ID}, subject.Shared); err != nil {
			return fmt.Errorf("lock the agent's chat: %w", err)
		}
		run, err := a.queue.LockAsked(ctx, q, by, agent.ID, chat.ID, in.ThreadID)
		if err != nil {
			return err
		}
		message, err := writeAnswer(ctx, q, by, run, in)
		if err != nil {
			return err
		}
		resumed, err := a.queue.AnswerAsked(ctx, q, run, revisions.Answer{MessageID: message, Text: in.Body})
		if err != nil {
			return err
		}
		posted = Posted{
			ChatID:    chat.ID.String(),
			MessageID: message.String(),
			ThreadID:  in.ThreadID.String(),
			Run:       &PostedRun{ID: resumed.ID.String(), Status: resumed.Status, AssignedKind: resumed.AssignedKind},
			To:        ToAgent,
		}
		return nil
	})
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return Posted{}, &InvalidInputError{Code: CodeChatNotPostable, Message: "this thread takes a reply only while its agent waits for an answer"}
	case err != nil:
		return Posted{}, err
	}
	return posted, nil
}

func writeAnswer(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, run revisions.Run, in PostInput) (pgtype.UUID, error) {
	cols, err := actorOf(ctx, by).Columns()
	if err != nil {
		return pgtype.UUID{}, err
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("stamp message: %w", err)
	}
	_, err = q.InsertThreadMessage(ctx, dbsqlc.InsertThreadMessageParams{
		ID:             stamp.ID,
		ConversationID: run.ConversationID,
		ThreadID:       run.ThreadID,
		AuthorKind:     cols.Kind,
		AuthorID:       cols.ID,
		AuthorName:     cols.Name,
		Origin:         cols.Origin,
		OriginClient:   cols.Client,
		Body:           in.Body,
		Refs:           []byte("{}"),
		ClientID:       pgtype.Text{String: in.ClientID.String(), Valid: in.ClientID.Valid},
		CreatedAt:      stamp.At,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("write the answer: %w", errReplayed)
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("write the answer: %w", err)
	}
	if err := q.TouchThread(ctx, dbsqlc.TouchThreadParams{At: stamp.At, RootID: run.ThreadID, ConversationID: run.ConversationID}); err != nil {
		return pgtype.UUID{}, fmt.Errorf("touch conversation: %w", err)
	}
	return stamp.ID, nil
}
