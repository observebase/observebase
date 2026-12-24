package tools_test

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/revisions"
)

func withDrafts(d *tools.Deps, _ *datasource.Registry) {
	queue := drafts.New(drafts.Config{Model: func(context.Context) (drafts.Model, error) {
		return drafts.Model{Settings: &claims.ModelSettings{Provider: "anthropic", Model: "claude"}}, nil
	}, Timeout: tools.DraftDeadline})
	d.Drafts, d.DraftQueue = queue, queue
}

type draftTurn struct {
	tool  string
	input map[string]any
}

func (w *world) harness(ctx context.Context, turns ...draftTurn) <-chan []string {
	worker := claims.WithClaimer(ctx, claims.Claimer{Kind: revisions.AssignBuiltin, ID: "test"})
	w.claimCall(worker, "claim_draft", map[string]any{"wait_seconds": 0})
	seen := make(chan []string, 1)
	go func() {
		var steps []string
		defer func() { seen <- steps }()
		var id string
		for id == "" && ctx.Err() == nil {
			res, err := w.reg.CallClaim(worker, "claim_draft", []byte(`{"wait_seconds":1}`))
			if err != nil {
				return
			}
			id = draftIDOf(res)
		}
		for i, turn := range turns {
			input := map[string]any{"id": id, "turn": map[string]any{"stop": "tool_use", "tool_calls": []any{map[string]any{"id": "c" + strconv.Itoa(i), "name": turn.tool, "input": turn.input}}}}
			raw, _ := json.Marshal(input)
			res, err := w.reg.CallClaim(worker, "finish_draft", raw)
			if err != nil {
				return
			}
			reply, _ := json.Marshal(res.Content)
			steps = append(steps, string(reply))
			if reply, ok := res.Content.(tools.DraftReply); ok && reply.Done {
				return
			}
		}
	}()
	return seen
}

func draftIDOf(res tools.Result) string {
	raw, _ := json.Marshal(res.Content)
	var body struct {
		Draft *struct {
			ID string `json:"id"`
		} `json:"draft"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Draft == nil {
		return ""
	}
	return body.Draft.ID
}

func TestDraftQueryAsksTheServersAgentAndChecksItsAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil, withDrafts)
	ctx := as(t.Context(), w.viewer)

	wantCode(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "prom", "question": "how many targets are up"}), "agent_unavailable")
	worker := claims.WithClaimer(ctx, claims.Claimer{Kind: revisions.AssignBuiltin, ID: "test"})
	wantCode(t, w.claimCall(ctx, "claim_draft", map[string]any{"wait_seconds": 0}), "not_a_worker")
	wantCode(t, w.claimCall(worker, "finish_draft", map[string]any{"id": "draft_x", "failure": "error"}), "not_found")
	wantCode(t, w.claimCall(worker, "finish_draft", map[string]any{"id": "draft_x"}), "invalid_request")

	done := w.harness(ctx, draftTurn{"submit_query", map[string]any{"query": "vector(1)", "explanation": "One series of ones."}})
	o := w.call(w.viewer, "draft_query", map[string]any{"datasource": "prom", "question": "how many targets are up", "from": "now-15m"})
	steps := <-done
	if o.IsError || o.str("query") != "vector(1)" {
		t.Fatalf("draft_query = %s after %v", o.raw, steps)
	}

	done = w.harness(ctx, draftTurn{"cannot_translate", map[string]any{"reason": "The data has no billing figures."}})
	refused := w.call(w.viewer, "draft_query", map[string]any{"datasource": "prom", "question": "what did we bill"})
	<-done
	wantCode(t, refused, "cannot_translate")
	wantIn(t, refused, "no billing figures")

	for _, tc := range []struct {
		name  string
		input map[string]any
	}{
		{"an unknown datasource", map[string]any{"datasource": "nope", "question": "x"}},
		{"a wrong signal", map[string]any{"datasource": "prom", "question": "x", "signal": "logs"}},
		{"no question", map[string]any{"datasource": "prom", "question": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if o := w.call(w.viewer, "draft_query", tc.input); !o.IsError {
				t.Errorf("draft_query = %s", o.raw)
			}
		})
	}
}
