package revisions

import (
	"time"

	"github.com/observebase/observebase/internal/lifecycle"
)

type ReplyState string

const (
	ReplyNotOwed   ReplyState = "not_owed"
	ReplyOwed      ReplyState = "owed"
	ReplyReplied   ReplyState = "replied"
	ReplyAbandoned ReplyState = "abandoned"
)

var ReplyStates = lifecycle.Derived{Name: "thread reply", States: []lifecycle.DerivedState{
	{Name: string(ReplyNotOwed), When: "The run was not asked in a comment thread, so it owes no reply."},
	{Name: string(ReplyOwed), When: "The run was asked in a thread and its reply is not posted yet: the run has not finished, or the server is still trying, for 24 hours after it finished."},
	{Name: string(ReplyReplied), When: "The reply is posted in the thread."},
	{Name: string(ReplyAbandoned), When: "The reply could not be posted within 24 hours after the run finished and the server stopped trying."},
}}

type replyJSON struct {
	State ReplyState `json:"state"`
}

func replyStateOf(row Run, now time.Time) ReplyState {
	switch {
	case !row.ThreadMessageID.Valid:
		return ReplyNotOwed
	case row.ThreadRepliedAt.Valid:
		return ReplyReplied
	case row.ThreadReplyAbandonedAt.Valid:
		return ReplyAbandoned
	case State(row.State).Terminal() && row.FinishedAt.Valid && !now.Before(row.FinishedAt.Time.Add(ReplyRetryFor)):
		return ReplyAbandoned
	}
	return ReplyOwed
}
