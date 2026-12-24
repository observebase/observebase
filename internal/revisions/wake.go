package revisions

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

type wake struct {
	Workspace string `json:"workspace,omitempty"`
	Run       string `json:"run"`
}

func WakePayload(ctx context.Context, runID string) string {
	payload, _ := json.Marshal(wake{Workspace: workspace.Field(ctx), Run: runID})
	return string(payload)
}

func WakeWorkspace(payload string) string {
	var w wake
	if json.Unmarshal([]byte(payload), &w) != nil {
		return ""
	}
	return w.Workspace
}

func notifyWorkers(ctx context.Context, q *dbsqlc.Queries, runID string) error {
	if err := q.NotifyEvent(ctx, dbsqlc.NotifyEventParams{Channel: WakeChannel, Payload: WakePayload(ctx, runID)}); err != nil {
		return fmt.Errorf("notify workers: %w", err)
	}
	return nil
}
