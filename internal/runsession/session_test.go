package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/brief"
	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/revisions"
)

func TestNewNeedsItsDependenciesAndDefaultsItsLogger(t *testing.T) {
	t.Parallel()
	func() {
		defer func() {
			if recover() == nil {
				t.Errorf("New without dependencies did not panic")
			}
		}()
		New(Config{})
	}()
	w := newWorld(t, func(c *Config) { c.Logger = nil })
	if w.svc.logger == nil || cap(w.svc.inFlight) < 1 {
		t.Errorf("service = %+v", w.svc)
	}
}

func TestACreateRunBuildsCommitsOnceAndThenAnswersOnlyThatItEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	req := w.claimed(ada, ask("Build a checkout dashboard"))
	ctx := t.Context()

	run, err := w.svc.Scope(ctx, req)
	if err != nil || run.Mode != tools.ModeCreate || !run.Build || run.ParentVersion != 0 {
		t.Fatalf("scope = %+v, %v", run, err)
	}
	if _, err := w.svc.Brief(ctx, req, "sideways"); !errors.Is(err, tools.ErrInvalidReason) {
		t.Errorf("an unknown reason = %v", err)
	}
	fresh, err := w.svc.Brief(ctx, req, "")
	if err != nil || fresh.Reason != "" || fresh.Build != nil || fresh.Brief == nil {
		t.Fatalf("fresh brief = %+v, %v", fresh, err)
	}
	if got, err := w.svc.Progress(ctx, req); got != nil || err != nil {
		t.Errorf("progress without a build = %+v, %v", got, err)
	}

	w.builds.holds(0)
	built := w.call(req, "create_dashboard", tools.Result{Content: map[string]any{"build": map[string]any{}, "version": 0}})
	if built.IsError || built.Meta.Build == nil || built.Meta.Build.Saves != 2 || built.Meta.Build.PlannedPanels != 3 || settledOf(built) != "" {
		t.Errorf("a build save = %+v", built)
	}
	if got, err := w.svc.Progress(ctx, req); err != nil || got == nil || got.Saves != 2 {
		t.Errorf("progress = %+v, %v", got, err)
	}
	resumed, err := w.svc.Brief(ctx, req, "")
	if err != nil || resumed.Reason != string(brief.Restart) || resumed.Build == nil {
		t.Errorf("brief with a build = %+v, %v", resumed, err)
	}
	folder := w.call(req, "create_folder", tools.Result{Content: map[string]any{"id": "f1"}, Created: []string{"f1", "", "f1"}})
	if folder.IsError || folder.Meta.Call == nil || folder.Meta.Call.Edits != nil {
		t.Errorf("a write = %+v", folder)
	}
	var scope tools.WriteScope
	if _, err := w.svc.Call(ctx, req, Call{Name: "list_folders"}, func(ctx context.Context) (tools.Result, error) {
		scope = tools.WriteScopeFrom(ctx)
		return tools.Result{Content: []string{}}, nil
	}); err != nil || len(scope.Created) != 1 || scope.Created[0] != "f1" {
		t.Errorf("the next call's write scope = %+v, %v", scope, err)
	}
	state, ok := w.session(req)
	if !ok || !state.Wrote || state.Counts.ToolCalls != 3 || state.Counts.BuildSaves != 1 || state.Live == nil || state.Live.ToolCalls != 3 {
		t.Errorf("stored session = %+v, %v", state, ok)
	}

	dash := w.dashboard()
	if _, err := w.d.Queries().InsertDashboardVersion(t.Context(), dbsqlc.InsertDashboardVersionParams{
		DashboardID: dash, Version: 2, Spec: []byte(minimalSpec), Summary: "Built", AuthorKind: "user", AuthorID: w.id(req), AuthorName: "Ada", RunID: w.id(req),
	}); err != nil {
		t.Fatal(err)
	}
	w.builds.queue(commitOut{commit: dashboards.Commit{Dashboard: dashboards.Dashboard{ID: dash.String()}, Version: dashboards.Version{VersionMeta: dashboards.VersionMeta{Number: 2}}}})
	done := w.finish(req, tools.RunFinish{Outcome: "succeeded", Commit: true})
	if done.State != "succeeded" || done.ResultVersion == nil || *done.ResultVersion != 2 || done.Restarted {
		t.Fatalf("finish = %+v", done)
	}
	if again := w.finish(req, tools.RunFinish{Outcome: "failed"}); again.State != "succeeded" || *again.ResultVersion != 2 {
		t.Errorf("a second finish = %+v", again)
	}
	if state, ok := w.session(req); !ok || state.Settled.Kind != settledEnded {
		t.Errorf("an ended run's session = %+v, %v", state.Settled, ok)
	}
	if msgs := w.messages(req); !strings.Contains(msgs, "create_dashboard:ok:create_dashboard") || !strings.Contains(msgs, "create_folder:ok") {
		t.Errorf("steps = %s", msgs)
	}

	ended := w.call(req, "create_dashboard", tools.Result{Content: map[string]any{}})
	if !ended.IsError || settledOf(ended) != settledEnded || !strings.Contains(string(ended.Content), codeRunEnded) {
		t.Errorf("a call after the end = %+v", ended)
	}
	if _, err := w.svc.Scope(ctx, req); !errors.Is(err, tools.ErrRunEnded) {
		t.Errorf("scope after the end = %v", err)
	}
	if _, err := w.svc.Brief(ctx, req, ""); !errors.Is(err, tools.ErrRunEnded) {
		t.Errorf("brief after the end = %v", err)
	}
	if err := w.svc.NoteAgent(ctx, req, tools.AgentReport{}); !errors.Is(err, tools.ErrRunEnded) {
		t.Errorf("note agent after the end = %v", err)
	}
	if stop, err := w.svc.NoteUsage(ctx, req, revisions.Usage{}); !stop || err != nil {
		t.Errorf("note usage after the end = %v, %v", stop, err)
	}
	stale := req
	stale.ClaimEpoch++
	if _, err := w.svc.Finish(ctx, stale, tools.RunFinish{Outcome: "succeeded"}); !errors.Is(err, claims.ErrNotYourRun) {
		t.Errorf("finish at another epoch = %v", err)
	}
	stale.ID = "not-a-uuid"
	if _, err := w.svc.Finish(ctx, stale, tools.RunFinish{Outcome: "succeeded"}); err == nil {
		t.Errorf("finish of a bad id passed")
	}
	if _, err := w.svc.Progress(ctx, stale); err == nil {
		t.Errorf("progress of a bad id passed")
	}
}

func TestFinishRefusesAnOutcomeItCannotRecord(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.claimed(w.user("Ada"), ask("Build"))
	for _, c := range []struct {
		in   tools.RunFinish
		want error
	}{
		{tools.RunFinish{Outcome: "done"}, claims.ErrInvalidOutcome},
		{tools.RunFinish{Outcome: "failed", FailureCode: "made_up"}, tools.ErrInvalidFailureCode},
		{tools.RunFinish{Outcome: "succeeded", FailureCode: string(revisions.FailureRateLimited)}, tools.ErrInvalidFailureCode},
		{tools.RunFinish{Outcome: "failed", Commit: true}, tools.ErrCommitNeedsSuccess},
	} {
		if _, err := w.svc.Finish(t.Context(), req, c.in); !errors.Is(err, c.want) {
			t.Errorf("%+v = %v, want %v", c.in, err, c.want)
		}
	}
	if got := w.row(req).State; got != "running" {
		t.Errorf("a refused finish moved the run to %s", got)
	}
}

func TestAFailedRunRecordsTheAgentsReasonOrTheMessageOfItsCode(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	rejected := map[string]any{"code": "invalid_spec", "failing_panels": []string{"p1"}, "issues": []map[string]any{{"code": "unknown_field"}}}
	for _, c := range []struct {
		name     string
		rejected bool
		in       tools.RunFinish
		code     revisions.FailureCode
		message  string
	}{
		{"silent", false, tools.RunFinish{Outcome: "failed"}, revisions.FailureAgentFailed, silentFailure},
		{"said why", false, tools.RunFinish{Outcome: "failed", Message: " the panel \x00would not fit "}, revisions.FailureAgentFailed, "the panel would not fit"},
		{"loop failure", false, tools.RunFinish{Outcome: "failed", FailureCode: string(revisions.FailureRateLimited), Message: "ignored"}, revisions.FailureRateLimited, revisions.FailureMessage(revisions.FailureRateLimited, revisions.SourceObservebase)},
		{"refused key", false, tools.RunFinish{Outcome: "failed", FailureCode: string(revisions.FailureProviderAuth), Message: "bad key sk-secret"}, revisions.FailureProviderAuth, revisions.FailureMessage(revisions.FailureProviderAuth, revisions.SourceObservebase)},
		{"guard failure", false, tools.RunFinish{Outcome: "failed", FailureCode: string(revisions.FailureNoProgress)}, revisions.FailureNoProgress, revisions.FailureMessage(revisions.FailureNoProgress, revisions.SourceObservebase)},
		{"guard failure with a message", false, tools.RunFinish{Outcome: "failed", FailureCode: string(revisions.FailureCallCeiling), Message: "out of calls"}, revisions.FailureCallCeiling, "out of calls"},
		{"validation exhausted", true, tools.RunFinish{Outcome: "failed", FailureCode: string(revisions.FailureValidationExhausted)}, revisions.FailureValidationExhausted, revisions.ValidationExhaustedMessage(revisions.SourceObservebase, revisions.Rejection{Panels: []string{"p1"}, Codes: []string{"unknown_field"}})},
	} {
		req := w.claimed(ada, ask(c.name))
		if c.rejected {
			if a := w.call(req, "create_dashboard", tools.Result{IsError: true, Content: rejected}); !a.IsError || settledOf(a) != "" {
				t.Errorf("%s: a rejected save = %+v", c.name, a)
			}
		}
		out := w.finish(req, c.in)
		row := w.row(req)
		if out.State != "failed" || out.FailureCode == nil || *out.FailureCode != string(c.code) || row.Error.String != c.message {
			t.Errorf("%s: finish = %+v, error %q; want %s %q", c.name, out, row.Error.String, c.code, c.message)
		}
	}
}

func TestAReviseBriefRebasesTheBuildOrRestartsOnTheLatestVersionOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	dash := w.dashboard()
	req := w.claimed(ada, revise(dash))
	ctx := t.Context()
	if run, err := w.svc.Scope(ctx, req); err != nil || run.Mode != tools.ModeRevise || run.ParentVersion != 1 {
		t.Fatalf("scope = %+v, %v", run, err)
	}

	w.builds.holds(1)
	w.dashes.set(dash, 2)
	w.builds.rebaseWith(rebaseOut{onto: 2, rebased: true})
	landed, err := w.svc.Brief(ctx, req, "")
	if err != nil || landed.Reason != string(brief.Restart) || landed.Build == nil {
		t.Fatalf("a rebased brief = %+v, %v", landed, err)
	}
	if msgs := w.messages(req); !strings.Contains(msgs, "agent:ok:Rebased onto version 2") {
		t.Errorf("steps = %s", msgs)
	}

	w.dashes.set(dash, 3)
	w.builds.rebaseWith(rebaseOut{onto: 9, rebased: true}, rebaseOut{onto: 9, rebased: true}, rebaseOut{onto: 9, rebased: true})
	w.builds.build.BaseVersion = 2
	before := w.builds.rebased
	restarted, err := w.svc.Brief(ctx, req, "")
	if err != nil || restarted.Reason != string(brief.Conflict) || restarted.Build != nil || w.builds.rebased-before != maxRebases || w.builds.discards != 1 {
		t.Fatalf("a rebase that never lands = %+v, %v after %d rebases and %d discards", restarted, err, w.builds.rebased-before, w.builds.discards)
	}
	if state, _ := w.session(req); state.Restarts != 1 || state.ParentVersion != 3 {
		t.Errorf("session after a restart = %+v", state)
	}

	w.builds.holds(3)
	w.dashes.set(dash, 4)
	w.builds.rebaseWith(rebaseOut{err: dashboards.ErrBuildChanged})
	if _, err := w.svc.Brief(ctx, req, ""); !errors.Is(err, tools.ErrRunEnded) {
		t.Fatalf("a second restart = %v", err)
	}
	row := w.row(req)
	if row.State != "failed" || row.FailureCode.String != string(revisions.FailureConflict) {
		t.Errorf("run = %s %s", row.State, row.FailureCode.String)
	}
}

func TestAFollowUpOnADraftIsBriefedOnItAndKeepsItWhenItCannotRebase(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	dash := w.dashboard()
	req := w.claimed(ada, revise(dash))
	ctx := t.Context()

	w.builds.holds(1)
	w.builds.build.Unsaved, w.builds.build.CarriedFrom = true, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	briefed, err := w.svc.Brief(ctx, req, "")
	if err != nil || briefed.Reason != string(brief.Draft) || briefed.Build == nil {
		t.Fatalf("a brief on a carried draft = %+v, %v", briefed, err)
	}

	w.dashes.set(dash, 2)
	w.builds.rebaseWith(rebaseOut{rebased: false})
	if _, err := w.svc.Brief(ctx, req, ""); !errors.Is(err, tools.ErrRunEnded) {
		t.Fatalf("a draft that cannot rebase = %v", err)
	}
	row := w.row(req)
	if row.State != "failed" || row.FailureCode.String != string(revisions.FailureDraftConflict) || w.builds.discards != 0 || w.builds.build == nil {
		t.Errorf("run = %s %s after %d discards", row.State, row.FailureCode.String, w.builds.discards)
	}
}

func TestAReviseSaveConflictCommitsTheRebasedBuildRestartsOnceThenEnds(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	dash := w.dashboard()
	req := w.claimed(ada, revise(dash))
	conflict := tools.Result{IsError: true, Content: map[string]any{"code": "version_conflict", "latest_version": 2}}

	w.builds.holds(1)
	w.builds.rebaseWith(rebaseOut{onto: 2, rebased: true})
	w.builds.queue(commitOut{commit: dashboards.Commit{Draft: &dashboards.DraftRef{BaseVersion: 2}}})
	if a := w.call(req, "update_panels", conflict); settledOf(a) != settledDrafted || len(a.Notes) != 0 {
		t.Errorf("a conflict on a build that rebases = %+v", a)
	}
	w.builds.holds(1)
	w.builds.rebaseWith(rebaseOut{onto: 2, rebased: true})
	w.builds.queue(commitOut{commit: dashboards.Commit{Proposal: &dashboards.ProposalRef{ID: "pr1"}}})
	if a := w.call(req, "update_panels", conflict); settledOf(a) != settledProposed || len(a.Notes) != 0 {
		t.Errorf("a conflict on a build that rebases into a proposal = %+v", a)
	}

	w.builds.holds(1)
	w.dashes.set(dash, 2)
	w.builds.rebaseWith(rebaseOut{onto: 2, rebased: true})
	w.builds.queue(commitOut{err: &dashboards.ConflictError{Latest: 3}})
	a := w.call(req, "update_panels", conflict)
	if settledOf(a) != settledRestarted || len(a.Notes) != 1 || a.Notes[0] != conflictNote || !strings.Contains(a.Text(), "<note>"+conflictNote+"</note>") {
		t.Errorf("a conflict whose commit conflicts again = %+v", a)
	}
	if state, _ := w.session(req); state.Restarts != 1 || state.ParentVersion != 2 {
		t.Errorf("session = %+v", state)
	}

	w.builds.holds(2)
	w.builds.rebaseWith(rebaseOut{rebased: false})
	ended := w.call(req, "update_panels", tools.Result{IsError: true, Content: map[string]any{"code": "version_conflict", "latest_version": 3}})
	if settledOf(ended) != settledEnded || ended.Meta.Build != nil || len(ended.Notes) != 1 || !strings.HasPrefix(ended.Notes[0], "Stopped: ") {
		t.Errorf("a third conflict = %+v", ended)
	}
	if row := w.row(req); row.FailureCode.String != string(revisions.FailureConflict) {
		t.Errorf("run failure = %s", row.FailureCode.String)
	}
	m := w.messages(req)
	if strings.Count(m, "update_panels:error:") != 4 || !strings.HasSuffix(m, "\n"+stopTool+":error:"+ended.Notes[0]) {
		t.Errorf("steps =\n%s", m)
	}
}

func TestACommitAtFinishSettlesRestartsOrPassesOnItsError(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	dash := w.dashboard()
	ctx := t.Context()
	cancel := func(req revisions.Request) {
		t.Helper()
		if _, err := w.runs.Cancel(ctx, w.id(req), ada); err != nil {
			t.Fatal(err)
		}
		if out := w.finish(req, tools.RunFinish{Outcome: "failed"}); out.State != "canceled" {
			t.Fatalf("cancel = %+v", out)
		}
	}

	req := w.claimed(ada, revise(dash))
	w.builds.holds(1)
	w.dashes.set(dash, 2)
	w.builds.queue(commitOut{err: &dashboards.ConflictError{Latest: 2}}, commitOut{err: &dashboards.ConflictError{Latest: 2}})
	w.builds.rebaseWith(rebaseOut{rebased: false})
	if out := w.finish(req, tools.RunFinish{Outcome: "succeeded", Commit: true}); !out.Restarted || out.State != "running" {
		t.Errorf("a conflicting commit = %+v", out)
	}

	required := &dashboards.ProposalRequiredError{}
	w.builds.queue(commitOut{err: required})
	if _, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded", Commit: true}); !errors.As(err, &required) {
		t.Errorf("a commit that needs a proposal = %v", err)
	}
	broken := errors.New("disk on fire")
	w.builds.queue(commitOut{err: broken})
	if _, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded", Commit: true}); !errors.Is(err, broken) {
		t.Errorf("a broken commit = %v", err)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "run session build store failed"), "run_session_build_failed", "disk on fire")
	w.builds.queue(commitOut{err: dashboards.ErrNotFound})
	if out := w.finish(req, tools.RunFinish{Outcome: "succeeded", Commit: true}); out.State != "failed" || *out.FailureCode != string(revisions.FailureNotFound) {
		t.Errorf("a commit on a deleted dashboard = %+v", out)
	}

	req = w.claimed(ada, revise(dash))
	w.builds.holds(2)
	w.builds.queue(commitOut{err: &dashboards.ConflictError{Latest: 3}}, commitOut{err: &dashboards.ConflictError{Latest: 3}}, commitOut{err: required})
	w.builds.rebaseWith(rebaseOut{onto: 3, rebased: true})
	if _, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded", Commit: true}); !errors.As(err, &required) {
		t.Errorf("a rebased commit that needs a proposal = %v", err)
	}
	w.builds.queue(commitOut{err: &dashboards.ConflictError{Latest: 3}}, commitOut{err: &dashboards.ConflictError{Latest: 3}})
	w.builds.rebaseWith(rebaseOut{err: broken})
	if _, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded", Commit: true}); !errors.Is(err, broken) {
		t.Errorf("a broken rebase = %v", err)
	}
	w.builds.queue(commitOut{err: &dashboards.ConflictError{Latest: 3}}, commitOut{err: &dashboards.ConflictError{Latest: 3}}, commitOut{err: broken})
	w.builds.rebaseWith(rebaseOut{onto: 3, rebased: true})
	if _, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded", Commit: true}); !errors.Is(err, broken) {
		t.Errorf("a broken rebased commit = %v", err)
	}
	if out := w.finish(req, tools.RunFinish{Outcome: "succeeded", Commit: true}); out.State != "failed" || *out.FailureCode != string(revisions.FailureNoToolCall) {
		t.Errorf("a commit with no build = %+v", out)
	}
	cancel(w.claimed(ada, revise(dash)))
}

func TestASaveSettlesTheRunByWhatItSaved(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	dash := w.dashboard()
	ctx := t.Context()

	req := w.claimed(ada, ask("Build"))
	if a := w.call(req, "create_dashboard", tools.Result{Content: map[string]any{"dashboard_id": dash.String(), "version": 1}}); settledOf(a) != settledSaved {
		t.Errorf("a saved dashboard = %+v", a)
	}
	if state, _ := w.session(req); state.Committed != dash.String() || state.Settled.Version != 1 {
		t.Errorf("session = %+v", state)
	}
	var scope tools.WriteScope
	if _, err := w.svc.Call(ctx, req, Call{Name: "get_dashboard"}, func(ctx context.Context) (tools.Result, error) {
		scope = tools.WriteScopeFrom(ctx)
		return tools.Result{}, nil
	}); err != nil || scope.Committed != dash.String() {
		t.Errorf("write scope = %+v, %v", scope, err)
	}
	if out := w.finish(req, tools.RunFinish{Outcome: "succeeded"}); out.State != "failed" {
		t.Errorf("finish = %+v", out)
	}

	req = w.claimed(ada, ask("Build"))
	if a := w.call(req, "create_dashboard", tools.Result{Content: "not an object"}); settledOf(a) != settledEnded {
		t.Errorf("a malformed save = %+v", a)
	}
	if row := w.row(req); row.FailureCode.String != string(revisions.FailureMalformedResult) || row.Error.String != "the create_dashboard tool returned an unreadable result" {
		t.Errorf("run = %s %q", row.FailureCode.String, row.Error.String)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "run session save result is malformed"), string(revisions.FailureMalformedResult))

	req = w.claimed(ada, revise(dash))
	if a := w.call(req, "update_dashboard", tools.Result{IsError: true, Content: map[string]any{"code": "not_found"}}); settledOf(a) != settledEnded {
		t.Errorf("a save on a deleted dashboard = %+v", a)
	}
	if row := w.row(req); row.FailureCode.String != string(revisions.FailureNotFound) {
		t.Errorf("run failure = %s", row.FailureCode.String)
	}

	req = w.claimed(ada, investigate("Why is checkout slow?"))
	if a := w.call(req, "save_answer", tools.Result{Content: map[string]any{"answer_id": "f1"}}); settledOf(a) != settledFinding {
		t.Errorf("a saved finding = %+v", a)
	}
	if out := w.finish(req, tools.RunFinish{Outcome: "succeeded", Commit: true}); out.State != "failed" || *out.FailureCode != string(revisions.FailureNoFinding) {
		t.Errorf("an investigation's commit = %+v", out)
	}
}

func TestASuggestionRunReadsItsBasePanelAndEndsWithTheSuggestedPanel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	dash := w.dashboard()
	ctx := t.Context()
	suggest := func(panel string) revisions.Request {
		t.Helper()
		if _, err := w.runs.SubmitSuggestion(ctx, dash, 1, panel, "Make it red", nil, ada); err != nil {
			t.Fatal(err)
		}
		return w.claim()
	}

	req := suggest("p1")
	run, err := w.svc.Scope(ctx, req)
	if err != nil || run.Mode != tools.ModeSuggest || run.ParentVersion != 1 || run.Base == nil || len(run.Base.Panels) != 1 {
		t.Fatalf("scope = %+v, %v", run, err)
	}
	if got, err := w.svc.Progress(ctx, req); got != nil || err != nil {
		t.Errorf("a suggestion's progress = %+v, %v", got, err)
	}
	panel := `{"id":"p1","type":"stat"}`
	if a := w.call(req, "update_panels", tools.Result{Content: map[string]any{"suggested": true, "panel": map[string]any{"id": "p1", "type": "stat"}}}); settledOf(a) != settledSuggested {
		t.Errorf("a suggested panel = %+v", a)
	}
	out := w.finish(req, tools.RunFinish{Outcome: "succeeded", Commit: true})
	if row := w.row(req); out.State != "succeeded" || !sameJSON(row.Suggestion, panel) {
		t.Errorf("finish = %+v with %s", out, row.Suggestion)
	}

	req = suggest("p1")
	w.dashes.set(dash, 0)
	delete(w.dashes.latest, dash)
	if _, err := w.svc.Scope(ctx, req); !errors.Is(err, tools.ErrRunEnded) {
		t.Errorf("scope of a suggestion on a deleted dashboard = %v", err)
	}
	if row := w.row(req); row.FailureCode.String != string(revisions.FailureNotFound) {
		t.Errorf("run failure = %s", row.FailureCode.String)
	}
}

type runCostLimit float64

func (r runCostLimit) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{AgentRunMaxCostUSD: float64(r)}, nil
}

type unreadSettings struct{}

func (unreadSettings) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{}, errors.New("unread")
}

func TestARunSessionIsNotOpenedWhenItsCostLimitCannotBeRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Settings = unreadSettings{} })
	req := w.claimed(w.user("Ada"), revisions.StartRequest{Prompt: str("Why is checkout slow?"), Kind: str("investigate"), DashboardID: str(w.dashboard().String())})
	if stop, err := w.svc.NoteUsage(t.Context(), req, revisions.Usage{Model: "m1", InputTokens: 2}); stop || err == nil {
		t.Errorf("usage with an unread limit = %v, %v", stop, err)
	}
}

func pricedPerToken(t *testing.T) pricing.Table {
	t.Helper()
	prices, err := pricing.Parse([]byte("models:\n  m1: { input: 1000000, output: 1000000, cache_read: 0, cache_write: 0 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	return prices
}

func TestASessionStoredWithoutACostLimitReadsTheWorkspaceSettingOnceAndKeepsIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Prices, c.Settings = pricedPerToken(t), runCostLimit(5) })
	req := w.claimed(w.user("Ada"), revisions.StartRequest{Prompt: str("Why is checkout slow?"), Kind: str("investigate"), DashboardID: str(w.dashboard().String())})
	if _, err := w.svc.Brief(t.Context(), req, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := w.d.SQLDB(t).ExecContext(t.Context(), `UPDATE runs SET session = session - 'max_run_cost_usd' WHERE id = $1`, w.id(req)); err != nil {
		t.Fatal(err)
	}
	if state, _ := w.session(req); state.MaxRunCostUSD != nil {
		t.Fatalf("stored limit before the first usage = %v", *state.MaxRunCostUSD)
	}
	if stop, err := w.svc.NoteUsage(t.Context(), req, revisions.Usage{Model: "m1", InputTokens: 2}); stop || err != nil {
		t.Fatalf("usage under the limit = %v, %v", stop, err)
	}
	if state, _ := w.session(req); state.MaxRunCostUSD == nil || *state.MaxRunCostUSD != 5 {
		t.Fatalf("stored limit = %v", state.MaxRunCostUSD)
	}
	w.svc.settings = runCostLimit(100)
	if stop, err := w.svc.NoteUsage(t.Context(), req, revisions.Usage{Model: "m1", InputTokens: 5}); !stop || err != nil {
		t.Errorf("usage past the first-read limit = %v, %v", stop, err)
	}
}

func TestAStoredLimitOfZeroMeansNoLimitAndIsNotReplacedByALaterSetting(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Prices, c.Settings = pricedPerToken(t), runCostLimit(0) })
	req := w.claimed(w.user("Ada"), revisions.StartRequest{Prompt: str("Why is checkout slow?"), Kind: str("investigate"), DashboardID: str(w.dashboard().String())})
	if _, err := w.svc.Brief(t.Context(), req, ""); err != nil {
		t.Fatal(err)
	}
	if state, _ := w.session(req); state.MaxRunCostUSD == nil || *state.MaxRunCostUSD != 0 {
		t.Fatalf("stored limit = %v", state.MaxRunCostUSD)
	}
	w.svc.settings = runCostLimit(5)
	if stop, err := w.svc.NoteUsage(t.Context(), req, revisions.Usage{Model: "m1", InputTokens: 50}); stop || err != nil {
		t.Errorf("usage under a stored limit of zero = %v, %v", stop, err)
	}
}

func TestTheAgentsReportsKeepItsStateTaskStepsAndUsageUntilTheCostLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Prices, c.Settings = pricedPerToken(t), runCostLimit(5) })
	ada := w.user("Ada")
	dash := w.dashboard()
	ctx := t.Context()
	req := w.claimed(ada, revisions.StartRequest{Prompt: str("Why is checkout slow?"), Kind: str("investigate"), DashboardID: str(dash.String())})

	task := route.Task("narrow")
	err := w.svc.NoteAgent(ctx, req, tools.AgentReport{
		State: &tools.AgentState{Session: []byte(`{"turn":3}`), Carry: []byte(` null `)},
		Task:  &task,
		Steps: []tools.ReportedStep{
			{Phase: "query", Tool: "", Status: "ok", Message: " Checked latency ", Budget: &tools.StepBudget{From: 1, To: 4, Ceiling: 10, Hypotheses: []string{"h1", " "}}},
			{Phase: "query", Tool: "x", Status: "ok", Message: "\x00 "},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	steps := w.steps(req)
	if len(steps) != 1 || steps[0].Tool != stopTool || steps[0].Message != "Checked latency" || steps[0].Budget == nil || len(steps[0].Budget.Hypotheses) != 1 {
		t.Errorf("steps = %+v", steps)
	}
	answer, err := w.svc.Brief(ctx, req, "")
	if err != nil || answer.AgentState == nil || !sameJSON(answer.AgentState.Session, `{"turn":3}`) || !isNull(answer.AgentState.Carry) {
		t.Errorf("brief = %+v, %v", answer.AgentState, err)
	}
	if run, err := w.svc.Scope(ctx, req); err != nil || run.Task != task {
		t.Errorf("scope task = %+v, %v", run.Task, err)
	}

	if stop, err := w.svc.NoteUsage(ctx, req, revisions.Usage{Model: "m1", InputTokens: 2}); stop || err != nil {
		t.Errorf("usage under the limit = %v, %v", stop, err)
	}
	if state, _ := w.session(req); state.Live == nil || state.Live.CostUSD == nil || *state.Live.CostUSD != 2 {
		t.Errorf("live usage = %+v", state.Live)
	}
	if stop, err := w.svc.NoteUsage(ctx, req, revisions.Usage{Model: "m1", InputTokens: 5}); !stop || err != nil {
		t.Errorf("usage at the limit = %v, %v", stop, err)
	}
	row := w.row(req)
	if row.State != "failed" || row.FailureCode.String != string(revisions.FailureBudgetExhausted) {
		t.Errorf("run = %s %s", row.State, row.FailureCode.String)
	}
	if !strings.Contains(string(row.RunUsage), `"cost_usd": 5`) {
		t.Errorf("run usage = %s", row.RunUsage)
	}
}

func TestACallRecordsItsStepHonoursHintsAndMarksAdminOnlyReads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	req := w.claimed(ada, investigate("Why?"))
	ctx := datasource.WithAccess(t.Context(), datasource.Access{By: ada})

	swept, err := w.svc.Call(ctx, req, Call{Name: "query_range", Hints: &Hints{Sweep: true}}, func(context.Context) (tools.Result, error) {
		return tools.Result{Content: map[string]any{"rows": 1}}, nil
	})
	if err != nil || swept.IsError || string(swept.Content) != `{"rows":1}` {
		t.Errorf("a sweep = %+v, %v", swept, err)
	}
	broken := errors.New("boom")
	if _, err := w.svc.Call(ctx, req, Call{Name: "query_range", Hints: &Hints{Sweep: true}}, func(context.Context) (tools.Result, error) { return tools.Result{}, broken }); !errors.Is(err, broken) {
		t.Errorf("a failed sweep = %v", err)
	}
	if a, err := w.svc.Call(ctx, req, Call{Name: "query_range"}, func(context.Context) (tools.Result, error) { return tools.Result{}, broken }); !errors.Is(err, broken) || a.Content != nil {
		t.Errorf("a failed call = %+v, %v", a, err)
	}
	if _, err := w.svc.Call(ctx, req, Call{Name: "query_range"}, func(context.Context) (tools.Result, error) { return tools.Result{Content: func() {}}, nil }); err == nil {
		t.Errorf("an unencodable result passed")
	}
	turn := &Turn{ID: "t1", Usage: &revisions.Usage{Model: "m1", ModelCalls: 2}}
	read, err := w.svc.Call(ctx, req, Call{Name: "query_range", Turn: turn, Hints: &Hints{Step: " Read the error rate "}}, func(ctx context.Context) (tools.Result, error) {
		datasource.NoteRead(ctx, datasource.AudienceAdmins)
		return tools.Result{Content: map[string]any{"rows": 2}, Source: "ch", Refusal: tools.RefusalOnePanel, Unchecked: "u", Discovered: &tools.Discovery{Datasource: "ch"}, Edits: tools.Edits{Settings: true}}, nil
	})
	if err != nil || read.Meta.Call == nil || read.Meta.Call.Refusal == nil || read.Meta.Call.Unchecked == nil || read.Meta.Call.Discovered == nil || read.Meta.Call.Edits == nil {
		t.Errorf("a read = %+v, %v", read, err)
	}
	refused := w.call(req, "query_range", tools.Result{IsError: true, Content: map[string]any{"code": "query_timeout", "message": "slow"}})
	if !refused.IsError {
		t.Errorf("a refused call = %+v", refused)
	}
	ledger := []revisions.Hypothesis{{ID: "h1", Text: "the cache", Status: "open"}}
	w.call(req, "note_hypotheses", tools.Result{Content: map[string]any{}, Ledger: ledger})
	w.call(req, "note_hypotheses", tools.Result{Content: map[string]any{}, Ledger: ledger, AllTools: true})

	row := w.row(req)
	if !row.ReadRestricted {
		t.Errorf("an Admin-only read did not mark the run")
	}
	var got []string
	for _, s := range w.steps(req) {
		got = append(got, s.Tool+"|"+s.Status+"|"+s.Code+"|"+s.Message+"|"+s.Source)
	}
	want := []string{
		"query_range|error||internal error|",
		"query_range|error||internal error|",
		"query_range|ok||Read the error rate|ch",
		"query_range|error|query_timeout|query_range|",
		"note_hypotheses|ok||note_hypotheses|",
		"note_hypotheses|ok||" + stepLedgerUnchanged + "|",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("steps =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	state, _ := w.session(req)
	if state.Counts.ToolCalls != 6 || state.Usage.ModelCalls != 2 || !state.AllTools || len(state.Ledger) != 1 {
		t.Errorf("session = %+v", state)
	}
	if run, err := w.svc.Scope(ctx, req); err != nil || !run.AllTools {
		t.Errorf("scope = %+v, %v", run, err)
	}
}

func TestAStaleAttemptIsToldItsRunEndedWithoutTouchingTheNewHolder(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	req := w.claimed(ada, ask("Build"))
	ctx := t.Context()

	var current revisions.Request
	a, err := w.svc.Call(ctx, req, Call{Name: "create_folder"}, func(context.Context) (tools.Result, error) {
		if err := w.runs.Release(ctx, w.row(req)); err != nil {
			t.Fatal(err)
		}
		current = w.claim()
		return tools.Result{Content: map[string]any{"id": "f1"}}, nil
	})
	if err != nil || settledOf(a) != settledEnded || string(a.Content) != `{"id":"f1"}` || a.Meta.Call == nil {
		t.Errorf("a call that outlived its attempt = %+v, %v", a, err)
	}
	if current.Attempt != req.Attempt || current.ClaimEpoch != req.ClaimEpoch+1 {
		t.Fatalf("reclaimed attempt %d epoch %d", current.Attempt, current.ClaimEpoch)
	}
	if _, err := w.svc.Brief(ctx, req, ""); !errors.Is(err, tools.ErrRunEnded) {
		t.Errorf("a stale brief = %v", err)
	}
	if stop, err := w.svc.NoteUsage(ctx, req, revisions.Usage{}); !stop || err != nil {
		t.Errorf("stale usage = %v, %v", stop, err)
	}
	if _, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded"}); !errors.Is(err, claims.ErrNotYourRun) {
		t.Errorf("a stale finish = %v", err)
	}
	if run, err := w.svc.Scope(ctx, current); err != nil || run.Mode != tools.ModeCreate {
		t.Errorf("the new holder's scope = %+v, %v", run, err)
	}
	if state, ok := w.session(current); !ok || state.Counts.ToolCalls != 1 {
		t.Errorf("the new holder's session = %+v, %v", state, ok)
	}
	if row := w.row(current); row.State != "running" {
		t.Errorf("run = %s", row.State)
	}
}

func TestAFinishThatLosesItsLeaseAnswersTheSettledRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	req := w.claimed(ada, ask("Build"))
	ctx := t.Context()
	w.d.Exec(t, `UPDATE runs SET lease_until = now() - interval '1 second' WHERE id = $1`, w.id(req))
	if _, err := w.runs.Cancel(ctx, w.id(req), ada); err != nil {
		t.Fatal(err)
	}
	out, err := w.svc.Finish(ctx, req, tools.RunFinish{Outcome: "succeeded"})
	if err != nil || out.State != "canceled" {
		t.Errorf("finish after a cancel settled the run = %+v, %v", out, err)
	}
}

func TestAContinuedInvestigationStartsFromTheStoppedRunsAgentStateAndLedger(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	ctx := t.Context()
	req := w.claimed(ada, investigate("Why is checkout slow?"))
	carry := []byte(`{"read":["p1"]}`)
	if err := w.svc.NoteAgent(ctx, req, tools.AgentReport{State: &tools.AgentState{Session: []byte(`{"turn":9}`), Carry: carry}}); err != nil {
		t.Fatal(err)
	}
	w.call(req, "react", tools.Result{Content: map[string]any{}, Reacted: true})
	w.d.Exec(t, `UPDATE runs SET lease_until = now() - interval '1 second' WHERE id = $1`, w.id(req))
	if err := w.runs.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	again := w.claim()
	if again.ID != req.ID || again.Attempt != req.Attempt+1 {
		t.Fatalf("the requeued run = attempt %d of %s", again.Attempt, again.ID)
	}
	answer, err := w.svc.Brief(ctx, again, "")
	if err != nil || answer.AgentState == nil || !sameJSON(answer.AgentState.Carry, string(carry)) || !isNull(answer.AgentState.Session) {
		t.Fatalf("the next attempt's brief = %+v, %v", answer.AgentState, err)
	}
	if state, _ := w.session(again); state.Reactions != 1 {
		t.Errorf("the next attempt's reactions = %d, want the 1 of the last", state.Reactions)
	}
	var older int
	if err := w.d.SQLDB(t).QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE id = $1 AND (session ->> 'attempt')::integer < $2`, w.id(again), again.Attempt).Scan(&older); err != nil || older != 0 {
		t.Errorf("older sessions = %d, %v", older, err)
	}

	w.call(again, "note_hypotheses", tools.Result{Content: map[string]any{}, Ledger: []revisions.Hypothesis{{ID: "h1", Text: "cache", Status: "open"}}})

	if _, err := w.runs.End(ctx, w.row(again), revisions.Ending{Failure: revisions.FailureCallCeiling, Message: "out of calls"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.runs.ContinueWith(ctx, w.id(again), ada, "", 2); err != nil {
		t.Fatal(err)
	}
	next := w.claim()
	if !next.Continues || next.Attempt != 1 {
		t.Fatalf("successor = %+v", next)
	}
	seeded, err := w.svc.Brief(ctx, next, "")
	if err != nil || seeded.AgentState == nil || !seeded.AgentState.Continued || !sameJSON(seeded.AgentState.Carry, string(carry)) {
		t.Fatalf("the successor's brief = %+v %+v, %v", seeded, seeded.AgentState, err)
	}
	if state, _ := w.session(next); len(state.Ledger) != 1 || state.Ledger[0].ID != "h1" {
		t.Errorf("seeded ledger = %+v", state.Ledger)
	}
	if err := w.svc.NoteAgent(ctx, next, tools.AgentReport{State: &tools.AgentState{Carry: carry, Continued: true}}); err != nil {
		t.Fatal(err)
	}
	if state, _ := w.session(next); state.Agent == nil || state.Agent.Continued {
		t.Errorf("the next report kept the continued mark: %+v", state.Agent)
	}
}

func TestAContinueSeedsFromARunThatEndedThroughFinish(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	ctx := t.Context()
	req := w.claimed(ada, investigate("Why is checkout slow?"))
	carry := []byte(`{"read":["p1"]}`)
	if err := w.svc.NoteAgent(ctx, req, tools.AgentReport{State: &tools.AgentState{Carry: carry}}); err != nil {
		t.Fatal(err)
	}
	w.call(req, "note_hypotheses", tools.Result{Content: map[string]any{}, Ledger: []revisions.Hypothesis{{ID: "h1", Text: "cache", Status: "open"}}})
	w.finish(req, tools.RunFinish{Outcome: outcomeFailed, FailureCode: string(revisions.FailureCallCeiling)})
	if a := w.call(req, "list_dashboards", tools.Result{Content: map[string]any{}}); settledOf(a) != settledEnded {
		t.Errorf("a call after the finish = %+v", a)
	}
	if again := w.finish(req, tools.RunFinish{Outcome: outcomeDone}); again.State != "failed" {
		t.Errorf("a second finish = %+v", again)
	}

	if _, err := w.runs.ContinueWith(ctx, w.id(req), ada, "", 2); err != nil {
		t.Fatal(err)
	}
	next := w.claim()
	seeded, err := w.svc.Brief(ctx, next, "")
	if err != nil || seeded.AgentState == nil || !seeded.AgentState.Continued || !sameJSON(seeded.AgentState.Carry, string(carry)) {
		t.Fatalf("the successor's brief = %+v, %v", seeded.AgentState, err)
	}
	if state, _ := w.session(next); len(state.Ledger) != 1 || state.Ledger[0].ID != "h1" {
		t.Errorf("seeded ledger = %+v", state.Ledger)
	}
}

func TestAnExistingCheckIsKeptForTheRunAndOnlyASuccessCounts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.claimed(w.user("Ada"), ask("Build"))
	if run, err := w.svc.Scope(t.Context(), req); err != nil || run.ExistingChecked || run.BuildNew {
		t.Fatalf("a new run's scope = %+v, %v", run, err)
	}
	w.call(req, "find_existing", tools.Result{IsError: true, Content: map[string]any{"code": "invalid_request"}, Existing: &tools.ExistingCheck{}})
	if state, _ := w.session(req); state.ExistingChecked {
		t.Fatal("a refused check counted")
	}
	matches := []tools.ExistingMatch{{Kind: "dashboard", ID: "d1", Grade: "same"}}
	w.call(req, "find_existing", tools.Result{Content: map[string]any{}, Existing: &tools.ExistingCheck{Matches: matches}})
	run, err := w.svc.Scope(t.Context(), req)
	if err != nil || !run.ExistingChecked || len(run.Existing) != 1 || !reflect.DeepEqual(run.Existing, matches) {
		t.Errorf("scope = %+v, %v", run, err)
	}
	more := []tools.ExistingMatch{{Kind: "dashboard", ID: "d1", Grade: "related"}, {Kind: "observation", ID: "o1", Grade: "related"}}
	w.call(req, "find_existing", tools.Result{Content: map[string]any{}, Existing: &tools.ExistingCheck{Matches: more}})
	w.call(req, "find_existing", tools.Result{Content: map[string]any{}, Existing: &tools.ExistingCheck{}})
	if run, _ := w.svc.Scope(t.Context(), req); !run.ExistingChecked || !reflect.DeepEqual(run.Existing, more) {
		t.Errorf("each check adds to what the run may cite, newest grade wins: %+v", run.Existing)
	}
}

func TestACheckThatFailsForAReasonOfItsOwnStopsHoldingBackTheBuild(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		content map[string]any
		held    bool
		step    string
	}{
		"bad input":        {map[string]any{"code": "invalid_request", "message": "ask is required"}, true, ""},
		"a refused role":   {map[string]any{"code": "forbidden_role", "message": "the role cannot do this"}, false, stepCheckLapsed + "the role cannot do this"},
		"a failed handler": {map[string]any{"code": "tool_failed", "message": "find_existing failed: pq: broken"}, false, stepCheckLapsed + "the check could not run"},
	} {
		w := newWorld(t, nil)
		req := w.claimed(w.user("Ada"), ask("Build"))
		w.call(req, "find_existing", tools.Result{IsError: true, Content: tc.content})
		state, _ := w.session(req)
		if state.ExistingChecked == tc.held {
			t.Errorf("%s: checked = %v", name, state.ExistingChecked)
		}
		if got := strings.Contains(w.messages(req), stepCheckLapsed); got == tc.held || (tc.step != "" && !strings.Contains(w.messages(req), tc.step)) {
			t.Errorf("%s: steps = %s", name, w.messages(req))
		}
	}
}

func TestARunThatChoseToBuildNewRecordsTheSkipOnceAtItsFirstCreate(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.claimed(w.user("Ada"), ask("Build"))
	req.BuildNew = true

	w.call(req, "create_observation", tools.Result{IsError: true, Content: map[string]any{"code": "invalid_request"}})
	w.call(req, "create_observation", tools.Result{Content: map[string]any{}, Created: []string{"o1"}})
	w.call(req, "create_observation", tools.Result{Content: map[string]any{}, Created: []string{"o2"}})
	skips := 0
	for _, s := range w.steps(req) {
		if s.Message == stepBuiltWithoutCheck {
			skips++
		}
	}
	if skips != 1 {
		t.Errorf("recorded the skip %d times: %s", skips, w.messages(req))
	}

	checked := w.claimed(w.user("Bo"), ask("Build another"))
	checked.BuildNew = true
	w.call(checked, "find_existing", tools.Result{Content: map[string]any{}, Existing: &tools.ExistingCheck{}})
	w.call(checked, "create_observation", tools.Result{Content: map[string]any{}, Created: []string{"o3"}})
	if strings.Contains(w.messages(checked), stepBuiltWithoutCheck) {
		t.Errorf("a run that checked recorded a skip: %s", w.messages(checked))
	}
}

func TestARunReservesEachReactionAndRefusesTheEleventh(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.claimed(w.user("Ada"), investigate("Why is checkout slow?"))
	w.call(req, "react", tools.Result{Content: map[string]any{}, Reacted: true})
	w.call(req, "react", tools.Result{Content: map[string]any{}, Reacted: true, IsError: true})
	w.call(req, "react", tools.Result{Content: map[string]any{}})
	w.call(req, "unreact", tools.Result{Content: map[string]any{}})
	state, ok := w.session(req)
	if !ok || state.Reactions != 1 || state.Wrote {
		t.Fatalf("session = reactions %d, wrote %v, %v", state.Reactions, state.Wrote, ok)
	}
	for range tools.MaxRunReactions - 1 {
		w.call(req, "react", tools.Result{Content: map[string]any{}, Reacted: true})
	}
	dispatched := false
	over, err := w.svc.Call(t.Context(), req, Call{Name: "react"}, func(context.Context) (tools.Result, error) {
		dispatched = true
		return tools.Result{Content: map[string]any{}, Reacted: true}, nil
	})
	if err != nil || !over.IsError || dispatched || !strings.Contains(string(over.Content), "reaction_limit") {
		t.Errorf("the eleventh = %s, dispatched %v, %v", over.Content, dispatched, err)
	}
	if state, _ := w.session(req); state.Reactions != tools.MaxRunReactions {
		t.Errorf("reactions = %d", state.Reactions)
	}
}

func TestACallsStepKeepsItsMaskedInputAndOutputUnlessTheToolCarriesOutsideCredentials(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	req := w.claimed(ada, investigate("Why?"))
	ctx := t.Context()
	call := func(name, input string, res tools.Result, err error) {
		t.Helper()
		_, _ = w.svc.Call(ctx, req, Call{Name: name, Input: json.RawMessage(input)}, func(context.Context) (tools.Result, error) { return res, err })
	}
	call("query_range", `{"query":"checkout_latency", "headers":{"Authorization":"Bearer abc"}}`, tools.Result{Content: map[string]any{"rows": 2, "note": "<b>"}}, nil)
	call("query_range", `{"query":"down"}`, tools.Result{IsError: true, Content: map[string]any{"code": "query_timeout"}}, nil)
	call("query_range", `{"query":"boom"}`, tools.Result{}, errors.New("boom"))
	call("call_mcp_tool", `{"source":"code","arguments":{"pat":"ghp_x"}}`, tools.Result{Content: map[string]any{"text": "secret repo"}}, nil)
	call("call_mcp_tool", `{"source":"code","arguments":{"pat":"ghp_x"}}`, tools.Result{Content: map[string]any{"text": "secret repo"}, MaskedInput: json.RawMessage(`{"arguments":{"token":"[secret]"},"source":"code"}`)}, nil)
	call("import_grafana_dashboard", `{"json":"{}"}`, tools.Result{Content: map[string]any{"dashboard_id": "d1"}}, nil)

	steps, err := w.row(req).StepsWithCalls(ctx, w.d.Queries())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range steps {
		got = append(got, s.Tool+"|"+s.Input+"|"+s.Output)
	}
	want := []string{
		`query_range|{"query":"checkout_latency","headers":{"Authorization":"***"}}|{"note":"<b>","rows":2}`,
		`query_range|{"query":"down"}|{"code":"query_timeout"}`,
		`query_range|{"query":"boom"}|`,
		`call_mcp_tool||`,
		`call_mcp_tool|{"arguments":{"token":"[secret]"},"source":"code"}|`,
		`import_grafana_dashboard||`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("steps =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, s := range w.steps(req) {
		if s.StepCall != (revisions.StepCall{}) {
			t.Errorf("a plain step read keeps the call of %s", s.Tool)
		}
	}
	w.logs.AssertAbsent(t, "Bearer", "checkout_latency", "rows", "ghp_x", "secret repo")
}

func TestAStepKeepsTheCodeRunItCameFromOnlyWhenItIsACanonicalUUID(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	req := w.claimed(ada, investigate("Why?"))
	ctx := t.Context()
	program := "0b5c8a52-3f1e-4c7a-9d2b-6e8f1a2b3c4d"
	call := func(codeRun string, res tools.Result, err error) {
		t.Helper()
		_, _ = w.svc.Call(ctx, req, Call{Name: "query_range", Input: json.RawMessage(`{}`), CodeRun: codeRun}, func(context.Context) (tools.Result, error) { return res, err })
	}
	ok := tools.Result{Content: map[string]any{"rows": 1}}
	call(program, ok, nil)
	call(program, tools.Result{IsError: true, Content: map[string]any{"code": "query_timeout"}}, nil)
	call(program, tools.Result{}, errors.New("boom"))
	call("", ok, nil)
	for _, refused := range []string{
		strings.ToUpper(program),
		"{" + program + "}",
		"urn:uuid:" + program,
		strings.ReplaceAll(program, "-", ""),
		program + " ",
		"not-a-uuid",
		"<script>",
	} {
		call(refused, ok, nil)
	}

	var got []string
	for _, s := range w.steps(req) {
		got = append(got, s.CodeRun)
	}
	want := []string{program, program, program, "", "", "", "", "", "", "", ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("code runs = %q, want %q", got, want)
	}
	w.logs.AssertAbsent(t, program)
}
