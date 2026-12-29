package studio

import (
	"errors"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5/pgtype"
)

func onClock(cron, zone string) TriggerInput {
	return TriggerInput{Kind: KindSchedule, Schedule: &ScheduleFilter{Cron: cron, TimeZone: zone}}
}

func (e *triggerEnv) dueAt(t Trigger, want time.Time) {
	e.t.Helper()
	if due := e.row(t).NextDueAt.Time; !due.Equal(want) {
		e.t.Errorf("next due %v, want %v", due.UTC(), want)
	}
}

func TestACronScheduleWakesAtItsClockTimeAndOnceAfterDowntime(t *testing.T) {
	e := newTriggerEnv(t)
	e.at(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, onClock(" 0  2 * * * ", "Asia/Kolkata"))
	if *trigger.Schedule != (ScheduleFilter{Cron: "0 2 * * *", TimeZone: "Asia/Kolkata"}) {
		t.Errorf("schedule %+v, want the cron and zone alone", trigger.Schedule)
	}
	first := time.Date(2026, 12, 28, 20, 30, 0, 0, time.UTC)
	e.dueAt(trigger, first)

	e.at(first.Add(-time.Second))
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Fatal("the schedule woke the agent before its time")
	}
	e.at(first.Add(3*24*time.Hour + time.Hour))
	e.evaluate()
	e.evaluate()
	if len(e.runs.started) != 1 {
		t.Fatalf("%d runs after three missed nights, want 1", len(e.runs.started))
	}
	e.dueAt(trigger, first.Add(4*24*time.Hour))
	if got := e.wakes(agent); len(got) != 1 || got[0].Summary != "scheduled every day at 02:00 (Asia/Kolkata)" {
		t.Errorf("wakes %+v, want one with the schedule in plain words", got)
	}
}

func TestAResumedOrChangedCronScheduleIsDueAtItsNextTime(t *testing.T) {
	e := newTriggerEnv(t)
	noon := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	e.at(noon)
	agent := e.create("Ed", basic("Checkout watcher"))
	trigger := e.trigger("Ed", agent, schedule(3600))
	var id pgtype.UUID
	if err := id.Scan(trigger.ID); err != nil {
		t.Fatal(err)
	}
	change := func(patch TriggerPatch) {
		t.Helper()
		if _, err := e.service.UpdateTrigger(t.Context(), e.users["Ed"], e.id(agent), id, patch); err != nil {
			t.Fatal(err)
		}
	}
	change(TriggerPatch{Schedule: onClock("@daily", "UTC").Schedule})
	e.dueAt(trigger, noon.Add(12*time.Hour))

	paused, active := TriggerPaused, TriggerActive
	change(TriggerPatch{State: &paused})
	e.at(noon.Add(48 * time.Hour))
	change(TriggerPatch{State: &active})
	e.dueAt(trigger, noon.Add(60*time.Hour))
}

func TestACronScheduleMovesOnWhileTheBuiltInAgentIsOff(t *testing.T) {
	e := newTriggerEnv(t)
	noon := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	e.at(noon)
	trigger := e.trigger("Ed", e.create("Ed", basic("Checkout watcher")), onClock("0 13 * * *", "UTC"))
	e.builtIn(false)
	e.at(noon.Add(2 * time.Hour))
	e.evaluate()
	if len(e.runs.started) != 0 {
		t.Error("an agent that is off ran")
	}
	e.dueAt(trigger, noon.Add(25*time.Hour))
}

func TestACooldownAsLongAsTheTimeBetweenRunsSkipsNone(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout watcher"))
	hour := 3600
	e.at(time.Date(2026, 12, 28, 8, 30, 0, 0, time.UTC))
	e.trigger("Ed", agent, TriggerInput{Kind: KindSchedule, Schedule: &ScheduleFilter{Cron: "0 * * * *", TimeZone: "UTC"}, CooldownSeconds: &hour})
	for i, late := range []int{12, 5, 9, 2} {
		e.at(time.Date(2026, 12, 28, 9+i, 0, late, 0, time.UTC))
		e.evaluate()
		if len(e.runs.started) != i+1 {
			t.Fatalf("%d runs after %d hours, want one an hour", len(e.runs.started), i+1)
		}
	}
}

func TestAScheduleIsOneFormAndCanRun(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		in   ScheduleFilter
		want string
	}{
		{ScheduleFilter{Cron: "0 2 * * *", TimeZone: "UTC", IntervalSeconds: 60}, "not both"},
		{ScheduleFilter{TimeZone: "UTC", IntervalSeconds: 60}, "not both"},
		{ScheduleFilter{Cron: "0 2 * * *"}, "needs time_zone"},
		{ScheduleFilter{TimeZone: "UTC"}, "five fields"},
		{ScheduleFilter{Cron: "0 0 30 2 *", TimeZone: "UTC"}, "never runs"},
		{ScheduleFilter{Cron: "*/30 * * * * *", TimeZone: "UTC"}, "no seconds"},
		{ScheduleFilter{IntervalSeconds: 59}, "interval_seconds must be between"},
	} {
		_, err := cleanSchedule(c.in, now)
		var invalid *InvalidInputError
		if !errors.As(err, &invalid) || invalid.Code != CodeInvalidTrigger || !strings.Contains(invalid.Message, c.want) {
			t.Errorf("%+v answers %v, want %s with %q", c.in, err, CodeInvalidTrigger, c.want)
		}
	}
	for _, in := range []ScheduleFilter{{Cron: "* * * * *", TimeZone: "UTC"}, {Cron: "0 0 29 2 *", TimeZone: "UTC"}, {IntervalSeconds: 60}} {
		if got, err := cleanSchedule(in, now); err != nil || got != in {
			t.Errorf("%+v became %+v %v, want it unchanged", in, got, err)
		}
	}
}

func TestABacktestCountsTheTimesOfACron(t *testing.T) {
	e := newTriggerEnv(t)
	e.at(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC))
	id := e.id(e.create("Ed", basic("Checkout watcher")))
	for _, c := range []struct {
		cron                string
		cooldown            int
		matching, wouldWake int
	}{
		{"0 9 * * 1-5", 0, 5, 5},
		{"0 2 * * *", 0, 7, 7},
		{"0 9,10 * * *", 7200, 14, 7},
	} {
		in := onClock(c.cron, "UTC")
		in.CooldownSeconds = &c.cooldown
		got, err := e.service.Backtest(t.Context(), e.users["Ed"], id, in, 0)
		if err != nil || got.Matching != c.matching || got.WouldWake != c.wouldWake {
			t.Errorf("%s with a cooldown of %d: %d matching, %d wakes, %v; want %d and %d", c.cron, c.cooldown, got.Matching, got.WouldWake, err, c.matching, c.wouldWake)
		}
	}
}

func TestADraftKeepsACronScheduleThatOnlyDiffersInSpaces(t *testing.T) {
	kept := onClock("0 2 * * *", "Asia/Kolkata")
	spaced := onClock(" 0 2  * * *", "Asia/Kolkata")
	moved := onClock("0 2 * * *", "Europe/London")
	key := func(in TriggerInput) string { return triggerKey(in.Kind, nil, nil, in.Schedule, nil) }
	if key(kept) != key(spaced) || key(kept) == key(moved) {
		t.Error("a schedule is known by its times and its zone")
	}
}
