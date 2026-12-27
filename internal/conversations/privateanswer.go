package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

var errNothingToAnswer = errors.New("no run in this thread waits for an answer")

func (a *Asks) answerPrivate(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, pick *dbsqlc.GetResponderAgentRow, in PostInput) (Posted, bool, error) {
	replayed, found, err := answerReplayed(ctx, a.service.db.Queries(), by, chat.ID, in)
	if err != nil || found {
		return replayed, found, err
	}
	if posted, answered, err := a.answerQuestion(ctx, by, chat.ID, pick, in); err != nil || answered {
		return posted, answered, err
	}
	waiting, ok, err := a.waitingAgent(ctx, chat.ID, pick, in)
	if err != nil || !ok {
		return Posted{}, false, err
	}
	var posted Posted
	err = a.service.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		posted, err = answerInChat(ctx, q, by, chat.ID, in, func(q *dbsqlc.Queries) (Posted, error) {
			return a.resumeAsked(ctx, q, by, chat.ID, waiting.AgentID, in)
		})
		return err
	})
	switch {
	case errors.Is(err, errNothingToAnswer):
		return Posted{}, false, nil
	case err != nil:
		return Posted{}, false, err
	}
	posted.Agent = &Responder{Kind: AgentKindA2A, ID: waiting.AgentID.String(), Name: waiting.AgentName}
	return posted, true, nil
}

func (a *Asks) waitingAgent(ctx context.Context, chatID pgtype.UUID, pick *dbsqlc.GetResponderAgentRow, in PostInput) (dbsqlc.ParkedAgentInThreadRow, bool, error) {
	if !in.ThreadID.Valid {
		return dbsqlc.ParkedAgentInThreadRow{}, false, nil
	}
	waiting, err := a.service.db.Queries().ParkedAgentInThread(ctx, dbsqlc.ParkedAgentInThreadParams{ConversationID: chatID, ThreadID: in.ThreadID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.ParkedAgentInThreadRow{}, false, nil
	case err != nil:
		return dbsqlc.ParkedAgentInThreadRow{}, false, fmt.Errorf("read the agent waiting in the thread: %w", err)
	}
	return waiting, pick == nil || pick.ID == waiting.AgentID, nil
}

func answerInChat(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chatID pgtype.UUID, in PostInput, resume func(*dbsqlc.Queries) (Posted, error)) (Posted, error) {
	ownerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Posted{}, fmt.Errorf("chat owner id: %w", err)
	}
	if _, err := revisions.WriteInChat(ctx, q, dbsqlc.TouchChatParams{ID: chatID, OwnerKind: string(by.Kind), OwnerID: ownerID}); err != nil {
		return Posted{}, &StartFailure{Err: ownerRefusal(ctx, q, by, chatID, err)}
	}
	posted, err := resume(q)
	if !errors.Is(err, errReplayed) {
		return posted, err
	}
	replayed, found, err := answerReplayed(ctx, q, by, chatID, in)
	if err == nil && !found {
		err = errReplayed
	}
	return replayed, err
}

func (a *Asks) resumeAsked(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chatID, agent pgtype.UUID, in PostInput) (Posted, error) {
	run, err := a.queue.LockAskedNow(ctx, q, by, agent, chatID, in.ThreadID)
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return Posted{}, errNothingToAnswer
	case errors.Is(err, revisions.ErrAskedBusy):
		return Posted{}, &InvalidInputError{Code: CodeChatNotPostable, Message: "the agent's run is stopping"}
	case err != nil:
		return Posted{}, err
	}
	message, err := writeAnswer(ctx, q, by, run, in)
	if err != nil {
		return Posted{}, err
	}
	resumed, err := a.queue.AnswerAsked(ctx, q, run, revisions.Answer{MessageID: message, Text: in.Body})
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return Posted{}, &InvalidInputError{Code: CodeChatNotPostable, Message: "the agent's run is stopping"}
	case err != nil:
		return Posted{}, err
	}
	return answered(ctx, q, chatID, message, resumed, in)
}

func answered(ctx context.Context, q *dbsqlc.Queries, chatID, message pgtype.UUID, resumed revisions.Run, in PostInput) (Posted, error) {
	if err := notifyStored(ctx, q, chatID, message, in.ThreadID); err != nil {
		return Posted{}, err
	}
	return Posted{
		ChatID:         chatID.String(),
		MessageID:      message.String(),
		ThreadID:       optionalID(in.ThreadID),
		Run:            &PostedRun{ID: resumed.ID.String(), Status: resumed.Status, AssignedKind: resumed.AssignedKind},
		To:             ToAgent,
		ContextDropped: len(in.Context),
	}, nil
}

func answerReplayed(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chatID pgtype.UUID, in PostInput) (Posted, bool, error) {
	if !in.ClientID.Valid {
		return Posted{}, false, nil
	}
	author, err := actorOf(ctx, by).Columns()
	if err != nil {
		return Posted{}, false, err
	}
	row, err := q.GetChatMessageByClient(ctx, dbsqlc.GetChatMessageByClientParams{ConversationID: chatID, AuthorKind: author.Kind, AuthorID: author.ID, ClientID: in.ClientID.String()})
	if errors.Is(err, pgx.ErrNoRows) {
		return Posted{}, false, nil
	}
	if err != nil {
		return Posted{}, false, fmt.Errorf("read the message of a client_id: %w", err)
	}
	if row.RunRefusalCode != "" {
		return Posted{}, false, nil
	}
	requester, err := db.ParseUUID(by.ID)
	if err != nil {
		return Posted{}, false, fmt.Errorf("requester id: %w", err)
	}
	if _, err := q.GetRunByClient(ctx, dbsqlc.GetRunByClientParams{RequestedByKind: string(by.Kind), RequestedByID: requester, ClientID: in.ClientID.String()}); err == nil {
		return Posted{}, false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Posted{}, false, fmt.Errorf("read the run of a client_id: %w", err)
	}
	if row.ThreadID != in.ThreadID || row.Body != in.Body {
		return Posted{}, false, &StartFailure{Err: revisions.ErrClientIDReused}
	}
	return Posted{ChatID: chatID.String(), MessageID: row.ID.String(), ThreadID: optionalID(in.ThreadID), To: ToAgent, Replayed: true}, true, nil
}
