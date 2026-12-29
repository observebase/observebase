package cronspec

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/observebase/observebase/pkg/spec"
)

const (
	MaxBytes = 200

	starBit   = 1 << 63
	everyHour = 1<<24 - 1

	longestClockChange = 3 * time.Hour
)

var (
	fiveFields = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

	shorthands = map[string]string{
		"@hourly":  "0 * * * *",
		"@daily":   "0 0 * * *",
		"@weekly":  "0 0 * * 0",
		"@monthly": "0 0 1 * *",
	}
)

type Schedule struct {
	fields cron.SpecSchedule
	zone   *time.Location
}

func Normal(expr string) string { return strings.Join(strings.Fields(expr), " ") }

func Parse(expr, zone string) (Schedule, error) {
	fields, err := parseFields(expr)
	if err != nil {
		return Schedule{}, err
	}
	if zone == "" {
		return Schedule{}, errors.New("a cron schedule needs time_zone, an IANA name such as Asia/Kolkata")
	}
	loc, err := spec.LoadZone(zone)
	if err != nil {
		return Schedule{}, fmt.Errorf("time_zone: %w", err)
	}
	return Schedule{fields: *fields, zone: loc}, nil
}

func parseFields(expr string) (*cron.SpecSchedule, error) {
	expr = Normal(expr)
	switch {
	case len(expr) > MaxBytes:
		return nil, fmt.Errorf("cron must be at most %d bytes", MaxBytes)
	case strings.Contains(expr, "="):
		return nil, errors.New("give the time zone in time_zone, not inside cron")
	case strings.HasPrefix(expr, "@"):
		full, known := shorthands[expr]
		if !known {
			return nil, errors.New("cron takes only the shorthands @hourly, @daily, @weekly and @monthly")
		}
		expr = full
	}
	parts := strings.Fields(expr)
	if len(parts) != 5 {
		return nil, fmt.Errorf("cron takes five fields (minute, hour, day of month, month, day of week) and no seconds, not %d", len(parts))
	}
	for _, part := range parts {
		if slices.Contains(strings.Split(part, ","), "") {
			return nil, fmt.Errorf("cron is not valid: the list %s has an empty entry", part)
		}
	}
	parts[4] = sundayAsZero(parts[4])
	parsed, err := fiveFields.Parse(strings.Join(parts, " "))
	if err != nil {
		return nil, fmt.Errorf("cron is not valid: %w", err)
	}
	fields, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return nil, errors.New("cron is not valid")
	}
	return fields, nil
}

func sundayAsZero(daysOfWeek string) string {
	days := strings.Split(daysOfWeek, ",")
	for i, day := range days {
		if from, ok := strings.CutSuffix(day, "-7"); ok {
			days[i] = from + "-6,0"
		} else if day == "7" {
			days[i] = "0"
		}
	}
	return strings.Join(days, ",")
}

func (s Schedule) Next(after time.Time) time.Time {
	fields := s.fields
	if fields.Hour&everyHour == everyHour {
		fields.Location = s.zone
		return fields.Next(after)
	}
	fields.Location = time.UTC
	for wall := fields.Next(s.wallBeforeAnySkip(after)); !wall.IsZero(); wall = fields.Next(wall) {
		if at := s.firstInstantOf(wall); at.After(after) {
			return at
		}
	}
	return time.Time{}
}

func (s Schedule) wallBeforeAnySkip(at time.Time) time.Time {
	return atOffset(at, min(s.offset(at), s.offset(at.Add(-longestClockChange))))
}

func (s Schedule) firstInstantOf(wall time.Time) time.Time {
	usual := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, s.zone)
	before := wall.Add(-s.offset(usual.Add(-longestClockChange))).In(s.zone)
	if !s.shows(before, wall) && s.shows(usual, wall) {
		return usual
	}
	return before
}

func (s Schedule) shows(at, wall time.Time) bool { return atOffset(at, s.offset(at)).Equal(wall) }

func (s Schedule) offset(at time.Time) time.Duration {
	_, seconds := at.In(s.zone).Zone()
	return time.Duration(seconds) * time.Second
}

func atOffset(at time.Time, offset time.Duration) time.Time { return at.UTC().Add(offset) }
