package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

var errEmptyNotice = errors.New("notification carries neither a sequence nor a live event")

type notice struct {
	Workspace string `json:"workspace,omitempty"`
	Seq       int64  `json:"seq,omitempty"`
	*Event
}

func NotifyRunChanged(ctx context.Context, q *dbsqlc.Queries, runID string) error {
	return Notify(ctx, q, 0, &Event{Type: TypeRunChanged, RunID: runID})
}

func Notify(ctx context.Context, q *dbsqlc.Queries, seq int64, live *Event) error {
	n := notice{Workspace: workspace.Field(ctx), Event: live}
	if seq > 0 {
		n.Seq = seq
	}
	if n.Seq == 0 && live == nil {
		return errEmptyNotice
	}
	var payload strings.Builder
	encoder := json.NewEncoder(&payload)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(n)
	if err := q.NotifyEvent(ctx, dbsqlc.NotifyEventParams{Channel: Channel, Payload: strings.TrimSuffix(payload.String(), "\n")}); err != nil {
		return fmt.Errorf("notify event: %w", err)
	}
	return nil
}
