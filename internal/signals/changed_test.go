package signals

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
)

var (
	scenarioNow = time.Date(2026, 3, 1, 12, 0, 30, 0, time.UTC)
	at          = func(hh, mm int) time.Time { return time.Date(2026, 3, 1, hh, mm, 0, 0, time.UTC) }
)

func promAnswer(text string) ([]datasource.Frame, error) {
	prev := func(name string) map[string]string { return labels(serviceLabel, name, previousLabel, previousValue) }
	cur := func(name string) map[string]string { return labels(serviceLabel, name) }
	now := at(12, 0)
	switch {
	case strings.HasPrefix(text, "group by (__name__)"):
		return []datasource.Frame{{Name: "traces_span_metrics_calls_total"}, {Name: "traces_span_metrics_duration_seconds_bucket"}}, nil
	case strings.Contains(text, versionLabel):
		return []datasource.Frame{
			series(labels(serviceLabel, "checkout", versionLabel, "v1"), at(10, 30), 5.0, at(11, 0), 5.0, at(11, 10), 0.0),
			series(labels(serviceLabel, "checkout", versionLabel, "v2"), at(11, 40), 20.0, at(11, 50), datasource.NonFinite(math.NaN()), at(11, 52), 20.0),
			series(labels(serviceLabel, "frontend", versionLabel, "v9"), at(11, 30), 50.0),
			series(labels(serviceLabel, "frontend")),
		}, nil
	case strings.HasSuffix(text, "* 60"):
		return []datasource.Frame{
			series(cur("checkout"), at(11, 32), 0.0, at(11, 42), 0.5, at(11, 52), 3.0, "not a time", 9.0),
			series(cur("elsewhere"), at(11, 52), 3.0),
			{Labels: cur("checkout")},
		}, nil
	case strings.Contains(text, "histogram_quantile"):
		return []datasource.Frame{
			series(cur("checkout"), now, 0.3), series(prev("checkout"), now, 0.1),
			series(cur("frontend"), now, datasource.NonFinite(math.NaN())), series(prev("frontend"), now, 0.05),
		}, nil
	case strings.Contains(text, errorSpans):
		return []datasource.Frame{series(cur("checkout"), now, 120.0), series(prev("checkout"), now, 0.0)}, nil
	}
	return []datasource.Frame{
		series(cur("checkout"), now, 7200.0), series(prev("checkout"), now, 3600.0),
		series(cur("frontend"), now, 1800.0), series(prev("frontend"), now, 1800.0),
		series(labels("job", "nameless"), now, 5.0), {Labels: cur("empty")},
	}, nil
}

func clickhouseAnswer(text string) ([]datasource.Frame, error) {
	switch {
	case strings.Contains(text, "spans_previous"):
		return []datasource.Frame{tableFrame([]string{"service", "version", "spans_previous", "spans_current", "first_current"},
			[]any{"cart", "v1", 100.0, 0.0, 0.0},
			[]any{"cart", "v2", 0.0, 50.0, float64(time.Date(2026, 3, 1, 11, 21, 7, 0, time.UTC).Unix())},
		)}, nil
	case strings.Contains(text, "AS bucket"):
		return []datasource.Frame{tableFrame([]string{"service", "bucket", "errors"},
			[]any{"cart", 10.0, 4.0}, []any{"cart", 20.0, 30.0}, []any{"gone", 1.0, 1.0},
		)}, nil
	}
	return []datasource.Frame{tableFrame([]string{"service", "calls_current", "calls_previous", "errors_current", "errors_previous", "p95_current_ms", "p95_previous_ms"},
		[]any{"cart", 1800.0, "1800", 600.0, 30.0, 80.0, -1.0},
		[]any{"checkout", 5.0, 5.0, 0.0, 0.0, -1.0, 12.0},
		[]any{"", 1.0, 1.0, 0.0, 0.0, -1.0, -1.0},
	)}, nil
}

func tempoStats(req datasource.TraceStatsRequest) (datasource.TraceStats, error) {
	p95 := 50.0
	if req.Range.From.Equal(at(11, 0)) {
		return datasource.TraceStats{Groups: []datasource.TraceGroup{
			{Value: "search", Spans: 600, TraceQuantiles: datasource.TraceQuantiles{P95: &p95}},
			{Value: "", Spans: 9}, {Value: "zero"},
		}}, nil
	}
	return datasource.TraceStats{Groups: []datasource.TraceGroup{{Value: "search", Spans: 1200}}}, nil
}

func spanIndexAnswer(text string) ([]datasource.Frame, error) {
	columns := []string{"startTimeMillis", spanIndexService, "count", "p95 95"}
	if strings.Contains(text, "otel.status_code") {
		return []datasource.Frame{tableFrame(columns,
			[]any{windowCurrent, "payment", 30.0, nil}, []any{windowPrevious, "payment", 0.0, nil},
			[]any{windowCurrent, "ghost", 9.0, nil}, []any{"other", "payment", 9.0, nil},
		)}, nil
	}
	return []datasource.Frame{tableFrame(columns,
		[]any{windowCurrent, "payment", 300.0, 250000.0}, []any{windowPrevious, "payment", 300.0, 50000.0},
		[]any{"other", "payment", 1.0, 1.0}, []any{windowCurrent, "", 1.0, 1.0},
	)}, nil
}

type scenario struct {
	service *Service
	runner  *fakeRunner
	prom    *fakeDS
	ch      *fakeDS
}

func newScenario() scenario {
	prom := &fakeDS{kind: "prometheus", answer: promAnswer}
	ch := &fakeDS{kind: "clickhouse", answer: clickhouseAnswer}
	runner := &fakeRunner{busy: map[string]bool{"busy": true}}
	all := visible{
		instance("loki", &fakeDS{kind: "loki"}),
		instance("jaeger", &fakeDS{kind: "jaeger"}),
		instance("es-plain", indexDS{fakeDS: &fakeDS{kind: "elasticsearch"}}),
		instance("es-jaeger", indexDS{fakeDS: &fakeDS{kind: "opensearch", answer: spanIndexAnswer}, format: "jaeger", pattern: "jaeger-span-*"}),
		instance("tempo", traceDS{fakeDS: &fakeDS{kind: "tempo"}, stats: tempoStats}),
		instance("ch", ch),
		instance("prom", prom),
		instance("empty", &fakeDS{kind: "prometheus"}),
		instance("busy", &fakeDS{kind: "prometheus", answer: promAnswer}),
	}
	s := New(Deps{Datasources: all, Runner: runner, Now: func() time.Time { return scenarioNow }})
	return scenario{service: s, runner: runner, prom: prom, ch: ch}
}

type readShape struct {
	Datasource, Type, Source string
	From, Mid, To, ReadAt    time.Time
	Services                 []string
	Truncated                bool
}

func shapes(read []Reading) []readShape {
	out := []readShape{}
	for _, r := range read {
		s := readShape{Datasource: r.Datasource, Type: r.Type, Source: r.Source, From: r.From, Mid: r.Mid, To: r.To, ReadAt: r.ReadAt, Truncated: r.Truncated}
		for _, svc := range r.Services {
			s.Services = append(s.Services, svc.Service)
		}
		out = append(out, s)
	}
	return out
}

func TestChangedReadsEveryVisibleDatasourceInPreferenceOrderAndSaysWhyOthersWereNotRead(t *testing.T) {
	t.Parallel()
	sc := newScenario()
	answer, err := sc.service.Changed(context.Background(), ChangedRequest{Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Window != time.Hour {
		t.Errorf("window = %v", answer.Window)
	}
	readAt := scenarioNow
	read := func(uid, kind, source string, services ...string) readShape {
		return readShape{Datasource: uid, Type: kind, Source: source, From: at(10, 0), Mid: at(11, 0), To: at(12, 0), ReadAt: readAt, Services: services}
	}
	wantRead := []readShape{
		read("prom", "prometheus", "traces_span_metrics_calls_total", "checkout", "frontend"),
		read("ch", "clickhouse", "otel_traces", "cart", "checkout"),
		read("tempo", "tempo", tempoServerSpans, "search"),
		read("es-jaeger", "opensearch", "jaeger-span-*", "payment"),
	}
	if got := shapes(answer.Read); !reflect.DeepEqual(got, wantRead) {
		t.Errorf("read =\n%+v\nwant\n%+v", got, wantRead)
	}
	wantUnavailable := []Unavailable{
		{Datasource: "busy", Code: CodeBusy, Message: "The server is making too many datasource calls; try again shortly"},
		{Datasource: "empty", Code: CodeNoSpanData, Message: "The datasource holds no span metrics or spans in this window"},
		{Datasource: "es-plain", Code: CodeUnsupported, Message: "The index is not configured as an index of Jaeger spans, so it holds no spans to compare"},
		{Datasource: "jaeger", Code: CodeUnsupported, Message: "Jaeger answers no span counts by service, so it is not read; read its span metrics from Prometheus instead"},
		{Datasource: "loki", Code: CodeUnsupported, Message: "Changed reads span metrics and spans from Prometheus, ClickHouse, Tempo, and Elasticsearch or OpenSearch indices of Jaeger spans; this datasource is not read"},
	}
	if !reflect.DeepEqual(answer.Unavailable, wantUnavailable) {
		t.Errorf("unavailable = %+v", answer.Unavailable)
	}
	wantRollouts := []Rollout{
		{Service: "checkout", Version: "v2", At: at(11, 38)},
		{Service: "cart", Version: "v2", At: time.Date(2026, 3, 1, 11, 21, 7, 0, time.UTC)},
	}
	if !reflect.DeepEqual(answer.Rollouts, wantRollouts) {
		t.Errorf("rollouts = %+v", answer.Rollouts)
	}
	wantMoves := []string{
		"prom checkout errors_per_minute 0->2 new since 11:50",
		"ch cart errors_per_minute 0.5->10 up 20x since 11:40",
		"es-jaeger payment errors_per_minute 0->0.5 new",
		"es-jaeger payment p95_latency_ms 50->250 up 5x",
		"prom checkout p95_latency_ms 100->300 up 3x",
		"prom checkout requests_per_second 1->2 up 2x",
		"tempo search requests_per_second 0.3333->0.1667 down 50%",
	}
	if got := showMoves(answer.Moves); !reflect.DeepEqual(got, wantMoves) {
		t.Errorf("moves =\n%q\nwant\n%q", got, wantMoves)
	}
	if held := sc.runner.held; held != 0 {
		t.Errorf("%d upstream slots were never released", held)
	}

	sent, busy := sc.prom.sent(), sc.runner.acquired["busy"]
	again, err := sc.service.Changed(context.Background(), ChangedRequest{Services: []string{"cart"}, Datasources: []string{"ch", "loki"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := shapes(again.Read); len(got) != 1 || !reflect.DeepEqual(got[0].Services, []string{"cart"}) {
		t.Errorf("scoped read = %+v", got)
	}
	if len(again.Unavailable) != 1 || again.Unavailable[0].Datasource != "loki" || len(again.Rollouts) != 1 || again.Rollouts[0].Service != "cart" {
		t.Errorf("scoped answer = %+v %+v", again.Unavailable, again.Rollouts)
	}
	if len(again.Moves) != 1 {
		t.Errorf("scoped moves = %q", showMoves(again.Moves))
	}
	third, err := sc.service.Changed(context.Background(), ChangedRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if sc.prom.sent() != sent || sc.runner.acquired["busy"] != busy {
		t.Errorf("a cached reading or failure was read again")
	}
	if got := shapes(third.Read); len(got[1].Services) != 2 || len(third.Moves) != DefaultMoves {
		t.Errorf("a scoped answer changed the cached reading: %+v, %d moves", got[1], len(third.Moves))
	}

	replay, err := sc.service.Changed(datasource.WithNow(context.Background(), at(9, 0)), ChangedRequest{Datasources: []string{"prom"}})
	if err != nil {
		t.Fatal(err)
	}
	if sc.prom.sent() == sent || !replay.Read[0].To.Equal(at(9, 0)) || !replay.Read[0].From.Equal(at(7, 0)) {
		t.Errorf("a replay reused the live reading: %+v", shapes(replay.Read))
	}
}

func failOn(answer func(string) ([]datasource.Frame, error), part string) func(string) ([]datasource.Frame, error) {
	return func(text string) ([]datasource.Frame, error) {
		if strings.Contains(text, part) {
			return nil, datasource.ErrUnavailable
		}
		return answer(text)
	}
}

func TestAReadFailsWithAnyOfItsMeasuresButNotWithItsOnsetOrRollouts(t *testing.T) {
	t.Parallel()
	span := readSpan{from: at(10, 0), mid: at(11, 0), to: at(12, 0)}
	esQuery := func(errorsOnly bool) string { return spanIndexQuery(span, errorsOnly) }
	cases := []struct {
		name string
		read readFunc
		ds   datasource.Datasource
		ok   bool
	}{
		{"prometheus probe", readSpanMetrics, &fakeDS{kind: "prometheus", answer: failOn(promAnswer, "group by")}, false},
		{"prometheus calls", readSpanMetrics, &fakeDS{kind: "prometheus", answer: failOn(promAnswer, `SERVER"}[3600s]`)}, false},
		{"prometheus errors", readSpanMetrics, &fakeDS{kind: "prometheus", answer: failOn(promAnswer, `ERROR"}[3600s]`)}, false},
		{"prometheus p95", readSpanMetrics, &fakeDS{kind: "prometheus", answer: failOn(promAnswer, "histogram_quantile")}, false},
		{"prometheus onset", readSpanMetrics, &fakeDS{kind: "prometheus", answer: failOn(promAnswer, "* 60")}, true},
		{"prometheus versions", readSpanMetrics, &fakeDS{kind: "prometheus", answer: failOn(promAnswer, versionLabel)}, true},
		{"clickhouse windows", readOtelTraces, &fakeDS{kind: "clickhouse", answer: failOn(clickhouseAnswer, "calls_current")}, false},
		{"clickhouse onset", readOtelTraces, &fakeDS{kind: "clickhouse", answer: failOn(clickhouseAnswer, "AS bucket")}, true},
		{"clickhouse versions", readOtelTraces, &fakeDS{kind: "clickhouse", answer: failOn(clickhouseAnswer, "spans_previous")}, true},
		{"span index calls", readSpanIndex, indexDS{fakeDS: &fakeDS{answer: failOn(spanIndexAnswer, esQuery(false))}, format: "jaeger"}, false},
		{"span index errors", readSpanIndex, indexDS{fakeDS: &fakeDS{answer: failOn(spanIndexAnswer, esQuery(true))}, format: "jaeger"}, false},
		{"span index empty", readSpanIndex, indexDS{fakeDS: &fakeDS{}, format: "jaeger"}, false},
		{"clickhouse empty", readOtelTraces, &fakeDS{kind: "clickhouse"}, false},
		{"span index unnamed", readSpanIndex, indexDS{fakeDS: &fakeDS{answer: spanIndexAnswer}, format: "jaeger"}, true},
		{"tempo current", readTempoSpans, tempoFailingFrom(span.mid), false},
		{"tempo previous", readTempoSpans, tempoFailingFrom(span.from), false},
		{"tempo without trace stats", readTempoSpans, &fakeDS{kind: "tempo"}, false},
	}
	for _, c := range cases {
		reading, err := c.read(context.Background(), querier{runner: &fakeRunner{}, in: instance("x", c.ds)}, span)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
			continue
		}
		if c.ok && len(reading.Services) == 0 {
			t.Errorf("%s: no services read", c.name)
		}
		if strings.HasSuffix(c.name, "onset") && slicesHaveSteps(reading.Services) {
			t.Errorf("%s: steps were kept from a failed read", c.name)
		}
		if strings.HasSuffix(c.name, "versions") && len(reading.Rollouts) != 0 {
			t.Errorf("%s: rollouts were kept from a failed read", c.name)
		}
	}
}

func tempoFailingFrom(from time.Time) traceDS {
	return traceDS{fakeDS: &fakeDS{}, stats: func(r datasource.TraceStatsRequest) (datasource.TraceStats, error) {
		if r.Range.From.Equal(from) {
			return datasource.TraceStats{}, datasource.ErrTimeout
		}
		return tempoStats(r)
	}}
}

func slicesHaveSteps(list []ServiceReading) bool {
	for _, s := range list {
		if len(s.ErrorSteps) > 0 {
			return true
		}
	}
	return false
}

func TestSpanMetricsUseTheFirstFamilyPresentAndItsFirstDuration(t *testing.T) {
	t.Parallel()
	cases := []struct {
		present map[string]bool
		want    spanMetrics
		ok      bool
	}{
		{map[string]bool{"calls_total": true, "traces_spanmetrics_calls_total": true, "traces_spanmetrics_duration_seconds_bucket": true, "traces_spanmetrics_latency_bucket": true},
			spanMetrics{calls: "traces_spanmetrics_calls_total", duration: durationMetric{"traces_spanmetrics_latency_bucket", 1}}, true},
		{map[string]bool{"calls_total": true, "duration_seconds_bucket": true}, spanMetrics{calls: "calls_total", duration: durationMetric{"duration_seconds_bucket", 1000}}, true},
		{map[string]bool{"duration_seconds_bucket": true}, spanMetrics{}, false},
	}
	for _, c := range cases {
		if got, ok := pickSpanMetrics(c.present); got != c.want || ok != c.ok {
			t.Errorf("pickSpanMetrics(%v) = %+v, %v", c.present, got, ok)
		}
	}
	ds := &fakeDS{kind: "prometheus", answer: func(text string) ([]datasource.Frame, error) {
		if strings.HasPrefix(text, "group by") {
			return []datasource.Frame{{Name: "calls_total"}}, nil
		}
		return promAnswer(text)
	}}
	reading, err := readSpanMetrics(context.Background(), querier{runner: &fakeRunner{}, in: instance("p", ds)}, readSpan{from: at(10, 0), mid: at(11, 0), to: at(12, 0)})
	if err != nil || reading.Source != "calls_total" || reading.Services[0].Current.HasP95 {
		t.Errorf("reading = %+v, %v", reading, err)
	}
	for _, q := range ds.queries {
		if strings.Contains(q, "histogram_quantile") {
			t.Errorf("a p95 was read with no duration metric: %s", q)
		}
	}
	wantProbe := `group by (__name__) ({__name__=~"traces_span_metrics_calls_total|traces_span_metrics_duration_milliseconds_bucket|traces_span_metrics_duration_seconds_bucket|traces_spanmetrics_calls_total|traces_spanmetrics_latency_bucket|traces_spanmetrics_duration_seconds_bucket|calls_total|duration_milliseconds_bucket|duration_seconds_bucket"})`
	if ds.queries[0] != wantProbe {
		t.Errorf("probe = %s", ds.queries[0])
	}
	wantCalls := `topk(200, sum by (service_name) (increase(calls_total{span_kind="SPAN_KIND_SERVER"}[3600s]))) or label_replace(topk(200, sum by (service_name) (increase(calls_total{span_kind="SPAN_KIND_SERVER"}[3600s] offset 3600s))), "window", "previous", "", "")`
	if ds.queries[1] != wantCalls {
		t.Errorf("calls query = %s", ds.queries[1])
	}
}

func TestPartialOrCutAnswersAreRefusedOrMarked(t *testing.T) {
	t.Parallel()
	_, err := tempoReading(datasource.TraceStats{Partial: true}, datasource.TraceStats{})
	if !errors.Is(err, datasource.ErrLimitExceeded) || unavailableOf("t", "", err).Code != CodeRefused {
		t.Errorf("a partial tempo answer = %v", err)
	}
	if _, err := tempoReading(datasource.TraceStats{}, datasource.TraceStats{}); !errors.Is(err, errNoSpanData) {
		t.Errorf("an empty tempo answer = %v", err)
	}
	cut, err := tempoReading(datasource.TraceStats{GroupsTruncated: true, Groups: []datasource.TraceGroup{{Value: "a", Spans: 1}}}, datasource.TraceStats{})
	if err != nil || !cut.Truncated {
		t.Errorf("a cut tempo answer = %+v, %v", cut, err)
	}
	partialFrame := []datasource.Frame{{Meta: &datasource.FrameMeta{Partial: true}}}
	if _, err := spanIndexReading(nil, partialFrame); !errors.Is(err, errPartial) {
		t.Errorf("a partial index answer = %v", err)
	}
	if _, err := spanIndexReading(nil, nil); !errors.Is(err, errNoSpanData) {
		t.Errorf("an empty index answer = %v", err)
	}
	var rows [][]any
	for i := range MaxReadServices + 1 {
		rows = append(rows, []any{windowCurrent, fmt.Sprintf("s%03d", i), 1.0, 0.0})
	}
	many, err := spanIndexReading([]datasource.Frame{tableFrame([]string{"startTimeMillis", spanIndexService, "count", "p95 95"}, rows...)}, nil)
	if err != nil || !many.Truncated || len(many.Services) != MaxReadServices || many.Services[0].Current.HasP95 {
		t.Errorf("a cut index answer = %d services, truncated %v, %v", len(many.Services), many.Truncated, err)
	}
	var tooMany [][]any
	for range maxVersionRows + 1 {
		tooMany = append(tooMany, []any{"a", "v", 1.0, 1.0, 0.0})
	}
	if got := versionsOfTable(tableOf([]datasource.Frame{tableFrame([]string{"service", "version", "spans_previous", "spans_current", "first_current"}, tooMany...)})); got != nil {
		t.Errorf("a cut versions table gave %d versions", len(got))
	}
	short := tableOf([]datasource.Frame{tableFrame([]string{"n"}, []any{true})})
	if tableOf(nil).rows() != 0 || short.number("n", 0) != 0 || short.number("n", 1) != 0 {
		t.Errorf("an empty table, a non-numeric cell or a row past the column read a number")
	}
}

func TestARolloutIsTheNewestVersionThatFirstServedInTheCurrentWindow(t *testing.T) {
	t.Parallel()
	span := readSpan{from: at(10, 0), mid: at(11, 0), to: at(12, 0)}
	seen := []versionSeen{
		{service: "a", version: "v1", before: 10},
		{service: "a", version: "v2", current: 10, first: at(11, 10)},
		{service: "a", version: "v3", current: 10, first: at(11, 20)},
		{service: "a", version: "v4", current: 10, first: at(11, 20)},
		{service: "a", version: "v5", current: 9, first: at(11, 50)},
		{service: "b", version: "v1", before: 1},
		{service: "b", version: "v2", current: 10, first: at(10, 59)},
		{service: "b", version: "v3", current: 10, first: at(12, 0)},
		{service: "c", version: "v1", current: 50, first: at(11, 30)},
		{service: "d", version: "v1", before: 1},
		{service: "d", version: "v2", before: 1, current: 50, first: at(11, 30)},
		{service: "e", version: "v1", before: 1},
		{service: "e", version: "v2", current: 10, first: at(11, 0)},
	}
	want := []Rollout{{Service: "a", Version: "v4", At: at(11, 20)}, {Service: "e", Version: "v2", At: at(11, 0)}}
	if got := rolloutsOf(seen, span); !reflect.DeepEqual(got, want) {
		t.Errorf("rolloutsOf = %+v", got)
	}
	readings := []Reading{{Rollouts: []Rollout{{Service: "a", Version: "x", At: at(11, 5)}}}, {Rollouts: []Rollout{{Service: "a", Version: "y", At: at(11, 30)}, {Service: "b", At: at(11, 1)}}}}
	if got := rollouts(readings, []string{"a"}); len(got) != 1 || got[0].Version != "x" {
		t.Errorf("rollouts = %+v", got)
	}
}

func TestUnavailableMessagesAreFixedPerKindOfFailure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		err  error
		code string
		msg  string
	}{
		{context.DeadlineExceeded, CodeTimeout, "The datasource did not answer in time"},
		{fmt.Errorf("read http://10.0.0.1:9090: %w", datasource.ErrTimeout), CodeTimeout, "The datasource did not answer in time"},
		{datasource.ErrUnavailable, CodeUnavailable, "The datasource is not answering"},
		{fmt.Errorf("prometheus: %w", datasource.ErrAuthFailed), CodeCredentials, "The datasource refused the credentials"},
		{datasource.ErrInvalidQuery, CodeRefused, "The datasource refused the read"},
		{datasource.ErrForbiddenQuery, CodeRefused, "The datasource refused the read"},
		{datasource.ErrLimitExceeded, CodeRefused, "The read hit a datasource limit"},
		{errors.New("dial tcp 10.0.0.1:9090: refused"), CodeFailed, "The read failed"},
	}
	for _, c := range cases {
		want := Unavailable{Datasource: "d", Signal: "logs", Code: c.code, Message: c.msg}
		if got := unavailableOf("d", "logs", c.err); got != want {
			t.Errorf("unavailableOf(%v) = %+v", c.err, got)
		}
	}
}

type grantingRunner struct {
	*fakeRunner
	grants int
}

func (r *grantingRunner) AcquireUpstreamBounded(ctx context.Context, uid string) (func(), error) {
	if r.grants == 0 {
		return nil, queryproxy.ErrUpstreamBusy
	}
	r.grants--
	return r.fakeRunner.AcquireUpstreamBounded(ctx, uid)
}

func TestABusyUpstreamFailsAMeasureButOnlyDropsTheOnsetAndRollouts(t *testing.T) {
	t.Parallel()
	span := readSpan{from: at(10, 0), mid: at(11, 0), to: at(12, 0)}
	measures := &grantingRunner{fakeRunner: &fakeRunner{}, grants: 4}
	reading, err := readSpanMetrics(context.Background(), querier{runner: measures, in: instance("p", &fakeDS{kind: "prometheus", answer: promAnswer})}, span)
	if err != nil || len(reading.Services) == 0 || slicesHaveSteps(reading.Services) || len(reading.Rollouts) != 0 {
		t.Errorf("reading with no slot for the onset or versions = %+v, %v", reading, err)
	}
	busy := &fakeRunner{busy: map[string]bool{"t": true}}
	if _, err := readTempoSpans(context.Background(), querier{runner: busy, in: instance("t", traceDS{fakeDS: &fakeDS{}, stats: tempoStats})}, span); !errors.Is(err, queryproxy.ErrUpstreamBusy) {
		t.Errorf("tempo with no slot: err = %v", err)
	}
}

func TestAClickHouseReadKeepsTheBusiestServicesAndSaysItWasCut(t *testing.T) {
	t.Parallel()
	columns := []string{"service", "calls_current", "calls_previous", "errors_current", "errors_previous", "p95_current_ms", "p95_previous_ms"}
	var rows [][]any
	for i := range MaxReadServices + 1 {
		rows = append(rows, []any{fmt.Sprintf("s%03d", i), float64(1000 - i), 0.0, 0.0, 0.0, -1.0, -1.0})
	}
	ds := &fakeDS{kind: "clickhouse", answer: func(text string) ([]datasource.Frame, error) {
		if strings.Contains(text, "calls_current") {
			return []datasource.Frame{tableFrame(columns, rows...)}, nil
		}
		return nil, nil
	}}
	reading, err := readOtelTraces(context.Background(), querier{runner: &fakeRunner{}, in: instance("ch", ds)}, readSpan{from: at(10, 0), mid: at(11, 0), to: at(12, 0)})
	if err != nil || !reading.Truncated || len(reading.Services) != MaxReadServices || reading.Services[MaxReadServices-1].Service != "s199" {
		t.Errorf("reading = %d services, truncated %v, %v", len(reading.Services), reading.Truncated, err)
	}
}

func TestAVersionFirstSeenWithinAStepOfTheWindowIsDatedFromItsStart(t *testing.T) {
	t.Parallel()
	span := readSpan{from: at(10, 0), mid: at(11, 0), to: at(12, 0)}
	frames := []datasource.Frame{
		series(labels(serviceLabel, "a", versionLabel, "v1"), at(10, 30), 20.0),
		series(labels(serviceLabel, "a", versionLabel, "v2"), at(11, 1), 20.0, at(11, 30), 20.0),
	}
	want := []Rollout{{Service: "a", Version: "v2", At: at(11, 0)}}
	if got := rolloutsOf(versionsOfSeries(frames, 2*time.Minute, span), span); !reflect.DeepEqual(got, want) {
		t.Errorf("rollouts = %+v", got)
	}
}
