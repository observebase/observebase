package spec_test

import (
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/pkg/spec"
)

func TestTimeMacroFormatsRenderInUTC(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 3, 7, 14, 5, 9, 42_000_000, time.FixedZone("x", 3600))
	cases := map[string]string{
		"":                             "1772888709042",
		"date":                         "2026-03-07T13:05:09.042Z",
		"date:iso":                     "2026-03-07T13:05:09.042Z",
		"date:seconds":                 "1772888709",
		"date:YYYY-MM-DD HH:mm:ss.SSS": "2026-03-07 13:05:09.042",
		"date:YY/M/D H:m:s":            "26/3/7 13:5:9",
		"date:hh h A a":                "01 1 PM pm",
		"date:MMMM MMM dddd ddd":       "March Mar Saturday Sat",
		"date:X x Z ZZ":                "1772888709 1772888709042 +00:00 +0000",
		"date:DDT09,_":                 "07T09,_",
	}
	for format, want := range cases {
		if !spec.ValidTimeMacroFormat(format) && format != "" {
			t.Errorf("ValidTimeMacroFormat(%q) = false", format)
		}
		if got, err := spec.FormatTimeMacro(at, format); err != nil || got != want {
			t.Errorf("FormatTimeMacro(%q) = %q, %v; want %q", format, got, err, want)
		}
	}
	midnight := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got, _ := spec.FormatTimeMacro(midnight, "date:hh A"); got != "12 AM" {
		t.Errorf("midnight = %q", got)
	}
	if got, _ := spec.FormatTimeMacro(midnight.Add(12*time.Hour), "date:hh A"); got != "12 PM" {
		t.Errorf("noon = %q", got)
	}
	if got, err := spec.FormatTimeMacro(at, "date:"+strings.Repeat("YYYY-", 12)+"YYYY"); err != nil || got != strings.Repeat("2026-", 12)+"2026" {
		t.Errorf("the longest pattern = %q, %v", got, err)
	}
	for _, format := range []string{"date:", "date:QQ", "date:YYYY!", "iso", "date:" + strings.Repeat("Y", 65)} {
		if spec.ValidTimeMacroFormat(format) {
			t.Errorf("ValidTimeMacroFormat(%q) = true", format)
		}
		if _, err := spec.FormatTimeMacro(at, format); err == nil || err.Error() != `invalid date format "`+format+`"` {
			t.Errorf("FormatTimeMacro(%q) error = %v", format, err)
		}
	}
}

func TestIntervalsParseAndFormat(t *testing.T) {
	t.Parallel()
	cases := map[string]time.Duration{
		"250ms": 250 * time.Millisecond, "30s": 30 * time.Second, "5m": 5 * time.Minute, "2h": 2 * time.Hour,
		"1d": 24 * time.Hour, "2w": 14 * 24 * time.Hour, "1y": 365 * 24 * time.Hour,
	}
	for s, want := range cases {
		got, err := spec.ParseInterval(s)
		if err != nil || got != want {
			t.Errorf("ParseInterval(%q) = %v, %v", s, got, err)
		}
		if back := spec.FormatInterval(got); back != s {
			t.Errorf("FormatInterval(%v) = %q", got, back)
		}
	}
	for _, s := range []string{"", "0s", "5", "1.5h", "100000s", "-1m"} {
		if _, err := spec.ParseInterval(s); err == nil || err.Error() != `"`+s+`" is not a valid interval` {
			t.Errorf("ParseInterval(%q) error = %v", s, err)
		}
	}
	if _, err := spec.ParseInterval("99999y"); err == nil || err.Error() != `"99999y" is too long an interval` {
		t.Errorf("ParseInterval(99999y) error = %v", err)
	}
	if got, err := spec.ParseInterval("292y"); err != nil || got != 292*365*24*time.Hour {
		t.Errorf("ParseInterval(292y) = %v, %v", got, err)
	}
	formatted := map[time.Duration]string{90 * time.Second: "90s", 1500 * time.Microsecond: "1ms", 0: "0ms", 36 * time.Hour: "36h"}
	for d, want := range formatted {
		if got := spec.FormatInterval(d); got != want {
			t.Errorf("FormatInterval(%v) = %q", d, got)
		}
	}
}

func TestTimeOptionsComeFromTheDashboard(t *testing.T) {
	t.Parallel()
	kolkata, err := spec.LoadZone("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		d       spec.Dashboard
		browser string
		zone    string
	}{
		{spec.Dashboard{}, "Asia/Kolkata", "UTC"},
		{spec.Dashboard{Timezone: "utc"}, "", "UTC"},
		{spec.Dashboard{Timezone: "browser"}, "", "UTC"},
		{spec.Dashboard{Timezone: "browser"}, "Asia/Kolkata", "Asia/Kolkata"},
		{spec.Dashboard{Timezone: "America/New_York"}, "", "America/New_York"},
	}
	for _, c := range cases {
		opts, err := spec.TimeOptionsFor(&c.d, c.browser)
		if err != nil || opts.Location.String() != c.zone {
			t.Errorf("TimeOptionsFor(%q, %q) = %+v, %v", c.d.Timezone, c.browser, opts, err)
		}
	}
	opts, err := spec.TimeOptionsFor(&spec.Dashboard{Timezone: "browser", WeekStart: spec.WeekStartSunday, FiscalYearStartMonth: 3, NowDelay: "1m"}, "Asia/Kolkata")
	if err != nil || opts.Location.String() != kolkata.String() || opts.WeekStart != spec.WeekStartSunday || opts.FiscalYearStartMonth != 3 || opts.NowDelay != time.Minute {
		t.Errorf("TimeOptionsFor = %+v, %v", opts, err)
	}
	failures := map[string]spec.Dashboard{
		`"Mars/Base" is not a known time zone`:     {Timezone: "Mars/Base"},
		`"Local" is not a known time zone`:         {Timezone: "browser"},
		`nowDelay: "soon" is not a valid interval`: {NowDelay: "soon"},
	}
	for want, d := range failures {
		browser := ""
		if d.Timezone == "browser" {
			browser = "Local"
		}
		if _, err := spec.TimeOptionsFor(&d, browser); err == nil || err.Error() != want {
			t.Errorf("TimeOptionsFor(%+v) = %v, want %s", d, err, want)
		}
	}
	for zone, ok := range map[string]bool{"browser": true, "utc": true, "Europe/Berlin": true, "": false, "Local": false, "Nowhere": false} {
		if err := spec.CheckTimezone(zone); (err == nil) != ok {
			t.Errorf("CheckTimezone(%q) = %v", zone, err)
		}
	}
}

func TestAbsoluteAndEpochTimesResolve(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 30, 20, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"1700000000000":             time.UnixMilli(1700000000000).UTC(),
		"2026-01-02T03:04:05+05:30": time.Date(2026, 1, 1, 21, 34, 5, 0, time.UTC),
		"now-1y/fy":                 time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		"0001700000000000":          time.UnixMilli(1700000000000).UTC(),
		"1699999999999":             time.UnixMilli(1699999999999).UTC(),
		"0001-01-01T00:00:01Z":      time.Date(1, 1, 1, 0, 0, 1, 0, time.UTC),
		"9999-12-31T23:59:59Z":      time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC),
		"now-2w":                    time.Date(2026, 10, 16, 20, 0, 0, 0, time.UTC),
	}
	for expr, want := range cases {
		if got, err := spec.ResolveTime(expr, now, false, spec.TimeOptions{}); err != nil || !got.Equal(want) {
			t.Errorf("ResolveTime(%q) = %v, %v", expr, got, err)
		}
	}
	for _, expr := range []string{"", "yesterday", "12345678901234567", "now-99999999999s", "now-9999999y", "0001-01-01T00:00:00Z", "now-3000y"} {
		if _, err := spec.ResolveTime(expr, now, false, spec.TimeOptions{}); err == nil || err.Error() != `"`+expr+`" is not a valid time` {
			t.Errorf("ResolveTime(%q) error = %v", expr, err)
		}
	}
	if _, err := spec.ResolveTime("now-1s/d", time.Date(1, 1, 1, 0, 0, 1, 0, time.UTC), false, spec.TimeOptions{}); err == nil {
		t.Errorf("a relative time landing on the zero time resolved")
	}
	within := time.Date(2026, 10, 30, 20, 34, 56, 789, time.UTC)
	if got, err := spec.ResolveTime("now/h", within, false, spec.TimeOptions{}); err != nil || !got.Equal(now) {
		t.Errorf("ResolveTime(now/h) = %v, %v", got, err)
	}
	from, to, err := spec.ResolveTimeRange(spec.TimeRange{From: "now-1h", To: "now"}, now, spec.TimeOptions{})
	if err != nil || !from.Equal(now.Add(-time.Hour)) || !to.Equal(now) {
		t.Errorf("ResolveTimeRange = %v %v %v", from, to, err)
	}
	failures := map[spec.TimeRange]string{
		{From: "soon", To: "now"}:   `time.from "soon" is not a valid time`,
		{From: "now", To: "later"}:  `time.to "later" is not a valid time`,
		{From: "now", To: "now-1h"}: "time.from must be before time.to",
	}
	for tr, want := range failures {
		if _, _, err := spec.ResolveTimeRange(tr, now, spec.TimeOptions{}); err == nil || err.Error() != want {
			t.Errorf("ResolveTimeRange(%+v) = %v", tr, err)
		}
	}
}
