package anchor

import (
	"testing"
	"time"
)

func TestATimeOfDayResolvesToItsLatestOccurrenceBeforeNow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 21, 0, 10, 0, 0, time.UTC)
	utc := func(day, hour, minute, second int) time.Time {
		return time.Date(2026, 11, day, hour, minute, second, 0, time.UTC)
	}
	cases := []struct {
		text     string
		from, to time.Time
	}{
		{"time:23:56Z", utc(20, 23, 56, 0), time.Time{}},
		{"time:00:10Z", utc(21, 0, 10, 0), time.Time{}},
		{"time:23:56:10+01:00", utc(20, 22, 56, 10), time.Time{}},
		{"range:23:50Z..00:05Z", utc(20, 23, 50, 0), utc(21, 0, 5, 0)},
		{"range:00:05Z..00:05Z", utc(21, 0, 5, 0), utc(21, 0, 5, 0)},
	}
	for _, c := range cases {
		a, err := parseShort(c.text, now)
		if err != nil || !a.From.Equal(c.from) || (a.To != nil) != !c.to.IsZero() || (a.To != nil && !a.To.Equal(c.to)) {
			t.Errorf("parseShort(%q) = %+v, %v", c.text, a, err)
		}
	}
	if _, err := parseShort("range:23:50Z..00:20Z", now); err == nil || err.Error() != "range: range would end in the future; check the order of the ends" {
		t.Errorf("future range = %v", err)
	}
}
