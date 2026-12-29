package cronspec

import (
	"fmt"
	"math/bits"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const (
	everyMonth  = 1<<13 - 1<<1
	mondayToFri = 1<<6 - 1<<1

	mostTimesNamed = 4
	mostDaysNamed  = 4
)

func Words(expr, zone string) string {
	words := Normal(expr)
	if fields, err := parseFields(expr); err == nil {
		if plain := wordsOf(fields); plain != "" {
			words = plain
		}
	}
	return fmt.Sprintf("%s (%s)", words, zone)
}

func wordsOf(f *cron.SpecSchedule) string {
	if f.Month&everyMonth != everyMonth {
		return ""
	}
	minutes, hours := valuesOf(f.Minute, 60), valuesOf(f.Hour, 24)
	anyDay := f.Dom&starBit != 0 && f.Dow&starBit != 0
	if anyDay && len(hours) == 24 {
		return hourlyWords(minutes)
	}
	if len(minutes) != 1 {
		return ""
	}
	if step := stepOf(hours, 24); anyDay && minutes[0] == 0 && step > 0 && len(hours) > 2 {
		return fmt.Sprintf("every %d hours", step)
	}
	days := dayWords(f)
	if days == "" || len(hours) == 0 || len(hours) > mostTimesNamed {
		return ""
	}
	times := make([]string, len(hours))
	for i, hour := range hours {
		times[i] = fmt.Sprintf("%02d:%02d", hour, minutes[0])
	}
	return days + " at " + listed(times)
}

func hourlyWords(minutes []int) string {
	step := stepOf(minutes, 60)
	switch {
	case step == 1:
		return "every minute"
	case step > 1 && len(minutes) > 1:
		return fmt.Sprintf("every %d minutes", step)
	case len(minutes) != 1:
		return ""
	case minutes[0] == 0:
		return "every hour"
	case minutes[0] == 1:
		return "every hour at 1 minute past"
	}
	return fmt.Sprintf("every hour at %d minutes past", minutes[0])
}

func dayWords(f *cron.SpecSchedule) string {
	switch {
	case f.Dom&starBit != 0 && f.Dow&starBit != 0:
		return "every day"
	case f.Dom&starBit != 0:
		if f.Dow == mondayToFri {
			return "every weekday"
		}
		var names []string
		for i := range 7 {
			if day := time.Weekday((i + 1) % 7); f.Dow&(1<<day) != 0 {
				names = append(names, day.String())
			}
		}
		if len(names) > mostDaysNamed {
			return ""
		}
		return "every " + listed(names)
	case f.Dow&starBit != 0:
		days := valuesOf(f.Dom, 32)
		if len(days) == 1 {
			return fmt.Sprintf("on day %d of every month", days[0])
		}
		if len(days) > mostDaysNamed {
			return ""
		}
		return "on days " + listed(strings.Fields(strings.Trim(fmt.Sprint(days), "[]"))) + " of every month"
	}
	return ""
}

func valuesOf(field uint64, limit int) []int {
	field &^= starBit
	out := make([]int, 0, bits.OnesCount64(field))
	for v := range limit {
		if field&(1<<v) != 0 {
			out = append(out, v)
		}
	}
	return out
}

func stepOf(values []int, size int) int {
	if len(values) == 0 || size%len(values) != 0 {
		return 0
	}
	step := size / len(values)
	for i, v := range values {
		if v != i*step {
			return 0
		}
	}
	return step
}

func listed(items []string) string {
	last := len(items) - 1
	if last <= 0 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:last], ", ") + " and " + items[last]
}
