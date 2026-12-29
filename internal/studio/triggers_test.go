package studio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/signals"
)

type fakeRules struct {
	mu       sync.Mutex
	value    func(service string, at time.Time) float64
	services []string
	reads    []signals.SeriesRequest
	checkErr error
	readErr  error
	deadline []time.Duration
	capped   bool
	keeps    time.Duration
	audience []datasource.Audience
}

func (f *fakeRules) CheckSeries(context.Context, string, string) error { return f.checkErr }

func (f *fakeRules) Series(ctx context.Context, req signals.SeriesRequest) (signals.SeriesAnswer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads = append(f.reads, req)
	access, _ := datasource.AccessFrom(ctx)
	f.audience = append(f.audience, access.Audience)
	if at, ok := ctx.Deadline(); ok {
		f.deadline = append(f.deadline, time.Until(at))
	}
	if f.readErr != nil {
		return signals.SeriesAnswer{}, f.readErr
	}
	if int(req.To.Sub(req.From)/req.Step) > signals.MaxSeriesPoints {
		return signals.SeriesAnswer{}, signals.ErrInvalid
	}
	answer := signals.SeriesAnswer{ByService: map[string][]signals.Point{}}
	for _, name := range f.services {
		if req.Service != "" && req.Service != name {
			continue
		}
		from := req.From
		if f.keeps > 0 && req.To.Add(-f.keeps).After(from) {
			from = req.To.Add(-f.keeps)
		}
		for at := from; !at.After(req.To); at = at.Add(req.Step) {
			answer.ByService[name] = append(answer.ByService[name], signals.Point{At: at, Value: f.value(name, at)})
		}
	}
	if f.capped && req.Service == "" {
		delete(answer.ByService, "checkout")
		answer.Truncated = true
	}
	return answer, nil
}

func constant(v float64) func(string, time.Time) float64 {
	return func(string, time.Time) float64 { return v }
}

type triggerEnv struct {
	*env
	rules *fakeRules
	base  time.Time
}

func newTriggerEnv(t *testing.T) *triggerEnv {
	e := newEnv(t)
	e.service.Activity = activity.NewStore(e.d.DB, e.service.Access)
	rules := &fakeRules{services: []string{"checkout", "cart"}, value: constant(1)}
	e.service.Rules = rules
	te := &triggerEnv{env: e, rules: rules, base: time.Now().UTC().Truncate(time.Second)}
	te.at(te.base)
	return te
}

func (e *triggerEnv) builtIn(on bool) {
	e.service.BuiltIn = func(context.Context) bool { return on }
}

func (e *triggerEnv) after(d time.Duration) { e.at(e.base.Add(d)) }

func (e *triggerEnv) agentWithTell(as string, in Input, tell ...string) Agent {
	e.t.Helper()
	for _, name := range tell {
		var id pgtype.UUID
		if err := id.Scan(e.users[name].ID); err != nil {
			e.t.Fatal(err)
		}
		in.TellUserIDs = append(in.TellUserIDs, id)
	}
	agent := e.create(as, in)
	shared := foldertest.Open(e.t, e.d, "Shared")
	e.d.Exec(e.t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, shared, agent.ObservationID)
	return agent
}

func (e *triggerEnv) trigger(as string, agent Agent, in TriggerInput) Trigger {
	e.t.Helper()
	got, err := e.service.CreateTrigger(e.t.Context(), e.users[as], e.id(agent), in)
	if err != nil {
		e.t.Fatalf("create trigger: %v", err)
	}
	return got
}

func (e *triggerEnv) row(t Trigger) dbsqlc.AgentTrigger {
	e.t.Helper()
	var id pgtype.UUID
	if err := id.Scan(t.ID); err != nil {
		e.t.Fatal(err)
	}
	var agent pgtype.UUID
	if err := agent.Scan(t.AgentID); err != nil {
		e.t.Fatal(err)
	}
	row, err := e.d.DB.Queries().GetAgentTrigger(e.t.Context(), dbsqlc.GetAgentTriggerParams{ID: id, AgentID: agent})
	if err != nil {
		e.t.Fatal(err)
	}
	return row
}

func (e *triggerEnv) evaluate() {
	e.t.Helper()
	if err := e.service.EvaluateTriggers(e.t.Context()); err != nil {
		e.t.Fatalf("evaluate triggers: %v", err)
	}
}

func (e *triggerEnv) wakes(agent Agent) []Firing {
	e.t.Helper()
	got, _, err := e.service.Wakes(e.t.Context(), e.users["Ed"], e.id(agent), nil, "", 50)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

func schedule(every int) TriggerInput {
	zero := 0
	return TriggerInput{Kind: KindSchedule, Schedule: &ScheduleFilter{IntervalSeconds: every}, CooldownSeconds: &zero}
}

func ruleInput(service string, threshold float64) TriggerInput {
	zero := 0
	return TriggerInput{Kind: KindRule, CooldownSeconds: &zero, Rule: &RuleFilter{
		DatasourceUID: "prom", Signal: signals.SignalErrorRate, Service: service, Comparison: ComparisonAbove, Threshold: threshold, IntervalSeconds: 60,
	}}
}

func eventInput(types ...string) TriggerInput {
	zero := 0
	return TriggerInput{Kind: KindEvent, Event: &EventFilter{Types: types}, CooldownSeconds: &zero}
}

func (e *triggerEnv) inbox(as string) []activity.InboxItem {
	e.t.Helper()
	page, err := e.service.Activity.(*activity.Store).Inbox(e.t.Context(), e.users[as], activity.ViewForYou, activity.TriageOpen, "", 50)
	if err != nil {
		e.t.Fatal(err)
	}
	return page.Items
}

func TestAScheduleTriggerStartsAReplayRunAsTheOwnerAndTellsNobodyYet(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	trigger := e.trigger("Ed", agent, schedule(60))
	if trigger.State != TriggerActive || trigger.NextDueAt == nil {
		t.Fatalf("trigger %+v, want active and armed", trigger)
	}

	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Fatal("a schedule woke the agent before its interval")
	}
	e.after(2 * time.Minute)
	e.evaluate()

	if len(e.runs.started) != 1 || e.runs.by[0].ID != e.users["Ed"].ID {
		t.Fatalf("runs %d as %v, want one as the owner", len(e.runs.started), e.runs.by)
	}
	scope := e.runs.scopes[0]
	if scope.TriggerID != trigger.ID || scope.Hop != 1 || scope.ID != agent.ID {
		t.Errorf("run scope %+v, want the trigger and hop 1", scope)
	}
	got := e.wakes(agent)
	if len(got) != 1 || got[0].Outcome != OutcomeWoke || got[0].RunID == "" || got[0].Hop != 1 {
		t.Fatalf("wakes %+v, want one that woke with a run", got)
	}
	if n := e.scalar(`SELECT count(*)::text FROM activity WHERE type = 'custom_agent.woke'`); n != "1" {
		t.Errorf("%s woke rows in the activity log, want 1", n)
	}
	if items := e.inbox("Eve"); len(items) != 0 {
		t.Fatalf("Eve's inbox %+v, want nothing until the run ends with a finding", items)
	}

	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Error("a schedule woke twice in one tick")
	}
	if due := e.row(trigger).NextDueAt.Time; !due.After(e.service.now()) {
		t.Errorf("next due %v, want after now", due)
	}
}

func TestATellRecipientWhoCannotViewTheAgentsFolderGetsNoItemAndNoCount(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve", "Ada")
	closed := foldertest.AdminsOnly(e.t, e.d, "Closed")
	e.d.Exec(e.t, `UPDATE observations SET folder_id = $1 WHERE id = $2::uuid`, closed, agent.ObservationID)
	e.trigger("Ed", agent, schedule(60))
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Fatalf("%d runs, want the paused agent's wake refused", len(e.runs.started))
	}

	if items := e.inbox("Eve"); len(items) != 0 {
		t.Errorf("Eve cannot view the folder and got %d items: %+v", len(items), items)
	}
	page, err := e.service.Activity.(*activity.Store).Inbox(e.t.Context(), e.users["Eve"], activity.ViewForYou, activity.TriageOpen, "", 50)
	if err != nil || page.UnreadCount != 0 {
		t.Errorf("Eve's unread count %d %v, want 0", page.UnreadCount, err)
	}
	if items := e.inbox("Ada"); len(items) != 1 || items[0].Reason != activity.ReasonCustomAgentWake {
		t.Errorf("Ada, an Admin on the Tell list, got %+v, want the item", items)
	}
}

func TestARuleTriggerWakesOncePerEpisodeAndClosesItsSection(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	trigger := e.trigger("Ed", agent, ruleInput("checkout", 5))
	e.rules.value = func(name string, _ time.Time) float64 {
		if name == "checkout" {
			return 9
		}
		return 0
	}

	e.after(2 * time.Minute)
	e.evaluate()
	e.after(3 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Fatalf("%d runs for one episode, want 1", len(e.runs.started))
	}
	if state := e.row(trigger).RuleState.String; state != RuleFiring {
		t.Errorf("rule state %q, want firing", state)
	}
	text := e.scalar(`SELECT body->>'markdown' FROM observation_blocks WHERE observation_id = $1::uuid`, agent.ObservationID)
	if !strings.Contains(text, "error_rate for checkout above 5 (now 9)") || strings.Contains(text, "Back to ok") {
		t.Errorf("episode section %q, want the open episode", text)
	}

	e.rules.value = constant(1)
	e.after(4 * time.Minute)
	e.evaluate()
	got := e.wakes(agent)
	if len(got) != 1 || got[0].ResolvedAt == nil {
		t.Fatalf("wakes %+v, want one resolved", got)
	}
	text = e.scalar(`SELECT body->>'markdown' FROM observation_blocks WHERE observation_id = $1::uuid`, agent.ObservationID)
	if run := "](/c/" + got[0].RunID + ")"; !strings.Contains(text, "Back to ok") || got[0].RunID == "" || !strings.Contains(text, run) {
		t.Errorf("episode section %q, want it closed and linking %s", text, run)
	}
	if n := e.scalar(`SELECT count(*)::text FROM observation_blocks WHERE observation_id = $1::uuid`, agent.ObservationID); n != "1" {
		t.Errorf("%s sections, want the one episode in the same block", n)
	}

	e.rules.value = constant(9)
	e.after(5 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 2 {
		t.Errorf("%d runs after a second episode, want 2", len(e.runs.started))
	}
	if n := e.scalar(`SELECT count(*)::text FROM observation_blocks WHERE observation_id = $1::uuid`, agent.ObservationID); n != "2" {
		t.Errorf("%s sections, want one for each episode", n)
	}
}

func TestARuleHoldWaitsBeforeItWakes(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	in := ruleInput("checkout", 5)
	in.Rule.HoldSeconds = 180
	trigger := e.trigger("Ed", agent, in)
	e.rules.value = constant(9)

	e.after(2 * time.Minute)
	e.evaluate()
	if state := e.row(trigger).RuleState.String; state != RulePend || len(e.runs.started) != 0 {
		t.Fatalf("state %q with %d runs, want pending and none", state, len(e.runs.started))
	}
	e.after(6 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Errorf("%d runs after the hold, want 1", len(e.runs.started))
	}
}

func TestARuleWithNoDataOrAFailingReadNeverWakes(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		state string
	}{
		"no data":      {signals.ErrNoData, RuleNoData},
		"a read error": {errors.New("upstream is down"), RuleError},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTriggerEnv(t)
			agent := e.create("Ed", basic("Checkout watcher"))
			trigger := e.trigger("Ed", agent, ruleInput("checkout", 5))
			e.rules.readErr = c.err

			e.after(2 * time.Minute)
			e.evaluate()
			if got := e.row(trigger).RuleState.String; got != c.state || len(e.runs.started) != 0 || len(e.wakes(agent)) != 0 {
				t.Errorf("state %q, %d runs, %d wakes, want %s and no wake", got, len(e.runs.started), len(e.wakes(agent)), c.state)
			}
		})
	}
}

func TestARuleOfAUserWhoIsNotAnAdminReadsOnlyWhatEveryoneReads(t *testing.T) {
	e := newTriggerEnv(t)
	e.trigger("Ed", e.create("Ed", basic("Checkout watcher")), ruleInput("checkout", 5))
	e.trigger("Ada", e.create("Ada", basic("Admin watcher")), ruleInput("checkout", 5))

	e.after(2 * time.Minute)
	e.evaluate()
	slices.Sort(e.rules.audience)
	if !slices.Equal(e.rules.audience, []datasource.Audience{datasource.AudienceCaller, datasource.AudienceEveryone}) {
		t.Errorf("the rules read for %q, want the Admin's own access and everyone's", e.rules.audience)
	}
}

func TestRulesOnTheSameSeriesShareOneRead(t *testing.T) {
	e := newTriggerEnv(t)
	first := e.create("Ed", basic("Checkout watcher"))
	second := e.create("Ed", basic("Cart watcher"))
	other := e.create("Eve", basic("Eve's watcher"))
	e.trigger("Ed", first, ruleInput("checkout", 5))
	e.trigger("Ed", second, ruleInput("cart", 5))
	e.trigger("Eve", other, ruleInput("cart", 5))

	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.rules.reads) != 2 {
		t.Fatalf("%d series reads for three rules over one series by two owners, want 2", len(e.rules.reads))
	}
	for _, read := range e.rules.reads {
		if read.To.Sub(read.From) > time.Hour || read.Step == 0 || read.Service != "" {
			t.Errorf("read %+v, want a bounded one for every service", read)
		}
	}
}

func TestAnEventTriggerWakesOnlyOnEventsAfterItWasMade(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "Before"}); err != nil {
		t.Fatal(err)
	}
	trigger := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))

	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Fatal("an event from before the trigger woke the agent")
	}
	made, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "After"})
	if err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if len(e.runs.started) != 1 || e.runs.by[0].ID != e.users["Ed"].ID {
		t.Fatalf("%d runs as %v, want one as the owner", len(e.runs.started), e.runs.by)
	}
	if scope := e.runs.scopes[0]; scope.TriggerID != trigger.ID || scope.Hop != 1 {
		t.Errorf("scope %+v", scope)
	}
	if got := e.wakes(agent); len(got) != 1 || !strings.Contains(got[0].Summary, made.ID) {
		t.Errorf("wakes %+v, want the new observation in the summary", got)
	}
	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Error("the same event woke the agent twice")
	}
}

func TestAnEventTriggerMadeWithItsAgentIsNotWokenByThatAgentsOwnObservation(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", withTriggers(basic("Checkout watcher"), eventInput(activity.TypeObservationCreated)))

	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Fatalf("the agent was woken %d times by the observation made with it", len(e.runs.started))
	}
	made, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "After"})
	if err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if got := e.wakes(agent); len(got) != 1 || !strings.Contains(got[0].Summary, made.ID) {
		t.Errorf("wakes %+v, want one for the later observation", got)
	}
}

func TestAnEventTriggerReadsOnlyWhatItsOwnerMaySee(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))
	if _, err := e.notes.Create(t.Context(), e.users["Eve"], observations.CreateInput{Title: "Eve's private notes"}); err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Error("an event in Eve's personal folder woke Ed's agent")
	}
}

func (e *triggerEnv) rawRun(agentID string, hop int) string {
	e.t.Helper()
	return e.scalar(`INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, agent_id, input)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', 'user', $1, 'Ed', 'agent', 'succeeded', $2::uuid,
			jsonb_build_object('prompt', 'p', 'scope', jsonb_build_object('agent', jsonb_build_object('id', $2::text, 'hop', $3::int))))
		RETURNING id::text`, e.users["Ed"].ID, agentID, hop)
}

func TestAnEventCauseDropsSelfTriggersAndCarriesTheHop(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	other := e.create("Ed", basic("Other watcher"))
	trigger := e.trigger("Ed", agent, eventInput(activity.TypeObservationBlockAdded))
	row, err := e.service.store.get(t.Context(), e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	fromRun := func(runID, target string) activity.Event {
		return activity.Event{Type: activity.TypeObservationBlockAdded, TargetKind: "observation", TargetID: target, Actor: actor.Actor{RunID: runID}}
	}

	for name, c := range map[string]struct {
		event   activity.Event
		wantOK  bool
		wantHop int
	}{
		"an event on the agent's own observation": {fromRun("", agent.ObservationID), false, 0},
		"an event on the agent itself":            {fromRun("", agent.ID), false, 0},
		"a run of the same agent":                 {fromRun(e.rawRun(agent.ID, 1), other.ObservationID), false, 0},
		"a user's change":                         {fromRun("", other.ObservationID), true, 0},
		"a run of another agent at hop 1":         {fromRun(e.rawRun(other.ID, 1), other.ObservationID), true, 1},
		"a run of another agent at hop 2":         {fromRun(e.rawRun(other.ID, 2), other.ObservationID), true, 2},
		"a run that is gone":                      {fromRun("0190a5c0-0000-7000-8000-0000000000aa", other.ObservationID), true, 0},
	} {
		cause, ok := e.service.eventCause(t.Context(), e.row(trigger), row, c.event)
		if ok != c.wantOK || cause.Hop != c.wantHop {
			t.Errorf("%s: ok %v hop %d, want %v and %d", name, ok, cause.Hop, c.wantOK, c.wantHop)
		}
	}
}

func TestAWakeFollowsTheBrakesInOrder(t *testing.T) {
	type step struct {
		hop     int
		key     string
		before  func(e *triggerEnv, agent Agent)
		advance time.Duration
		reason  string
	}
	steady := func(*triggerEnv, Agent) {}
	for name, c := range map[string]struct {
		cooldown int
		steps    []step
	}{
		"the first wake goes through":     {0, []step{{key: "a", before: steady}}},
		"a second cause inside cooldown":  {3600, []step{{key: "a", before: steady}, {key: "b", before: steady, advance: time.Minute, reason: ReasonCooldown}}},
		"a second cause after cooldown":   {600, []step{{key: "a", before: steady}, {key: "b", before: steady, advance: 11 * time.Minute}}},
		"the same cause twice":            {0, []step{{key: "a", before: steady}, {key: "a", before: steady, reason: ReasonDuplicate}}},
		"the same cause after the window": {0, []step{{key: "a", before: steady}, {key: "a", before: steady, advance: 11 * time.Minute}}},
		"a chain that reaches hop 3":      {0, []step{{key: "a", hop: 2, before: steady}}},
		"a chain past hop 3":              {0, []step{{key: "a", hop: 3, before: steady, reason: ReasonHopLimit}}},
		"an agent its owner paused": {0, []step{{key: "a", reason: string(StatePaused), before: func(e *triggerEnv, a Agent) {
			if _, err := e.service.Pause(e.t.Context(), e.users["Ed"], e.id(a)); err != nil {
				e.t.Fatal(err)
			}
		}}}},
		"an agent an Admin paused": {0, []step{{key: "a", reason: string(StatePausedAdmin), before: func(e *triggerEnv, _ Agent) {
			if _, err := e.service.PauseAll(e.t.Context(), e.users["Ada"]); err != nil {
				e.t.Fatal(err)
			}
		}}}},
		"the built-in agent off for the workspace": {0, []step{{key: "a", reason: ReasonBuiltinAgentOff, before: func(e *triggerEnv, _ Agent) { e.builtIn(false) }}}},
		"the built-in agent off before every other brake": {0, []step{{key: "a", hop: 3, reason: ReasonBuiltinAgentOff, before: func(e *triggerEnv, a Agent) {
			e.builtIn(false)
			if _, err := e.service.Pause(e.t.Context(), e.users["Ed"], e.id(a)); err != nil {
				e.t.Fatal(err)
			}
		}}}},
		"an agent that spent its budget": {0, []step{{key: "a", reason: string(StatePausedBudget), before: func(e *triggerEnv, a Agent) {
			e.d.Exec(e.t, `UPDATE agents SET state = 'paused_budget' WHERE id = $1::uuid`, a.ID)
		}}}},
		"an agent over its monthly budget": {0, []step{{key: "a", reason: ReasonBudgetSpent, before: func(e *triggerEnv, a Agent) {
			e.spend(a, "succeeded", `{"cost_usd":1000,"model_calls":3}`, "", e.base.Add(-time.Minute))
		}}}},
		"an agent whose month is held by queued runs": {0, []step{{key: "a", reason: ReasonBudgetSpent, before: func(e *triggerEnv, a Agent) {
			e.run(a, runSpec{status: "queued", created: e.base.Add(-time.Minute), cap: DefaultMonthlyCapUSD})
		}}}},
		"an agent whose model has no price": {0, []step{{key: "a", reason: ReasonModelUnpriced, before: func(e *triggerEnv, _ Agent) { e.unpriced = true }}}},
		"an agent whose owner lost access":  {0, []step{{key: "a", reason: string(StateStoppedLostAccess), before: func(e *triggerEnv, _ Agent) { e.hidden["loki"] = true }}}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTriggerEnv(t)
			agent := e.create("Ed", Input{Name: "Checkout watcher", Instructions: "x", DatasourceUIDs: []string{"loki"}})
			zero := c.cooldown
			in := schedule(3600)
			in.CooldownSeconds = &zero
			trigger := e.trigger("Ed", agent, in)
			started := 0
			for i, s := range c.steps {
				s.before(e, agent)
				e.at(e.service.now().Add(s.advance))
				fired, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "because", Key: s.key, Hop: s.hop})
				if err != nil {
					t.Fatalf("step %d: %v", i, err)
				}
				wantOutcome := OutcomeWoke
				if s.reason != "" {
					wantOutcome = OutcomeRefused
				}
				if fired.Outcome != wantOutcome || fired.Reason != s.reason {
					t.Errorf("step %d: outcome %q reason %q, want %q %q", i, fired.Outcome, fired.Reason, wantOutcome, s.reason)
				}
				if s.reason == "" {
					started++
				}
			}
			if len(e.runs.started) != started {
				t.Errorf("%d runs, want %d", len(e.runs.started), started)
			}
			if started == 0 && len(e.runs.started) != 0 {
				t.Error("a refused wake started a run")
			}
		})
	}
}

func TestARefusedWakeIsRecordedToldAndRateLimited(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	trigger := e.trigger("Ed", agent, schedule(3600))
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}

	first, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "because", Key: "a"})
	if err != nil || first.Outcome != OutcomeRefused || first.Reason != string(StatePaused) {
		t.Fatalf("first %+v %v, want refused for paused", first, err)
	}
	second, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "again", Key: "b"})
	if err != nil || second.ID.Valid {
		t.Fatalf("second %+v %v, want no second record inside the spacing", second, err)
	}
	if n := e.scalar(`SELECT count(*)::text FROM activity WHERE type = 'custom_agent.wake_refused'`); n != "1" {
		t.Errorf("%s refusal rows, want 1", n)
	}
	items := e.inbox("Eve")
	if len(items) != 1 || items[0].Reason != activity.ReasonCustomAgentWake || !strings.Contains(items[0].Excerpt, "paused") {
		t.Errorf("Eve's inbox %+v, want the refusal with its reason", items)
	}

	e.at(e.service.now().Add(11 * time.Minute))
	third, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "later", Key: "c"})
	if err != nil || !third.ID.Valid {
		t.Errorf("third %+v %v, want a new record after the spacing", third, err)
	}
	if len(e.runs.started) != 0 {
		t.Error("a paused agent ran")
	}
}

func TestATriggerOnAnAgentWhoseOwnerIsGoneStartsNothing(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ed", agent, schedule(60))
	delete(e.known, e.users["Ed"].ID)

	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Error("an agent whose owner is gone ran")
	}
	if got, err := e.service.Get(t.Context(), e.users["Ada"], e.id(agent)); err != nil || got.State != StateStoppedLostAccess {
		t.Errorf("state %v %v, want stopped_lost_access", got.State, err)
	}
}

func TestATriggerOnAnAgentWhoseOwnerWasRemovedFromTheWorkspaceStartsNothing(t *testing.T) {
	e := newTriggerEnv(t)
	principals, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "http", Host: "observebase.test"}}, e.d.Queries(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	e.members = principals
	agent := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ed", agent, schedule(60))
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, e.users["Ed"].ID)

	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Error("an agent whose owner left the workspace ran")
	}
	if got, err := e.service.Get(t.Context(), e.users["Ada"], e.id(agent)); err != nil || got.State != StateStoppedLostAccess {
		t.Errorf("state %v %v, want stopped_lost_access", got.State, err)
	}
}

func TestATriggerOnAnAgentWhoseOwnerLostAccessStartsNothing(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", Input{Name: "Checkout watcher", Instructions: "x", DatasourceUIDs: []string{"loki"}})
	e.trigger("Ed", agent, schedule(60))
	e.hidden["loki"] = true

	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Error("an agent whose owner lost a datasource ran")
	}
	got := e.wakes(agent)
	if len(got) != 1 || got[0].Outcome != OutcomeRefused || got[0].Reason != string(StateStoppedLostAccess) {
		t.Errorf("wakes %+v, want one refusal for lost access", got)
	}
}

func TestAFailedRunStartIsRecordedAsARefusedWake(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, schedule(3600))
	e.runs.failure = errors.New("queue is down")

	got, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "because", Key: "a"})
	if err != nil || got.Outcome != OutcomeRefused || got.Reason != ReasonStartFailed {
		t.Errorf("wake %+v %v, want refused with start_failed", got, err)
	}
}

func (e *triggerEnv) refuseFirings() (restore func()) {
	e.t.Helper()
	e.d.Exec(e.t, `CREATE FUNCTION refuse_firing() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'firing refused'; END $$`)
	e.d.Exec(e.t, `CREATE TRIGGER refuse_firing BEFORE INSERT ON agent_trigger_firings FOR EACH ROW EXECUTE FUNCTION refuse_firing()`)
	return func() { e.d.Exec(e.t, `DROP TRIGGER refuse_firing ON agent_trigger_firings`) }
}

func TestAnEventWakeWhoseFiringIsNotRecordedAfterItsRunWasQueuedIsNotReplayed(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))
	e.evaluate()
	parked := e.row(trigger)
	if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "After"}); err != nil {
		t.Fatal(err)
	}

	restore := e.refuseFirings()
	if err := e.service.EvaluateTriggers(t.Context()); err != nil {
		t.Errorf("evaluate with the firing refused: %v, want the queued run taken as a wake", err)
	}
	restore()
	moved := e.row(trigger)
	if moved.CursorXid == parked.CursorXid && moved.CursorSeq == parked.CursorSeq {
		t.Error("the cursor stayed on the event whose run was queued")
	}
	if err := e.service.EvaluateTriggers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(e.runs.started) != 1 {
		t.Errorf("%d runs, want the one queued run and no replay", len(e.runs.started))
	}
	if got := e.wakes(agent); len(got) != 0 {
		t.Errorf("wakes %+v, want none recorded", got)
	}
}

func TestAScheduleWakeWhoseFiringIsNotRecordedAfterItsRunWasQueuedIsNotReplayed(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, schedule(60))
	e.after(2 * time.Minute)

	restore := e.refuseFirings()
	if err := e.service.EvaluateTriggers(t.Context()); err != nil {
		t.Errorf("evaluate with the firing refused: %v, want the queued run taken as a wake", err)
	}
	restore()
	if due := e.row(trigger).NextDueAt.Time; !due.After(e.service.now()) {
		t.Errorf("next due %v, want the schedule moved on past now", due)
	}
	if err := e.service.EvaluateTriggers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(e.runs.started) != 1 {
		t.Errorf("%d runs, want the one queued run and no replay", len(e.runs.started))
	}
}

func TestARuleWakeWhoseFiringIsNotRecordedIsNotLeftFiringAndWakesAgain(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, ruleInput("checkout", 5))
	e.rules.value = constant(9)
	e.after(2 * time.Minute)

	restore := e.refuseFirings()
	err := e.service.EvaluateTriggers(t.Context())
	restore()
	if !errors.Is(err, errFiringUnrecorded) || len(e.runs.started) != 1 {
		t.Fatalf("evaluate %v with %d runs, want the unrecorded firing reported after one run", err, len(e.runs.started))
	}
	row := e.row(trigger)
	if row.RuleState.String == RuleFiring || row.RuleFiringID.Valid {
		t.Errorf("rule %q with firing %v, want it neither firing nor holding a firing id", row.RuleState.String, row.RuleFiringID)
	}

	e.after(3 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 2 {
		t.Errorf("%d runs, want the rule to wake again once its firing can be recorded", len(e.runs.started))
	}
	if row := e.row(trigger); row.RuleState.String != RuleFiring || !row.RuleFiringID.Valid {
		t.Errorf("rule %q with firing %v, want it firing with its firing id", row.RuleState.String, row.RuleFiringID)
	}
}

func TestCreatingTriggersFollowsTheModeOfTheServerAndTheLimits(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))

	if got := e.trigger("Ed", agent, schedule(60)); got.State != TriggerActive {
		t.Errorf("state %q on a replay server, want active", got.State)
	}
	e.service.TriggersStartPaused = true
	started := e.trigger("Ed", agent, schedule(60))
	if started.State != TriggerPaused {
		t.Fatalf("state %q on a real provider, want paused", started.State)
	}
	e.after(5 * time.Minute)
	e.evaluate()
	if n := len(e.runs.started); n != 1 {
		t.Errorf("%d runs, want only the active trigger's", n)
	}
	active := TriggerActive
	got, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, started.ID), TriggerPatch{State: &active})
	if err != nil || got.State != TriggerActive {
		t.Errorf("a user turning it on: %+v %v", got, err)
	}

	for len(e.mustList(agent)) < MaxTriggersPerAgent {
		e.trigger("Ed", agent, schedule(60))
	}
	_, err = e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), schedule(60))
	wantInvalid(t, err, CodeTriggerLimit)
}

func TestARealProviderRefusesATriggerCreatedActiveAndSaysWhoTurnsItOn(t *testing.T) {
	e := newTriggerEnv(t)
	e.service.TriggersStartPaused = true
	agent := e.create("Ed", basic("Checkout watcher"))
	active, paused := TriggerActive, TriggerPaused

	in := schedule(60)
	in.State = &active
	_, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), in)
	wantInvalid(t, err, CodeInvalidTrigger)
	if !strings.Contains(err.Error(), "update") {
		t.Errorf("message %q, want a hint that a user turns it on with an update", err)
	}
	if n := len(e.mustList(agent)); n != 0 {
		t.Errorf("%d triggers saved by a refused create", n)
	}
	in.State = &paused
	if got, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), in); err != nil || got.State != TriggerPaused {
		t.Errorf("an explicit paused create: %+v %v", got, err)
	}
	if _, err := e.service.Backtest(t.Context(), e.users["Ed"], e.id(agent), TriggerInput{Kind: KindSchedule, Schedule: &ScheduleFilter{IntervalSeconds: 60}, State: &active}, 0); err != nil {
		t.Errorf("a backtest creates nothing and is not refused for its state: %v", err)
	}

	body := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/"+agent.ID+"/triggers", `{"kind":"schedule","schedule":{"interval_seconds":60},"state":"active"}`), http.StatusUnprocessableEntity)
	if body["code"] != CodeInvalidTrigger {
		t.Errorf("API code %v, want %s", body["code"], CodeInvalidTrigger)
	}
}

func (e *triggerEnv) mustList(agent Agent) []Trigger {
	e.t.Helper()
	got, err := e.service.ListTriggers(e.t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAWorkspaceHoldsAtMostTwoHundredRuleTriggers(t *testing.T) {
	e := newTriggerEnv(t)
	for i := range MaxRulesPerWorkspace / MaxTriggersPerAgent {
		filled := e.create("Ed", basic(fmt.Sprintf("Watcher %d", i)))
		for range MaxTriggersPerAgent {
			_, err := e.d.DB.Queries().InsertAgentTrigger(t.Context(), dbsqlc.InsertAgentTriggerParams{
				AgentID: e.id(filled), Kind: KindRule, Filter: []byte(`{}`), State: TriggerPaused,
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	agent := e.create("Ed", basic("Checkout watcher"))

	_, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), ruleInput("checkout", 5))
	wantInvalid(t, err, CodeTriggerLimit)
	if _, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), schedule(60)); err != nil {
		t.Errorf("a schedule is not a rule: %v", err)
	}
}

func TestTriggerInputIsCheckedBeforeItIsStored(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", Input{Name: "Checkout watcher", Instructions: "x", DatasourceUIDs: []string{"loki"}})
	longCooldown := int(MaxCooldown/time.Second) + 1
	badRule := func(change func(*RuleFilter)) TriggerInput {
		in := ruleInput("checkout", 5)
		in.Rule.DatasourceUID = "loki"
		change(in.Rule)
		return in
	}
	folder := "0190a5c0-0000-7000-8000-0000000000ff"

	for name, c := range map[string]struct {
		in   TriggerInput
		code string
	}{
		"a schedule under a minute":          {schedule(30), CodeInvalidTrigger},
		"a schedule over a week":             {schedule(int(MaxInterval/time.Second) + 1), CodeInvalidTrigger},
		"an unknown kind":                    {TriggerInput{Kind: "cron"}, CodeInvalidTrigger},
		"a schedule without an interval":     {TriggerInput{Kind: KindSchedule}, CodeInvalidTrigger},
		"a cooldown past a week":             {TriggerInput{Kind: KindSchedule, Schedule: &ScheduleFilter{IntervalSeconds: 60}, CooldownSeconds: &longCooldown}, CodeInvalidTrigger},
		"an event with no types":             {eventInput(), CodeInvalidTrigger},
		"an unknown event type":              {eventInput("made.up"), CodeInvalidTrigger},
		"an administrative event type":       {eventInput(activity.TypeUserRoleChanged), CodeInvalidTrigger},
		"an event on a bad folder id":        {TriggerInput{Kind: KindEvent, Event: &EventFilter{Types: []string{activity.TypeObservationCreated}, FolderID: "x"}}, CodeInvalidTrigger},
		"an event on a folder not readable":  {TriggerInput{Kind: KindEvent, Event: &EventFilter{Types: []string{activity.TypeObservationCreated}, FolderID: folder}}, CodeScopeNotRead},
		"an event on an observation hidden":  {TriggerInput{Kind: KindEvent, Event: &EventFilter{Types: []string{activity.TypeObservationCreated}, ObservationID: folder}}, CodeScopeNotRead},
		"an event on a bad alert rule id":    {ofRule("x", activity.TypeAlertOpened), CodeInvalidTrigger},
		"an event on no alert rule":          {ofRule(folder, activity.TypeAlertOpened), CodeScopeNotRead},
		"an alert rule on one dashboard":     {TriggerInput{Kind: KindEvent, Event: &EventFilter{Types: []string{activity.TypeAlertOpened}, AlertRuleID: folder, DashboardID: folder}}, CodeInvalidTrigger},
		"other activity of an alert rule":    {ofRule(folder, activity.TypeAlertOpened, activity.TypeObservationCreated), CodeInvalidTrigger},
		"a rule with an unknown signal":      {badRule(func(r *RuleFilter) { r.Signal = "cpu" }), CodeInvalidTrigger},
		"a rule with a bad service":          {badRule(func(r *RuleFilter) { r.Service = "a{b}" }), CodeInvalidTrigger},
		"a rule with a bad comparison":       {badRule(func(r *RuleFilter) { r.Comparison = "equal" }), CodeInvalidTrigger},
		"a rule with a hold over six hours":  {badRule(func(r *RuleFilter) { r.HoldSeconds = 7 * 3600 }), CodeInvalidTrigger},
		"a rule on another datasource":       {ruleInput("checkout", 5), CodeInvalidTrigger},
		"a rule with an interval of seconds": {badRule(func(r *RuleFilter) { r.IntervalSeconds = 10 }), CodeInvalidTrigger},
	} {
		_, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), c.in)
		var invalid *InvalidInputError
		if !errors.As(err, &invalid) || invalid.Code != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
	if n := len(e.mustList(agent)); n != 0 {
		t.Errorf("%d triggers stored from refused input", n)
	}
}

func TestOnlyTheOwnerOrAnAdminChangesTriggers(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	made := e.trigger("Ed", agent, schedule(60))

	if _, err := e.service.CreateTrigger(t.Context(), e.users["Eve"], e.id(agent), schedule(60)); err == nil {
		t.Error("another editor made a trigger")
	}
	if _, err := e.service.CreateTrigger(t.Context(), e.users["Vic"], e.id(agent), schedule(60)); err == nil {
		t.Error("a viewer made a trigger")
	}
	if err := e.service.DeleteTrigger(t.Context(), e.users["Eve"], e.id(agent), mustUUID(t, made.ID)); err == nil {
		t.Error("another editor deleted a trigger")
	}
	if _, err := e.service.CreateTrigger(t.Context(), e.users["Ada"], e.id(agent), schedule(120)); err != nil {
		t.Errorf("an Admin: %v", err)
	}
	if runs := len(e.runs.started); runs != 0 {
		t.Errorf("%d runs started by changing triggers", runs)
	}
}

func TestAMemberWhoCannotViewTheObservationReadsOnlyTheKindAndTimesOfTriggers(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ed", agent, schedule(3600))
	e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))

	got, err := e.service.ListTriggers(t.Context(), e.users["Vic"], e.id(agent))
	if err != nil || len(got) != 2 {
		t.Fatalf("triggers = %+v, %v; want both", got, err)
	}
	for _, trigger := range got {
		wantKeys(t, "a "+trigger.Kind+" trigger", TriggerJSONOf(trigger), "agent_id", "id", "kind", "next_due_at", "schedule")
	}
	if at := got[0]; at.Kind != KindSchedule || at.Schedule == nil || at.Schedule.IntervalSeconds != 3600 || at.NextDueAt == nil {
		t.Errorf("the schedule = %+v, want its times", at)
	}
	if on := got[1]; on.Kind != KindEvent || on.Event != nil || on.Schedule != nil {
		t.Errorf("the event trigger = %+v, want its kind only", on)
	}
}

func TestUpdatingAndDeletingATriggerIsAuditedAndRearmed(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	made := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))
	id, agentID := mustUUID(t, made.ID), e.id(agent)
	before := e.row(made)

	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, id, TriggerPatch{}); !errors.Is(err, ErrNothingChanged) {
		t.Errorf("an empty patch: %v", err)
	}
	paused := TriggerPaused
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, id, TriggerPatch{State: &paused}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "While paused"}); err != nil {
		t.Fatal(err)
	}
	active := TriggerActive
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, id, TriggerPatch{State: &active}); err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Error("an event from while the trigger was paused woke the agent after resume")
	}
	if after := e.row(made); after.CursorSeq.Int64 < before.CursorSeq.Int64 {
		t.Errorf("cursor moved back from %d to %d", before.CursorSeq.Int64, after.CursorSeq.Int64)
	}
	cooldown := 120
	got, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, id, TriggerPatch{
		Event: &EventFilter{Types: []string{activity.TypeObservationUpdated}}, CooldownSeconds: &cooldown,
	})
	if err != nil || got.Event.Types[0] != activity.TypeObservationUpdated || got.CooldownSeconds != 120 {
		t.Fatalf("updated %+v %v", got, err)
	}
	if err := e.service.DeleteTrigger(t.Context(), e.users["Ed"], agentID, id); err != nil {
		t.Fatal(err)
	}
	if err := e.service.DeleteTrigger(t.Context(), e.users["Ed"], agentID, id); !errors.Is(err, ErrTriggerNotFound) {
		t.Errorf("a second delete: %v", err)
	}
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, id, TriggerPatch{State: &paused}); !errors.Is(err, ErrTriggerNotFound) {
		t.Errorf("updating a deleted trigger: %v", err)
	}
	for action, want := range map[string]int{
		"custom_agent.trigger_create": 1, "custom_agent.trigger_pause": 1, "custom_agent.trigger_resume": 1,
		"custom_agent.trigger_update": 1, "custom_agent.trigger_delete": 1,
	} {
		if got := len(e.d.AuditEvents(t, action)); got != want {
			t.Errorf("%d %s events, want %d", got, action, want)
		}
	}
}

func TestDeletingAnAgentRemovesItsTriggersAndKeepsItsWakes(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, schedule(3600))
	if _, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "because", Key: "a"}); err != nil {
		t.Fatal(err)
	}
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	if n := e.scalar(`SELECT concat_ws('/', (SELECT count(*) FROM agent_triggers), (SELECT count(*) FROM agent_trigger_firings))`); n != "0/1" {
		t.Errorf("triggers and wakes left = %s, want 0/1", n)
	}
}

func TestWakesPageNewestFirstAndFilterByTrigger(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	a := e.trigger("Ed", agent, schedule(3600))
	b := e.trigger("Ed", agent, schedule(7200))
	for i, trigger := range []Trigger{a, b, a} {
		if _, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger), Summary: "because", Key: string(rune('a' + i))}); err != nil {
			t.Fatal(err)
		}
	}
	page, next, err := e.service.Wakes(t.Context(), e.users["Ed"], e.id(agent), nil, "", 2)
	if err != nil || len(page) != 2 || next == "" {
		t.Fatalf("page %+v next %q %v", page, next, err)
	}
	rest, next, err := e.service.Wakes(t.Context(), e.users["Ed"], e.id(agent), nil, next, 2)
	if err != nil || len(rest) != 1 || next != "" {
		t.Fatalf("rest %+v next %q %v", rest, next, err)
	}
	only := mustUUID(t, a.ID)
	if got, _, _ := e.service.Wakes(t.Context(), e.users["Ed"], e.id(agent), &only, "", 10); len(got) != 2 {
		t.Errorf("%d wakes of one trigger, want 2", len(got))
	}
	if _, _, err := e.service.Wakes(t.Context(), e.users["Ed"], e.id(agent), nil, "garbage", 10); !errors.Is(err, ErrInvalidCursor) {
		t.Errorf("a bad cursor: %v", err)
	}
	listed := e.mustList(agent)
	if len(listed) != 2 || listed[0].Last == nil || listed[0].Last.Outcome != OutcomeWoke {
		t.Errorf("triggers %+v, want each with its last firing", listed)
	}
}

func TestBacktestsAreReadOnlyAndCountWhatWouldHaveWoken(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	id := e.id(agent)
	e.spend(agent, "succeeded", `{"cost_usd":0.4,"model_calls":3}`, "", e.base.Add(-time.Hour))
	hour := 3600
	runsBefore := e.scalar(`SELECT count(*)::text FROM runs`)

	every := schedule(3600)
	every.CooldownSeconds = &hour
	got, err := e.service.Backtest(t.Context(), e.users["Ed"], id, every, 0)
	if err != nil || got.Kind != KindSchedule || got.WouldWake != 168 || got.To.Sub(got.From) != DefaultBacktestWindow {
		t.Fatalf("schedule backtest %+v %v, want 168 wakes over 7 days", got, err)
	}
	if got.EstimatedUSD == nil || *got.EstimatedUSD < 0.4*168-1e-6 || got.UpperBoundUSD != DefaultCostCapUSD*168 {
		t.Errorf("schedule cost %+v, want the estimate from past runs and the cap as the upper bound", got)
	}

	for range 3 {
		if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "Seen"}); err != nil {
			t.Fatal(err)
		}
	}
	e.after(time.Hour)
	zero := 0
	events := eventInput(activity.TypeObservationCreated)
	events.CooldownSeconds = &zero
	if got, err := e.service.Backtest(t.Context(), e.users["Ed"], id, events, 0); err != nil || got.Matching < 3 || got.WouldWake != got.Matching {
		t.Errorf("event backtest %+v %v, want every recent event", got, err)
	}
	events.CooldownSeconds = &hour
	if got, err := e.service.Backtest(t.Context(), e.users["Ed"], id, events, 0); err != nil || got.WouldWake != 1 {
		t.Errorf("event backtest with a cooldown %+v %v, want one wake", got, err)
	}

	e.rules.value = func(_ string, at time.Time) float64 {
		if m := at.Sub(e.base.Add(-DefaultBacktestWindow)) / time.Hour; m%48 < 2 {
			return 9
		}
		return 1
	}
	rule := ruleInput("checkout", 5)
	got, err = e.service.Backtest(t.Context(), e.users["Ed"], id, rule, 0)
	if err != nil || got.Threshold == nil || *got.Threshold != 5 || len(got.Series) == 0 || got.WouldWake < 3 || got.WouldWake > 4 {
		t.Errorf("rule backtest %+v %v, want the series and a few episodes", got, err)
	}
	e.rules.readErr = signals.ErrNoData
	if got, err := e.service.Backtest(t.Context(), e.users["Ed"], id, rule, 0); err != nil || !got.NoData || got.WouldWake != 0 {
		t.Errorf("rule backtest with no data %+v %v", got, err)
	}
	e.rules.readErr = errors.New("down")
	if _, err := e.service.Backtest(t.Context(), e.users["Ed"], id, rule, 0); err == nil {
		t.Error("a failing read gave a backtest")
	}

	if after := e.scalar(`SELECT count(*)::text FROM runs`); after != runsBefore || len(e.runs.started) != 0 {
		t.Errorf("backtests changed runs from %s to %s or started %d", runsBefore, after, len(e.runs.started))
	}
	if n := len(e.mustList(agent)); n != 0 {
		t.Errorf("%d triggers stored by backtests", n)
	}
	if _, err := e.service.Backtest(t.Context(), e.users["Eve"], id, every, 0); err == nil {
		t.Error("another editor ran a backtest")
	}
	_, err = e.service.Backtest(t.Context(), e.users["Ed"], id, schedule(5), 0)
	wantInvalid(t, err, CodeInvalidTrigger)
}

func TestABacktestReplaysTheWindowItIsGivenUpToWhatTheDatasourceKeeps(t *testing.T) {
	e := newTriggerEnv(t)
	id := e.id(e.create("Ed", basic("Checkout watcher")))
	every := schedule(3600)
	got, err := e.service.Backtest(t.Context(), e.users["Ed"], id, every, 24*time.Hour)
	if err != nil || got.WouldWake != 24 || got.To.Sub(got.From) != 24*time.Hour {
		t.Fatalf("a day's backtest %+v %v, want 24 hourly wakes", got, err)
	}
	if got, err := e.service.BacktestDraft(t.Context(), e.users["Ed"], DraftBacktestInput{Trigger: every, Window: MaxBacktestWindow}); err != nil || got.WouldWake != 720 {
		t.Errorf("a draft's 30 day backtest %+v %v, want 720 wakes", got, err)
	}
	for _, window := range []time.Duration{time.Minute, MaxBacktestWindow + time.Hour} {
		_, err := e.service.Backtest(t.Context(), e.users["Ed"], id, every, window)
		wantInvalid(t, err, CodeInvalidTrigger)
		_, err = e.service.BacktestDraft(t.Context(), e.users["Ed"], DraftBacktestInput{Trigger: every, Window: window})
		wantInvalid(t, err, CodeInvalidTrigger)
	}
	e.rules.value = func(string, time.Time) float64 { return 1 }
	e.rules.keeps = 10 * 24 * time.Hour
	got, err = e.service.Backtest(t.Context(), e.users["Ed"], id, ruleInput("checkout", 5), MaxBacktestWindow)
	if err != nil || got.To.Sub(got.From) != e.rules.keeps {
		t.Errorf("a rule over 30 days of a datasource that keeps 10 %+v %v, want it to start where the data does", got.To.Sub(got.From), err)
	}
	if last := e.rules.reads[len(e.rules.reads)-1]; last.To.Sub(last.From) != MaxBacktestWindow || last.Step <= backtestStep {
		t.Errorf("the rule read %v at %v steps, want the whole window at longer steps", last.To.Sub(last.From), last.Step)
	}
	if got := backtestStepFor(DefaultBacktestWindow); got != backtestStep {
		t.Errorf("a week's step = %v, want %v", got, backtestStep)
	}
}

func TestADraftBacktestReplaysATriggerOfAnAgentThatIsNotSaved(t *testing.T) {
	e := newTriggerEnv(t)
	runsBefore := e.scalar(`SELECT count(*)::text FROM runs`)
	agentsBefore := e.scalar(`SELECT count(*)::text FROM agents`)
	e.rules.value = func(_ string, at time.Time) float64 {
		if m := at.Sub(e.base.Add(-DefaultBacktestWindow)) / time.Hour; m%48 < 2 {
			return 9
		}
		return 1
	}
	budget := 2.0
	draft := DraftBacktestInput{Trigger: ruleInput("checkout", 5), DatasourceUIDs: []string{"prom"}, CostCapUSD: &budget}
	got, err := e.service.BacktestDraft(t.Context(), e.users["Ed"], draft)
	if err != nil || got.Threshold == nil || len(got.Series) == 0 || got.WouldWake < 3 || got.WouldWake > 4 {
		t.Fatalf("draft rule backtest %+v %v, want the series and a few episodes", got, err)
	}
	if got.EstimatedUSD != nil || got.UpperBoundUSD != budget*float64(got.WouldWake) {
		t.Errorf("draft cost %+v, want no estimate and the draft's budget as the upper bound", got)
	}

	draft.CostCapUSD = nil
	if got, err := e.service.BacktestDraft(t.Context(), e.users["Ed"], draft); err != nil || got.UpperBoundUSD != DefaultCostCapUSD*float64(got.WouldWake) {
		t.Errorf("draft without a budget %+v %v, want the default budget as the upper bound", got, err)
	}

	hour := 3600
	every := schedule(3600)
	every.CooldownSeconds = &hour
	if got, err := e.service.BacktestDraft(t.Context(), e.users["Ed"], DraftBacktestInput{Trigger: every}); err != nil || got.WouldWake != 168 {
		t.Errorf("draft schedule backtest %+v %v, want 168 wakes", got, err)
	}

	_, err = e.service.BacktestDraft(t.Context(), e.users["Ed"], DraftBacktestInput{Trigger: ruleInput("checkout", 5), DatasourceUIDs: []string{"loki"}})
	wantInvalid(t, err, CodeInvalidTrigger)
	zero := 0.0
	_, err = e.service.BacktestDraft(t.Context(), e.users["Ed"], DraftBacktestInput{Trigger: every, CostCapUSD: &zero})
	wantInvalid(t, err, CodeInvalid)
	if _, err := e.service.BacktestDraft(t.Context(), e.users["Vic"], draft); err == nil {
		t.Error("a viewer ran a draft backtest")
	}

	if after := e.scalar(`SELECT count(*)::text FROM runs`); after != runsBefore || len(e.runs.started) != 0 {
		t.Errorf("draft backtests changed runs from %s to %s or started %d", runsBefore, after, len(e.runs.started))
	}
	if after := e.scalar(`SELECT count(*)::text FROM agents`); after != agentsBefore {
		t.Errorf("draft backtests changed custom agents from %s to %s", agentsBefore, after)
	}
}

func TestTheTriggerAPISavesListsBacktestsAndDeletes(t *testing.T) {
	e := newTriggerEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"x"}`), http.StatusCreated)
	base := "/custom-agents/" + created["id"].(string)

	made := decodeBody(t, e.do("Ed", http.MethodPost, base+"/triggers", `{"kind":"schedule","schedule":{"interval_seconds":300},"cooldown_seconds":0}`), http.StatusCreated)
	id := made["id"].(string)
	if made["kind"] != "schedule" || made["state"] != "active" || made["next_due_at"] == nil || made["last_firing"] != nil {
		t.Errorf("created %v", made)
	}
	list := decodeBody(t, e.do("Ed", http.MethodGet, base+"/triggers", ""), http.StatusOK)["triggers"].([]any)
	if len(list) != 1 {
		t.Fatalf("list %v", list)
	}
	patched := decodeBody(t, e.do("Ed", http.MethodPatch, base+"/triggers/"+id, `{"state":"paused"}`), http.StatusOK)
	if patched["state"] != "paused" {
		t.Errorf("patched %v", patched)
	}
	back := decodeBody(t, e.do("Ed", http.MethodPost, base+"/triggers/backtest", `{"kind":"schedule","schedule":{"interval_seconds":3600},"cooldown_seconds":0}`), http.StatusOK)
	if back["would_wake"] != 168.0 || back["upper_bound_spend_usd"] == nil {
		t.Errorf("backtest %v", back)
	}
	wakes := decodeBody(t, e.do("Ed", http.MethodGet, base+"/wakes", ""), http.StatusOK)
	if got := wakes["wakes"].([]any); len(got) != 0 || wakes["next_cursor"] != nil {
		t.Errorf("wakes %v", wakes)
	}

	for name, c := range map[string]struct {
		as, method, target, body string
		status                   int
		code                     string
	}{
		"a bad interval":        {"Ed", http.MethodPost, base + "/triggers", `{"kind":"schedule","schedule":{"interval_seconds":5}}`, http.StatusUnprocessableEntity, CodeInvalidTrigger},
		"a body that is not it": {"Ed", http.MethodPost, base + "/triggers", `{"kind":`, http.StatusBadRequest, "invalid_request"},
		"an empty patch":        {"Ed", http.MethodPatch, base + "/triggers/" + id, `{}`, http.StatusBadRequest, "invalid_request"},
		"an unknown trigger":    {"Ed", http.MethodPatch, base + "/triggers/0190a5c0-0000-7000-8000-0000000000ff", `{"state":"active"}`, http.StatusNotFound, "not_found"},
		"a bad trigger id":      {"Ed", http.MethodDelete, base + "/triggers/x", "", http.StatusBadRequest, "invalid_request"},
		"someone else's wakes":  {"Eve", http.MethodGet, base + "/wakes", "", http.StatusNotFound, "not_found"},
		"a viewer saving":       {"Vic", http.MethodPost, base + "/triggers", `{"kind":"schedule","schedule":{"interval_seconds":60}}`, http.StatusNotFound, "not_found"},
		"a bad wakes cursor":    {"Ed", http.MethodGet, base + "/wakes?cursor=zz", "", http.StatusBadRequest, "invalid_request"},
	} {
		got := decodeBody(t, e.do(c.as, c.method, c.target, c.body), c.status)
		if got["code"] != c.code {
			t.Errorf("%s: code %v, want %s", name, got["code"], c.code)
		}
	}
	decodeBody(t, e.do("Ed", http.MethodDelete, base+"/triggers/"+id, ""), http.StatusNoContent)
	decodeBody(t, e.do("Ed", http.MethodDelete, base+"/triggers/"+id, ""), http.StatusNotFound)
}

func TestReasonTextNamesEveryRefusalReason(t *testing.T) {
	for _, reason := range []string{
		string(StatePaused), string(StatePausedBudget), string(StatePausedAdmin), string(StateStoppedLostAccess),
		ReasonHopLimit, ReasonCooldown, ReasonDuplicate, ReasonBudgetSpent, ReasonModelUnpriced, ReasonStartFailed, ReasonOwnerBelowEditor, ReasonBuiltinAgentOff, ReasonTooManyAlerts,
	} {
		if ReasonText(reason) == "" {
			t.Errorf("reason %q has no text", reason)
		}
	}
	if got := shorten(strings.Repeat("é", 400), maxSummaryRunes); len([]rune(got)) != maxSummaryRunes {
		t.Errorf("shortened to %d runes, want %d", len([]rune(got)), maxSummaryRunes)
	}
	if got := shorten("short", maxSummaryRunes); got != "short" {
		t.Errorf("shortened %q", got)
	}
}

func TestAnEventTriggerWithoutACursorParksAtTheHeadBeforeItReadsAnything(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	made, err := e.d.DB.Queries().InsertAgentTrigger(t.Context(), dbsqlc.InsertAgentTriggerParams{
		AgentID: e.id(agent), Kind: KindEvent, Filter: []byte(`{"types":["observation.created"]}`), State: TriggerActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if got := e.row(triggerOf(made)); !got.CursorXid.Valid || len(e.runs.started) != 0 {
		t.Errorf("cursor %+v with %d runs, want it parked and nothing woken", got.CursorXid, len(e.runs.started))
	}
}

func TestARuleWhoseServiceFellOutOfTheSharedReadIsReadOnItsOwn(t *testing.T) {
	e := newTriggerEnv(t)
	e.rules.capped = true
	e.rules.value = constant(9)
	agent := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ed", agent, ruleInput("checkout", 5))

	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 1 || len(e.rules.reads) != 2 || e.rules.reads[1].Service != "checkout" {
		t.Errorf("%d runs and reads %+v, want a read of the one service after the shared one was cut", len(e.runs.started), e.rules.reads)
	}
}

func TestUpdatingARuleOrAScheduleRearmsIt(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	rule := e.trigger("Ed", agent, ruleInput("checkout", 5))
	every := e.trigger("Ed", agent, schedule(3600))
	agentID := e.id(agent)

	changed := *ruleInput("checkout", 50).Rule
	got, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, mustUUID(t, rule.ID), TriggerPatch{Rule: &changed})
	if err != nil || got.Rule.Threshold != 50 || got.RuleStatus.State != RuleOK || got.RuleStatus.Value != nil {
		t.Errorf("rule %+v %v, want the new threshold and a fresh state", got, err)
	}
	faster := ScheduleFilter{IntervalSeconds: 60}
	got, err = e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, mustUUID(t, every.ID), TriggerPatch{Schedule: &faster})
	if err != nil || got.Schedule.IntervalSeconds != 60 || got.NextDueAt == nil || !got.NextDueAt.Before(e.base.Add(2*time.Minute)) {
		t.Errorf("schedule %+v %v, want it due within a minute", got, err)
	}
	bad := ScheduleFilter{IntervalSeconds: 5}
	_, err = e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, mustUUID(t, every.ID), TriggerPatch{Schedule: &bad})
	wantInvalid(t, err, CodeInvalidTrigger)
	stray := "paused"
	_, err = e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, mustUUID(t, every.ID), TriggerPatch{State: &stray, Event: &EventFilter{}})
	wantInvalid(t, err, CodeInvalidTrigger)
	odd := "sleeping"
	_, err = e.service.UpdateTrigger(t.Context(), e.users["Ed"], agentID, mustUUID(t, every.ID), TriggerPatch{State: &odd})
	wantInvalid(t, err, CodeInvalidTrigger)
}

func TestTheTriggerAPIShowsRulesEventsLastFiringsAndWhyAWakeWasRefused(t *testing.T) {
	e := newTriggerEnv(t)
	created := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"x"}`), http.StatusCreated)
	base := "/custom-agents/" + created["id"].(string)
	observation := created["observation_id"].(string)

	rule := decodeBody(t, e.do("Ed", http.MethodPost, base+"/triggers", `{"kind":"rule","cooldown_seconds":0,"rule":{"datasource_uid":"prom","signal":"error_rate","service":"checkout","comparison":"above","threshold":5,"hold_seconds":0,"interval_seconds":60}}`), http.StatusCreated)
	if rule["rule_status"].(map[string]any)["state"] != "ok" || rule["rule"].(map[string]any)["threshold"] != 5.0 {
		t.Errorf("rule %v", rule)
	}
	event := decodeBody(t, e.do("Ed", http.MethodPost, base+"/triggers", `{"kind":"event","event":{"types":["observation.created","observation.created"],"observation_id":"`+observation+`"}}`), http.StatusCreated)
	if got := event["event"].(map[string]any); len(got["types"].([]any)) != 1 || got["observation_id"] != observation || got["folder_id"] != nil {
		t.Errorf("event %v", got)
	}
	patched := decodeBody(t, e.do("Ed", http.MethodPatch, base+"/triggers/"+event["id"].(string), `{"event":{"types":["observation.updated"]},"cooldown_seconds":60}`), http.StatusOK)
	if patched["cooldown_seconds"] != 60.0 || patched["event"].(map[string]any)["types"].([]any)[0] != "observation.updated" {
		t.Errorf("patched %v", patched)
	}
	decodeBody(t, e.do("Ed", http.MethodPatch, base+"/triggers/"+rule["id"].(string), `{"rule":{"datasource_uid":"prom","signal":"p95_latency_ms","service":"cart","comparison":"below","threshold":1,"interval_seconds":120}}`), http.StatusOK)

	decodeBody(t, e.do("Ed", http.MethodPost, base+"/pause", ""), http.StatusOK)
	trigger := e.mustList(Agent{ID: created["id"].(string)})
	if err := e.service.EvaluateTriggers(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(trigger[0]), Summary: "because", Key: "k"})
	if err != nil || first.Outcome != OutcomeRefused {
		t.Fatalf("wake %+v %v", first, err)
	}
	wakes := decodeBody(t, e.do("Ed", http.MethodGet, base+"/wakes?trigger_id="+trigger[0].ID, ""), http.StatusOK)["wakes"].([]any)
	if len(wakes) != 1 || wakes[0].(map[string]any)["reason"] != "paused" || wakes[0].(map[string]any)["reason_text"] != "the agent is paused" {
		t.Errorf("wakes %v, want the refusal with its reason", wakes)
	}
	listed := decodeBody(t, e.do("Ed", http.MethodGet, base+"/triggers", ""), http.StatusOK)["triggers"].([]any)
	if listed[0].(map[string]any)["last_firing"] == nil {
		t.Errorf("triggers %v, want the last firing", listed)
	}
	decodeBody(t, e.do("Ed", http.MethodGet, base+"/wakes?trigger_id=x", ""), http.StatusBadRequest)

	e.rules.value = constant(9)
	back := decodeBody(t, e.do("Ed", http.MethodPost, base+"/triggers/backtest", `{"kind":"rule","cooldown_seconds":0,"rule":{"datasource_uid":"prom","signal":"error_rate","service":"checkout","comparison":"above","threshold":5,"interval_seconds":60}}`), http.StatusOK)
	if back["threshold"] != 5.0 || len(back["series"].([]any)) == 0 || back["would_wake"] != 1.0 {
		t.Errorf("rule backtest %v, want the series and one episode", back["would_wake"])
	}
	const draftRule = `{"trigger":{"kind":"rule","cooldown_seconds":0,"rule":{"datasource_uid":"prom","signal":"error_rate","service":"checkout","comparison":"above","threshold":5,"interval_seconds":60}},"datasource_uids":["prom"],"cost_cap_usd":2}`
	draft := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/backtest", draftRule), http.StatusOK)
	if draft["threshold"] != 5.0 || draft["would_wake"] != 1.0 || draft["estimated_spend_usd"] != nil || draft["upper_bound_spend_usd"] != 2.0 {
		t.Errorf("draft backtest %v, want the series, one episode and the draft's budget as the bound", draft)
	}
	decodeBody(t, e.do("Vic", http.MethodPost, "/custom-agents/backtest", draftRule), http.StatusForbidden)
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents/backtest", `{"trigger":{"kind":"rule"}}`), http.StatusUnprocessableEntity)
}

func TestAnEventTriggerWithACooldownWakesOncePerPageOfEvents(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	cooldown := 600
	in := eventInput(activity.TypeObservationCreated)
	in.CooldownSeconds = &cooldown
	e.trigger("Ed", agent, in)
	e.evaluate()

	for i := range 40 {
		if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: fmt.Sprintf("Burst %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Fatalf("%d runs from one page of events, want 1 inside the cooldown", len(e.runs.started))
	}
}

func TestATriggerCannotListenForWakeRecords(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	for _, typ := range []string{activity.TypeCustomAgentWoke, activity.TypeCustomAgentWakeRefused} {
		_, err := e.service.CreateTrigger(t.Context(), e.users["Ed"], e.id(agent), eventInput(typ))
		wantInvalid(t, err, CodeInvalidTrigger)
	}
}

func TestAnEpisodeBlockCarriesTheHopOfTheWakeThatWroteIt(t *testing.T) {
	e := newTriggerEnv(t)
	source := e.create("Ed", basic("Source"))
	listener := e.create("Ed", basic("Listener"))
	in := eventInput(activity.TypeObservationBlockAdded)
	in.Event.ObservationID = source.ObservationID
	e.trigger("Ed", listener, in)
	e.evaluate()
	ruleTrigger := e.trigger("Ed", source, eventInput(activity.TypeDashboardDeleted))

	wake := func(hop int, key string) {
		t.Helper()
		if _, err := e.service.Wake(t.Context(), Cause{Trigger: e.row(ruleTrigger), Summary: "episode", Key: key, Hop: hop, Episode: true}); err != nil {
			t.Fatal(err)
		}
	}
	wake(0, "first")
	e.evaluate()
	if len(e.runs.scopes) != 2 || e.runs.scopes[1].Hop != 2 {
		t.Fatalf("scopes %+v, want the listener woken at hop 2 by a wake at hop 1", e.runs.scopes)
	}

	e.after(time.Hour)
	wake(2, "second")
	e.evaluate()
	if len(e.runs.started) != 3 {
		t.Fatalf("%d runs, want the hop 3 wake and no run from the listener, which would be hop 4: %+v", len(e.runs.started), e.runs.scopes)
	}
	if got := e.wakes(listener); len(got) == 0 || got[0].Reason != ReasonHopLimit {
		t.Errorf("listener wakes %+v, want a hop_limit refusal first", got)
	}
}

func TestEditingOrResumingARuleDuringAnEpisodeClosesItAndWakesOnTheNextBreach(t *testing.T) {
	for name, patch := range map[string]func(Trigger) TriggerPatch{
		"an edit of the threshold": func(Trigger) TriggerPatch {
			rule := ruleInput("checkout", 6).Rule
			return TriggerPatch{Rule: rule}
		},
		"a pause and a resume": nil,
	} {
		t.Run(name, func(t *testing.T) {
			e := newTriggerEnv(t)
			agent := e.agentWithTell("Ed", basic("Checkout watcher"))
			trigger := e.trigger("Ed", agent, ruleInput("checkout", 5))
			e.rules.value = constant(9)
			e.after(2 * time.Minute)
			e.evaluate()
			if len(e.runs.started) != 1 {
				t.Fatalf("%d runs, want the first episode's wake", len(e.runs.started))
			}

			update := func(p TriggerPatch) {
				t.Helper()
				if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, trigger.ID), p); err != nil {
					t.Fatal(err)
				}
			}
			if patch != nil {
				update(patch(trigger))
			} else {
				paused, active := TriggerPaused, TriggerActive
				update(TriggerPatch{State: &paused})
				update(TriggerPatch{State: &active})
			}
			if e.row(trigger).RuleFiringID.Valid {
				t.Error("the open firing stayed on the trigger")
			}
			if got := e.wakes(agent); len(got) != 1 || got[0].ResolvedAt == nil {
				t.Errorf("wakes %+v, want the first episode resolved", got)
			}
			text := e.scalar(`SELECT body->>'markdown' FROM observation_blocks WHERE observation_id = $1::uuid`, agent.ObservationID)
			if strings.Contains(text, "Back to ok") || !strings.Contains(text, "was still firing") {
				t.Errorf("episode section %q, want it closed without claiming the rule recovered", text)
			}

			e.after(5 * time.Minute)
			e.evaluate()
			e.after(6 * time.Minute)
			e.evaluate()
			if len(e.runs.started) != 2 {
				t.Errorf("%d runs, want a second wake for the breach that continued", len(e.runs.started))
			}
		})
	}
}

func TestARuleWakeThatWasRefusedStaysPendingAndRetriesOnceTheAgentCanRun(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, ruleInput("checkout", 5))
	e.rules.value = constant(9)
	e.d.Exec(e.t, `UPDATE agents SET state = 'paused_budget' WHERE id = $1::uuid`, agent.ID)

	e.after(2 * time.Minute)
	e.evaluate()
	refused := e.row(trigger)
	if len(e.runs.started) != 0 || refused.RuleState.String != RulePend || refused.RuleFiringID.Valid {
		t.Fatalf("state %q with firing %v and %d runs, want pending, no episode and no run", refused.RuleState.String, refused.RuleFiringID.Valid, len(e.runs.started))
	}

	e.after(3 * time.Minute)
	e.evaluate()
	if again := e.row(trigger); again.RuleSince.Time != refused.RuleSince.Time || again.RuleState.String != RulePend {
		t.Errorf("rule since %v state %q, want the breach kept from %v", again.RuleSince.Time, again.RuleState.String, refused.RuleSince.Time)
	}

	e.d.Exec(e.t, `UPDATE agents SET state = 'active' WHERE id = $1::uuid`, agent.ID)
	e.after(4 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 1 || e.row(trigger).RuleState.String != RuleFiring {
		t.Errorf("%d runs and state %q, want one wake and firing", len(e.runs.started), e.row(trigger).RuleState.String)
	}
}

func TestDueTriggersComeOldestCheckFirstSoASlowTickCannotStarveTheRest(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	var ids []string
	for i := range 3 {
		in := ruleInput("checkout", float64(5+i))
		ids = append(ids, e.trigger("Ed", agent, in).ID)
	}
	for i, id := range []string{ids[0], ids[1], ids[2]} {
		checked := e.base.Add(time.Duration(2-i) * time.Minute)
		e.d.Exec(e.t, `UPDATE agent_triggers SET rule_checked_at = $1, next_due_at = $2 WHERE id = $3::uuid`, checked, e.base, id)
	}
	e.after(time.Hour)
	due, err := e.d.DB.Queries().ListDueAgentTriggers(t.Context(), dbsqlc.ListDueAgentTriggersParams{
		Kinds: []string{KindRule}, Now: pgtype.Timestamptz{Time: e.base.Add(time.Hour), Valid: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range due {
		got = append(got, d.ID.String())
	}
	if want := []string{ids[2], ids[1], ids[0]}; !slices.Equal(got, want) {
		t.Errorf("due order %v, want the longest unchecked first %v", got, want)
	}
}

func TestARuleReadIsBoundedByItsOwnTimeout(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	e.trigger("Ed", agent, ruleInput("checkout", 5))
	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.rules.deadline) == 0 || e.rules.deadline[0] <= 0 || e.rules.deadline[0] > ruleReadTimeout {
		t.Errorf("deadlines %v, want one of at most %v on every rule read", e.rules.deadline, ruleReadTimeout)
	}
}

func TestAPauseMadeBetweenListingAndActingStopsTheEvaluation(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))
	listed := e.row(trigger)
	id := mustUUID(t, trigger.ID)
	update := func(state string) {
		t.Helper()
		if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), id, TriggerPatch{State: &state}); err != nil {
			t.Fatal(err)
		}
	}
	listedEvaluate := func() {
		t.Helper()
		if err := e.service.evaluate(t.Context(), newTick(e.service.now()), listed); err != nil {
			t.Fatal(err)
		}
	}

	update(TriggerPaused)
	if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "While paused"}); err != nil {
		t.Fatal(err)
	}
	listedEvaluate()
	if len(e.runs.started) != 0 {
		t.Fatal("a trigger paused after it was listed woke the agent")
	}

	update(TriggerActive)
	parked := e.row(trigger)
	listedEvaluate()
	if len(e.runs.started) != 0 {
		t.Error("the stale trigger replayed an event the resume had skipped")
	}
	if now := e.row(trigger); now.CursorSeq.Int64 < parked.CursorSeq.Int64 || now.CursorXid.Uint64 < parked.CursorXid.Uint64 {
		t.Errorf("cursor %v %v, want it no further back than where the resume parked it %v %v", now.CursorXid, now.CursorSeq, parked.CursorXid, parked.CursorSeq)
	}
}

func TestAWriteFromAStaleReadOfATriggerChangesNothing(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))
	listed := e.row(trigger)
	paused := TriggerPaused
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, trigger.ID), TriggerPatch{State: &paused}); err != nil {
		t.Fatal(err)
	}
	active := TriggerActive
	if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, trigger.ID), TriggerPatch{State: &active}); err != nil {
		t.Fatal(err)
	}
	before := e.row(trigger)
	if err := e.service.advanceCursor(t.Context(), listed, activity.At(1, 1)); err != nil {
		t.Fatal(err)
	}
	if after := e.row(trigger); after.CursorXid != before.CursorXid || after.CursorSeq != before.CursorSeq {
		t.Errorf("cursor %v %v, want %v %v: a stale write rewound it", after.CursorXid, after.CursorSeq, before.CursorXid, before.CursorSeq)
	}
}

func TestAnAgentIsCreatedWithItsTriggersInOneStep(t *testing.T) {
	e := newTriggerEnv(t)
	in := basic("Checkout watcher")
	in.Triggers = []TriggerInput{ruleInput("checkout", 5), eventInput(activity.TypeObservationCreated)}
	agent, err := e.service.Create(t.Context(), e.users["Ed"], in)
	if err != nil {
		t.Fatal(err)
	}
	got := e.mustList(agent)
	if len(got) != 2 || got[0].Kind != KindRule || got[1].Kind != KindEvent {
		t.Fatalf("triggers %+v, want the rule and the event", got)
	}
	if n := e.scalar(`SELECT count(*)::text FROM audit_events WHERE action = 'custom_agent.trigger_create'`); n != "2" {
		t.Errorf("%s trigger audit events, want 2", n)
	}
}

func TestACreateWithABadTriggerSavesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		triggers []TriggerInput
		code     string
	}{
		"a rule with an unknown signal after a good event": {[]TriggerInput{eventInput(activity.TypeObservationCreated), func() TriggerInput {
			bad := ruleInput("checkout", 5)
			bad.Rule.Signal = "mood"
			return bad
		}()}, CodeInvalidTrigger},
		"a trigger of an unknown kind": {[]TriggerInput{{Kind: "weekly"}}, CodeInvalidTrigger},
		"more triggers than an agent holds": {func() []TriggerInput {
			out := make([]TriggerInput, MaxTriggersPerAgent+1)
			for i := range out {
				out[i] = schedule(3600)
			}
			return out
		}(), CodeTriggerLimit},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTriggerEnv(t)
			in := basic("Checkout watcher")
			in.Triggers = c.triggers
			_, err := e.service.Create(t.Context(), e.users["Ed"], in)
			wantInvalid(t, err, c.code)
			if n := e.scalar(`SELECT count(*)::text FROM agents WHERE owner_id IS NOT NULL`); n != "0" {
				t.Errorf("%s agents saved, want none", n)
			}
			if n := e.scalar(`SELECT count(*)::text FROM observations`); n != "0" {
				t.Errorf("%s observations made, want none", n)
			}
		})
	}
}

func TestACreateOnARealProviderStartsItsTriggersPausedAndRefusesActive(t *testing.T) {
	e := newTriggerEnv(t)
	e.service.TriggersStartPaused = true
	in := basic("Checkout watcher")
	in.Triggers = []TriggerInput{schedule(3600)}
	agent, err := e.service.Create(t.Context(), e.users["Ed"], in)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.mustList(agent); len(got) != 1 || got[0].State != TriggerPaused {
		t.Errorf("triggers %+v, want one paused", got)
	}
	active := TriggerActive
	loud := schedule(3600)
	loud.State = &active
	in.Name, in.Triggers = "Another watcher", []TriggerInput{loud}
	_, err = e.service.Create(t.Context(), e.users["Ed"], in)
	wantInvalid(t, err, CodeInvalidTrigger)
}

func TestTheTriggerJobSkipsAWorkspaceWithTheBuiltInAgentOffAndReplaysNothingWhenItIsBackOn(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	scheduled := e.trigger("Ed", agent, schedule(60))
	listening := e.trigger("Ed", agent, eventInput(activity.TypeObservationCreated))
	e.evaluate()

	e.builtIn(false)
	if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "While off"}); err != nil {
		t.Fatal(err)
	}
	e.after(2 * time.Minute)
	e.evaluate()
	e.after(10 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 0 || len(e.wakes(agent)) != 0 {
		t.Fatalf("%d runs and %d wakes while the built-in agent was off, want none and none recorded", len(e.runs.started), len(e.wakes(agent)))
	}
	if due := e.row(scheduled).NextDueAt.Time; !due.After(e.service.now()) {
		t.Errorf("the schedule is due at %v, want it moved past now so it does not fire the moment the agent is back", due)
	}

	e.builtIn(true)
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Fatalf("%d runs on the first tick back, want the missed schedule and event not replayed", len(e.runs.started))
	}
	if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "After"}); err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if len(e.runs.started) != 1 || !e.row(listening).LastWokeAt.Valid {
		t.Errorf("%d runs after an event with the agent back on, want 1", len(e.runs.started))
	}
}

func TestCustomAgentsReadAsAdminPausedWithTheirReasonWhileTheBuiltInAgentIsOffAndRunNowIsRefused(t *testing.T) {
	e := newEnv(t)
	active := e.create("Ed", basic("Active one"))
	paused := e.create("Ed", basic("Paused one"))
	if _, err := e.service.Pause(t.Context(), e.users["Ed"], e.id(paused)); err != nil {
		t.Fatal(err)
	}
	e.service.BuiltIn = func(context.Context) bool { return false }

	got, err := e.service.Get(t.Context(), e.users["Ed"], e.id(active))
	if err != nil || got.State != StatePausedAdmin || got.StateReason != ReasonBuiltinAgentOff || contains(got.AllowedActions, ActionRun) {
		t.Fatalf("an active agent reads %v / %q with %v (%v), want paused_admin, builtin_agent_off and no Run now", got.State, got.StateReason, got.AllowedActions, err)
	}
	if got, err := e.service.Get(t.Context(), e.users["Ed"], e.id(paused)); err != nil || got.State != StatePaused || got.StateReason != "" {
		t.Errorf("an agent its owner paused reads %v / %q (%v), want it unchanged", got.State, got.StateReason, err)
	}
	if stored := e.scalar(`SELECT state FROM agents WHERE id = $1::uuid`, active.ID); stored != string(StateActive) {
		t.Errorf("stored state %q, want active: nothing is written", stored)
	}
	_, err = e.service.RunNow(t.Context(), e.users["Ed"], e.id(active))
	wantInvalid(t, err, ReasonBuiltinAgentOff)
	if len(e.runs.started) != 0 {
		t.Error("Run now started a run with the built-in agent off")
	}
	if err := e.admitOwn(active.ID); err == nil {
		t.Error("Admit let a run through with the built-in agent off")
	}

	listed := func(state State) []Agent {
		t.Helper()
		got, err := e.service.List(t.Context(), e.users["Ed"], ListFilter{State: state}, httpapi.PageRequest{Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if got.Total != len(got.Agents) {
			t.Errorf("state %q: total %d for %d agents", state, got.Total, len(got.Agents))
		}
		return got.Agents
	}
	if got := listed(StateActive); len(got) != 0 {
		t.Errorf("state=active lists %d agents with the built-in agent off, want none", len(got))
	}
	if got := listed(StatePausedAdmin); len(got) != 1 || got[0].ID != active.ID || got[0].StateReason != ReasonBuiltinAgentOff {
		t.Errorf("state=paused_admin lists %+v, want the active agent with its reason", got)
	}
	if got := listed(StatePaused); len(got) != 1 || got[0].ID != paused.ID {
		t.Errorf("state=paused lists %+v, want the agent its owner paused", got)
	}

	e.service.BuiltIn = func(context.Context) bool { return true }
	if got := listed(StateActive); len(got) != 1 || got[0].ID != active.ID {
		t.Errorf("state=active lists %+v after turning it on, want the agent back", got)
	}
	back, err := e.service.Get(t.Context(), e.users["Ed"], e.id(active))
	if err != nil || back.State != StateActive || back.StateReason != "" || !contains(back.AllowedActions, ActionRun) {
		t.Errorf("after turning it on the agent reads %v / %q with %v (%v), want active and runnable", back.State, back.StateReason, back.AllowedActions, err)
	}
	if _, err := e.service.RunNow(t.Context(), e.users["Ed"], e.id(active)); err != nil {
		t.Errorf("Run now with the built-in agent on: %v", err)
	}
}

func TestADeletedAgentsScheduleNeverWakesIt(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	e.trigger("Ed", agent, schedule(60))
	if err := e.service.Delete(t.Context(), e.users["Ed"], e.id(agent)); err != nil {
		t.Fatal(err)
	}
	e.after(2 * time.Minute)
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Errorf("a deleted agent's schedule started %d runs", len(e.runs.started))
	}
	if n := e.scalar(`SELECT count(*)::text FROM agent_trigger_firings WHERE agent_id = $1`, e.id(agent)); n != "0" {
		t.Errorf("%s wakes recorded for a deleted agent", n)
	}
}
