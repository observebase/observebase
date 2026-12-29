package studio

import (
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/cronspec"
)

type ScheduleFilter struct {
	Cron            string `json:"cron,omitempty"`
	TimeZone        string `json:"time_zone,omitempty"`
	IntervalSeconds int    `json:"interval_seconds,omitempty"`
}

func (f ScheduleFilter) onClock() bool { return f.Cron != "" || f.TimeZone != "" }

func (f ScheduleFilter) normal() ScheduleFilter {
	if f.onClock() {
		f.Cron = cronspec.Normal(f.Cron)
		return f
	}
	f.IntervalSeconds = intervalOr(f.IntervalSeconds)
	return f
}

func (f ScheduleFilter) words() string {
	if f.onClock() {
		return cronspec.Words(f.Cron, f.TimeZone)
	}
	return everyText(f.IntervalSeconds)
}

func (f ScheduleFilter) next() (func(time.Time) time.Time, error) {
	if !f.onClock() {
		every := time.Duration(f.IntervalSeconds) * time.Second
		return func(after time.Time) time.Time { return after.Add(every) }, nil
	}
	parsed, err := cronspec.Parse(f.Cron, f.TimeZone)
	return parsed.Next, err
}

func (f ScheduleFilter) dueAfter(now time.Time) (pgtype.Timestamptz, error) {
	next, err := f.next()
	if err != nil {
		return pgtype.Timestamptz{}, err
	}
	return pgtype.Timestamptz{Time: next(now), Valid: true}, nil
}

func (f ScheduleFilter) runsBetween(from, to time.Time) ([]time.Time, error) {
	next, err := f.next()
	if err != nil {
		return nil, err
	}
	var runs []time.Time
	for at := next(from); !at.IsZero() && !at.After(to); at = next(at) {
		runs = append(runs, at)
	}
	return runs, nil
}

func cleanScheduleTrigger(in *ScheduleFilter, now time.Time, out *cleanTrigger) error {
	if in == nil {
		return invalidTrigger("a schedule trigger needs a schedule with cron and time_zone")
	}
	clean, err := cleanSchedule(*in, now)
	if err != nil {
		return err
	}
	out.schedule = &clean
	out.filter, err = json.Marshal(clean)
	return err
}

func cleanSchedule(in ScheduleFilter, now time.Time) (ScheduleFilter, error) {
	if !in.onClock() {
		interval, err := cleanInterval(in.IntervalSeconds, "interval_seconds")
		return ScheduleFilter{IntervalSeconds: interval}, err
	}
	if in.IntervalSeconds != 0 {
		return in, invalidTrigger("a schedule takes cron with time_zone, or interval_seconds, not both")
	}
	parsed, err := cronspec.Parse(in.Cron, in.TimeZone)
	if err != nil {
		return in, invalidTrigger("%s", err)
	}
	if parsed.Next(now).IsZero() {
		return in, invalidTrigger("this cron never runs, because no date matches it")
	}
	return in.normal(), nil
}
