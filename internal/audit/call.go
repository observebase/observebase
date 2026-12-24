package audit

import (
	"context"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const ActionToolCall Action = "agent.tool_call"

func BeginCall(ctx context.Context, tool string) {
	if st := stateOf(ctx); st != nil {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.call, st.callRecorded = tool, false
	}
}

func InCall(ctx context.Context) bool {
	tool, _ := callOf(ctx)
	return tool != ""
}

func CallRecorded(ctx context.Context) bool {
	_, recorded := callOf(ctx)
	return recorded
}

func RecordCall(ctx context.Context, q *dbsqlc.Queries, e Event) error {
	tool, _ := callOf(ctx)
	if tool == "" {
		return nil
	}
	e.Action, e.Target.Kind, e.Target.ID = ActionToolCall, "tool", tool
	if err := Record(ctx, q, e); err != nil {
		return err
	}
	st := stateOf(ctx)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.callRecorded = true
	return nil
}

func callOf(ctx context.Context) (tool string, recorded bool) {
	st := stateOf(ctx)
	if st == nil {
		return "", false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.call, st.callRecorded
}
