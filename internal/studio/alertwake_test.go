package studio

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

func (e *triggerEnv) alerts(status string, names ...string) {
	e.t.Helper()
	in := make([]alerts.Incoming, len(names))
	for i, name := range names {
		in[i] = alerts.Incoming{Status: status, Labels: map[string]string{"alertname": name}}
	}
	if _, err := alerts.New(e.d.DB).Receive(e.t.Context(), e.users["Eve"], in); err != nil {
		e.t.Fatal(err)
	}
}

func alertWatcher(e *triggerEnv, cooldown int) Agent {
	agent := e.agentWithTell("Ed", basic("Checkout watcher"), "Eve")
	in := eventInput(activity.TypeAlertOpened)
	in.CooldownSeconds = &cooldown
	e.trigger("Ed", agent, in)
	e.evaluate()
	return agent
}

func TestEachAlertWakesItsAgentOnceAndRepeatsDoNot(t *testing.T) {
	e := newTriggerEnv(t)
	agent := alertWatcher(e, 1800)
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
	if got := e.wakes(agent)[0]; !strings.HasPrefix(got.Summary, `alert.opened on alert "HighErrorRate" `) {
		t.Errorf("summary = %q", got.Summary)
	}
}

func TestABurstOfAlertsWakesAnAgentAtMostTenTimesInACooldown(t *testing.T) {
	e := newTriggerEnv(t)
	agent := alertWatcher(e, 1800)
	names := make([]string, 25)
	for i := range names {
		names[i] = fmt.Sprintf("Burst%d", i)
	}
	e.alerts("firing", names...)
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

func TestTheRunOfAnAlertNamesTheAlert(t *testing.T) {
	post, err := postFor(pgtype.UUID{}, dbsqlc.Agent{Name: "Checkout watcher"}, runVia{triggerID: "t", triggerKind: KindEvent, about: &revisions.ContextRef{Kind: "alert", ID: "a1", Name: "HighErrorRate"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(post.Refs), `"objects":[{"kind":"alert","id":"a1","name":"HighErrorRate"}]`) {
		t.Errorf("refs = %s", post.Refs)
	}
}
