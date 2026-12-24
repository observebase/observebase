package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const protocolA2A = "a2a"

func (a *Asks) postAgentChat(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, in PostInput) (Posted, error) {
	agent, err := a.agentRow(ctx, by, chat.AgentID)
	if err != nil {
		return Posted{}, err
	}
	if in.ThreadID.Valid && agent.Protocol == protocolA2A {
		if err := agentChatFields(in); err != nil {
			return Posted{}, err
		}
		return a.answerAgent(ctx, by, chat, agent, in)
	}
	observation, err := observationOf(agent)
	if err != nil {
		return Posted{}, err
	}
	if in.ThreadID.Valid {
		return Posted{}, &InvalidInputError{Code: CodeChatNotPostable, Message: "a custom agent's chat takes questions at its top level; its run threads take no replies"}
	}
	if err := agentChatFields(in); err != nil {
		return Posted{}, err
	}
	ctx, err = a.pickCustomAgent(ctx, by, agent)
	if err != nil {
		return Posted{}, err
	}
	id, kind := observation.String(), revisions.KindAsk
	req := revisions.StartRequest{
		Prompt: &in.Body, Kind: &kind, ObservationID: &id, TimeZone: in.TimeZone, Context: in.Context, Model: in.Model, Effort: in.Effort,
	}
	if in.ClientID.Valid {
		client := in.ClientID.String()
		req.ClientID = &client
	}
	started, err := a.queue.Start(revisions.WithPost(ctx, revisions.Post{ConversationID: chat.ID, Kind: revisions.PostMessage}), by, req)
	if err != nil {
		return Posted{}, &StartFailure{Err: err}
	}
	return Posted{
		ChatID:         chat.ID.String(),
		MessageID:      started.MessageID.String(),
		Run:            &PostedRun{ID: started.ID.String(), Status: started.Status, AssignedKind: started.AssignedKind},
		To:             ToAgent,
		Replayed:       started.Replayed,
		ContextDropped: started.ContextDropped,
	}, nil
}

var errAgentDeleted = &InvalidInputError{Code: CodeChatNotPostable, Message: "this custom agent was deleted, so its chat is read only and nothing can ask it again"}

var errAskNotAllowed = &InvalidInputError{Code: CodeChatNotPostable, Message: "you may not ask this custom agent: only its owner, an Admin or someone who can view its observation may, and only while it is active"}

func (a *Asks) pickCustomAgent(ctx context.Context, by auth.Principal, agent dbsqlc.Agent) (context.Context, error) {
	picked, err := a.service.chosenAgent(ctx, by, AgentRef{Kind: AgentKindCustom, ID: agent.ID}, agentsview.PurposePrivateResponder)
	var invalid *InvalidInputError
	if errors.As(err, &invalid) && invalid.Code == CodeInvalidResponder {
		return ctx, errAskNotAllowed
	}
	if err != nil {
		return ctx, err
	}
	ctx, _, err = a.service.responderRun(ctx, by, picked)
	return ctx, err
}

func agentChatFields(in PostInput) error {
	switch {
	case in.Kind != nil:
		return fieldNotAllowed("kind applies only to a private chat; a question in a custom agent's chat is an ask")
	case in.BlockID != nil || in.ReplyToID != nil:
		return fieldNotAllowed("block_id and reply_to_id apply only to an observation's shared chat threads")
	case in.To == ToEveryone:
		return fieldNotAllowed("a message in a custom agent's chat is a question for Observer; to everyone is not supported")
	}
	return nil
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

func observationOf(row dbsqlc.Agent) (pgtype.UUID, error) {
	if row.Protocol == protocolA2A || !row.ObservationID.Valid {
		return pgtype.UUID{}, &InvalidInputError{Code: CodeChatNotPostable, Message: "this agent's chat takes no questions: it answers through its own runs"}
	}
	return row.ObservationID, nil
}
