package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) changeKind(req revisions.Request, kind string) error {
	w.t.Helper()
	return w.runs.ChangeKind(w.t.Context(), req.RequestedBy, w.id(req), req.ClaimEpoch, kind, revisions.ThreadOpener{})
}

func open(prompt string) revisions.StartRequest {
	kind := revisions.KindAuto
	return revisions.StartRequest{Prompt: &prompt, Kind: &kind}
}

func aboutDashboard(prompt, dashboard string) revisions.StartRequest {
	req := open(prompt)
	req.DashboardID = &dashboard
	return req
}

func TestAQuestionThatBecomesAnInvestigationStartsAgainAsOneAndKeepsWhatItSpent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	first := w.claimed(w.user("Ada"), open("Why did checkout errors rise?"))
	if got := first.KindChanges(); !slices.Equal(got, []string{revisions.KindInvestigate, revisions.KindBuild}) {
		t.Fatalf("a question from Home may change to %v", got)
	}
	if _, err := w.svc.NoteUsage(t.Context(), first, revisions.Usage{Provider: "anthropic", Model: "haiku", InputTokens: 100, OutputTokens: 10, ModelCalls: 1}); err != nil {
		t.Fatal(err)
	}
	answer, err := w.svc.Call(t.Context(), first, Call{Name: revisions.ChangeKindTool}, func(context.Context) (tools.Result, error) {
		return tools.Result{}, w.changeKind(first, revisions.KindInvestigate)
	})
	if err != nil || answer.Meta.Settled == nil || *answer.Meta.Settled != settledEnded {
		t.Fatalf("the call that changed the kind = %+v, %v; want the attempt told that it ended", answer, err)
	}
	if row := w.row(first); row.State != "queued" || row.RunKind != "investigate" || row.Input.KindOpen || row.ThreadID != row.MessageID {
		t.Fatalf("the changed run is %s, kind %s, open %v", row.State, row.RunKind, row.Input.KindOpen)
	}

	second := w.claim()
	if second.ID != first.ID || !second.Investigation || second.Attempt != first.Attempt || second.ClaimEpoch <= first.ClaimEpoch || len(second.KindChanges()) != 0 {
		t.Fatalf("the run came back as %+v", second)
	}
	if _, err := w.svc.NoteUsage(t.Context(), second, revisions.Usage{Provider: "anthropic", Model: "haiku", InputTokens: 50, OutputTokens: 5, ModelCalls: 2}); err != nil {
		t.Fatal(err)
	}
	state, _ := w.session(second)
	if state.Mode != tools.ModeInvestigate || state.Live == nil || state.Live.InputTokens != 150 || state.Live.OutputTokens != 15 || state.Live.ModelCalls != 3 {
		t.Errorf("the second session is %s with usage %+v", state.Mode, state.Live)
	}
	if steps := w.messages(second); strings.Count(steps, "change_kind:ok:Changed to an investigation") != 1 {
		t.Errorf("steps = %q", steps)
	}
	if err := w.changeKind(second, revisions.KindInvestigate); !errors.Is(err, revisions.ErrKindSettled) {
		t.Errorf("changing the kind twice = %v", err)
	}
}

func TestAQuestionAboutADashboardBecomesAReviseOfItsLatestVersion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	dashboard := w.dashboard()
	first := w.claimed(w.user("Ada"), aboutDashboard("Add a p99 panel", dashboard.String()))
	if got := first.KindChanges(); !slices.Equal(got, []string{revisions.KindInvestigate, revisions.KindRevise}) {
		t.Fatalf("a question about a dashboard may change to %v", got)
	}
	if err := w.changeKind(first, revisions.KindRevise); err != nil {
		t.Fatal(err)
	}
	second := w.claim()
	if second.ID != first.ID || second.Intent != revisions.IntentApply || second.Source != revisions.SourcePrompt || second.BaseVersion != 1 || second.From != nil {
		t.Errorf("the run came back as %+v", second)
	}
	if second.Prompt != "Add a p99 panel" {
		t.Errorf("the changed run's prompt is %q", second.Prompt)
	}
}

func TestOnlyAnOpenQuestionMayChangeItsKind(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada, dashboard := w.user("Ada"), w.dashboard().String()
	kinded := func(kind string) revisions.StartRequest {
		req := aboutDashboard("Errors?", dashboard)
		req.Kind = &kind
		return req
	}
	buildNew := open("Checkout overview")
	yes := true
	buildNew.BuildNew = &yes
	for name, req := range map[string]revisions.StartRequest{
		"no kind":                 ask("Errors?"),
		"an explicit ask":         kinded(revisions.KindAsk),
		"an explicit search":      kinded(revisions.KindSearch),
		"an explicit investigate": kinded(revisions.KindInvestigate),
		"a build_new request":     buildNew,
	} {
		run := w.claimed(ada, req)
		if got := run.KindChanges(); len(got) != 0 {
			t.Errorf("%s may change to %v", name, got)
		}
		if name == "a build_new request" {
			continue
		}
		if err := w.changeKind(run, revisions.KindInvestigate); !errors.Is(err, revisions.ErrKindSettled) {
			t.Errorf("changing the kind of %s = %v", name, err)
		}
	}
}

func TestARunKeepsItsKindOnceItSavedSomethingOrLostItsClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	wrote := w.claimed(ada, open("Start an observation"))
	w.d.Exec(t, `UPDATE runs SET session = '{"attempt": 1, "wrote": true}' WHERE id = $1`, wrote.ID)
	if err := w.changeKind(wrote, revisions.KindInvestigate); !errors.Is(err, revisions.ErrKindSettled) {
		t.Errorf("changing the kind after a write = %v", err)
	}
	stale := w.claimed(ada, open("Why is search slow?"))
	stale.ClaimEpoch--
	if err := w.changeKind(stale, revisions.KindInvestigate); !errors.Is(err, revisions.ErrKindSettled) {
		t.Errorf("changing the kind from a stale claim = %v", err)
	}
}

func TestAChangeOfKindChecksTheRequestersOwnAccess(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	dashboard := w.dashboard()
	run := w.claimed(w.user("Ada"), aboutDashboard("Add a p99 panel", dashboard.String()))
	run.RequestedBy.Role = auth.RoleViewer
	if err := w.changeKind(run, revisions.KindRevise); !errors.Is(err, revisions.ErrForbidden) {
		t.Errorf("a revise for someone who may only view = %v", err)
	}
	if row := w.row(run); row.State != "running" || row.RunKind != "ask" {
		t.Errorf("after a refusal the run is %s, kind %s", row.State, row.RunKind)
	}
}

func TestARunThatEndsBeforeItsNewKindStartsKeepsWhatItSpent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	changed := func(prompt string) revisions.Request {
		run := w.claimed(ada, open(prompt))
		if _, err := w.svc.NoteUsage(t.Context(), run, revisions.Usage{Provider: "anthropic", Model: "haiku", InputTokens: 100, OutputTokens: 10, ModelCalls: 1}); err != nil {
			t.Fatal(err)
		}
		if err := w.changeKind(run, revisions.KindInvestigate); err != nil {
			t.Fatal(err)
		}
		return run
	}
	spent := func(run revisions.Request, how string) {
		t.Helper()
		row := w.row(run)
		var usage revisions.Usage
		if err := json.Unmarshal(row.RunUsage, &usage); err != nil || usage.InputTokens != 100 || usage.ModelCalls != 1 {
			t.Errorf("a run %s is %s with usage %s, %v", how, row.State, row.RunUsage, err)
		}
	}

	canceled := changed("Why did checkout errors rise?")
	if _, err := w.runs.Cancel(t.Context(), w.id(canceled), ada); err != nil {
		t.Fatal(err)
	}
	spent(canceled, "canceled while it waits")

	failed := changed("Why is search slow?")
	w.claim()
	if _, err := w.runs.End(t.Context(), w.row(failed), revisions.Ending{Failure: revisions.FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	spent(failed, "failed before its session")
}

func TestARunWithAWriteInFlightOrLostWithItsWorkerKeepsItsKind(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := w.claimed(w.user("Ada"), open("Start an observation"))
	if _, err := w.svc.Call(t.Context(), run, Call{Name: "create_observation"}, func(context.Context) (tools.Result, error) {
		if err := w.changeKind(run, revisions.KindInvestigate); !errors.Is(err, revisions.ErrKindSettled) {
			t.Errorf("changing the kind while a write runs = %v", err)
		}
		return tools.Result{IsError: true, Content: map[string]string{"code": "invalid_input"}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if state, _ := w.session(run); state.Writing != 0 || state.Wrote {
		t.Errorf("after a refused write the session has %d in flight, wrote %v", state.Writing, state.Wrote)
	}

	w.d.Exec(t, `UPDATE runs SET session = session || '{"writing": 1}', lease_until = now() - interval '1 minute' WHERE id = $1`, run.ID)
	again := w.claim()
	if again.ID != run.ID || again.Attempt != run.Attempt+1 {
		t.Fatalf("the run came back as %+v", again)
	}
	if _, err := w.svc.NoteUsage(t.Context(), again, revisions.Usage{ModelCalls: 1}); err != nil {
		t.Fatal(err)
	}
	if err := w.changeKind(again, revisions.KindInvestigate); !errors.Is(err, revisions.ErrKindSettled) {
		t.Errorf("changing the kind after a write the last attempt may have made = %v", err)
	}
}

func TestTheDailySpendCountsWhatAChangedRunSpentWhileItWaits(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := w.claimed(w.user("Ada"), open("Why did checkout errors rise?"))
	spent := func(when string, want float64) {
		t.Helper()
		got, err := w.d.DB.Queries().BuiltinSpendSince(t.Context(), pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true})
		if err != nil || got != want {
			t.Errorf("%s the day's spend is %v, %v; want %v", when, got, err, want)
		}
	}
	cost, more := 0.5, 0.25
	if _, err := w.svc.NoteUsage(t.Context(), run, revisions.Usage{ModelCalls: 1, CostUSD: &cost}); err != nil {
		t.Fatal(err)
	}
	spent("before the change", 0.5)
	if err := w.changeKind(run, revisions.KindInvestigate); err != nil {
		t.Fatal(err)
	}
	spent("while the run waits", 0.5)
	second := w.claim()
	spent("once it is claimed", 0.5)
	if _, err := w.svc.NoteUsage(t.Context(), second, revisions.Usage{ModelCalls: 1, CostUSD: &more}); err != nil {
		t.Fatal(err)
	}
	spent("as an investigation", 0.75)
}

func TestAQuestionAboutADashboardThatBecomesAReviseBuildsOnTheRequestersDraft(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada, dashboard := w.user("Ada"), w.dashboard()
	var earlier pgtype.UUID
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO runs (workspace_id, kind, intent, dashboard_id, input, base_version, state, origin, requested_by_kind, requested_by_id, requested_by_name)
VALUES ('00000000-0000-0000-0000-000000000001', 'revise', 'apply', $1, '{"prompt": "add a sum"}', 1, 'succeeded', 'user', 'user', $2, 'Ada') RETURNING id`, dashboard, ada.ID).Scan(&earlier); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `INSERT INTO run_drafts (workspace_id, run_id, kind, dashboard_id, base_version, body) VALUES ('00000000-0000-0000-0000-000000000001', $1::uuid, 'build', $2::uuid, 1, '{"spec":{"specVersion":"0","title":"Shop","time":{"from":"now-1h","to":"now"}},"summary":"x","saves":1,"unsaved":true}')`, earlier, dashboard)
	first := w.claimed(ada, aboutDashboard("And a max", dashboard.String()))
	if err := w.changeKind(first, revisions.KindRevise); err != nil {
		t.Fatal(err)
	}
	second := w.claim()
	var holder, carried, carriedTo string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT b.run_id::text, coalesce(b.body ->> 'carried_from', ''), coalesce(r.draft_carried_to::text, '') FROM run_drafts b, runs r WHERE b.dashboard_id = $1 AND r.id = $2`, dashboard, earlier).Scan(&holder, &carried, &carriedTo); err != nil {
		t.Fatal(err)
	}
	if holder != second.ID || carried != earlier.String() || carriedTo != second.ID {
		t.Errorf("the draft is held by %s carried from %q, the earlier run carried it to %q; want %s from %s", holder, carried, carriedTo, second.ID, earlier)
	}
}
