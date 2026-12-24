package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMetricsFormatTheirValueByUnitAndJudgeTheirTarget(t *testing.T) {
	t.Parallel()
	cases := []struct {
		m    metric
		want string
	}{
		{durationMetric("d", 1500*time.Microsecond), "2 ms"},
		{durationMetric("d", 12*time.Second), "12.0 s"},
		{secondsMetric("s", 0.25), "250 ms"},
		{secondsMetric("s", math.NaN()), "n/a"},
		{countMetric("c", 41.6), "42"},
		{percentMetric("p", 12.345), "12.3%"},
		{bytesMetric("b", 512), "512 B"},
		{bytesMetric("b", 1536), "1.5 KiB"},
		{bytesMetric("b", 5<<30), "5.0 GiB"},
		{bytesMetric("b", 3<<40), "3072.0 GiB"},
		{countMetric("c", math.Inf(1)), "n/a"},
	}
	for _, c := range cases {
		if got := c.m.text(); got != c.want {
			t.Errorf("%+v text = %q, want %q", c.m, got, c.want)
		}
	}
	judged := []metric{
		secondsMetric("p95", 0.2).under(300, "300 ms"),
		secondsMetric("p95", 0.3).under(300, "300 ms"),
		secondsMetric("p95", math.NaN()).under(300, "300 ms"),
	}
	for i, want := range []string{"met", "missed", "no data"} {
		if judged[i].Result != want || judged[i].Target != "< 300 ms" {
			t.Errorf("judged %d = %+v", i, judged[i])
		}
	}
}

func TestFailureMetricsAndGatesCountEachKindOfFailure(t *testing.T) {
	t.Parallel()
	r := newRecorder()
	for range 1000 {
		r.Observe(time.Millisecond)
	}
	r.Fail(429, "rate_limited")
	r.Fail(404, "not_found")
	got := failureMetrics("viewers", r)
	var names []string
	for _, m := range got {
		names = append(names, m.Name+"="+m.text())
	}
	want := []string{"viewers requests=1002", "viewers 5xx or transport errors=0", "viewers 4xx other than 429=1", "viewers 429=1", "viewers error code not_found=1", "viewers error code rate_limited=1"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("metrics = %q", names)
	}
	gates := outcomeGates("viewers", r)
	if !gates[0].Pass || gates[0].Detail != "0 of 1002 requests" || !gates[1].Pass {
		t.Errorf("gates = %+v", gates)
	}
	r.Fail(404, "")
	r.Fail(0, "")
	gates = outcomeGates("viewers", r)
	if gates[0].Pass || gates[1].Pass || gates[1].Name != "4xx other than 429 under 0.1% in viewers" {
		t.Errorf("failing gates = %+v", gates)
	}
	if ls := latencyMetrics("x", r); len(ls) != 3 || ls[2].Name != "x p99" || ls[2].text() != "1 ms" {
		t.Errorf("latency = %+v", ls)
	}
}

func sampleReport() report {
	return report{
		Label:   "smoke",
		Commit:  "abc123",
		Target:  "http://localhost:48080",
		Started: time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC),
		Ended:   time.Date(2026, 3, 1, 10, 5, 0, 0, time.UTC),
		Flags:   map[string]string{"viewers": "2"},
		Sections: []section{{
			Title:   "Viewers",
			Metrics: []metric{secondsMetric("p95", 0.2).under(300, "300 ms")},
			Errors:  []errorSample{{Tool: "get_dashboard", Code: "tool_error", Count: 2, Messages: []string{"a|b", "c"}}},
		}},
		Gates: []gate{{Name: "no 5xx", Pass: true, Detail: "0 of 10"}, {Name: "no lost events", Pass: false}},
	}
}

func TestTheReportIsWrittenAsMarkdownAndJSON(t *testing.T) {
	t.Parallel()
	r := sampleReport()
	wantMD := `# Load test smoke

Target: http://localhost:48080

Commit: abc123

Started: 2026-03-01T10:00:00Z

Ended: 2026-03-01T10:05:00Z

## Viewers

| Measure | Value | Page target | Result |
| --- | --- | --- | --- |
| p95 | 200 ms | < 300 ms | met |

| Tool | Error code | Count | Messages |
| --- | --- | --- | --- |
| get_dashboard | tool_error | 2 | a/b; c |

## Gates

| Gate | Result | Detail |
| --- | --- | --- |
| no 5xx | pass | 0 of 10 |
| no lost events | FAIL |  |
`
	if got := r.markdown(); got != wantMD {
		t.Errorf("markdown =\n%s", got)
	}
	if !r.failed() || r.gateSummary() != "pass  no 5xx\nFAIL  no lost events\n" {
		t.Errorf("summary = %q", r.gateSummary())
	}
	out := t.TempDir()
	dir, err := writeReport(out, r)
	if err != nil || dir != filepath.Join(out, "20260301T100000Z-smoke") {
		t.Fatalf("writeReport = %q, %v", dir, err)
	}
	md, err := os.ReadFile(filepath.Join(dir, "report.md")) //nolint:gosec // the directory is the test's own
	if err != nil || string(md) != wantMD {
		t.Errorf("report.md = %q, %v", md, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "report.json")) //nolint:gosec // the directory is the test's own
	if err != nil {
		t.Fatal(err)
	}
	var back report
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, r) || !strings.HasSuffix(string(raw), "}\n") {
		t.Errorf("report.json does not round-trip: %v", err)
	}
	blocked := filepath.Join(out, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeReport(blocked, r); err == nil || !strings.HasPrefix(err.Error(), "create the report directory: ") {
		t.Errorf("blocked err = %v", err)
	}
	if err := writeFiles(filepath.Join(out, "x"), map[string][]byte{"a/b": nil}); err == nil || !strings.HasPrefix(err.Error(), "write a/b: ") {
		t.Errorf("writeFiles err = %v", err)
	}
}
