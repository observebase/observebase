package cronspec

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func runs(t *testing.T, expr, zone, from string, n int) []string {
	t.Helper()
	s, err := Parse(expr, zone)
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, from)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for range n {
		at = s.Next(at)
		got = append(got, at.In(s.zone).Format("01-02T15:04Z07:00"))
	}
	return got
}

func TestNextKeepsTheClockTimeOfItsZone(t *testing.T) {
	for _, c := range []struct {
		name, expr, zone, from string
		want                   []string
	}{
		{"a night in Kolkata", "0 2 * * *", "Asia/Kolkata", "2026-12-28T00:00:00Z", []string{"12-29T02:00+05:30", "12-30T02:00+05:30"}},
		{"weekdays skip the weekend", "0 9 * * MON-FRI", "UTC", "2026-12-25T09:00:00Z", []string{"12-28T09:00Z", "12-29T09:00Z"}},
		{"a late tick still moves on", "0 9 * * *", "UTC", "2026-12-25T09:00:42Z", []string{"12-26T09:00Z"}},
		{"daily across the spring change", "0 9 * * *", "America/New_York", "2026-03-07T15:00:00Z", []string{"03-08T09:00-04:00", "03-09T09:00-04:00"}},
		{"daily across the autumn change", "0 9 * * *", "America/New_York", "2026-10-31T15:00:00Z", []string{"11-01T09:00-05:00", "11-02T09:00-05:00"}},
		{"a time the spring change skips runs an hour later", "30 2 * * *", "America/New_York", "2026-03-07T15:00:00Z", []string{"03-08T03:30-04:00", "03-09T02:30-04:00"}},
		{"two times the spring change skips", "0,30 2 * * *", "America/New_York", "2026-03-07T15:00:00Z", []string{"03-08T03:00-04:00", "03-08T03:30-04:00", "03-09T02:00-04:00"}},
		{"a skipped hour that lands on a chosen one runs once", "0 2,3 * * *", "America/New_York", "2026-03-07T15:00:00Z", []string{"03-08T03:00-04:00", "03-09T02:00-04:00"}},
		{"a time the autumn change repeats runs once", "30 1 * * *", "America/New_York", "2026-10-31T15:00:00Z", []string{"11-01T01:30-04:00", "11-02T01:30-05:00"}},
		{"set inside the repeated hour", "30 1 * * *", "America/New_York", "2026-11-01T06:10:00Z", []string{"11-02T01:30-05:00"}},
		{"midnight that the spring change skips", "0 0 * * *", "America/Santiago", "2026-09-05T12:00:00Z", []string{"09-06T01:00-03:00", "09-07T00:00-03:00"}},
		{"hourly runs every real hour in spring", "0 * * * *", "America/New_York", "2026-03-08T06:00:00Z", []string{"03-08T03:00-04:00", "03-08T04:00-04:00"}},
		{"hourly runs every real hour in autumn", "0 * * * *", "America/New_York", "2026-11-01T04:30:00Z", []string{"11-01T01:00-04:00", "11-01T01:00-05:00", "11-01T02:00-05:00"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := runs(t, c.expr, c.zone, c.from, len(c.want)); !slices.Equal(got, c.want) {
				t.Errorf("runs %v, want %v", got, c.want)
			}
		})
	}
}

func TestADailyScheduleRunsOnceEveryDayOfAYearInEveryZone(t *testing.T) {
	for _, zone := range []string{"America/New_York", "America/Santiago", "Europe/London", "Australia/Lord_Howe", "Asia/Kolkata", "Africa/Cairo"} {
		for _, expr := range []string{"0 0 * * *", "30 1 * * *", "15 2 * * *", "45 23 * * *"} {
			s, err := Parse(expr, zone)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Date(2026, 1, 1, 0, 0, 0, 0, s.zone).Add(-time.Second)
			for day := range 365 {
				at = s.Next(at)
				if want := time.Date(2026, 1, 1+day, 12, 0, 0, 0, s.zone).Format(time.DateOnly); at.In(s.zone).Format(time.DateOnly) != want {
					t.Fatalf("%s in %s ran at %v, want a run on %s", expr, zone, at, want)
				}
			}
		}
	}
}

func TestParseRefusesWhatIsNotFiveFieldsInANamedZone(t *testing.T) {
	for _, c := range []struct{ expr, zone, want string }{
		{"", "UTC", "five fields"},
		{"0 0 2 * * *", "UTC", "no seconds"},
		{"@every 5m", "UTC", "only the shorthands"},
		{"TZ=UTC 0 2 * * *", "UTC", "time_zone"},
		{"CRON_TZ=UTC 0 2 * * *", "UTC", "time_zone"},
		{"61 * * * *", "UTC", "not valid"},
		{"0 9 1, * *", "UTC", "empty entry"},
		{"0,,5 9 * * *", "UTC", "empty entry"},
		{"0 9 * * noday", "UTC", "not valid"},
		{strings.Repeat("1,", MaxBytes) + "1 * * * *", "UTC", "at most"},
		{"0 2 * * *", "", "needs time_zone"},
		{"0 2 * * *", "Local", "not a known time zone"},
		{"0 2 * * *", "Mars/Olympus", "not a known time zone"},
	} {
		if _, err := Parse(c.expr, c.zone); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%.40q, %q) = %v, want an error with %q", c.expr, c.zone, err, c.want)
		}
	}
}

func TestADateThatNeverComesHasNoNext(t *testing.T) {
	s, err := Parse("0 0 30 2 *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if at := s.Next(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); !at.IsZero() {
		t.Errorf("30 February comes at %v", at)
	}
}

func TestWordsReadCommonShapesPlainly(t *testing.T) {
	raw, err := os.ReadFile("testdata/words.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Cron, Words string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got, want := Words(c.Cron, "Asia/Kolkata"), c.Words+" (Asia/Kolkata)"; got != want {
			t.Errorf("Words(%q) = %q, want %q", c.Cron, got, want)
		}
	}
}
