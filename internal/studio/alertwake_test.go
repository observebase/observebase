package studio

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

func (e *triggerEnv) alerts(status string, names ...string) {
	e.t.Helper()
	in := make([]alerts.Incoming, len(names))
	for i, name := range names {
		in[i] = alerts.Incoming{Status: status, Labels: map[string]string{"alertname": name}}
	}
	if _, err := alerts.New(e.d.DB, e.service.Access).Receive(e.t.Context(), e.users["Eve"], in); err != nil {
		e.t.Fatal(err)
	}
}

func alertWatcher(e *triggerEnv, cooldown int, types ...string) Agent {
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	in := eventInput(types...)
	in.CooldownSeconds = &cooldown
	e.trigger("Ed", agent, in)
	e.evaluate()
	return agent
}

func TestEachAlertWakesItsAgentOnceAndRepeatsDoNot(t *testing.T) {
	e := newTriggerEnv(t)
	agent := alertWatcher(e, 1800, activity.TypeAlertOpened)
	e.alerts("firing", "HighErrorRate", "SlowCheckout")
	e.evaluate()
	if len(e.runs.started) != 2 {
		t.Fatalf("%d runs for two alerts, want 2", len(e.runs.started))
	}
	e.alerts("firing", "HighErrorRate", "SlowCheckout")
	e.evaluate()
	if len(e.runs.started) != 2 {
		t.Fatalf("%d runs after a repeat, want 2", len(e.runs.started))
	}
	e.after(5 * time.Minute)
	e.alerts("resolved", "HighErrorRate")
	e.alerts("firing", "HighErrorRate")
	e.evaluate()
	if len(e.runs.started) != 2 {
		t.Fatalf("%d runs after an alert flapped inside the cooldown, want 2", len(e.runs.started))
	}
	e.after(time.Hour)
	e.alerts("resolved", "HighErrorRate")
	e.alerts("firing", "HighErrorRate")
	e.evaluate()
	if len(e.runs.started) != 3 {
		t.Fatalf("%d runs after the cooldown, want 3", len(e.runs.started))
	}
	if got, want := e.runs.scopes[0].AlertID, e.scalar(`SELECT id::text FROM alerts WHERE title = 'HighErrorRate'`); got != want {
		t.Errorf("the first run is about alert %q, want %q", got, want)
	}
	if got := e.wakes(agent)[0]; !strings.HasPrefix(got.Summary, `alert.opened on alert "HighErrorRate" `) {
		t.Errorf("summary = %q", got.Summary)
	}
}

func ofRule(id string, types ...string) TriggerInput {
	in := eventInput(types...)
	in.Event.AlertRuleID = id
	return in
}

func (e *triggerEnv) alertRule(name string) actor.Columns {
	e.t.Helper()
	rule := actor.Columns{Name: name}
	if err := rule.ID.Scan(e.scalar(`INSERT INTO alert_rules (workspace_id, name, kind, source, comparison, threshold, hold_seconds, interval_seconds, state, created_by_kind, created_by_id, created_by_name)
		SELECT workspace_id, $1, 'service_signal', '{}', 'above', 5, 0, 60, 'active', 'user', $2, 'Ed' FROM agents LIMIT 1 RETURNING id::text`, name, e.users["Ed"].ID)); err != nil {
		e.t.Fatal(err)
	}
	return rule
}

func (e *triggerEnv) alertOf(rule actor.Columns, service string) {
	e.t.Helper()
	in := alerts.RuleReport{Series: map[string]string{"service": service}, Incoming: alerts.Incoming{Status: "firing", Labels: map[string]string{"alertname": rule.Name}}}
	if err := e.d.InTx(e.t.Context(), func(q *dbsqlc.Queries) error {
		return alerts.New(e.d.DB, e.service.Access).ReceiveFromRule(e.t.Context(), q, rule, []alerts.RuleReport{in}, time.Now())
	}); err != nil {
		e.t.Fatal(err)
	}
}

func TestATriggerOnOneAlertRuleWakesOnlyOnItsAlerts(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	errorRate, latency := e.alertRule("Errors"), e.alertRule("Latency")
	in := ofRule(errorRate.ID.String(), activity.TypeAlertOpened)
	if made := e.trigger("Ed", agent, in); made.Event.AlertRuleID != errorRate.ID.String() || *TriggerJSONOf(made).Event.AlertRuleID != errorRate.ID.String() {
		t.Errorf("trigger = %+v", made.Event)
	}
	e.evaluate()
	e.alerts("firing", "Errors")
	e.alertOf(latency, "checkout")
	e.alertOf(errorRate, "checkout")
	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Errorf("%d runs, want one for the alert of the chosen rule", len(e.runs.started))
	}
	e.after(time.Hour)
	if got, err := e.service.Backtest(t.Context(), e.users["Ed"], e.id(agent), in, 0); err != nil || got.Matching != 1 {
		t.Errorf("backtest %+v %v, want 1 event", got, err)
	}
}

func TestATriggerOutlivesItsAlertRule(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	rule := e.alertRule("Errors")
	made := e.trigger("Ed", agent, ofRule(rule.ID.String(), activity.TypeAlertOpened))
	e.d.Exec(t, `DELETE FROM alert_rules WHERE id = $1`, rule.ID)
	update := func(in TriggerPatch) error {
		_, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), mustUUID(t, made.ID), in)
		return err
	}
	cooldown, paused, active := 120, TriggerPaused, TriggerActive
	for _, in := range []TriggerPatch{{CooldownSeconds: &cooldown}, {State: &paused, Event: made.Event}} {
		if err := update(in); err != nil {
			t.Errorf("%+v: %v", in, err)
		}
	}
	wantInvalid(t, update(TriggerPatch{State: &active}), CodeScopeNotRead)
}

func TestABurstOfAlertsWakesAnAgentAtMostTenTimesInACooldown(t *testing.T) {
	e := newTriggerEnv(t)
	agent := alertWatcher(e, 1800, activity.TypeAlertOpened)
	e.alerts("firing", burst(25)...)
	e.evaluate()
	if len(e.runs.started) != MaxAlertWakes {
		t.Fatalf("%d runs, want %d", len(e.runs.started), MaxAlertWakes)
	}
	if got := e.wakes(agent)[0]; got.Outcome != OutcomeRefused || got.Reason != ReasonTooManyAlerts {
		t.Errorf("last wake = %+v", got)
	}
	e.after(time.Hour)
	e.alerts("firing", "Later")
	e.evaluate()
	if len(e.runs.started) != MaxAlertWakes+1 {
		t.Errorf("%d runs after the cooldown, want %d", len(e.runs.started), MaxAlertWakes+1)
	}
}

func burst(size int) []string {
	names := make([]string, size)
	for i := range names {
		names[i] = fmt.Sprintf("Burst%d", i)
	}
	return names
}

func TestResolvedAlertsWakeAnAgentUnderTheSameLimits(t *testing.T) {
	e := newTriggerEnv(t)
	alertWatcher(e, 0, activity.TypeAlertResolved)
	e.alerts("firing", burst(25)...)
	e.alerts("resolved", burst(25)...)
	e.evaluate()
	if len(e.runs.started) != MaxAlertWakes {
		t.Errorf("%d runs, want %d", len(e.runs.started), MaxAlertWakes)
	}
}

func TestAnOpenedAlertDoesNotHideItsOwnResolution(t *testing.T) {
	e := newTriggerEnv(t)
	alertWatcher(e, 1800, activity.TypeAlertOpened, activity.TypeAlertResolved)
	e.alerts("firing", "HighErrorRate")
	e.alerts("resolved", "HighErrorRate")
	e.evaluate()
	if len(e.runs.started) != 2 {
		t.Errorf("%d runs, want one for the alert and one for its resolution", len(e.runs.started))
	}
}

func TestARefusedRepeatDoesNotHideThatAlertsWereDropped(t *testing.T) {
	e := newTriggerEnv(t)
	agent := alertWatcher(e, 1800, activity.TypeAlertOpened)
	e.alerts("firing", "HighErrorRate")
	e.alerts("resolved", "HighErrorRate")
	e.alerts("firing", "HighErrorRate")
	e.evaluate()
	if got := e.wakes(agent)[0]; got.Reason != ReasonDuplicate {
		t.Fatalf("last wake = %+v, want the repeat refused", got)
	}
	e.alerts("firing", burst(25)...)
	e.evaluate()
	if got := e.wakes(agent)[0]; got.Reason != ReasonTooManyAlerts {
		t.Errorf("last wake = %+v, want the dropped alerts named", got)
	}
}

func TestOnlyAlertsCountTowardTheLimitOfAlerts(t *testing.T) {
	e := newTriggerEnv(t)
	alertWatcher(e, 0, activity.TypeAlertOpened, activity.TypeObservationCreated)
	for range MaxAlertWakes {
		if _, err := e.notes.Create(t.Context(), e.users["Ed"], observations.CreateInput{Title: "Seen"}); err != nil {
			t.Fatal(err)
		}
	}
	e.alerts("firing", "HighErrorRate")
	e.evaluate()
	if len(e.runs.started) != MaxAlertWakes+1 {
		t.Errorf("%d runs, want %d", len(e.runs.started), MaxAlertWakes+1)
	}
}

func TestABacktestCountsAlertsAsTheTriggerWould(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	in := eventInput(activity.TypeAlertOpened)
	e.alerts("firing", "HighErrorRate", "SlowCheckout")
	e.alerts("resolved", "HighErrorRate")
	e.alerts("firing", "HighErrorRate")
	e.after(time.Hour)
	if got, err := e.service.Backtest(t.Context(), e.users["Ed"], e.id(agent), in, 0); err != nil || got.Matching != 3 || got.WouldWake != 2 {
		t.Errorf("backtest %+v %v, want 2 wakes of 3 events", got, err)
	}
	e.alerts("firing", burst(25)...)
	if got, err := e.service.Backtest(t.Context(), e.users["Ed"], e.id(agent), in, 0); err != nil || got.WouldWake != MaxAlertWakes {
		t.Errorf("backtest of a burst %+v %v, want %d wakes", got, err, MaxAlertWakes)
	}
}

func TestEventWakesFollowTheCooldownOfEachAlert(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	event := func(minute int, kind, target string) activity.Event {
		return activity.Event{Type: kind, TargetID: target, CreatedAt: start.Add(time.Duration(minute) * time.Minute)}
	}
	events := []activity.Event{
		event(0, activity.TypeAlertOpened, "a"),
		event(5, activity.TypeAlertOpened, "b"),
		event(10, activity.TypeAlertOpened, "a"),
		event(15, activity.TypeObservationCreated, "o"),
		event(40, activity.TypeAlertOpened, "a"),
		event(80, activity.TypeObservationCreated, "o"),
	}
	if got := eventWakes(events, 30*time.Minute); got != 4 {
		t.Errorf("%d wakes, want 4", got)
	}
}

func TestTheRunOfAnAlertNamesTheAlert(t *testing.T) {
	post, err := postFor(pgtype.UUID{}, dbsqlc.Agent{Name: "Checkout watcher"}, runVia{triggerID: "t", triggerKind: KindEvent, about: &revisions.ContextRef{Kind: "alert", ID: "a1", Name: "HighErrorRate"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(post.Refs), `"objects":[{"kind":"alert","id":"a1","name":"HighErrorRate"}]`) {
		t.Errorf("refs = %s", post.Refs)
	}
}

func TestAVerdictWakesAnAgentWithoutAskingForAnother(t *testing.T) {
	e := newTriggerEnv(t)
	e.alerts("firing", "HighErrorRate")
	alertWatcher(e, 0, activity.TypeAlertVerdictGiven)
	eve := e.users["Eve"]
	alert, err := db.ParseUUID(e.scalar(`SELECT id::text FROM alerts`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := activity.Append(t.Context(), e.d.Queries(), activity.Entry{
		Type: activity.TypeAlertVerdictGiven, TargetID: alert, Owner: activity.General(), Actor: actor.Actor{Kind: eve.Kind, ID: eve.ID, Name: eve.Name}, Data: map[string]string{"title": "HighErrorRate"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	e.evaluate()
	if len(e.runs.started) != 1 || e.runs.scopes[0].AlertID != "" {
		t.Errorf("started %d runs with scopes %+v, want one that owes no verdict", len(e.runs.started), e.runs.scopes)
	}
}
