package tools

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/studio"
)

const (
	BacktestDeadline = 30 * time.Second

	problemBacktestFailed   = "this trigger could not be replayed"
	problemBacktestTimedOut = "this trigger was not replayed in time"
)

func draftWindow(seconds *int64) (time.Duration, error) {
	if seconds == nil {
		return studio.DefaultBacktestWindow, nil
	}
	window, ok := studio.BacktestWindowOf(strconv.FormatInt(*seconds, 10))
	if !ok {
		return 0, invalidDraftf("%s", studio.WindowProblem)
	}
	return window, nil
}

func backtestTargets(draft AgentDraft) []int {
	if draft.Change == nil {
		targets := make([]int, len(draft.Triggers))
		for i := range targets {
			targets[i] = i
		}
		return targets
	}
	var targets []int
	for _, row := range draft.Change.Rows {
		if row.Field == studio.RowTrigger && row.State == studio.RowAdded && row.TriggerIndex != nil {
			targets = append(targets, *row.TriggerIndex)
		}
	}
	return targets
}

func (r *Registry) backtestDraft(ctx context.Context, principal auth.Principal, draft AgentDraft, window time.Duration) []DraftBacktest {
	out := []DraftBacktest{}
	var agent studio.DraftBacktestInput
	if draft.Change != nil {
		agent.AgentID, _ = db.ParseUUID(draft.Change.AgentID)
	}
	phase, cancel := context.WithTimeout(ctx, BacktestDeadline)
	defer cancel()
	for _, i := range backtestTargets(draft) {
		if i < 0 || i >= len(draft.Triggers) {
			continue
		}
		if phase.Err() != nil {
			out = append(out, problemEntry(i, problemBacktestTimedOut))
			continue
		}
		in := agent
		in.Trigger, in.DatasourceUIDs, in.CostCapUSD, in.Window = draft.Triggers[i].Input(), draft.DatasourceUIDs, draft.CostCapUSD.USD, window
		result, err := r.deps.CustomAgents.BacktestDraft(phase, principal, in)
		if err != nil {
			out = append(out, problemEntry(i, r.backtestProblem(phase, err)))
			continue
		}
		body := studio.BacktestJSONOf(result)
		out = append(out, DraftBacktest{TriggerIndex: i, Backtest: &body})
	}
	return out
}

func problemEntry(index int, problem string) DraftBacktest {
	return DraftBacktest{TriggerIndex: index, Problem: &problem}
}

func (r *Registry) backtestProblem(ctx context.Context, err error) string {
	var invalid *studio.InvalidInputError
	switch {
	case ctx.Err() != nil:
		return problemBacktestTimedOut
	case errors.As(err, &invalid):
		return invalid.Message
	}
	r.deps.Logger.WarnContext(ctx, "draft_agent backtest failed", logattrs.Failure("backtest_failed", err)...)
	return problemBacktestFailed
}
