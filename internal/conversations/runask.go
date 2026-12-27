package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	agentAuthorKind  = "agent"
	maxQuestionRunes = 4000
)

var askedNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("observebase.com/agent-asked"))

func (r *Runs) AgentAsked(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, question string) (pgtype.UUID, error) {
	home, placed := placedHome(run)
	if !placed {
		return pgtype.UUID{}, nil
	}
	if !home.root.Valid {
		return askInChat(ctx, q, run, home, question)
	}
	thread, err := getThreadOfMessage(ctx, q, home.root)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("read the thread of the question: %w", err)
	}
	if sc, _, ok := scopeOfThread(thread); err == nil && ok {
		return askInCommentThread(ctx, q, sc, thread, run, question)
	}
	return askInChat(ctx, q, run, home, question)
}

func askInCommentThread(ctx context.Context, q *dbsqlc.Queries, sc scope, thread threadRoot, run revisions.Run, question string) (pgtype.UUID, error) {
	author, err := replyAuthor(ctx, q, run)
	if err != nil {
		return pgtype.UUID{}, err
	}
	asked := newMessage{
		threadID: thread.ID,
		body:     clip(question, maxQuestionRunes),
		clientID: pgtype.UUID{Bytes: askedClientID(run), Valid: true},
	}
	if revisions.AssigneeKind(run.AssignedKind) == revisions.AssignBuiltin {
		asked.runID = run.ID
	}
	message, err := writeMessage(ctx, q, author, "", asked)
	if errors.Is(err, errReplayed) {
		return pgtype.UUID{}, nil
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("write the agent's question: %w", err)
	}
	return message.ID, emitter{scope: sc, thread: thread, actor: author}.replied(ctx, q, message, nil)
}

func askedClientID(run revisions.Run) uuid.UUID {
	return uuid.NewSHA1(askedNamespace, fmt.Appendf(nil, "%s/%d", run.ID, run.ClaimEpoch))
}

func chatAuthor(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) (actor.Columns, error) {
	if revisions.AssigneeKind(run.AssignedKind) == revisions.AssignBuiltin {
		return revisions.AssigneeActor(run, "").Columns()
	}
	name, err := q.GetAssigneeName(ctx, dbsqlc.GetAssigneeNameParams{Kind: agentAuthorKind, ID: run.AgentID})
	if err != nil {
		return actor.Columns{}, fmt.Errorf("read the agent that asked: %w", err)
	}
	return actor.Columns{Kind: agentAuthorKind, ID: run.AgentID, Name: name}, nil
}

func askInChat(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, home threadHome, question string) (pgtype.UUID, error) {
	author, err := chatAuthor(ctx, q, run)
	if err != nil {
		return pgtype.UUID{}, err
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("stamp message: %w", err)
	}
	clientID := askedClientID(run)
	_, err = q.InsertThreadMessage(ctx, dbsqlc.InsertThreadMessageParams{
		ID:             stamp.ID,
		ConversationID: home.conversation,
		ThreadID:       home.root,
		AuthorKind:     author.Kind,
		AuthorID:       author.ID,
		AuthorName:     author.Name,
		Origin:         author.Origin,
		OriginClient:   author.Client,
		RunID:          author.RunID,
		Body:           clip(question, maxQuestionRunes),
		Refs:           []byte("{}"),
		ClientID:       pgtype.Text{String: clientID.String(), Valid: true},
		CreatedAt:      stamp.At,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, nil
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("write the agent's question: %w", err)
	}
	if err := q.TouchThread(ctx, dbsqlc.TouchThreadParams{At: stamp.At, RootID: home.root, ConversationID: home.conversation}); err != nil {
		return pgtype.UUID{}, fmt.Errorf("touch conversation: %w", err)
	}
	return stamp.ID, notifyStored(ctx, q, home.conversation, stamp.ID, home.root)
}

func (r *Runs) QuestionAnswered(ctx context.Context, q *dbsqlc.Queries, message pgtype.UUID, answer string) error {
	place, err := q.AppendToMessageBody(ctx, dbsqlc.AppendToMessageBodyParams{ID: message, Added: answer})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("add the answer to the question: %w", err)
	}
	return notifyStored(ctx, q, place.ConversationID, message, place.ThreadID)
}
