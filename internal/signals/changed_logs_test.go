package signals

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/loki"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/telemetry"
)

const lokiField = "service_name"

func lokiLogs(service, level string) map[string]string {
	return labels(lokiField, service, "level", level)
}

func lokiAnswer(text string) ([]datasource.Frame, error) {
	now := at(12, 0)
	switch {
	case strings.Contains(text, " offset "):
		return []datasource.Frame{series(lokiLogs("checkout", "info"), now, 1000.0), series(lokiLogs("checkout", "error"), now, 5.0), series(lokiLogs("quiet", "info"), now, 30.0)}, nil
	case strings.HasPrefix(text, "topk"):
		return []datasource.Frame{
			series(lokiLogs("checkout", "info"), now, 3000.0), series(lokiLogs("checkout", "error"), now, 300.0),
			series(lokiLogs("quiet", "info"), now, 31.0), series(labels("job", "nameless"), now, 9.0),
		}, nil
	}
	return []datasource.Frame{
		series(lokiLogs("checkout", "error"), at(11, 36), 2.0, at(11, 46), 10.0, at(11, 56), 20.0),
		series(lokiLogs("checkout", "info"), at(11, 36), 20.0, at(11, 46), 40.0, at(11, 56), 60.0, "not a time", 9.0),
		series(lokiLogs("elsewhere", "info"), at(11, 56), 5.0),
	}, nil
}

func clickhouseLogsAnswer(text string) ([]datasource.Frame, error) {
	if strings.Contains(text, "AS bucket") {
		return []datasource.Frame{tableFrame([]string{"service", "bucket", "lines", "errors"},
			[]any{"cart", 5.0, 20.0, 0.0}, []any{"cart", 20.0, 100.0, 50.0}, []any{"gone", 1.0, 1.0, 1.0},
		)}, nil
	}
	return []datasource.Frame{tableFrame([]string{"service", "lines_current", "lines_previous", "errors_current", "errors_previous"},
		[]any{"cart", 900.0, "300", 200.0, 0.0},
		[]any{"steady", 500.0, 500.0, 0.0, 0.0},
		[]any{"", 1.0, 1.0, 0.0, 0.0},
	)}, nil
}

func trend(counts ...int64) []queryproxy.TrendBucket {
	out := make([]queryproxy.TrendBucket, 30)
	for i := range out {
		out[i].Start = at(11, 0).Add(time.Duration(i) * 2 * time.Minute).Format(time.RFC3339Nano)
	}
	for i, n := range counts {
		out[30-len(counts)+i].Count = n
	}
	return out
}

func pattern(text string, count int64) queryproxy.LogPattern {
	return queryproxy.LogPattern{Pattern: text, Count: count, First: at(11, 41).Format(time.RFC3339Nano), Trend: trend(count)}
}

type patternCalls struct {
	mu    sync.Mutex
	texts []string
}

func (c *patternCalls) add(text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.texts = append(c.texts, text)
}

func (c *patternCalls) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.texts)
}

func serviceNamed(text string) string {
	for _, name := range []string{"cart", "checkout", "quiet", "steady"} {
		if strings.Contains(text, `"`+name+`"`) || strings.Contains(text, `'`+name+`'`) {
			return name
		}
	}
	return ""
}

func patternAnswers(current, previous map[string][]queryproxy.LogPattern, previousTruncated bool, calls *patternCalls) func(string, queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
	return func(_ string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
		calls.add(req.Query.Text)
		service := serviceNamed(req.Query.Text)
		if req.Range.From.Equal(at(11, 0)) {
			return queryproxy.LogPatterns{Patterns: current[service]}, nil
		}
		return queryproxy.LogPatterns{Patterns: previous[service], Truncated: previousTruncated}, nil
	}
}

type logScenario struct {
	service *Service
	runner  *fakeRunner
	loki    *fakeDS
	ch      *fakeDS
	calls   *patternCalls
}

func newLogScenario(current, previous map[string][]queryproxy.LogPattern, previousTruncated bool) logScenario {
	lk := &fakeDS{kind: "loki", answer: lokiAnswer}
	ch := &fakeDS{kind: "clickhouse", answer: clickhouseLogsAnswer}
	calls := &patternCalls{}
	runner := &fakeRunner{
		lists:    map[string]queryproxy.Services{"loki/logs": {Field: lokiField}},
		patterns: patternAnswers(current, previous, previousTruncated, calls),
	}
	all := visible{
		instance("loki", lk),
		instance("ch", ch),
		instance("es-logs", &fakeDS{kind: "elasticsearch"}),
		instance("prom", &fakeDS{kind: "prometheus", answer: promAnswer}),
		instance("tempo", traceDS{fakeDS: &fakeDS{kind: "tempo"}, stats: tempoStats}),
	}
	s := New(Deps{Datasources: all, Runner: runner, Now: func() time.Time { return scenarioNow }})
	return logScenario{service: s, runner: runner, loki: lk, ch: ch, calls: calls}
}

func movesBy(moves []Move, measure Measure) []Move {
	return slices.DeleteFunc(slices.Clone(moves), func(m Move) bool { return m.Measure != measure })
}

func TestChangedForLogsReadsLogLinesAndLogErrorsByServiceAndLevel(t *testing.T) {
	t.Parallel()
	sc := newLogScenario(nil, nil, false)

	answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}

	if got := shapes(answer.Read); len(got) != 2 || got[0].Datasource != "ch" || got[1].Datasource != "loki" || got[0].Source != otelLogs || got[1].Source != `{service_name=~".+"}` {
		t.Errorf("logs were read from %+v, want ClickHouse then Loki", got)
	}
	for _, r := range answer.Read {
		if r.Signal != telemetry.Logs {
			t.Errorf("%s reading has signal %q, want logs", r.Datasource, r.Signal)
		}
	}
	want := []string{
		"loki checkout log_errors_per_minute 0.08333->5 up 60x since 11:44",
		"ch cart log_errors_per_minute 0->3.333 new since 11:40",
		"loki checkout log_lines_per_minute 16.75->55 up 3.3x since 11:54",
		"ch cart log_lines_per_minute 5->15 up 3x since 11:10",
	}
	got := showMoves(answer.Moves)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("moves =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, m := range answer.Moves {
		if m.Measure == MeasureLogErrors && m.Service == "checkout" && len(m.Points) != 3 {
			t.Errorf("checkout log errors carry %d points, want the 3 steps of the range read", len(m.Points))
		}
	}
	if unavailable := answer.Unavailable; len(unavailable) != 1 || unavailable[0].Datasource != "es-logs" || unavailable[0].Code != CodeUnsupported || !strings.Contains(unavailable[0].Message, "Loki and ClickHouse") {
		t.Errorf("unavailable = %+v, want the Elasticsearch log index as unsupported", unavailable)
	}
}

func TestChangedForLogsAsksLokiForServiceAndLevelCountsOverBothWindows(t *testing.T) {
	t.Parallel()
	sc := newLogScenario(nil, nil, false)

	if _, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Datasources: []string{"loki"}}); err != nil {
		t.Fatal(err)
	}

	byLevel := "sum by (service_name, level, lvl, severity_text, severity, detected_level) (count_over_time({service_name=~\".+\"}[3600s]"
	want := []string{
		"topk(400, " + byLevel + ")))",
		"topk(400, " + byLevel + " offset 3600s)))",
		"sum by (service_name, level, lvl, severity_text, severity, detected_level) (count_over_time({service_name=~\".+\"}[120s]))",
	}
	got := slices.Clone(sc.loki.queries)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("Loki was asked\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLokiLevelLabelsAreTheVolumeQuerysLabels(t *testing.T) {
	t.Parallel()
	query, err := loki.VolumeQuery(`{a="b"}`, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if want := "sum by (" + strings.Join(lokiLevelLabels, ", ") + ") ("; !strings.HasPrefix(query, want) {
		t.Errorf("the volume query %q does not group by %q", query, want)
	}
}

func TestANewLogPatternNeedsTwentyLinesInTheCurrentWindowAndNoneInThePrevious(t *testing.T) {
	t.Parallel()
	current := map[string][]queryproxy.LogPattern{"checkout": {
		pattern("connection to <*> refused", 40),
		pattern("retrying order <*>", 20),
		pattern("a rare thing", 19),
		pattern("heartbeat <*>", 500),
	}}
	previous := map[string][]queryproxy.LogPattern{"checkout": {pattern("heartbeat <*>", 480)}}
	sc := newLogScenario(current, previous, false)

	answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Datasources: []string{"loki"}, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}

	found := movesBy(answer.Moves, MeasureNewLogPattern)
	if len(found) != 2 {
		t.Fatalf("new patterns = %v, want the two with at least 20 lines and no lines before", showMoves(found))
	}
	first, second := found[0], found[1]
	if first.Label() != "connection to <*> refused" || second.Label() != "retrying order <*>" {
		t.Errorf("labels = %q, %q, want the patterns, the more frequent first", first.Label(), second.Label())
	}
	if first.Change() != "new" || first.Service != "checkout" || first.Datasource != "loki" || first.Since == nil || !first.Since.Equal(at(11, 41)) {
		t.Errorf("first move = %+v, want new on checkout from loki since its first line", first)
	}
	if len(first.Points) != 30 || first.Points[29].PerMinute != 20 {
		t.Errorf("points = %v, want 30 steps ending at 40 lines over 2 minutes", first.Points)
	}
	if asked := sc.calls.asked(); !slices.Contains(asked, `{service_name="checkout"}`) {
		t.Errorf("patterns were asked with %v, want the service's own stream selector", asked)
	}
}

func TestNoLogPatternIsNewWhenThePreviousWindowWasCutOrNothingHasTwentyLines(t *testing.T) {
	t.Parallel()
	current := map[string][]queryproxy.LogPattern{"checkout": {pattern("connection to <*> refused", 40)}, "cart": {pattern("cart <*> failed", 19)}}
	cut := newLogScenario(current, nil, true)
	answer, err := cut.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}
	if got := movesBy(answer.Moves, MeasureNewLogPattern); len(got) != 0 {
		t.Errorf("new patterns = %v, want none from a cut previous window or 19 lines", showMoves(got))
	}

	failing := newLogScenario(current, nil, false)
	failing.runner.patterns = func(string, queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
		return queryproxy.LogPatterns{}, errors.New("loki is down")
	}
	answer, err = failing.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}
	if len(movesBy(answer.Moves, MeasureLogLines)) == 0 || len(movesBy(answer.Moves, MeasureNewLogPattern)) != 0 {
		t.Errorf("moves = %v, want the counts without patterns when the pattern reads fail", showMoves(answer.Moves))
	}
}

func TestClickHouseLogPatternsAreAskedPerServiceWithItsOwnLinesQuery(t *testing.T) {
	t.Parallel()
	current := map[string][]queryproxy.LogPattern{"cart": {pattern("cart <*> failed", 30)}}
	sc := newLogScenario(current, nil, false)

	answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Datasources: []string{"ch"}, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}

	if got := movesBy(answer.Moves, MeasureNewLogPattern); len(got) != 1 || got[0].Service != "cart" || got[0].Datasource != "ch" {
		t.Errorf("new patterns = %v, want one on cart from ch", showMoves(got))
	}
	want := "SELECT Timestamp, SeverityText, Body FROM otel_logs WHERE $__timeFilter(Timestamp) AND ServiceName = 'cart' ORDER BY Timestamp DESC"
	if asked := sc.calls.asked(); !slices.Contains(asked, want) {
		t.Errorf("patterns were asked with %v, want %q", asked, want)
	}
}

func TestChangedReadsOnlyTheSourcesOfTheSignalAsked(t *testing.T) {
	t.Parallel()
	cases := []struct {
		signal string
		read   []string
		left   []string
	}{
		{telemetry.Metrics, []string{"prom"}, nil},
		{telemetry.Traces, []string{"ch", "tempo"}, nil},
		{telemetry.Logs, []string{"ch", "loki"}, []string{"es-logs"}},
		{"", []string{"prom", "ch", "tempo"}, []string{"es-logs", "loki"}},
	}
	for _, c := range cases {
		sc := newLogScenario(nil, nil, false)
		answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: c.signal})
		if err != nil {
			t.Fatal(err)
		}
		var read, left []string
		for _, r := range answer.Read {
			read = append(read, r.Datasource)
		}
		for _, u := range answer.Unavailable {
			left = append(left, u.Datasource)
		}
		slices.Sort(read)
		slices.Sort(left)
		wantRead, wantLeft := slices.Sorted(slices.Values(c.read)), slices.Sorted(slices.Values(c.left))
		if !slices.Equal(read, wantRead) || !slices.Equal(left, wantLeft) {
			t.Errorf("signal %q read %v and left out %v, want %v and %v", c.signal, read, left, wantRead, wantLeft)
		}
	}
}

func TestTraceAndMetricSignalsKeepTheSpanMeasures(t *testing.T) {
	t.Parallel()
	sc := newLogScenario(nil, nil, false)

	answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Metrics, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}

	for _, m := range answer.Moves {
		if m.Datasource != "prom" || !slices.Contains([]Measure{MeasureErrors, MeasureLatency, MeasureRequests}, m.Measure) {
			t.Errorf("move %v is not a span measure read from prom", showMoves([]Move{m}))
		}
	}
	if len(movesBy(answer.Moves, MeasureErrors)) != 1 {
		t.Errorf("moves = %v, want checkout's error move from the metrics source", showMoves(answer.Moves))
	}
}

func TestTheSignalIsValidated(t *testing.T) {
	t.Parallel()
	sc := newLogScenario(nil, nil, false)
	if _, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: "events"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("signal events = %v, want an invalid request", err)
	}
	for _, target := range []string{"changed?signal=events", "changed?signal=logs&signal=traces"} {
		if code, body, _ := get(t, sc.service, viewer, target); code != http.StatusBadRequest {
			t.Errorf("GET %s = %d %s, want 400", target, code, body)
		}
	}
	code, body, _ := get(t, sc.service, viewer, "changed?signal=logs&datasource=loki&limit=20")
	if code != http.StatusOK || !strings.Contains(body, `"measure":"log_lines_per_minute"`) || !strings.Contains(body, `"label":"log lines per minute"`) {
		t.Errorf("GET signal=logs = %d %s, want log measures", code, body)
	}
}

func TestLogReadingsAreCachedApartFromSpanReadingsOfTheSameDatasource(t *testing.T) {
	t.Parallel()
	sc := newLogScenario(nil, nil, false)
	for _, signal := range []string{telemetry.Logs, telemetry.Traces, telemetry.Logs, telemetry.Traces} {
		if _, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: signal, Datasources: []string{"ch"}}); err != nil {
			t.Fatal(err)
		}
	}
	logQueries := 0
	for _, q := range sc.ch.queries {
		if strings.Contains(q, otelLogs) {
			logQueries++
		}
	}
	if logQueries != 2 || len(sc.ch.queries) <= 2 {
		t.Errorf("ClickHouse was asked %d log queries of %d, want the logs read once next to the span reads", logQueries, len(sc.ch.queries))
	}
}

func TestANewPatternMoveCarriesItsPatternInTheJSONLabelAndRanksAboveSmallChanges(t *testing.T) {
	t.Parallel()
	reading := Reading{Signal: telemetry.Logs, Datasource: "loki", Mid: t0.Add(-time.Hour), To: t0, Services: []ServiceReading{{
		Service: "checkout", Current: Window{Calls: 1000}, Previous: Window{Calls: 900},
		NewPatterns: []NewPattern{{Pattern: "boom <*>", Lines: 25}},
	}}}

	moves := Rank([]Reading{reading}, 5)

	if len(moves) != 1 || moves[0].Label() != "boom <*>" || moves[0].Change() != "new" {
		t.Fatalf("moves = %v, want only the new pattern since 1000 against 900 lines is no move", showMoves(moves))
	}
	if got := moveOut(moves[0]); got.Label != "boom <*>" || got.Measure != MeasureNewLogPattern || got.Factor != nil {
		t.Errorf("moveOut = %+v, want the pattern as the label and no factor", got)
	}
}

func TestLogLineAndErrorFloorsKeepNoiseOut(t *testing.T) {
	t.Parallel()
	reading := Reading{Signal: telemetry.Logs, Datasource: "loki", Mid: t0.Add(-time.Hour), To: t0, Services: []ServiceReading{
		{Service: "small", Current: Window{Calls: 99, Errors: 9}, Previous: Window{Calls: 10}},
		{Service: "quiet", Current: Window{Calls: 150, Errors: 0}, Previous: Window{Calls: 100}},
		{Service: "loud", Current: Window{Calls: 1000, Errors: 100}, Previous: Window{Calls: 100, Errors: 10}},
	}}

	got := showMoves(Rank([]Reading{reading}, MaxMoves))

	want := []string{
		fmt.Sprintf("loki loud log_lines_per_minute %.4g->%.4g up 10x", 100.0/60, 1000.0/60),
		fmt.Sprintf("loki loud log_errors_per_minute %.4g->%.4g up 10x", 10.0/60, 100.0/60),
	}
	if !slices.Equal(got, want) {
		t.Errorf("moves = %v, want %v", got, want)
	}
}

func TestANewPatternBelowTheTopOfTheCurrentWindowIsFoundAgainstTheWholePreviousList(t *testing.T) {
	t.Parallel()
	var old []queryproxy.LogPattern
	for i := range 9 {
		old = append(old, pattern(fmt.Sprintf("steady %d <*>", i), int64(900-i*10)))
	}
	current := map[string][]queryproxy.LogPattern{"checkout": append(slices.Clone(old), pattern("rare burst <*>", 21))}
	previous := map[string][]queryproxy.LogPattern{"checkout": old}
	sc := newLogScenario(current, previous, false)
	var mu sync.Mutex
	var limits []int
	inner := sc.runner.patterns
	sc.runner.patterns = func(uid string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
		mu.Lock()
		limits = append(limits, req.Limit)
		mu.Unlock()
		return inner(uid, req)
	}

	answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Datasources: []string{"loki"}, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}

	found := movesBy(answer.Moves, MeasureNewLogPattern)
	if len(found) != 1 || found[0].Label() != "rare burst <*>" {
		t.Fatalf("new patterns = %v, want the pattern that ranks tenth", showMoves(found))
	}
	if !slices.Contains(limits, currentPatterns) || !slices.Contains(limits, previousPatterns) || currentPatterns < 50 {
		t.Errorf("patterns were read with limits %v, want %d for the current window and %d for the previous", limits, currentPatterns, previousPatterns)
	}
}
