package conversations

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	CodeInvalidResponder     = "invalid_responder"
	CodeResponderPrivateOnly = "responder_private_only"
	CodeResponderNotAllowed  = "responder_not_allowed"

	AgentKindBuiltin        = "builtin"
	AgentKindCustom         = "custom"
	AgentKindMCP            = "mcp"
	AgentKindServiceAccount = "service_account"
	AgentKindA2A            = "a2a"
)

var agentKinds = []string{AgentKindBuiltin, AgentKindCustom, AgentKindMCP, AgentKindServiceAccount, AgentKindA2A}

var (
	errInvalidResponder     = &InvalidInputError{Code: CodeInvalidResponder, Message: "responder must be the id and kind of an agent you can choose, as GET /agents lists them"}
	errResponderNotAllowed  = &InvalidInputError{Code: CodeResponderNotAllowed, Message: "this chat's responder is no longer an agent you may choose; choose another with PUT /chats/{id}/responder, or name an agent for this message"}
	errResponderPrivateOnly = &InvalidInputError{Code: CodeResponderPrivateOnly, Message: "only a private chat has a responder you set; in a shared chat, mention the agent or pick one for the message"}
)

type AgentRef struct {
	Kind string
	ID   pgtype.UUID
}

type Responder struct {
	Kind string
	ID   string
	Name string
}

type ChatResponder struct {
	ChatID    string
	ReadOnly  bool
	Responder *Responder
}

func (s *Service) ChatResponder(ctx context.Context, by auth.Principal, chatID string) (ChatResponder, error) {
	chat, err := s.readableChat(ctx, by, chatID)
	if err != nil {
		return ChatResponder{}, err
	}
	out := ChatResponder{ChatID: chat.row.ID.String(), ReadOnly: chat.readOnly}
	if !chat.row.ResponderID.Valid {
		return out, nil
	}
	agent, err := s.responderAgent(ctx, chat.row.ResponderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return ChatResponder{}, err
	}
	out.Responder = &Responder{Kind: agent.Kind, ID: agent.ID.String(), Name: agent.Name}
	return out, nil
}

func (s *Service) SetChatResponder(ctx context.Context, by auth.Principal, chatID string, ref *AgentRef) (ChatResponder, error) {
	chat, err := s.readableChat(ctx, by, chatID)
	if err != nil {
		return ChatResponder{}, err
	}
	if chat.row.Visibility != visibilityPrivate {
		return ChatResponder{}, errResponderPrivateOnly
	}
	if chat.readOnly {
		return ChatResponder{}, revisions.ErrChatReadOnly
	}
	if chat.row.AgentID.Valid && (ref == nil || ref.ID != chat.row.AgentID) {
		return ChatResponder{}, errOnlyTheChatsAgent
	}
	var agent dbsqlc.GetResponderAgentRow
	if ref != nil {
		if agent, err = s.chosenAgent(ctx, by, *ref, agentsview.PurposePrivateResponder); err != nil {
			return ChatResponder{}, err
		}
	}
	params := dbsqlc.SetChatResponderParams{ID: chat.row.ID}
	if ref != nil {
		params.ResponderID = agent.ID
	}
	if err := s.db.Queries().SetChatResponder(ctx, params); err != nil {
		return ChatResponder{}, fmt.Errorf("set the chat's responder: %w", err)
	}
	out := ChatResponder{ChatID: chat.row.ID.String()}
	if ref != nil {
		out.Responder = &Responder{Kind: agent.Kind, ID: agent.ID.String(), Name: agent.Name}
	}
	return out, nil
}

type AgentChoices interface {
	MayChoose(ctx context.Context, caller auth.Principal, subject *agentsview.Subject, purpose agentsview.Purpose, agent pgtype.UUID) (bool, error)
}

func (s *Service) AgentChoicesWith(choices AgentChoices) {
	s.choices = choices
}

type CustomAgents interface {
	AskRunScope(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.AgentScope, error)
}

func (s *Service) CustomAgentsWith(agents CustomAgents) {
	s.customAgents = agents
}

func (s *Service) askRunScope(ctx context.Context, by auth.Principal, agent pgtype.UUID) (revisions.AgentScope, error) {
	if s.customAgents == nil {
		return revisions.AgentScope{}, revisions.ErrAssigneeUnavailable
	}
	return s.customAgents.AskRunScope(ctx, by, agent)
}

func (s *Service) chosenAgent(ctx context.Context, by auth.Principal, ref AgentRef, purpose agentsview.Purpose) (dbsqlc.GetResponderAgentRow, error) {
	if !slices.Contains(agentKinds, ref.Kind) || !ref.ID.Valid {
		return dbsqlc.GetResponderAgentRow{}, errInvalidResponder
	}
	agent, err := s.responderAgent(ctx, ref.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && agent.Kind != ref.Kind {
		return dbsqlc.GetResponderAgentRow{}, errInvalidResponder
	}
	if err != nil {
		return dbsqlc.GetResponderAgentRow{}, err
	}
	may, err := s.mayChooseResponder(ctx, by, agent, purpose)
	if err != nil {
		return dbsqlc.GetResponderAgentRow{}, err
	}
	if !may {
		return dbsqlc.GetResponderAgentRow{}, errInvalidResponder
	}
	return agent, nil
}

func (s *Service) mayChooseResponder(ctx context.Context, by auth.Principal, agent dbsqlc.GetResponderAgentRow, purpose agentsview.Purpose) (bool, error) {
	if s.choices == nil {
		return false, nil
	}
	may, err := s.choices.MayChoose(ctx, by, nil, purpose, agent.ID)
	if err != nil || !may {
		return false, err
	}
	if agent.Kind != AgentKindA2A {
		return true, nil
	}
	if s.a2a == nil {
		return false, nil
	}
	may, err = s.a2a.MayRunA2A(ctx, by, agent.ID)
	if err != nil {
		return false, fmt.Errorf("check who may run the A2A agent: %w", err)
	}
	return may, nil
}

func (s *Service) responderAgent(ctx context.Context, id pgtype.UUID) (dbsqlc.GetResponderAgentRow, error) {
	return s.db.Queries().GetResponderAgent(ctx, id)
}

func (s *Service) assigneeOf(ctx context.Context, agent *dbsqlc.GetResponderAgentRow) (revisions.Assignee, error) {
	if agent == nil {
		return revisions.Assignee{}, nil
	}
	switch agent.Kind {
	case AgentKindA2A:
		return revisions.Assignee{Kind: revisions.AssignA2A, ID: agent.ID}, nil
	case AgentKindMCP, AgentKindServiceAccount:
		row, err := s.db.Queries().MentionableAgentRow(ctx, agent.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return revisions.Assignee{}, errInvalidResponder
		}
		if err != nil {
			return revisions.Assignee{}, fmt.Errorf("read the chosen agent: %w", err)
		}
		switch {
		case row.GrantID.Valid:
			return revisions.Assignee{Kind: revisions.AssignMCP, ID: row.GrantID}, nil
		case row.ServiceAccountID.Valid:
			return revisions.Assignee{Kind: revisions.AssignServiceAccount, ID: row.ServiceAccountID}, nil
		}
		return revisions.Assignee{}, errInvalidResponder
	}
	return revisions.Assignee{}, nil
}

func (s *Service) ChooseResponder(ctx context.Context, by auth.Principal, pick revisions.AgentPick) (context.Context, revisions.ChosenAgent, error) {
	ref, err := parseAgentRef(&agentRefJSON{Kind: pick.Kind, ID: pick.ID})
	if err == nil {
		var agent dbsqlc.GetResponderAgentRow
		if agent, err = s.chosenAgent(ctx, by, *ref, agentsview.PurposePrivateResponder); err == nil {
			return s.responderRun(ctx, by, agent)
		}
	}
	var invalid *InvalidInputError
	if errors.As(err, &invalid) {
		return ctx, revisions.ChosenAgent{}, &revisions.AgentRefusal{Code: invalid.Code, Message: invalid.Message}
	}
	return ctx, revisions.ChosenAgent{}, err
}

func (s *Service) responderRun(ctx context.Context, by auth.Principal, agent dbsqlc.GetResponderAgentRow) (context.Context, revisions.ChosenAgent, error) {
	assignee, err := s.assigneeOf(ctx, &agent)
	if err != nil {
		return ctx, revisions.ChosenAgent{}, err
	}
	chosen := revisions.ChosenAgent{Kind: agent.Kind, ID: agent.ID, Name: agent.Name, Assignee: assignee}
	if agent.Kind == AgentKindCustom {
		scope, err := s.askRunScope(ctx, by, agent.ID)
		if err != nil {
			return ctx, chosen, err
		}
		return revisions.WithAgent(revisions.WithPickedAgent(ctx, agent.ID), scope), chosen, nil
	}
	if agent.Kind != AgentKindA2A {
		return ctx, chosen, nil
	}
	if ctx, err = s.withA2AScope(ctx, by, agent.ID); errors.Is(err, errA2AUnavailable) {
		err = revisions.ErrAssigneeUnavailable
	}
	return ctx, chosen, err
}
