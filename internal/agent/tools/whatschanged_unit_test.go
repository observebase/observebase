package tools

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/transcript"
)

type cutChanges struct{ from activity.Position }

func (c *cutChanges) Since(_ context.Context, _ transcript.Reading, from activity.Position, _ time.Time, _ int) (transcript.Summary, error) {
	c.from = from
	return transcript.Summary{Groups: []transcript.Group{{Kind: "dashboard", Objects: []transcript.Object{{Title: "Shop", Events: 2}}}}, Position: activity.At(9, 4), Cut: true}, nil
}

func TestWhatsChangedHandsBackWhereACutPageStopped(t *testing.T) {
	t.Parallel()
	changes := &cutChanges{}
	r := New(Deps{Changes: changes})
	ctx := auth.WithPrincipal(t.Context(), auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleViewer})
	res, err := r.whatsChanged(ctx, json.RawMessage(`{}`))
	if err != nil || res.IsError {
		t.Fatalf("first page = %+v, %v", res, err)
	}
	out := res.Content.(whatsChangedOut)
	if len(out.Changes) != 1 || out.Changes[0] != "1 dashboard changed (Shop: 2 changes)" || out.NextCursor == nil {
		t.Fatalf("first page = %+v", out)
	}
	input, _ := json.Marshal(map[string]string{"cursor": *out.NextCursor, "since": "2026-01-02T03:04:05Z"})
	if res, err := r.whatsChanged(ctx, input); err != nil || res.IsError || changes.from != activity.At(9, 4) {
		t.Errorf("next page from %+v = %+v, %v", changes.from, res, err)
	}
}
