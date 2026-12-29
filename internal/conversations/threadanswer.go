package conversations

import (
	"errors"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (r *ask) answerAsked(q *dbsqlc.Queries, message Message, agent revisions.Assignee, prompt string) (bool, error) {
	if agent.Kind == revisions.AssignBuiltin || agent.Kind == assignCustom {
		return r.answerQuestion(q, message, agent, prompt)
	}
	if agent.Kind != revisions.AssignA2A || !agent.ID.Valid {
		return false, nil
	}
	messageID, err := db.ParseUUID(message.ID)
	if err != nil {
		return false, err
	}
	home, err := q.GetMessageThread(r.ctx, messageID)
	if err != nil || !home.ThreadID.Valid {
		return false, err
	}
	waiting, err := r.asks.queue.LockAskedNow(r.ctx, q, r.by, agent.ID, home.ConversationID, home.ThreadID)
	switch {
	case errors.Is(err, revisions.ErrAskedBusy):
		return false, &InvalidInputError{Code: CodeChatNotPostable, Message: "the agent's run is stopping"}
	case errors.Is(err, revisions.ErrNothingAsked):
		return false, nil
	case errors.Is(err, revisions.ErrAssigneeUnavailable):
		r.refusal = &RunRefusal{Code: RefusalNotYourAgent, Message: notYourAgentMessage(agent)}
		return true, nil
	case err != nil:
		return false, err
	}
	resumed, err := r.asks.queue.AnswerAsked(r.ctx, q, waiting, revisions.Answer{MessageID: messageID, Text: prompt})
	switch {
	case errors.Is(err, revisions.ErrNothingAsked):
		return false, &InvalidInputError{Code: CodeChatNotPostable, Message: "the agent's run is stopping"}
	case err != nil:
		return false, err
	}
	r.queuedRun = &StartedRun{ID: resumed.ID.String(), Status: resumed.Status, AssignedKind: resumed.AssignedKind}
	return true, nil
}
