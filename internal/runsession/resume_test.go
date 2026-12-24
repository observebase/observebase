package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/brief"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) lost(req revisions.Request) revisions.Request {
	w.t.Helper()
	w.d.Exec(w.t, `UPDATE runs SET lease_until = now() - interval '1 second' WHERE id = $1`, w.id(req))
	next := w.claim()
	if next.ID != req.ID || next.Attempt != req.Attempt+1 {
		w.t.Fatalf("the reclaim is run %s attempt %d", next.ID, next.Attempt)
	}
	return next
}

func (w *world) savesVersion(req revisions.Request, version int32) pgtype.UUID {
	w.t.Helper()
	dash := w.dashboard()
	if _, err := w.d.Queries().InsertDashboardVersion(w.t.Context(), dbsqlc.InsertDashboardVersionParams{
		DashboardID: dash, Version: version, Spec: []byte(minimalSpec), Summary: "Built", AuthorKind: "user", AuthorID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, AuthorName: "Ada", RunID: w.id(req),
	}); err != nil {
		w.t.Fatal(err)
	}
	w.dashes.set(dash, int(version))
	return dash
}

func TestARunReclaimedAfterItSavedGoesOnFromItsVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ctx := t.Context()
	first := w.claimed(w.user("Ada"), ask("Build a checkout dashboard and tell the team"))
	w.call(first, "create_folder", tools.Result{Content: map[string]any{"id": "f1"}, Created: []string{"f1"}})
	dash := w.savesVersion(first, 2)

	second := w.lost(first)
	answer, err := w.svc.Brief(ctx, second, "")
	if err != nil || answer.Reason != string(brief.Saved) || answer.Build != nil || answer.Brief.Current == nil ||
		answer.Brief.Current.DashboardID != dash.String() || answer.Brief.Current.Number != 2 {
		t.Fatalf("the brief of a saved run = %+v, %v", answer, err)
	}
	if renewed, err := w.svc.Brief(ctx, second, "renewed"); err != nil || renewed.Reason != string(brief.Saved) {
		t.Errorf("a later brief of a saved run = %q, %v", renewed.Reason, err)
	}
	state, _ := w.session(second)
	if state.Settled != (Settled{Kind: settledSaved, Version: 2}) || state.Committed != dash.String() || !slices.Equal(state.Created, []string{"f1"}) {
		t.Errorf("the session starts as %+v", state)
	}

	ran := false
	late, err := w.svc.Call(ctx, first, Call{Name: "update_dashboard"}, func(context.Context) (tools.Result, error) {
		ran = true
		return tools.Result{}, nil
	})
	if err != nil || ran || settledOf(late) != settledEnded {
		t.Errorf("the old holder's save ran = %v, %+v, %v", ran, late, err)
	}
	late, err = w.svc.Call(ctx, first, Call{Name: "call_mcp_tool"}, func(context.Context) (tools.Result, error) {
		ran = true
		return tools.Result{}, nil
	})
	if err != nil || ran || settledOf(late) != settledEnded {
		t.Errorf("the old holder's MCP call ran = %v, %+v, %v", ran, late, err)
	}
	if _, err := w.svc.Finish(ctx, first, tools.RunFinish{Outcome: "failed"}); !errors.Is(err, claims.ErrNotYourRun) {
		t.Errorf("the old holder's finish = %v", err)
	}

	if a := w.call(second, "post_message", tools.Result{Content: map[string]any{"id": "m1"}}); settledOf(a) != settledSaved {
		t.Errorf("a write after the reclaim = %+v", a)
	}
	if out := w.finish(second, tools.RunFinish{Outcome: "succeeded"}); out.State != "succeeded" {
		t.Errorf("finish = %+v", out)
	}
	if row := w.row(second); row.ResultVersion.Int32 != 2 || row.DashboardID != dash {
		t.Errorf("the run ends with v%d of %v", row.ResultVersion.Int32, row.DashboardID)
	}
}

func (w *world) tries(req revisions.Request, name, input string, res tools.Result, during func()) (Answer, bool) {
	w.t.Helper()
	ran := false
	answer, err := w.svc.Call(w.t.Context(), req, Call{Name: name, Input: json.RawMessage(input)}, func(context.Context) (tools.Result, error) {
		ran = true
		if during != nil {
			during()
		}
		return res, nil
	})
	if err != nil {
		w.t.Fatalf("%s: %v", name, err)
	}
	return answer, ran
}

func TestARepeatOfAWriteFromALostAttemptIsToldAboutItOnce(t *testing.T) {
	t.Parallel()
	done := func(content map[string]any) tools.Result { return tools.Result{Content: content} }
	refused := func(code string) tools.Result {
		return tools.Result{IsError: true, Content: map[string]any{"code": code, "message": "no"}}
	}
	for name, tc := range map[string]struct {
		tool, first, repeat string
		res                 tools.Result
		dies                bool
		code                string
		says                []string
	}{
		"no result recorded": {
			tool: "call_mcp_tool", first: `{"source":"ops","tool":"restart_pod","arguments":{"pod":"a","n":1}}`, repeat: `{"tool":"restart_pod","arguments":{"n":1,"pod":"a"},"source":"ops"}`,
			dies: true, code: tools.CodeMayHaveRun, says: []string{"may already have run"},
		},
		"connection lost": {
			tool: "call_mcp_tool", first: `{"source":"ops","tool":"restart_pod"}`, repeat: `{"source":"ops","tool":"restart_pod","arguments":{}}`,
			res: refused(tools.ContextCodeSourceDown), code: tools.CodeMayHaveRun, says: []string{"may already have run"},
		},
		"finished, with its result": {
			tool: "post_message", first: `{"target":"t1","body":"Built it"}`, repeat: `{"target":"t1","body":"Built it"}`,
			res: done(map[string]any{"message_id": "m1"}), code: tools.CodeAlreadyRan, says: []string{"finished", "m1"},
		},
		"finished, with a result the run does not keep": {
			tool: "call_mcp_tool", first: `{"source":"ops","tool":"open_ticket"}`, repeat: `{"source":"ops","tool":"open_ticket"}`,
			res: done(map[string]any{"text": "ticket 7"}), code: tools.CodeAlreadyRan, says: []string{"finished", "does not keep its result"},
		},
		"finished reading": {
			tool: "call_mcp_tool", first: `{"source":"code","tool":"read_file"}`, repeat: `{"source":"code","tool":"read_file"}`,
			res: tools.Result{Content: map[string]any{"text": "x"}, OnlyRead: true},
		},
		"refused before it ran": {
			tool: "post_message", first: `{"target":"t1","body":"x"}`, repeat: `{"target":"t1","body":"x"}`,
			res: refused("forbidden"),
		},
		"other arguments": {
			tool: "call_mcp_tool", first: `{"source":"ops","tool":"restart_pod","arguments":{"pod":"a"}}`, repeat: `{"source":"ops","tool":"restart_pod","arguments":{"pod":"b"}}`,
			dies: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, nil)
			first := w.claimed(w.user("Ada"), ask("Restart checkout"))
			var second revisions.Request
			var die func()
			if tc.dies {
				die = func() { second = w.lost(first) }
			}
			w.tries(first, tc.tool, tc.first, tc.res, die)
			if !tc.dies {
				second = w.lost(first)
			}

			ok := done(map[string]any{"ok": true})
			answer, ran := w.tries(second, tc.tool, tc.repeat, ok, nil)
			if ran != (tc.code == "") || refusalCode(answer.Content) != tc.code {
				t.Fatalf("the repeat ran = %v and answered %s, want code %q", ran, answer.Content, tc.code)
			}
			for _, words := range tc.says {
				if !strings.Contains(string(answer.Content), words) {
					t.Errorf("the refusal %s does not say %q", answer.Content, words)
				}
			}
			if _, ran := w.tries(second, tc.tool, tc.repeat, ok, nil); !ran {
				t.Error("a repeat the agent insists on did not run")
			}
		})
	}
}

func TestARunHandedBackDuringAWriteWarnsItsNextHolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	first := w.claimed(w.user("Ada"), ask("Restart checkout"))
	input := `{"source":"ops","tool":"restart_pod"}`
	w.tries(first, "call_mcp_tool", input, tools.Result{}, func() {
		if err := w.runs.Release(t.Context(), w.row(first)); err != nil {
			t.Fatal(err)
		}
	})
	second := w.claim()
	if second.Attempt != first.Attempt {
		t.Fatalf("a run handed back is on attempt %d", second.Attempt)
	}
	if answer, ran := w.tries(second, "call_mcp_tool", input, tools.Result{}, nil); ran || refusalCode(answer.Content) != tools.CodeMayHaveRun {
		t.Errorf("the repeat ran = %v and answered %s", ran, answer.Content)
	}
}

func TestACallRepeatedByTheAgentThatMadeItIsNotRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.claimed(w.user("Ada"), ask("Restart checkout"))
	for range 2 {
		if answer, ran := w.tries(req, "call_mcp_tool", `{"source":"ops","tool":"restart_pod"}`, tools.Result{Content: map[string]any{}}, nil); !ran {
			t.Errorf("a repeat in one session answered %s", answer.Content)
		}
	}
}

func TestOnlyOpenCallsOutliveTheLimitOnKeptCalls(t *testing.T) {
	t.Parallel()
	var state State
	state.noteCall("open")
	for i := range maxMadeCalls {
		key := strings.Repeat("x", i+1)
		state.noteCall(key)
		state.noteCallEnded(key, dispatched{})
	}
	if len(state.Calls) != maxMadeCalls || state.Calls[0].Key != "open" || state.Calls[1].Key != "xx" {
		t.Errorf("kept %d calls, first %v", len(state.Calls), state.Calls[:2])
	}
}
