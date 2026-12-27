package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

var errAgentChatIsReadOnly = &InvalidInputError{Code: CodeChatNotPostable, Message: "a custom agent's shared chat is read only: open your own chat with the agent and ask it there"}

var errRunTakesNoReply = &InvalidInputError{Code: CodeChatNotPostable, Message: "an automated run takes no replies: post in this chat without thread_id, with the run as a context reference"}

var errOnlyTheChatsAgent = &InvalidInputError{Code: revisions.ErrOnlyTheChatsAgent.Code, Message: revisions.ErrOnlyTheChatsAgent.Message}

var errAgentDeleted = &InvalidInputError{Code: CodeChatNotPostable, Message: "this custom agent was deleted, so its chat is read only and nothing can ask it again"}

func (a *Asks) refuseAgentPost(ctx context.Context, by auth.Principal, agent pgtype.UUID) error {
	if _, err := a.agentRow(ctx, by, agent); err != nil {
		return err
	}
	return errAgentChatIsReadOnly
}

func (a *Asks) answerRun(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, pick *dbsqlc.GetResponderAgentRow, in PostInput) (Posted, bool, error) {
	if posted, answered, err := a.answerPrivate(ctx, by, chat, pick, in); err != nil || answered {
		return posted, answered, err
	}
	return a.answerSharedRun(ctx, by, chat, in)
}

func (a *Asks) answerSharedRun(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, in PostInput) (Posted, bool, error) {
	if !chat.AgentID.Valid || !in.ThreadID.Valid {
		return Posted{}, false, nil
	}
	q := a.service.db.Queries()
	place, err := q.GetMessagePlace(ctx, in.ThreadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Posted{}, false, ErrNotFound
	}
	if err != nil {
		return Posted{}, false, fmt.Errorf("read the chat of the agent's run: %w", err)
	}
	if place.ConversationID == chat.ID {
		return Posted{}, false, nil
	}
	shared, err := q.GetPostConversation(ctx, place.ConversationID)
	if err != nil {
		return Posted{}, false, fmt.Errorf("read the agent's shared chat: %w", err)
	}
	if shared.Visibility == visibilityPrivate || shared.AgentID != chat.AgentID {
		return Posted{}, false, ErrNotFound
	}
	agent, err := a.agentRow(ctx, by, chat.AgentID)
	if errors.Is(err, ErrNotFound) || err == nil && agent.Kind != AgentKindA2A {
		return Posted{}, false, errRunTakesNoReply
	}
	if err != nil {
		return Posted{}, false, err
	}
	posted, err := a.answerAgent(ctx, by, shared, agent, in)
	return posted, err == nil, err
}

func (a *Asks) agentRow(ctx context.Context, by auth.Principal, agent pgtype.UUID) (dbsqlc.Agent, error) {
	row, err := a.service.db.Queries().GetCustomAgentOrDeleted(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbsqlc.Agent{}, ErrNotFound
	}
	if err != nil {
		return dbsqlc.Agent{}, fmt.Errorf("read the chat's custom agent: %w", err)
	}
	owner := string(by.Kind) == row.OwnerKind && by.ID == row.OwnerID.String()
	if !owner && !by.Role.AtLeast(auth.RoleAdmin) {
		if !row.ObservationID.Valid {
			return dbsqlc.Agent{}, ErrNotFound
		}
		placed, err := a.service.observations.Access(ctx, by, row.ObservationID)
		switch {
		case isHidden(err), err == nil && !placed.Abilities.View:
			return dbsqlc.Agent{}, ErrNotFound
		case err != nil:
			return dbsqlc.Agent{}, err
		}
	}
	if row.DeletedAt.Valid {
		return dbsqlc.Agent{}, errAgentDeleted
	}
	return row, nil
}
