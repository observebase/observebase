package tools_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) claimCall(ctx context.Context, name string, input any) out {
	w.t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		w.t.Fatal(err)
	}
	res, err := w.reg.CallClaim(ctx, name, raw)
	if err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	b, _ := json.Marshal(res.Content)
	o := out{Result: res, raw: string(b)}
	_ = json.Unmarshal(b, &o.body)
	return o
}

func TestAServiceAccountClaimsReportsAndFinishesItsRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	account := w.text(`INSERT INTO service_accounts (name, takes_runs, role, workspace_id) VALUES ('runner', true, 'editor', '00000000-0000-0000-0000-000000000001') RETURNING id::text`)
	sa := auth.Principal{Kind: auth.KindServiceAccount, ID: account, Name: "runner", Role: auth.RoleEditor}
	id := w.dashboard(w.editor, w.general, "Shop")
	if err := w.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := w.runs.Enqueue(t.Context(), q, revisions.EnqueueParams{DashboardID: mustID(t, id), Prompt: "Add a panel", BaseVersion: 1, By: w.editor,
			Assignee: revisions.Assignee{Kind: revisions.AssignServiceAccount, ID: mustID(t, account)}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ctx := claims.WithClaimer(as(t.Context(), sa), claims.Claimer{Kind: revisions.AssignServiceAccount, ID: account})

	wantCode(t, w.claimCall(ctx, "list_folders", nil), "unknown_tool")
	wantCode(t, w.claimCall(as(t.Context(), w.editor), "claim_run", map[string]any{"wait_seconds": 0}), "not_a_worker")
	wantCode(t, w.claimCall(ctx, "claim_draft", map[string]any{"wait_seconds": 0}), "not_a_worker")
	wantCode(t, w.claimCall(ctx, "claim_run", map[string]any{"wait_seconds": 999}), "invalid_request")

	offer := w.claimCall(ctx, "claim_run", map[string]any{"wait_seconds": 0})
	run, _ := offer.body["run"].(map[string]any)
	if offer.IsError || run["prompt"] != "Add a panel" || run["intent"] != "apply" {
		t.Fatalf("claim_run = %s", offer.raw)
	}
	ref := func(extra map[string]any) map[string]any {
		in := map[string]any{"run_id": run["id"], "attempt": run["attempt"], "claim_epoch": run["claim_epoch"]}
		for k, v := range extra {
			in[k] = v
		}
		return in
	}
	for _, tc := range []struct {
		name, tool string
		input      map[string]any
		code       string
	}{
		{"a bad run id", "report_run", map[string]any{"run_id": "x", "attempt": 1}, "invalid_request"},
		{"no attempt", "report_run", map[string]any{"run_id": run["id"]}, "invalid_request"},
		{"a bad reason", "get_run_brief", ref(map[string]any{"reason": "bored"}), "invalid_request"},
		{"a stale attempt", "report_run", map[string]any{"run_id": run["id"], "attempt": 7, "claim_epoch": run["claim_epoch"]}, "not_your_run"},
		{"a bad stage", "report_run", ref(map[string]any{"usage": map[string]any{"stage": "nap"}}), "invalid_request"},
		{"a bad task", "report_run", ref(map[string]any{"task": "dance"}), "invalid_request"},
		{"a bad outcome", "finish_run", ref(map[string]any{"outcome": "maybe"}), "invalid_request"},
		{"a commit that failed", "finish_run", ref(map[string]any{"outcome": "failed", "commit": true}), "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.claimCall(ctx, tc.tool, tc.input), tc.code) })
	}

	brief := w.claimCall(ctx, "get_run_brief", ref(map[string]any{"reason": "restart"}))
	wantIn(t, brief, `"reason":"restart"`, "Add a panel")
	reported := w.claimCall(ctx, "report_run", ref(map[string]any{"note": "Reading the dashboard", "text": "Looking", "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}}))
	if reported.IsError {
		t.Fatalf("report_run = %s", reported.raw)
	}
	finished := w.claimCall(ctx, "finish_run", ref(map[string]any{"outcome": "failed", "message": "gave up"}))
	if finished.IsError || finished.str("state") != "failed" {
		t.Errorf("finish_run = %s", finished.raw)
	}
	if o := w.claimCall(ctx, "release_run", ref(nil)); o.IsError || o.str("state") != "failed" {
		t.Errorf("release_run after finish = %s", o.raw)
	}
}
