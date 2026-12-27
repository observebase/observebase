package conversations

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	visibilityPrivate   = "private"
	CodeFieldNotAllowed = "field_not_allowed"
	CodeChatNotPostable = "chat_not_postable"

	DeliveryRun           = "run"
	DeliveryWaitsForAgent = "waits_for_agent"
	DeliveryNoRun         = "no_run"
)

type PostInput struct {
	ChatID    pgtype.UUID
	ThreadID  pgtype.UUID
	Body      string
	Kind      *string
	BlockID   *string
	ReplyToID *string
	To        To
	ClientID  pgtype.UUID
	Model     *string
	Effort    *string
	TimeZone  *string
	Context   []revisions.ContextRef
	Agent     *AgentRef
}

type Posted struct {
	ChatID         string
	MessageID      string
	ThreadID       string
	Run            *PostedRun
	Refusal        *RunRefusal
	To             To
	Replayed       bool
	ContextDropped int
	Delivery       string
	Agent          *Responder
}

type PostedRun struct {
	ID           string
	Status       string
	AssignedKind string
}

type StartFailure struct{ Err error }

func (e *StartFailure) Error() string { return e.Err.Error() }

func (e *StartFailure) Unwrap() error { return e.Err }

func (a *Asks) Post(ctx context.Context, by auth.Principal, in PostInput) (Posted, error) {
	q := a.service.db.Queries()
	chatID := in.ChatID
	if !chatID.Valid {
		place, err := q.GetMessagePlace(ctx, in.ThreadID)
		if errors.Is(err, pgx.ErrNoRows) {
			return Posted{}, ErrNotFound
		}
		if err != nil {
			return Posted{}, fmt.Errorf("read the thread's chat: %w", err)
		}
		chatID = place.ConversationID
	}
	if _, err := a.service.accessToChat(ctx, by, chatID); errors.Is(err, revisions.ErrChatNotFound) {
		return Posted{}, unreadable(in, err)
	} else if err != nil {
		return Posted{}, err
	}
	chat, err := q.GetPostConversation(ctx, chatID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Posted{}, unreadable(in, revisions.ErrChatNotFound)
	}
	if err != nil {
		return Posted{}, fmt.Errorf("read the chat: %w", err)
	}
	var pick *dbsqlc.GetResponderAgentRow
	if in.Agent != nil {
		purpose := agentsview.PurposeCommentAgent
		if chat.Visibility == visibilityPrivate {
			purpose = agentsview.PurposePrivateResponder
		}
		agent, err := a.service.chosenAgent(ctx, by, *in.Agent, purpose)
		if err != nil {
			return Posted{}, err
		}
		pick = &agent
	}
	if chat.Visibility == visibilityPrivate {
		return a.postPrivate(ctx, by, chat, pick, in)
	}
	posted, err := a.postShared(ctx, by, chat, pick, in)
	if err != nil {
		return Posted{}, err
	}
	return posted.delivered(pick), nil
}

func unreadable(in PostInput, chatNotFound error) error {
	if !in.ChatID.Valid {
		return ErrNotFound
	}
	return &StartFailure{Err: chatNotFound}
}

func (p Posted) delivered(agent *dbsqlc.GetResponderAgentRow) Posted {
	switch {
	case p.Delivery != "":
	case p.Run != nil && revisions.AssigneeKind(p.Run.AssignedKind) != revisions.AssignBuiltin && p.Run.AssignedKind != "":
		p.Delivery = DeliveryWaitsForAgent
	case p.Run != nil:
		p.Delivery = DeliveryRun
	case p.Refusal != nil:
		p.Delivery = DeliveryNoRun
	}
	if agent != nil {
		p.Agent = &Responder{Kind: agent.Kind, ID: agent.ID.String(), Name: agent.Name}
	}
	return p
}

func (a *Asks) postPrivate(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, pick *dbsqlc.GetResponderAgentRow, in PostInput) (Posted, error) {
	if in.BlockID != nil || in.ReplyToID != nil {
		return Posted{}, fieldNotAllowed("block_id and reply_to_id apply only to a shared chat's threads")
	}
	if posted, answered, err := a.answerPrivate(ctx, by, chat, pick, in); err != nil || answered {
		return posted.delivered(nil), err
	}
	if posted, answered, err := a.answerSharedRun(ctx, by, chat, in); err != nil || answered {
		return posted.delivered(nil), err
	}
	agent, err := a.privateResponder(ctx, by, chat, pick)
	if err != nil {
		return Posted{}, err
	}
	ctx, assignee, err := a.responderAssignee(ctx, by, agent)
	if err != nil {
		return Posted{}, err
	}
	if assignee.Kind == "" && !a.queue.BuiltIn(ctx) {
		posted, err := a.postWithoutRun(ctx, by, chat, in)
		if err != nil {
			return Posted{}, err
		}
		return posted.delivered(agent), nil
	}
	id := chat.ID.String()
	req := revisions.StartRequest{Prompt: &in.Body, ChatID: &id, Kind: in.Kind, TimeZone: in.TimeZone, Context: in.Context, Model: in.Model, Effort: in.Effort, Assignee: assignee}
	if in.ThreadID.Valid {
		thread := in.ThreadID.String()
		req.ThreadID = &thread
	}
	if in.ClientID.Valid {
		client := in.ClientID.String()
		req.ClientID = &client
	}
	started, err := a.queue.Start(ctx, by, req)
	if err != nil {
		return Posted{}, &StartFailure{Err: err}
	}
	out := Posted{
		ChatID:         id,
		MessageID:      started.MessageID.String(),
		Run:            &PostedRun{ID: started.ID.String(), Status: started.Status, AssignedKind: started.AssignedKind},
		To:             ToAgent,
		Replayed:       started.Replayed,
		ContextDropped: started.ContextDropped,
	}
	if in.ThreadID.Valid {
		out.ThreadID = in.ThreadID.String()
	}
	return out.delivered(agent), nil
}

func (a *Asks) responderAssignee(ctx context.Context, by auth.Principal, agent *dbsqlc.GetResponderAgentRow) (context.Context, revisions.Assignee, error) {
	if agent == nil {
		return ctx, revisions.Assignee{}, nil
	}
	ctx, chosen, err := a.service.responderRun(ctx, by, *agent)
	if err != nil {
		var invalid *InvalidInputError
		if errors.As(err, &invalid) {
			return ctx, revisions.Assignee{}, err
		}
		return ctx, revisions.Assignee{}, &StartFailure{Err: err}
	}
	return ctx, chosen.Assignee, nil
}

func (a *Asks) postShared(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, pick *dbsqlc.GetResponderAgentRow, in PostInput) (Posted, error) {
	if chat.AgentID.Valid {
		return Posted{}, a.refuseAgentPost(ctx, by, chat.AgentID)
	}
	target, ok := sharedTargetOf(chat)
	if !ok {
		return Posted{}, &InvalidInputError{Code: CodeChatNotPostable, Message: "messages are posted only in a dashboard's, observation's or proposal's shared chat"}
	}
	if in.Kind != nil {
		return Posted{}, fieldNotAllowed("kind applies only to a private chat; in a shared chat, mention the agent that should answer")
	}
	if pick != nil {
		var err error
		if in, err = withPickedAgent(in, *pick); err != nil {
			return Posted{}, err
		}
	}
	if in.ThreadID.Valid {
		root, err := a.service.db.Queries().GetThreadRootInChat(ctx, dbsqlc.GetThreadRootInChatParams{MessageID: in.ThreadID, ConversationID: chat.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Posted{}, fmt.Errorf("check the thread: %w", err)
		}
		if !root.Valid {
			return Posted{}, &InvalidInputError{Code: CodeWrongThread, Message: "thread_id is not a thread of this chat"}
		}
		in.ThreadID = root
	}
	ctx, err := a.withChoice(ctx, by, target, in)
	if err != nil {
		return Posted{}, &StartFailure{Err: err}
	}
	var sent Sent
	if in.ThreadID.Valid {
		sent, err = a.Reply(ctx, by, in.ThreadID, ReplyInput{Body: in.Body, BlockID: in.BlockID, ReplyToID: in.ReplyToID, ClientID: in.ClientID}, in.To)
	} else {
		sent, err = a.OpenThread(ctx, by, OpenInput{Target: target, BlockID: in.BlockID, ClientID: in.ClientID, Body: in.Body}, in.To)
	}
	if err != nil {
		return Posted{}, err
	}
	out := Posted{
		ChatID:         chat.ID.String(),
		MessageID:      sent.Message.ID,
		Refusal:        sent.Refusal,
		To:             sent.To,
		Replayed:       sent.Replayed,
		ContextDropped: revisions.ContextDroppedOf(ctx),
	}
	if in.ThreadID.Valid {
		out.ThreadID = in.ThreadID.String()
	}
	if sent.Run != nil {
		out.Run = &PostedRun{ID: sent.Run.ID, Status: sent.Run.Status, AssignedKind: sent.Run.AssignedKind}
	}
	return out, nil
}

func withPickedAgent(in PostInput, agent dbsqlc.GetResponderAgentRow) (PostInput, error) {
	if in.To == ToEveryone {
		return in, fieldNotAllowed("agent and to everyone exclude each other")
	}
	in.Body = strings.TrimSpace(in.Body) + " @[" + mentionNameOf(agent.Name) + "](agent:" + agent.ID.String() + ")"
	return in, nil
}

var mentionNameCleaner = strings.NewReplacer("]", " ", "\n", " ", "\r", " ")

func mentionNameOf(name string) string {
	return strings.TrimSpace(mentionNameCleaner.Replace(name))
}

func (a *Asks) privateResponder(ctx context.Context, by auth.Principal, chat dbsqlc.GetPostConversationRow, pick *dbsqlc.GetResponderAgentRow) (*dbsqlc.GetResponderAgentRow, error) {
	if pick != nil && chat.AgentID.Valid && pick.ID != chat.AgentID {
		return nil, errOnlyTheChatsAgent
	}
	agent := pick
	if agent == nil && chat.ResponderID.Valid {
		row, err := a.service.responderAgent(ctx, chat.ResponderID)
		switch {
		case err == nil:
			agent = &row
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, err
		}
		if err == nil && row.Kind != AgentKindBuiltin {
			may, err := a.service.mayChooseResponder(ctx, by, row, agentsview.PurposePrivateResponder)
			if err != nil {
				return nil, err
			}
			if !may {
				return nil, errResponderNotAllowed
			}
		}
	}
	return agent, nil
}

func (a *Asks) withChoice(ctx context.Context, by auth.Principal, target Target, in PostInput) (context.Context, error) {
	if in.TimeZone != nil {
		ctx = withRequestZone(ctx, in.TimeZone)
	}
	if in.Model == nil && in.Effort == nil && len(in.Context) == 0 {
		return ctx, nil
	}
	ctx, err := a.queue.WithRequestedChoice(ctx, in.Model, in.Effort)
	if err != nil || len(in.Context) == 0 {
		return ctx, err
	}
	return a.queue.WithRequestedContext(revisions.WithContextSubject(ctx, string(target.Kind), target.ID), by, in.Context)
}

func sharedTargetOf(chat dbsqlc.GetPostConversationRow) (Target, bool) {
	switch {
	case chat.DashboardID.Valid:
		return Target{Kind: KindDashboard, ID: chat.DashboardID}, true
	case chat.ObservationID.Valid:
		return Target{Kind: KindObservation, ID: chat.ObservationID}, true
	case chat.ProposalID.Valid:
		return Target{Kind: KindProposal, ID: chat.ProposalID}, true
	}
	return Target{}, false
}

func fieldNotAllowed(message string) error {
	return &InvalidInputError{Code: CodeFieldNotAllowed, Message: message}
}
