package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/revisions"
)

func TestASaveIsClassifiedByItsModeAndBody(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		mode     tools.Mode
		parent   int
		tool     string
		res      tools.Result
		body     string
		want     outcome
		err      bool
		saves    int
		rejected int
	}{
		{"a proposal", tools.ModeRevise, 1, "update_panels", tools.Result{}, `{"code":"proposed","proposal_id":"p9"}`, outcome{Proposal: "p9"}, false, 1, 0},
		{"an answer", tools.ModeInvestigate, 0, "save_answer", tools.Result{}, `{"answer_id":"a1"}`, outcome{Finding: "a1"}, false, 0, 0},
		{"a result card", tools.ModeInvestigate, 0, "save_result", tools.Result{}, `{"signal":"logs"}`, outcome{Result: true}, false, 0, 0},
		{"a refused result card", tools.ModeInvestigate, 0, "save_result", tools.Result{IsError: true}, `{"code":"invalid_request"}`, outcome{}, false, 0, 0},
		{"a finding without an id", tools.ModeCreate, 0, "save_answer", tools.Result{}, `{}`, outcome{}, true, 0, 0},
		{"a suggestion", tools.ModeSuggest, 1, "update_panels", tools.Result{}, `{"suggested":true,"panel":{"id":"p1"}}`, outcome{Suggestion: json.RawMessage(`{"id":"p1"}`)}, false, 0, 0},
		{"a suggestion without a panel", tools.ModeSuggest, 1, "update_panels", tools.Result{}, `{"suggested":true}`, outcome{}, true, 0, 0},
		{"a build save", tools.ModeCreate, 0, "create_dashboard", tools.Result{}, `{"build":{}}`, outcome{Built: true}, false, 1, 0},
		{"a saved version", tools.ModeCreate, 0, "create_dashboard", tools.Result{}, `{"dashboard_id":"d1","version":2}`, outcome{Saved: &saved{DashboardID: "d1", Version: 2}}, false, 1, 0},
		{"an import", tools.ModeCreate, 0, "import_grafana_dashboard", tools.Result{}, `{"dashboard_id":"d1","version":1}`, outcome{Saved: &saved{DashboardID: "d1", Version: 1}}, false, 0, 0},
		{"a save without a version", tools.ModeCreate, 0, "create_dashboard", tools.Result{}, `{"dashboard_id":"d1"}`, outcome{}, true, 0, 0},
		{"not JSON", tools.ModeCreate, 0, "create_dashboard", tools.Result{}, `nope`, outcome{}, true, 0, 0},
		{"a refusal without a code", tools.ModeCreate, 0, "create_dashboard", tools.Result{IsError: true}, `{}`, outcome{}, true, 0, 0},
		{"a conflict past the parent", tools.ModeRevise, 1, "update_panels", tools.Result{IsError: true}, `{"code":"version_conflict","latest_version":2}`, outcome{Conflict: true}, false, 0, 0},
		{"a conflict on the parent", tools.ModeRevise, 2, "update_panels", tools.Result{IsError: true}, `{"code":"version_conflict","latest_version":2}`, outcome{Rejected: true, IssueCodes: []string{"version_conflict"}}, false, 0, 1},
		{"a revised dashboard gone", tools.ModeRevise, 1, "update_panels", tools.Result{IsError: true}, `{"code":"not_found"}`, outcome{NotFound: true}, false, 0, 0},
		{"a restricted answer", tools.ModeInvestigate, 0, "save_answer", tools.Result{IsError: true}, `{"code":"restricted_answer"}`, outcome{Rejected: true}, false, 0, 0},
		{"an unreachable check", tools.ModeInvestigate, 0, "save_answer", tools.Result{IsError: true, Refusal: tools.RefusalOnePanel}, `{"code":"invalid","issues":[{"code":"query_timeout"},{"code":"datasource_unavailable"}]}`,
			outcome{Rejected: true, IssueCodes: []string{"query_timeout", "datasource_unavailable"}, RejectedFinding: true, Transient: true}, false, 0, 1},
		{"failing panels and codes", tools.ModeCreate, 0, "create_dashboard", tools.Result{IsError: true},
			`{"code":"invalid_spec","failing_panels":["p1","p1","9bad","p2"],"issues":[{"code":"a"},{"code":"a"},{"code":"bad code"},{"code":"b"},{"code":"c"},{"code":"d"}]}`,
			outcome{Rejected: true, IssueCodes: []string{"a", "b", "c"}, FailingPanels: []string{"p1", "p2"}, FailingOther: 1}, false, 0, 1},
		{"no plain code at all", tools.ModeCreate, 0, "create_dashboard", tools.Result{IsError: true}, `{"code":"not plain!"}`, outcome{Rejected: true}, false, 0, 1},
	} {
		s := State{Mode: c.mode, ParentVersion: c.parent}
		got, err := s.classifySave(c.tool, c.res, []byte(c.body))
		if (err != nil) != c.err || (err != nil && !errors.Is(err, errMalformed)) {
			t.Errorf("%s: error %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) || s.Counts.BuildSaves != c.saves || s.Rejected != c.rejected {
			t.Errorf("%s: %+v, saves %d, rejected %d; want %+v, %d, %d", c.name, got, s.Counts.BuildSaves, s.Rejected, c.want, c.saves, c.rejected)
		}
	}
}

func TestAnAcceptedSaveAfterRejectionsCountsOneRepair(t *testing.T) {
	t.Parallel()
	s := State{Mode: tools.ModeCreate}
	for range 2 {
		if _, err := s.classifySave("create_dashboard", tools.Result{IsError: true, Refusal: tools.RefusalOnePanel}, []byte(`{"code":"invalid_spec"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if s.phase("create_dashboard") != phaseRepair || s.phase("list_datasources") != tools.PhaseDiscover {
		t.Errorf("phases while rejected = %s, %s", s.phase("create_dashboard"), s.phase("list_datasources"))
	}
	if _, err := s.classifySave("create_dashboard", tools.Result{}, []byte(`{"build":{}}`)); err != nil {
		t.Fatal(err)
	}
	if s.Rejected != 0 || s.Counts.Repairs != 1 || s.Counts.OnePanelRefusals != 2 || s.phase("create_dashboard") != tools.PhaseSave {
		t.Errorf("state = %+v", s)
	}
	s.Rejected = 3
	s.restart()
	if s.Rejected != 0 {
		t.Errorf("a restart kept %d rejections", s.Rejected)
	}
}

func TestReportedUsageIsCleanedAndOnlyEverGrows(t *testing.T) {
	t.Parallel()
	cost := func(v float64) *float64 { return &v }
	long := strings.Repeat("m", 200)
	big := make([]revisions.Hypothesis, tools.MaxHypotheses+1)
	huge := []revisions.Hypothesis{{ID: "h1", Text: strings.Repeat("x", tools.MaxLedgerBytes+1)}}
	ledger := []revisions.Hypothesis{{ID: "h1", Text: "cache"}}

	clean := cleanUsage(revisions.Usage{Provider: " anthropic\x00", Model: long, InputTokens: -5, CallLimit: 5000, CallsUsed: -1, Stage: "dance", StageAtSave: "test", CostUSD: cost(math.NaN()), Hypotheses: big})
	if clean.Provider != "anthropic" || len([]rune(clean.Model)) != maxUsageTextRunes || clean.InputTokens != 0 || clean.CallLimit != maxReportedCallLimit || clean.CallsUsed != 0 || clean.Stage != "" || clean.StageAtSave != "test" || clean.CostUSD != nil || clean.Hypotheses != nil {
		t.Errorf("clean = %+v", clean)
	}
	for _, bad := range []float64{-1, maxCostUSD + 1} {
		if got := cleanUsage(revisions.Usage{CostUSD: cost(bad)}); got.CostUSD != nil {
			t.Errorf("cost %v kept", bad)
		}
	}
	if got := cleanUsage(revisions.Usage{Hypotheses: huge}); got.Hypotheses != nil {
		t.Errorf("an oversized ledger was kept")
	}

	var s State
	s.noteModel(revisions.Usage{Provider: "anthropic", Model: "m1", Effort: "low", InputTokens: 10, CallsUsed: 4, Stage: "test", StageAtSave: "conclude", Hypotheses: ledger, CostUSD: cost(2), Focus: "h1"})
	s.noteModel(revisions.Usage{InputTokens: 3, CallsUsed: 2, CostUSD: cost(1)})
	if u := s.Usage; u.Provider != "anthropic" || u.Model != "m1" || u.Effort != "low" || u.InputTokens != 10 || u.CallsUsed != 2 || u.Stage != "test" || u.StageAtSave != "conclude" || len(u.Hypotheses) != 1 || *u.CostUSD != 2 || u.Focus != "" {
		t.Errorf("noted = %+v", u)
	}
	s.Counts = Counts{ToolCalls: 4, Repairs: 2, BuildSaves: 1, OnePanelRefusals: 1}
	s.Ledger = []revisions.Hypothesis{{ID: "h2"}}
	if u := s.usage(); u.ToolCalls != 4 || u.RepairRounds != 2 || u.BuildSaves != 1 || u.OnePanelRefusals != 1 || u.Hypotheses[0].ID != "h2" {
		t.Errorf("usage = %+v", u)
	}
	if got := (&State{}).storedUsage(pricing.Default()); got != nil {
		t.Errorf("an idle run stored %+v", got)
	}
}

func TestTheCostLimitPricesTheModelOrFallsBackToTheReportedCost(t *testing.T) {
	t.Parallel()
	prices, err := pricing.Parse([]byte("models:\n  m1: { input: 1000000, output: 0, cache_read: 0, cache_write: 0 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	cost := func(v float64) *float64 { return &v }
	agent := func(capUSD float64) revisions.Request {
		return revisions.Request{CustomAgent: &revisions.AgentScope{CostCapUSD: capUSD}}
	}
	for _, c := range []struct {
		name  string
		limit float64
		req   revisions.Request
		u     revisions.Usage
		want  bool
	}{
		{"no limit", 0, revisions.Request{}, revisions.Usage{Model: "m1", InputTokens: 99}, false},
		{"priced under", 5, revisions.Request{}, revisions.Usage{Model: "m1", InputTokens: 4, CostUSD: cost(50)}, false},
		{"priced at", 5, revisions.Request{}, revisions.Usage{Model: "m1", InputTokens: 5}, true},
		{"unpriced reported over", 5, revisions.Request{}, revisions.Usage{Model: "other", CostUSD: cost(6)}, true},
		{"unpriced and unreported", 5, revisions.Request{}, revisions.Usage{Model: "other", InputTokens: 1 << 30}, false},
		{"an agent cap under the server limit", 5, agent(2), revisions.Usage{Model: "m1", InputTokens: 2}, true},
		{"an agent cap over the server limit", 5, agent(50), revisions.Usage{Model: "m1", InputTokens: 6}, true},
		{"an agent cap with no server limit", 0, agent(2), revisions.Usage{Model: "m1", InputTokens: 2}, true},
		{"under an agent cap", 0, agent(2), revisions.Usage{Model: "m1", InputTokens: 1}, false},
	} {
		if got := (&Service{prices: prices}).overCostLimit(agentCapped(c.limit, c.req), 0, c.u); got != c.want {
			t.Errorf("%s = %v", c.name, got)
		}
	}
	s := State{Usage: revisions.Usage{Model: "m1", InputTokens: 3}}
	if got := s.storedUsage(prices); got == nil || got.CostUSD == nil || *got.CostUSD != 3 {
		t.Errorf("stored usage = %+v", got)
	}
}

func TestARunThatChangedItsKindIsPricedPartByPart(t *testing.T) {
	t.Parallel()
	prices, err := pricing.Parse([]byte("models:\n  m1: { input: 1000000, output: 0, cache_read: 0, cache_write: 0 }\n  m2: { input: 2000000, output: 0, cache_read: 0, cache_write: 0 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	cost := func(v float64) *float64 { return &v }
	before := &revisions.Usage{Model: "m1", InputTokens: 3, ModelCalls: 1, CostUSD: cost(3)}
	for _, c := range []struct {
		name string
		now  revisions.Usage
		want *float64
	}{
		{"on another model", revisions.Usage{Model: "m2", InputTokens: 5, ModelCalls: 1}, cost(13)},
		{"before its next model call", revisions.Usage{}, cost(3)},
		{"on a model with no price", revisions.Usage{Model: "other", InputTokens: 5, ModelCalls: 1}, nil},
	} {
		got := (&State{Usage: c.now, Before: before}).storedUsage(prices)
		if got == nil || (got.CostUSD == nil) != (c.want == nil) || got.CostUSD != nil && *got.CostUSD != *c.want || got.InputTokens != c.now.InputTokens+3 {
			t.Errorf("%s = %+v", c.name, got)
		}
	}
	s := &State{Before: before}
	if svc := (&Service{prices: prices}); !svc.overCostLimit(5, s.spentBefore(), revisions.Usage{Model: "m1", InputTokens: 2}) || svc.overCostLimit(5, s.spentBefore(), revisions.Usage{Model: "m1", InputTokens: 1}) {
		t.Error("the cost limit does not count what the run spent before it changed")
	}
}

func TestWhereARunWritesDecidesItsAudience(t *testing.T) {
	t.Parallel()
	a, b := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	for _, c := range []struct {
		name string
		row  dbsqlc.GetRunWritesRow
		want tools.RunWrites
	}{
		{"nowhere", dbsqlc.GetRunWritesRow{Intent: "ask", OnDashboard: true}, tools.RunWrites{}},
		{"an Admin-only thread", dbsqlc.GetRunWritesRow{Intent: "ask", InThread: true, ThreadAdminsOnly: true, ThreadFolderID: a}, tools.RunWrites{Shared: true, AdminsOnly: true, Folders: []pgtype.UUID{a}}},
		{"an observation and a build", dbsqlc.GetRunWritesRow{Intent: "ask", IntoObservation: true, ObservationAdminsOnly: true, ObservationFolderID: a, Building: true, BuildFolderID: a}, tools.RunWrites{Shared: true, Folders: []pgtype.UUID{a}}},
		{"a revised dashboard", dbsqlc.GetRunWritesRow{Intent: "apply", OnDashboard: true, DashboardFolderID: b, Building: true, BuildAdminsOnly: true}, tools.RunWrites{Shared: true, Folders: []pgtype.UUID{b}}},
	} {
		if got := writesOf(c.row); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestReportedBudgetsAndAgentStateKeepOnlyWhatIsWellFormed(t *testing.T) {
	t.Parallel()
	for _, bad := range []*tools.StepBudget{nil, {From: -1, To: 2, Ceiling: 3}, {From: 2, To: 2, Ceiling: 3}, {From: 1, To: 4, Ceiling: 3}, {From: 1, To: 2, Ceiling: maxReportedCallLimit + 1}} {
		if got := keptBudget(bad); got != nil {
			t.Errorf("budget %+v kept as %+v", bad, got)
		}
	}
	ids := make([]string, tools.MaxHypotheses+2)
	for i := range ids {
		ids[i] = "h"
	}
	if got := keptBudget(&tools.StepBudget{From: 0, To: 1, Ceiling: 1, Hypotheses: ids}); got == nil || len(got.Hypotheses) != tools.MaxHypotheses {
		t.Errorf("budget = %+v", got)
	}
	if keptAgentState(tools.AgentState{Session: []byte("null"), Continued: true}) != nil {
		t.Errorf("an empty agent state was kept")
	}
	if got := keptAgentState(tools.AgentState{Carry: []byte(`{}`), Continued: true}); got == nil || got.Continued || string(got.Carry) != `{}` {
		t.Errorf("agent state = %+v", got)
	}
}

func TestAPriorSessionCarriesOnlyWhatTheNextSessionMayUse(t *testing.T) {
	t.Parallel()
	ledger := []revisions.Hypothesis{{ID: "h1"}}
	for _, c := range []struct {
		name    string
		p       prior
		carried bool
		seeded  bool
	}{
		{"nothing", prior{}, false, false},
		{"only a session", prior{Agent: &tools.AgentState{Session: []byte(`{"a":1}`)}}, false, true},
		{"a carry and a ledger", prior{Agent: &tools.AgentState{Carry: []byte(`{"b":2}`)}, Ledger: ledger}, true, true},
	} {
		if got := c.p.carried(); (got != nil) != c.carried || (got != nil && got.Session != nil) {
			t.Errorf("%s: carried %+v", c.name, got)
		}
		var into State
		c.p.seed(&into)
		if (into.Agent != nil) != c.seeded || (into.Agent != nil && !into.Agent.Continued) || len(into.Ledger) != len(c.p.Ledger) {
			t.Errorf("%s: seeded %+v", c.name, into)
		}
	}
	if !seedsFromContinued(revisions.SourceInvestigate, &tools.BuildProgress{}) || !seedsFromContinued(revisions.SourceObservebase, nil) || seedsFromContinued(revisions.SourceObservebase, &tools.BuildProgress{}) {
		t.Errorf("seedsFromContinued disagrees with prior.go")
	}
}

func TestARunWaitsForItsLockOrGivesUpWithItsContext(t *testing.T) {
	t.Parallel()
	var locks runLocks
	key := runKey{id: [16]byte{1}, attempt: 1}
	release, err := locks.acquire(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	other, err := locks.acquire(t.Context(), runKey{id: [16]byte{1}, attempt: 2})
	if err != nil {
		t.Fatalf("another attempt waited: %v", err)
	}
	other()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := locks.acquire(canceled, key); !errors.Is(err, context.Canceled) {
		t.Errorf("a waiter with a canceled context = %v", err)
	}
	got := make(chan error, 1)
	go func() {
		next, err := locks.acquire(t.Context(), key)
		if err == nil {
			next()
		}
		got <- err
	}()
	release()
	release()
	if err := <-got; err != nil {
		t.Errorf("the next holder = %v", err)
	}
	if len(locks.entries) != 0 {
		t.Errorf("locks kept %d entries", len(locks.entries))
	}
	full := make(slots, 1)
	free, err := full.acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := full.acquire(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("a full slot with a canceled context = %v", err)
	}
	free()
}

func TestAStepKeepsOnlyARefusalThatReadsAsACode(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		`{"code":"query_timeout"}`: "query_timeout",
		`{"code":"Query Timeout"}`: "",
		`{"code":"x"}`:             "",
		`[]`:                       "",
	} {
		if got := refusalCode([]byte(body)); got != want {
			t.Errorf("refusalCode(%s) = %q, want %q", body, got, want)
		}
	}
	s := State{Settled: Settled{Kind: settledEnded}, Build: &tools.BuildProgress{}}
	if m := s.meta(true); m.Build != nil || *m.Settled != settledEnded {
		t.Errorf("an ended run's meta = %+v", m)
	}
	s.noteCreated(make([]string, 1))
	for i := range tools.MaxCreatedIDs + 1 {
		s.noteCreated([]string{string(rune('a' + i%26)), strings.Repeat("z", i+1)})
	}
	if len(s.Created) != tools.MaxCreatedIDs {
		t.Errorf("created ids = %d", len(s.Created))
	}
}
