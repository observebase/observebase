package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	agentAuthorKind  = "agent"
	maxQuestionRunes = 4000
)

var askedNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("observebase.com/agent-asked"))

func (r *Runs) AgentAsked(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, question string) error {
	if !run.ConversationID.Valid || !run.ThreadID.Valid {
		return nil
	}
	thread, err := getThreadOfMessage(ctx, q, run.ThreadID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read the thread of the question: %w", err)
	}
	if sc, _, ok := scopeOfThread(thread); err == nil && ok {
		return askInCommentThread(ctx, q, sc, thread, run, question)
	}
	return askInChat(ctx, q, run, question)
}

func askInCommentThread(ctx context.Context, q *dbsqlc.Queries, sc scope, thread threadRoot, run revisions.Run, question string) error {
	author, err := replyAuthor(ctx, q, run)
	if err != nil {
		return err
	}
	message, err := writeMessage(ctx, q, author, "", newMessage{
		threadID: thread.ID,
		body:     clip(question, maxQuestionRunes),
		clientID: pgtype.UUID{Bytes: askedClientID(run), Valid: true},
	})
	if errors.Is(err, errReplayed) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("write the agent's question: %w", err)
	}
	return emitter{scope: sc, thread: thread, actor: author}.replied(ctx, q, message, nil)
}

func askedClientID(run revisions.Run) uuid.UUID {
	return uuid.NewSHA1(askedNamespace, fmt.Appendf(nil, "%s/%d", run.ID, run.ClaimEpoch))
}

func askInChat(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, question string) error {
	name, err := q.GetAssigneeName(ctx, dbsqlc.GetAssigneeNameParams{Kind: run.AssignedKind, ID: run.AssignedID})
	if err != nil {
		return fmt.Errorf("read the agent that asked: %w", err)
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return fmt.Errorf("stamp message: %w", err)
	}
	clientID := askedClientID(run)
	_, err = q.InsertThreadMessage(ctx, dbsqlc.InsertThreadMessageParams{
		ID:             stamp.ID,
		ConversationID: run.ConversationID,
		ThreadID:       run.ThreadID,
		AuthorKind:     agentAuthorKind,
		AuthorID:       run.AssignedID,
		AuthorName:     name,
		Body:           clip(question, maxQuestionRunes),
		Refs:           []byte("{}"),
		ClientID:       pgtype.Text{String: clientID.String(), Valid: true},
		CreatedAt:      stamp.At,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("write the agent's question: %w", err)
	}
	if err := q.TouchThread(ctx, dbsqlc.TouchThreadParams{At: stamp.At, RootID: run.ThreadID, ConversationID: run.ConversationID}); err != nil {
		return fmt.Errorf("touch conversation: %w", err)
	}
	return notifyStored(ctx, q, run.ConversationID, stamp.ID, run.ThreadID)
}
