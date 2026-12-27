package revisions

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type AgentPick struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type ChosenAgent struct {
	Kind     string
	ID       pgtype.UUID
	Name     string
	Assignee Assignee
}

type AgentRefusal struct {
	Code    string
	Message string
}

func (e *AgentRefusal) Error() string { return e.Message }

type Responders interface {
	ChooseResponder(ctx context.Context, by auth.Principal, pick AgentPick) (context.Context, ChosenAgent, error)
}

func (s *Service) RespondersWith(r Responders) {
	s.responders = r
}

func (s *Service) chooseResponder(ctx context.Context, by auth.Principal, pick AgentPick) (context.Context, ChosenAgent, error) {
	if s.responders == nil {
		return ctx, ChosenAgent{}, ErrAssigneeUnavailable
	}
	ctx, chosen, err := s.responders.ChooseResponder(ctx, by, pick)
	if err != nil {
		return ctx, chosen, err
	}
	return withResponder(ctx, chosen), chosen, nil
}

const agentKindCustom = "custom"

func (s *Service) pickAgain(ctx context.Context, by auth.Principal, agent pgtype.UUID) (context.Context, error) {
	if s.responders == nil {
		return ctx, ErrAssigneeUnavailable
	}
	ctx, _, err := s.responders.ChooseResponder(ctx, by, AgentPick{Kind: agentKindCustom, ID: agent.String()})
	return ctx, err
}

const codeResponderNotAllowed = "responder_not_allowed"

var ErrOnlyTheChatsAgent = &AgentRefusal{Code: codeResponderNotAllowed, Message: "only its own agent answers in a chat with a custom agent; open another chat to ask another agent"}

func (s *Service) askTheChatsAgent(ctx context.Context, by auth.Principal, req *StartRequest, agent AgentPick) (context.Context, error) {
	picked := pickedAgentOf(ctx)
	if chosen, ok := ctx.Value(responderKey{}).(ChosenAgent); ok {
		picked = chosen.ID
	}
	switch {
	case picked.Valid && picked.String() != agent.ID:
		return ctx, ErrOnlyTheChatsAgent
	case picked.Valid || !req.Assignee.builtin():
		return ctx, nil
	}
	ctx, chosen, err := s.chooseResponder(ctx, by, agent)
	req.Assignee = chosen.Assignee
	return ctx, err
}

type responderKey struct{}

type pickedAgentKey struct{}

func WithPickedAgent(ctx context.Context, id pgtype.UUID) context.Context {
	return context.WithValue(ctx, pickedAgentKey{}, id)
}

func pickedAgentOf(ctx context.Context) pgtype.UUID {
	id, _ := ctx.Value(pickedAgentKey{}).(pgtype.UUID)
	return id
}

func withResponder(ctx context.Context, chosen ChosenAgent) context.Context {
	return context.WithValue(ctx, responderKey{}, chosen)
}

func rememberNewChatResponder(ctx context.Context, q *dbsqlc.Queries, chat pgtype.UUID) error {
	chosen, ok := ctx.Value(responderKey{}).(ChosenAgent)
	if !ok {
		return nil
	}
	if err := q.SetChatResponder(ctx, dbsqlc.SetChatResponderParams{ID: chat, ResponderID: chosen.ID}); err != nil {
		return fmt.Errorf("set the new chat's responder: %w", err)
	}
	return nil
}

func refusalReplyFor(err error) (Reply, bool) {
	var refusal *AgentRefusal
	if !errors.As(err, &refusal) {
		return Reply{}, false
	}
	return Reply{Status: http.StatusUnprocessableEntity, Code: refusal.Code, Message: refusal.Message}, true
}

type startedAgentJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type agentRequestStartedJSON struct {
	Request  agentRequestJSON  `json:"request"`
	Delivery string            `json:"delivery"`
	Agent    *startedAgentJSON `json:"agent"`
}

const (
	deliveryRun           = "run"
	deliveryWaitsForAgent = "waits_for_agent"
)

func newStartedJSON(view agentRequestJSON, started Started, chosen *ChosenAgent) agentRequestStartedJSON {
	out := agentRequestStartedJSON{Request: view, Delivery: deliveryRun}
	if !assigneeOf(started.Run).builtin() {
		out.Delivery = deliveryWaitsForAgent
	}
	if chosen != nil {
		out.Agent = &startedAgentJSON{Kind: chosen.Kind, ID: chosen.ID.String(), Name: chosen.Name}
	}
	return out
}
