package tools

import (
	"context"
	"errors"
)

type DraftAsker interface {
	AskQuery(ctx context.Context, in DraftInput) (Draft, error)
	AskAgent(ctx context.Context, in AgentDraftInput) (AgentDraftResult, error)
}

type DraftEndedError struct{ Code, Message string }

func (e *DraftEndedError) Error() string { return e.Message }

func DraftEndOf(ctx context.Context, err error) (*DraftEndedError, bool) {
	var cannot *CannotDraft
	if errors.As(err, &cannot) {
		return &DraftEndedError{Code: CodeCannotDraft, Message: cannot.Reason}, true
	}
	if code, message, ok := DraftFailure(err); ok {
		return &DraftEndedError{Code: code, Message: message}, true
	}
	res, unhandled := customAgentFailure(ctx, err)
	body, ok := res.Content.(errorBody)
	return &DraftEndedError{Code: body.Code, Message: body.Message}, unhandled == nil && ok
}
