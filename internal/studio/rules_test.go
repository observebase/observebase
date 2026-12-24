package studio

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/signals"
)

var t0 = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func above(threshold float64, holdSeconds int) RuleFilter {
	return RuleFilter{Signal: signals.SignalErrorRate, Service: "checkout", Comparison: ComparisonAbove, Threshold: threshold, HoldSeconds: holdSeconds, IntervalSeconds: 60}
}

func value(v float64) reading { return reading{kind: readingValue, value: v} }

func TestStepRuleMovesThroughItsStates(t *testing.T) {
	since := t0.Add(-3 * time.Minute)
	for _, c := range []struct {
		name        string
		was         ruleNow
		rule        RuleFilter
		got         reading
		wantState   string
		wantFire    bool
		wantResolve bool
	}{
		{"under the threshold stays ok", ruleNow{state: RuleOK}, above(5, 0), value(4), RuleOK, false, false},
		{"over with no hold fires at once", ruleNow{state: RuleOK}, above(5, 0), value(6), RuleFiring, true, false},
		{"over with a hold waits as pending", ruleNow{state: RuleOK}, above(5, 300), value(6), RulePend, false, false},
		{"pending past its hold fires", ruleNow{state: RulePend, since: &since}, above(5, 120), value(6), RuleFiring, true, false},
		{"pending within its hold keeps waiting", ruleNow{state: RulePend, since: &since}, above(5, 600), value(6), RulePend, false, false},
		{"pending that recovers goes back to ok", ruleNow{state: RulePend, since: &since}, above(5, 600), value(1), RuleOK, false, false},
		{"firing stays firing without a second wake", ruleNow{state: RuleFiring, since: &since, episode: true}, above(5, 0), value(9), RuleFiring, false, false},
		{"firing that recovers resolves", ruleNow{state: RuleFiring, since: &since, episode: true}, above(5, 0), value(1), RuleOK, false, true},
		{"equal to the threshold is not over it", ruleNow{state: RuleOK}, above(5, 0), value(5), RuleOK, false, false},
		{"below compares the other way", ruleNow{state: RuleOK}, RuleFilter{Comparison: ComparisonBelow, Threshold: 10}, value(3), RuleFiring, true, false},
		{"no data never fires", ruleNow{state: RuleOK}, above(5, 0), reading{kind: readingNoData}, RuleNoData, false, false},
		{"an error never fires", ruleNow{state: RuleOK}, above(5, 0), reading{kind: readingError}, RuleError, false, false},
		{"no data in an open episode keeps it open", ruleNow{state: RuleFiring, since: &since, episode: true}, above(5, 0), reading{kind: readingNoData}, RuleNoData, false, false},
		{"back over after no data in an open episode does not wake again", ruleNow{state: RuleNoData, since: &since, episode: true}, above(5, 0), value(9), RuleFiring, false, false},
		{"recovering after no data in an open episode resolves it", ruleNow{state: RuleNoData, since: &since, episode: true}, above(5, 0), value(1), RuleOK, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := stepRule(c.was, c.rule, t0, c.got)
			if got.state != c.wantState || got.fire != c.wantFire || got.resolve != c.wantResolve {
				t.Errorf("step %+v, want state %s fire %v resolve %v", got, c.wantState, c.wantFire, c.wantResolve)
			}
		})
	}
}

func TestReadingOfUsesTheLatestFreshPoint(t *testing.T) {
	fresh := signals.Point{At: t0.Add(-time.Minute), Value: 7}
	stale := signals.Point{At: t0.Add(-staleAfter - time.Minute), Value: 7}
	if got := readingOf(nil, t0); got.kind != readingNoData {
		t.Errorf("no points read as %+v", got)
	}
	if got := readingOf([]signals.Point{stale}, t0); got.kind != readingNoData {
		t.Errorf("a stale point read as %+v", got)
	}
	if got := readingOf([]signals.Point{stale, fresh}, t0); got.kind != readingValue || got.value != 7 {
		t.Errorf("a fresh last point read as %+v", got)
	}
}

func TestReplayRuleCountsEpisodesAndSpacedKeepsTheCooldown(t *testing.T) {
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	points := []signals.Point{
		{At: at(0), Value: 1}, {At: at(5), Value: 9}, {At: at(10), Value: 9}, {At: at(15), Value: 1},
		{At: at(20), Value: 9}, {At: at(25), Value: 1}, {At: at(30), Value: 9},
	}
	rule := above(5, 0)
	rule.IntervalSeconds = 300
	fires := replayRule(points, rule)
	if len(fires) != 3 {
		t.Fatalf("fires %v, want one for each of the three episodes", fires)
	}
	if kept := spaced(fires, 20*time.Minute); len(kept) != 2 || !kept[0].Equal(at(5)) || !kept[1].Equal(at(30)) {
		t.Errorf("a 20 minute cooldown kept %v, want the first and the last", kept)
	}
	if kept := spaced(fires, 0); len(kept) != 3 {
		t.Errorf("no cooldown kept %v, want all", kept)
	}
	held := above(5, 600)
	held.IntervalSeconds = 300
	if got := replayRule(points, held); len(got) != 0 {
		t.Errorf("a hold of 10 minutes fired %v, but no episode lasts that long", got)
	}
}

func TestRuleTextNamesTheSignalAndTheValue(t *testing.T) {
	if got := ruleSentence(above(5.5, 0)); got != "error_rate for checkout above 5.5" {
		t.Errorf("sentence %q", got)
	}
	if got := formatNumber(12); got != "12" {
		t.Errorf("number %q", got)
	}
	resolved := t0.Add(14 * time.Minute)
	text := episodeText("Checkout watcher", "error_rate for checkout above 5 (now 12.3)", "r1", t0, &episodeEnd{at: resolved})
	for _, part := range []string{"## Checkout watcher: error_rate for checkout above 5 (now 12.3)", "Fired at 2026-12-06 12:00 UTC. [Open the run](/c/r1)", "Back to ok at 2026-12-06 12:14 UTC, after 14m0s."} {
		if !strings.Contains(text, part) {
			t.Errorf("episode text %q lacks %q", text, part)
		}
	}
	if open := episodeText("A", "s", "", t0, nil); strings.Contains(open, "Back to ok") || strings.Contains(open, "Open the run") {
		t.Errorf("an open episode says it is back to ok: %q", open)
	}
	stopped := episodeText("A", "s", "", t0, &episodeEnd{at: resolved, cause: resumedWhileFiring})
	if strings.Contains(stopped, "Back to ok") || !strings.Contains(stopped, "Closed at 2026-12-06 12:14 UTC, after 14m0s: the trigger was resumed while its rule was still firing.") {
		t.Errorf("an episode closed by a resume says %q", stopped)
	}
}

func TestACooldownRefusalSaysWhenTheTriggerLastWokeAndWhenItEnds(t *testing.T) {
	trigger := func(wokeAgo time.Duration, cooldownSeconds int32) Cause {
		c := Cause{}
		c.Trigger.CooldownSeconds = cooldownSeconds
		c.Trigger.LastWokeAt = pgtype.Timestamptz{Time: t0.Add(-wokeAgo), Valid: true}
		return c
	}
	for _, tc := range []struct {
		name  string
		cause Cause
		want  string
	}{
		{"twelve minutes into thirty", trigger(12*time.Minute, 1800), "the trigger woke the agent 12m ago and is cooling down until 12:18 UTC"},
		{"over an hour", trigger(75*time.Minute, 7200), "the trigger woke the agent 1h15m ago and is cooling down until 12:45 UTC"},
		{"whole hours", trigger(2*time.Hour, 10800), "the trigger woke the agent 2h ago and is cooling down until 13:00 UTC"},
		{"seconds ago", trigger(20*time.Second, 1800), "the trigger woke the agent under a minute ago and is cooling down until 12:29 UTC"},
		{"no wake on record", Cause{}, "the trigger is cooling down after its last wake"},
	} {
		if got := refusalText(ReasonCooldown, tc.cause, t0); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := refusalText(ReasonHopLimit, Cause{}, t0); got != ReasonText(ReasonHopLimit) {
		t.Errorf("another reason: %q", got)
	}
}

func TestEveryTextNamesTheIntervalInWholeUnits(t *testing.T) {
	for seconds, want := range map[int]string{
		30:     "every 30 seconds",
		60:     "every minute",
		120:    "every 2 minutes",
		90:     "every 90 seconds",
		3600:   "every hour",
		7200:   "every 2 hours",
		5400:   "every 90 minutes",
		86400:  "every day",
		172800: "every 2 days",
	} {
		if got := everyText(seconds); got != want {
			t.Errorf("%d seconds: %q, want %q", seconds, got, want)
		}
	}
}
