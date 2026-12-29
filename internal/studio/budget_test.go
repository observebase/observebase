package studio

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/revisions"
)

func dollars(usd float64) pgtype.Float8 { return float(&usd) }

func TestBudgetMovesFollowSpendAndCap(t *testing.T) {
	for _, c := range []struct {
		name  string
		state State
		spent float64
		cap   pgtype.Float8
		want  Action
		moves bool
	}{
		{"active under the cap stays", StateActive, 9.99, dollars(10), "", false},
		{"active at the cap pauses", StateActive, 10, dollars(10), ActionBudgetPause, true},
		{"active over the cap pauses", StateActive, 12, dollars(10), ActionBudgetPause, true},
		{"budget paused still at the cap stays", StatePausedBudget, 10, dollars(10), "", false},
		{"budget paused under a raised cap resumes", StatePausedBudget, 10, dollars(11), ActionBudgetResume, true},
		{"budget paused in a new month resumes", StatePausedBudget, 0, dollars(10), ActionBudgetResume, true},
		{"paused by its owner is left alone", StatePaused, 0, dollars(10), "", false},
		{"paused by an Admin is left alone", StatePausedAdmin, 99, dollars(10), "", false},
		{"stopped for lost access is left alone", StateStoppedLostAccess, 99, dollars(10), "", false},
		{"active with no budget stays", StateActive, 1000, pgtype.Float8{}, "", false},
		{"budget paused whose budget was turned off resumes", StatePausedBudget, 1000, pgtype.Float8{}, ActionBudgetResume, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, moves := budgetMoveOf(c.state, c.spent, c.cap)
			if moves != c.moves || got.action != c.want {
				t.Errorf("move %+v %v, want %q %v", got, moves, c.want, c.moves)
			}
		})
	}
}

func TestEachStateOffersTheActionsItsMachineAllows(t *testing.T) {
	owner := func(w lifecycle.Who) bool { return w == lifecycle.Requester || w == lifecycle.RequesterWhoEdits }
	loweredOwner := func(w lifecycle.Who) bool { return w == lifecycle.Requester }
	admin := func(w lifecycle.Who) bool { return w == lifecycle.Admin || w == lifecycle.Requester }
	for _, c := range []struct {
		state State
		can   func(lifecycle.Who) bool
		want  []Action
	}{
		{StateActive, owner, []Action{ActionUpdate, ActionPause, ActionRun, ActionDelete}},
		{StatePaused, owner, []Action{ActionUpdate, ActionResume, ActionDelete}},
		{StatePausedBudget, owner, []Action{ActionUpdate, ActionDelete}},
		{StatePausedAdmin, owner, []Action{ActionUpdate, ActionRun, ActionDelete}},
		{StatePausedAdmin, admin, []Action{ActionUpdate, ActionRun, ActionDelete, ActionResumeAll}},
		{StateActive, admin, []Action{ActionUpdate, ActionPause, ActionRun, ActionPauseAll, ActionDelete}},
		{StateStoppedLostAccess, owner, []Action{ActionUpdate, ActionResume, ActionDelete}},
		{StateActive, loweredOwner, []Action{ActionPause, ActionDelete}},
		{StatePaused, loweredOwner, []Action{ActionDelete}},
		{StatePausedAdmin, loweredOwner, []Action{ActionDelete}},
	} {
		got := Machine.Allowed(c.state, c.can)
		if !sameActions(got, c.want) {
			t.Errorf("%s offers %v, want %v", c.state, got, c.want)
		}
	}
	if err := Machine.Check(); err != nil {
		t.Fatal(err)
	}
}

func sameActions(a, b []Action) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[Action]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			return false
		}
	}
	return true
}

func (e *env) at(now time.Time) {
	e.service.Now = func() time.Time { return now }
}

type runSpec struct {
	status, usage, live string
	created, finished   time.Time
	cap                 float64
}

func (e *env) run(agent Agent, r runSpec) {
	e.t.Helper()
	scope := fmt.Sprintf(`{"agent":{"id":%q,"name":"x","tools":[],"cost_cap_usd":%v}}`, agent.ID, r.cap)
	var finished any
	if !r.finished.IsZero() {
		finished = r.finished
	}
	e.d.Exec(e.t, `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, input, usage, created_at, finished_at, attempt, session)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', 'user', $1, 'Ed', 'agent', $2, $7::uuid, jsonb_build_object('prompt', 'p', 'scope', $3::jsonb),
			NULLIF($4, '')::jsonb, $5, $6, CASE WHEN $8 = '' THEN 0 ELSE 1 END, CASE WHEN $8 = '' THEN NULL ELSE $8::jsonb || '{"attempt": 1}' END)`,
		e.users["Ed"].ID, r.status, scope, r.usage, r.created, finished, agent.ID, r.live)
}

func (e *env) spend(agent Agent, status, usage, live string, created time.Time) {
	e.t.Helper()
	spec := runSpec{status: status, usage: usage, live: live, created: created, cap: 1}
	if usage != "" {
		spec.finished = created
	}
	e.run(agent, spec)
}

var june = time.Date(2026, time.June, 15, 12, 0, 0, 0, time.UTC)

func TestSpentThisMonthCountsFinishedAndRunningRunsAndNeverAnUnpricedOneAsZero(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", CostCapUSD: LimitOf(ptr(2.0)), MonthlyCapUSD: LimitOf(ptr(50.0))})
	other := e.create("Ed", basic("Other"))
	e.spend(agent, "succeeded", `{"cost_usd":0.4,"model_calls":3}`, "", june.Add(-time.Hour))
	e.spend(agent, "succeeded", `{"cost_usd":null,"model_calls":2}`, "", june.Add(-2*time.Hour))
	e.spend(agent, "failed", `{"cost_usd":null,"model_calls":0}`, "", june.Add(-3*time.Hour))
	e.spend(agent, "running", "", `{"live":{"cost_usd":0.25,"model_calls":1}}`, june.Add(-4*time.Hour))
	e.spend(agent, "succeeded", `{"cost_usd":7,"model_calls":3}`, "", time.Date(2026, time.May, 31, 23, 59, 0, 0, time.UTC))
	e.spend(other, "succeeded", `{"cost_usd":3,"model_calls":3}`, "", june.Add(-time.Hour))

	got, err := e.service.Get(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	want := 0.4 + 1 + 0.25
	if got.SpentUSD < want-1e-9 || got.SpentUSD > want+1e-9 {
		t.Errorf("spent %v, want %v: a priced run at its cost, an unpriced run at the cap its run was given, a running run at its live cost, nothing from another month or agent", got.SpentUSD, want)
	}
	if got.MonthlyCapUSD == nil || *got.MonthlyCapUSD != DefaultMonthlyCapUSD {
		t.Errorf("monthly cap %v, want the default %v", got.MonthlyCapUSD, DefaultMonthlyCapUSD)
	}
}

func TestTheBudgetJobPausesAtTheCapAndResumesWhenTheMonthTurnsOrTheCapIsRaised(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	monthly := 2.0
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(&monthly)})
	id := e.id(agent)
	e.spend(agent, "succeeded", `{"cost_usd":1.5,"model_calls":3}`, "", june.Add(-time.Hour))

	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], id); got.State != StateActive {
		t.Fatalf("state %v under the cap, want active", got.State)
	}

	e.spend(agent, "succeeded", `{"cost_usd":0.5,"model_calls":3}`, "", june.Add(-30*time.Minute))
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := e.service.Get(t.Context(), e.users["Ed"], id)
	if err != nil || got.State != StatePausedBudget {
		t.Fatalf("state %v %v at the cap, want paused_budget", got.State, err)
	}
	events := e.d.AuditEvents(t, "custom_agent.pause_budget")
	if len(events) != 1 || events[0].TargetID != agent.ID || events[0].Data["monthly_cap_usd"] != 2.0 {
		t.Errorf("audit %+v, want one pause_budget event naming the cap", events)
	}
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if events := e.d.AuditEvents(t, "custom_agent.pause_budget"); len(events) != 1 {
		t.Errorf("a second pass wrote %d pause events, want still 1", len(events))
	}

	e.at(time.Date(2026, time.July, 1, 0, 0, 1, 0, time.UTC))
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], id); got.State != StateActive || got.SpentUSD != 0 {
		t.Fatalf("state %v spent %v in the next month, want active and 0", got.State, got.SpentUSD)
	}
	if events := e.d.AuditEvents(t, "custom_agent.resume_budget"); len(events) != 1 {
		t.Errorf("resume_budget events %d, want 1", len(events))
	}

	e.at(june)
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	raised := 10.0
	got, err = e.service.Update(t.Context(), e.users["Ed"], id, Patch{MonthlyCapUSD: LimitOf(&raised)})
	if err != nil || got.State != StateActive {
		t.Fatalf("raising the cap: state %v %v, want active at once", got.State, err)
	}
	lowered := 1.0
	if _, err := e.service.Update(t.Context(), e.users["Ed"], id, Patch{CostCapUSD: LimitOf(&lowered), MonthlyCapUSD: LimitOf(&lowered)}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], id); got.State != StatePausedBudget {
		t.Errorf("state %v after lowering the cap under the spend, want paused_budget", got.State)
	}
}

func TestMonthlyCapIsValidatedAndKeptWithTheAgent(t *testing.T) {
	e := newEnv(t)
	for name, in := range map[string]Input{
		"zero":            {MonthlyCapUSD: LimitOf(ptr(0.0))},
		"above the limit": {MonthlyCapUSD: LimitOf(ptr(MaxMonthlyCapUSD + 1))},
		"under the run":   {CostCapUSD: LimitOf(ptr(5.0)), MonthlyCapUSD: LimitOf(ptr(4.0))},
	} {
		in.Name, in.Instructions = name, "x"
		if _, err := e.service.Create(t.Context(), e.users["Ed"], in); err == nil {
			t.Errorf("%s: saved", name)
		} else {
			wantInvalid(t, err, CodeInvalid)
		}
	}
	agent := e.create("Ed", Input{Name: "a", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(30.0))})
	if agent.MonthlyCapUSD == nil || *agent.MonthlyCapUSD != 30 {
		t.Errorf("monthly cap %v, want 30", agent.MonthlyCapUSD)
	}
	_, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{CostCapUSD: LimitOf(ptr(31.0))})
	wantInvalid(t, err, CodeInvalid)
}

func ptr[T any](v T) *T { return &v }

func TestRunNowAtTheCapStartsNothingMovesTheAgentAndSaysWhy(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	e.spend(agent, "succeeded", `{"cost_usd":2.5,"model_calls":3}`, "", june.Add(-time.Hour))

	_, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent))
	wantInvalid(t, err, CodeBudgetSpent)
	if len(e.runs.started) != 0 {
		t.Error("a run started over its monthly budget")
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(agent)); got.State != StatePausedBudget {
		t.Errorf("state %v, want paused_budget at once", got.State)
	}
}

func TestARunIsLimitedOnlyByTheAgentsOwnCostLimit(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	free := e.create("Ed", Input{Name: "Free", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	capped := e.create("Ed", Input{Name: "Capped", Instructions: "x", CostCapUSD: LimitOf(ptr(1.5)), MonthlyCapUSD: LimitOf(ptr(2.0))})
	for i, want := range []float64{0, 1.5} {
		agent := []Agent{free, capped}[i]
		e.spend(agent, "succeeded", `{"cost_usd":1.7,"model_calls":3}`, "", june.Add(-time.Hour))
		if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
			t.Fatal(err)
		}
		if got := e.runs.scopes[i].CostCapUSD; got != want {
			t.Errorf("%s: run limit %v, want %v whatever is left of the month", agent.Name, got, want)
		}
	}
}

func TestARunOnAPausedAgentStartsNothingAndSaysWhy(t *testing.T) {
	for _, state := range []State{StatePaused, StatePausedBudget, StateStoppedLostAccess} {
		t.Run(string(state), func(t *testing.T) {
			e := newEnv(t)
			agent := e.create("Ed", basic("Checkout"))
			e.d.Exec(t, `UPDATE agents SET state = $2 WHERE id = $1`, e.id(agent), string(state))

			_, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent))
			var refusal *lifecycle.Refusal
			if !errors.As(err, &refusal) || refusal.Reason == "" || refusal.State != string(state) {
				t.Fatalf("error %v, want a refusal of state %s that gives a reason", err, state)
			}
			if want := "Checkout " + noRunReasons[state]; err.Error() != want {
				t.Errorf("message %q, want %q", err.Error(), want)
			}
			var gone *revisions.CustomAgentRefusal
			if err := e.admitOwn(agent.ID); !errors.As(err, &gone) {
				t.Errorf("admit: %v, want a refusal", err)
			}
			if len(e.runs.started) != 0 {
				t.Error("a run started")
			}
		})
	}
}

func TestAdmitRefusesAnAgentOverItsMonthlyBudget(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	e.spend(agent, "succeeded", `{"cost_usd":2,"model_calls":3}`, "", june.Add(-time.Hour))

	var refusal *revisions.CustomAgentRefusal
	if err := e.admitOwn(agent.ID); !errors.As(err, &refusal) {
		t.Fatalf("admit: %v, want a refusal", err)
	}
	if got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(agent)); got.State != StatePausedBudget {
		t.Errorf("state %v, want paused_budget", got.State)
	}
}

func TestPauseAllAndResumeAllAreForAdminsAndAudited(t *testing.T) {
	e := newEnv(t)
	active := e.create("Ed", basic("Active"))
	budget := e.create("Ed", basic("Budget"))
	paused := e.create("Ed", basic("Paused"))
	stopped := e.create("Ed", basic("Stopped"))
	e.d.Exec(t, `UPDATE agents SET state = 'paused_budget' WHERE id = $1`, e.id(budget))
	e.d.Exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, e.id(paused))
	e.d.Exec(t, `UPDATE agents SET state = 'stopped_lost_access' WHERE id = $1`, e.id(stopped))

	for _, who := range []string{"Ed", "Vic"} {
		if _, err := e.service.PauseAll(t.Context(), e.users[who]); !errors.Is(err, folders.ErrForbidden) {
			t.Errorf("%s paused all: %v, want forbidden", who, err)
		}
		if _, err := e.service.ResumeAll(t.Context(), e.users[who]); !errors.Is(err, folders.ErrForbidden) {
			t.Errorf("%s resumed all: %v, want forbidden", who, err)
		}
	}
	changed, err := e.service.PauseAll(t.Context(), e.users["Ada"])
	if err != nil || changed != 2 {
		t.Fatalf("pause all: %d %v, want 2", changed, err)
	}
	states := func() map[string]State {
		out := map[string]State{}
		for _, a := range []Agent{active, budget, paused, stopped} {
			got, err := e.service.Get(t.Context(), e.users["Ada"], e.id(a))
			if err != nil {
				t.Fatal(err)
			}
			out[a.Name] = got.State
		}
		return out
	}
	want := map[string]State{"Active": StatePausedAdmin, "Budget": StatePausedAdmin, "Paused": StatePaused, "Stopped": StateStoppedLostAccess}
	for name, state := range states() {
		if state != want[name] {
			t.Errorf("after pause all %s is %s, want %s", name, state, want[name])
		}
	}
	got, _ := e.service.Get(t.Context(), e.users["Ed"], e.id(active))
	if contains(got.AllowedActions, ActionPauseAll) || contains(got.AllowedActions, ActionResumeAll) || !contains(got.AllowedActions, ActionRun) {
		t.Errorf("a paused_admin agent offers %v", got.AllowedActions)
	}
	if _, err := e.service.Resume(t.Context(), e.users["Ed"], e.id(active)); err == nil {
		t.Error("an owner resumed an agent an Admin paused")
	}

	if changed, err = e.service.ResumeAll(t.Context(), e.users["Ada"]); err != nil || changed != 2 {
		t.Fatalf("resume all: %d %v, want 2", changed, err)
	}
	want = map[string]State{"Active": StateActive, "Budget": StateActive, "Paused": StatePaused, "Stopped": StateStoppedLostAccess}
	for name, state := range states() {
		if state != want[name] {
			t.Errorf("after resume all %s is %s, want %s", name, state, want[name])
		}
	}
	for action, count := range map[string]float64{"custom_agent.pause_all": 2, "custom_agent.resume_all": 2} {
		events := e.d.AuditEvents(t, action)
		if len(events) != 1 || events[0].Data["count"] != count {
			t.Errorf("%s audit %+v, want one event counting %v", action, events, count)
		}
	}
}

func (e *env) spent(agent Agent) float64 {
	e.t.Helper()
	got, err := e.service.Get(e.t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		e.t.Fatal(err)
	}
	return got.SpentUSD
}

func TestEditingTheRunCapDoesNotRewriteWhatAnUnpricedRunCost(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", CostCapUSD: LimitOf(ptr(1.0))})
	e.spend(agent, "succeeded", `{"cost_usd":null,"model_calls":2}`, "", june.Add(-time.Hour))
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{CostCapUSD: LimitOf(ptr(9.0))}); err != nil {
		t.Fatal(err)
	}
	if got := e.spent(agent); got != 1 {
		t.Errorf("spent %v after raising the run cap to 9, want the 1 the run was capped at", got)
	}
}

func TestAMonthsSpendCountsRunsByWhenTheyFinishAndRunningRunsWhateverTheirStart(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, time.June, 1, 0, 0, 30, 0, time.UTC)
	e.at(now)
	agent := e.create("Ed", basic("Checkout"))
	may := time.Date(2026, time.May, 31, 23, 0, 0, 0, time.UTC)
	e.run(agent, runSpec{status: "succeeded", usage: `{"cost_usd":3,"model_calls":3}`, created: may.Add(50 * time.Minute), finished: now.Add(-20 * time.Second), cap: 5})
	e.run(agent, runSpec{status: "running", live: `{"live":{"cost_usd":2,"model_calls":1}}`, created: may, cap: 5})
	e.run(agent, runSpec{status: "succeeded", usage: `{"cost_usd":7,"model_calls":3}`, created: may.Add(-time.Hour), finished: may.Add(59 * time.Minute), cap: 5})
	if got := e.spent(agent); got != 5 {
		t.Errorf("spent %v on the first minute of June, want 5: the run that finished in June and the one still running, not the one that finished in May", got)
	}
}

func TestAMonthsSpendCountsOnlyWhatRunsSpent(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", CostCapUSD: LimitOf(ptr(3.0)), MonthlyCapUSD: LimitOf(ptr(50.0))})
	e.run(agent, runSpec{status: "queued", created: june.Add(-time.Minute), cap: 3})
	e.run(agent, runSpec{status: "running", created: june.Add(-2 * time.Minute), cap: 4})
	e.run(agent, runSpec{status: "running", live: `{"live":{"cost_usd":0.5,"model_calls":1}}`, created: june.Add(-3 * time.Minute), cap: 4})
	e.run(agent, runSpec{status: "failed", usage: `{"cost_usd":null,"model_calls":0}`, created: june.Add(-4 * time.Minute), finished: june.Add(-4 * time.Minute), cap: 4})
	e.run(agent, runSpec{status: "running", live: `{"live":{"cost_usd":0.25,"model_calls":1}}`, created: june.Add(-60 * 24 * time.Hour), cap: 4})

	if got := e.spent(agent); got != 0.75 {
		t.Errorf("spent %v, want 0.75: what the two running runs spent, however long ago they started, and nothing for a run that has not reported", got)
	}
}

func TestWhatARunSpentBeforeItsAnswerCountsWhileItWaitsToGoOn(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	e.spend(agent, "queued", "", `{"live":{"cost_usd":0.75,"model_calls":2},"before":{"cost_usd":0.75,"model_calls":2}}`, june.Add(-time.Hour))
	if got := e.spent(agent); got != 0.75 {
		t.Errorf("spent %v, want 0.75 once", got)
	}
}

func TestRunsStartUntilTheMonthsBudgetIsSpent(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	e.spend(agent, "succeeded", `{"cost_usd":1.9,"model_calls":3}`, "", june.Add(-time.Hour))
	e.run(agent, runSpec{status: "queued", created: june.Add(-time.Minute), cap: 1})

	if err := e.admitOwn(agent.ID); err != nil {
		t.Errorf("a queued run was refused with $0.10 left: %v", err)
	}
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Errorf("a run was refused with $0.10 left: %v", err)
	}
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.wantState(agent, StateActive)
	e.spend(agent, "running", "", `{"live":{"cost_usd":0.3,"model_calls":2}}`, june.Add(-time.Minute))
	_, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent))
	wantInvalid(t, err, CodeBudgetSpent)
	e.wantState(agent, StatePausedBudget)
}

func TestARunThatPassesTheMonthlyBudgetFinishesAndNoNewOneStarts(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	e.spend(agent, "running", "", `{"live":{"cost_usd":3,"model_calls":2}}`, june.Add(-time.Hour))
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.wantState(agent, StatePausedBudget)

	started := revisions.AgentScope{ID: agent.ID, Started: true}
	if err := e.service.Admit(t.Context(), started, auth.Principal{}); err != nil {
		t.Errorf("a started run claimed again after a restart: %v, want it to finish", err)
	}
	var refusal *revisions.CustomAgentRefusal
	if err := e.admitOwn(agent.ID); !errors.As(err, &refusal) {
		t.Errorf("a run that never started: %v, want a refusal", err)
	}
	e.d.Exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, e.id(agent))
	if err := e.service.Admit(t.Context(), started, auth.Principal{}); !errors.As(err, &refusal) {
		t.Errorf("a started run of an agent that its owner paused: %v, want a refusal", err)
	}
}

func TestAnAgentWithNoLimitsKeepsRunningAndTakesAnyModel(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	e.unpriced = true
	agent := e.createShared("Ed", Input{Name: "Checkout", Instructions: "x", Model: ptr("local"), MonthlyCapUSD: LimitOf(nil)})
	if agent.CostCapUSD != nil || agent.MonthlyCapUSD != nil {
		t.Fatalf("limits %v and %v, want none", agent.CostCapUSD, agent.MonthlyCapUSD)
	}
	e.spend(agent, "succeeded", `{"cost_usd":5000,"model_calls":3}`, "", june.Add(-time.Hour))
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.wantState(agent, StateActive)
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Errorf("run now: %v", err)
	}
	if err := e.admitOwn(agent.ID); err != nil {
		t.Errorf("admit: %v", err)
	}
	if got, err := e.service.AskRunScope(t.Context(), e.users["Eve"], e.id(agent)); err != nil || got.CostCapUSD != 0 {
		t.Errorf("a question gets %+v, %v; want no cost limit", got, err)
	}

	_, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{MonthlyCapUSD: LimitOf(ptr(9000.0))})
	wantInvalid(t, err, CodeModelUnpriced)
	e.unpriced = false
	limited, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{MonthlyCapUSD: LimitOf(ptr(9000.0))})
	if err != nil || limited.MonthlyCapUSD == nil || *limited.MonthlyCapUSD != 9000 {
		t.Errorf("a budget on a priced model: %+v, %v", limited.MonthlyCapUSD, err)
	}
}

func TestTurningTheBudgetOffLetsASpentAgentRunAtOnceAndLeavesTheOtherLimit(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", CostCapUSD: LimitOf(ptr(1.0)), MonthlyCapUSD: LimitOf(ptr(2.0))})
	e.spend(agent, "succeeded", `{"cost_usd":2,"model_calls":3}`, "", june.Add(-time.Hour))
	if err := e.service.EnforceBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.wantState(agent, StatePausedBudget)
	got, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{MonthlyCapUSD: LimitOf(nil)})
	if err != nil || got.State != StateActive || got.MonthlyCapUSD != nil || got.CostCapUSD == nil || *got.CostCapUSD != 1 {
		t.Errorf("agent %+v, %v; want it active with no budget and its $1 a run", got, err)
	}
}

func TestAnAgentThatLostAccessIsStoppedFromEveryStateAndNothingRevivesIt(t *testing.T) {
	for _, state := range []State{StateActive, StatePaused, StatePausedBudget, StatePausedAdmin} {
		t.Run(string(state), func(t *testing.T) {
			e := newEnv(t)
			e.at(june)
			agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
			id := e.id(agent)
			e.d.Exec(t, `UPDATE agents SET state = $2 WHERE id = $1`, id, string(state))
			row, err := e.service.store.get(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			wantInvalid(t, e.service.stop(t.Context(), row, "it lost a folder", nil), CodeStopped)
			if got, _ := e.service.Get(t.Context(), e.users["Ed"], id); got.State != StateStoppedLostAccess {
				t.Fatalf("state %v after losing access from %s, want stopped_lost_access", got.State, state)
			}
			if _, err := e.service.ResumeAll(t.Context(), e.users["Ada"]); err != nil {
				t.Fatal(err)
			}
			if err := e.service.EnforceBudgets(t.Context()); err != nil {
				t.Fatal(err)
			}
			e.at(time.Date(2026, time.July, 2, 0, 0, 0, 0, time.UTC))
			if err := e.service.EnforceBudgets(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got, _ := e.service.Get(t.Context(), e.users["Ed"], id); got.State != StateStoppedLostAccess {
				t.Errorf("state %v after resume all and the month turning, want it still stopped", got.State)
			}
		})
	}
}

func TestAFailedSettleAfterASavedChangeDoesNotFailTheChange(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(10.0))})
	e.spend(agent, "succeeded", `{"cost_usd":4,"model_calls":3}`, "", june.Add(-time.Hour))
	e.d.Exec(t, `CREATE FUNCTION refuse_budget_pause() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.state = 'paused_budget' THEN RAISE EXCEPTION 'pause refused'; END IF; RETURN NEW; END $$`)
	e.d.Exec(t, `CREATE TRIGGER refuse_budget_pause BEFORE UPDATE ON agents FOR EACH ROW EXECUTE FUNCTION refuse_budget_pause()`)

	got, err := e.service.Update(t.Context(), e.users["Ed"], e.id(agent), Patch{MonthlyCapUSD: LimitOf(ptr(3.0)), CostCapUSD: LimitOf(ptr(1.0))})
	if err != nil {
		t.Fatalf("a saved change failed because the budget move after it did: %v", err)
	}
	if got.MonthlyCapUSD == nil || *got.MonthlyCapUSD != 3 || got.State != StateActive {
		t.Errorf("agent %+v, want the new cap saved and the state left for the minute job", got)
	}
}

func TestAStaleReadingCannotPauseAnAgentWhoseBudgetWasRaisedMeanwhile(t *testing.T) {
	e := newEnv(t)
	e.at(june)
	agent := e.create("Ed", Input{Name: "Checkout", Instructions: "x", MonthlyCapUSD: LimitOf(ptr(2.0))})
	stale, err := e.service.store.get(t.Context(), e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE agents SET monthly_cap_usd = 10 WHERE id = $1`, e.id(agent))

	moved, err := e.service.settle(t.Context(), stale, 5)
	if err != nil || moved.State != string(StateActive) {
		t.Fatalf("settle: %v %v, want the agent left active", moved.State, err)
	}
	if events := e.d.AuditEvents(t, "custom_agent.pause_budget"); len(events) != 0 {
		t.Errorf("%d pause events, want none", len(events))
	}
}
