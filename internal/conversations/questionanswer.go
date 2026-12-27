package conversations

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

var errAskingRunIsStopping = &InvalidInputError{Code: CodeChatNotPostable, Message: "the agent's run is stopping"}

func (s *Service) questionsIn(ctx context.Context, by auth.Principal, messages []pgtype.UUID) (map[pgtype.UUID]*revisions.QuestionView, error) {
	asked, err := revisions.AskedInMessages(ctx, s.db.Queries(), messages)
	if err != nil {
		return nil, err
	}
	views := make(map[pgtype.UUID]*revisions.QuestionView, len(asked))
	for message, question := range asked {
		views[message] = question.View(by)
	}
	return views, nil
}

func (a *Asks) answerQuestion(ctx context.Context, by auth.Principal, chatID pgtype.UUID, pick *dbsqlc.GetResponderAgentRow, in PostInput) (Posted, bool, error) {
	asking, found, err := a.queue.AskingIn(ctx, by, chatID, in.ThreadID)
	if err != nil || !found || (pick != nil && pick.ID != asking.AgentID) {
		return Posted{}, false, err
	}
	if !a.queue.BuiltIn(ctx) {
		return Posted{}, false, a.endAskingWhileOff(ctx, by, chatID, in.ThreadID)
	}
	var posted Posted
	err = a.service.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		posted, err = answerInChat(ctx, q, by, chatID, in, func(q *dbsqlc.Queries) (Posted, error) {
			return a.resumeAsking(ctx, q, by, chatID, in)
		})
		return err
	})
	if errors.Is(err, errNothingToAnswer) {
		return Posted{}, false, nil
	}
	if err != nil {
		return Posted{}, false, err
	}
	posted.Agent = &Responder{Kind: asking.AgentKind, ID: asking.AgentID.String(), Name: asking.AgentName}
	return posted, true, nil
}

func (a *Asks) endAskingWhileOff(ctx context.Context, by auth.Principal, chat, thread pgtype.UUID) error {
	err := a.queue.EndAskingWhileOff(ctx, by, chat, thread)
	switch {
	case errors.Is(err, revisions.ErrAskedBusy):
		return errAskingRunIsStopping
	case errors.Is(err, revisions.ErrUnavailable):
		return &StartFailure{Err: err}
	}
	return err
}

func (a *Asks) resumeAsking(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, chatID pgtype.UUID, in PostInput) (Posted, error) {
	body, err := revisions.CheckPrompt("prompt", in.Body)
	if err != nil {
		return Posted{}, &StartFailure{Err: &revisions.StartError{Message: err.Error(), Cause: err}}
	}
	run, err := a.queue.LockAskingIn(ctx, q, by, chatID, in.ThreadID)
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return Posted{}, errNothingToAnswer
	case errors.Is(err, revisions.ErrAskedBusy):
		return Posted{}, errAskingRunIsStopping
	case err != nil:
		return Posted{}, err
	}
	message, err := writeAnswer(ctx, q, by, run, in)
	if err != nil {
		return Posted{}, err
	}
	resumed, err := a.queue.AnswerWithMessage(ctx, q, by, run, body)
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return Posted{}, errAskingRunIsStopping
	case err != nil:
		return Posted{}, err
	}
	return answered(ctx, q, chatID, message, resumed, in)
}

func (r *ask) answerQuestion(q *dbsqlc.Queries, message Message, agent revisions.Assignee, prompt string) (bool, error) {
	messageID, err := db.ParseUUID(message.ID)
	if err != nil {
		return false, err
	}
	home, err := q.GetMessageThread(r.ctx, messageID)
	if err != nil || !home.ThreadID.Valid {
		return false, err
	}
	asking, found, err := r.asks.queue.AskingIn(r.ctx, r.by, home.ConversationID, home.ThreadID)
	if err != nil || !found || !asks(agent, asking) {
		return false, err
	}
	waiting, err := r.asks.queue.LockAskingIn(r.ctx, q, r.by, home.ConversationID, home.ThreadID)
	switch {
	case errors.Is(err, revisions.ErrAskedBusy):
		return false, errAskingRunIsStopping
	case errors.Is(err, revisions.ErrNothingAsked):
		return false, nil
	case err != nil:
		return false, err
	}
	resumed, err := r.asks.queue.AnswerWithMessage(r.ctx, q, r.by, waiting, prompt)
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return false, errAskingRunIsStopping
	case err != nil:
		return false, err
	}
	r.queuedRun = &StartedRun{ID: resumed.ID.String(), Status: resumed.Status, AssignedKind: resumed.AssignedKind}
	return true, nil
}

func asks(agent revisions.Assignee, asking dbsqlc.RunAskingInPlaceRow) bool {
	if agent.Kind == assignCustom {
		return agent.ID == asking.AgentID
	}
	return asking.AgentKind == AgentKindBuiltin
}

func optionalID(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return id.String()
}
