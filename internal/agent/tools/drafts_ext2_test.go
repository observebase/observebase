package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
)

type scriptedTurn struct {
	turn tools.DraftTurn
	cost *float64
	err  error
}

type scriptedModel struct {
	mu      sync.Mutex
	turns   []scriptedTurn
	starts  []error
	asked   []tools.DraftRequest
	replies [][]tools.DraftResult
}

func (m *scriptedModel) Available() bool { return true }

func (m *scriptedModel) Start(_ context.Context, req tools.DraftRequest) (tools.DraftSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, req)
	if len(m.starts) > 0 {
		err := m.starts[0]
		m.starts = m.starts[1:]
		if err != nil {
			return nil, err
		}
	}
	return &scriptedSession{model: m, charge: req.Charge}, nil
}

type scriptedSession struct {
	model  *scriptedModel
	charge tools.DraftCharge
}

func (s *scriptedSession) Next(_ context.Context, results []tools.DraftResult) (tools.DraftTurn, error) {
	next := s.model.next(results)
	if next.err != nil {
		return tools.DraftTurn{}, next.err
	}
	return next.turn, s.charge(next.turn.Usage, next.cost)
}

func (s *scriptedSession) Close() {}

func (m *scriptedModel) next(results []tools.DraftResult) scriptedTurn {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.replies = append(m.replies, results)
	if len(m.turns) == 0 {
		return scriptedTurn{turn: tools.DraftTurn{Stop: tools.DraftStopEndTurn}}
	}
	next := m.turns[0]
	m.turns = m.turns[1:]
	return next
}

func (m *scriptedModel) script(turns ...scriptedTurn) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns = turns
}

func (m *scriptedModel) lastContext() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.asked[len(m.asked)-1].Context
}

func (m *scriptedModel) option(d *tools.Deps, _ *datasource.Registry) { d.Drafts = m }

func called(name string, input any) scriptedTurn {
	raw, _ := json.Marshal(input)
	return scriptedTurn{turn: tools.DraftTurn{Stop: tools.DraftStopToolUse, ToolCalls: []tools.DraftCall{{ID: "c1", Name: name, Input: raw}}}}
}

func submitted(input any) scriptedTurn { return called("submit_query", input) }

func (w *world) draft(model *scriptedModel, input map[string]any, turns ...scriptedTurn) out {
	w.t.Helper()
	model.script(turns...)
	return w.call(w.viewer, "draft_query", input)
}

func wantContext(t *testing.T, model *scriptedModel, parts ...string) {
	t.Helper()
	got := model.lastContext()
	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Errorf("the model's facts lack %q:\n%s", part, got)
		}
	}
}

func TestDraftQueryAnswersEveryWayTheModelCanEnd(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	ask := map[string]any{"datasource": "prom", "question": "how many targets are up"}

	o := w.draft(model, ask, submitted(map[string]any{"query": "vector(", "explanation": "Broken."}), submitted(map[string]any{"query": "vector(1)", "explanation": "One series."}))
	if o.IsError || o.str("query") != "vector(1)" || o.str("language") != "promql" || o.Step != "Wrote a promql draft" {
		t.Fatalf("a corrected draft = %s", o.raw)
	}
	if len(model.replies) != 2 || len(model.replies[1]) != 1 || !model.replies[1][0].IsError || !strings.Contains(model.replies[1][0].Content, "This is your last turn") {
		t.Errorf("the correction sent = %+v", model.replies)
	}

	for _, tc := range []struct {
		name  string
		turns []scriptedTurn
		code  string
		text  string
	}{
		{"a query that fails twice", []scriptedTurn{submitted(map[string]any{"query": "vector(", "explanation": "x"}), submitted(map[string]any{"query": "sum(", "explanation": "x"})}, "cannot_translate", "still fails after one correction"},
		{"a refusal", []scriptedTurn{{turn: tools.DraftTurn{Stop: tools.DraftStopRefusal}}}, "cannot_translate", "The model declined this question."},
		{"a cut-off answer", []scriptedTurn{{turn: tools.DraftTurn{Stop: tools.DraftStopMaxTokens}}}, "cannot_translate", "The model's answer was cut off."},
		{"no tool call", []scriptedTurn{{turn: tools.DraftTurn{Stop: tools.DraftStopEndTurn}}}, "cannot_translate", "The model did not return a query."},
		{"an unknown tool", []scriptedTurn{called("run_shell", map[string]any{})}, "cannot_translate", "The model did not return a query."},
		{"an unusable reason", []scriptedTurn{called("cannot_translate", map[string]any{"reason": strings.Repeat("r", 400)})}, "cannot_translate", "The model did not return a query."},
		{"a reason that is not an object", []scriptedTurn{called("cannot_translate", "why")}, "cannot_translate", "The model did not return a query."},
		{"an answer with no explanation", []scriptedTurn{submitted(map[string]any{"query": "vector(1)", "explanation": " "})}, "cannot_translate", "explanation must be 1 to 300 characters"},
		{"an explanation on two lines", []scriptedTurn{submitted(map[string]any{"query": "vector(1)", "explanation": "a\nb"})}, "cannot_translate", "one line of plain text"},
		{"filters on prometheus", []scriptedTurn{submitted(map[string]any{"query": "", "trace_filters": map[string]any{}, "explanation": "x"})}, "cannot_translate", "query is required"},
		{"an unknown field", []scriptedTurn{submitted(map[string]any{"query": "vector(1)", "explanation": "x", "extra": 1})}, "cannot_translate", "broke a rule"},
		{"a missing fixture", []scriptedTurn{{err: &tools.DraftModelError{Failure: tools.DraftFailureNoFixture}}}, "cannot_translate", "No replay fixture matches this question."},
		{"a rate limit", []scriptedTurn{{err: &tools.DraftModelError{Failure: tools.DraftFailureRateLimited}}}, "provider_error", "rate limited"},
		{"a refused key", []scriptedTurn{{err: &tools.DraftModelError{Failure: tools.DraftFailureProviderAuth}}}, "provider_auth", "refused the server's API key"},
		{"a provider failure", []scriptedTurn{{err: &tools.DraftModelError{Failure: tools.DraftFailureCallTimeout}}}, "provider_error", "the model provider failed"},
		{"an agent that stops twice", []scriptedTurn{{err: tools.ErrDraftStopped}, {err: tools.ErrDraftStopped}}, "agent_unavailable", "stopped before it answered"},
		{"a provider failure on the correction", []scriptedTurn{submitted(map[string]any{"query": "vector(", "explanation": "x"}), {err: &tools.DraftModelError{Failure: tools.DraftFailureProviderError}}}, "provider_error", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.draft(model, ask, tc.turns...)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}

	model.starts = []error{&tools.DraftModelError{Failure: tools.DraftFailureProviderError}}
	wantCode(t, w.draft(model, ask), "provider_error")
	model.starts = []error{errors.New("boom")}
	failed := w.draft(model, ask)
	wantCode(t, failed, tools.FailureToolFailed)
	wantIn(t, failed, "draft_query failed")

	for _, tc := range []struct {
		name  string
		input map[string]any
		text  string
	}{
		{"a long question", map[string]any{"datasource": "prom", "question": strings.Repeat("q", 2001)}, "at most 2000 characters"},
		{"an unknown signal", map[string]any{"datasource": "prom", "question": "x", "signal": "events"}, "signal must be logs, traces or metrics"},
		{"no datasource", map[string]any{"datasource": "", "question": "x"}, "datasource is required"},
		{"a bad range", map[string]any{"datasource": "prom", "question": "x", "from": "the dawn of time"}, "from"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.call(w.viewer, "draft_query", tc.input)
			wantCode(t, o, "invalid_request")
			wantIn(t, o, tc.text)
		})
	}
}

func TestDraftQueryGivesTheModelTheFactsOfATraceStore(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, []datasource.Instance{tempoSource(t), jaegerSource(t)}, model.option)
	tempoAsk := map[string]any{"datasource": "tempo", "question": "failed checkout traces"}

	o := w.draft(model, tempoAsk, submitted(map[string]any{"trace_filters": map[string]any{"service": " checkout ", "errors": true}, "explanation": "Failed checkout traces."}))
	wantIn(t, o, `"query":"","language":"filters","trace_filters":{"service":"checkout","errors":true}`, `"warnings":[]`)
	wantContext(t, model, "datasource: tempo (tempo), signal: traces", "answer: trace_filters in submit_query, or a TraceQL query", "attributes: ", "span.http.route",
		`values of resource.service.name: "checkout", "frontend", "payments"`)
	wantIn(t, w.draft(model, tempoAsk, submitted(map[string]any{"trace_filters": map[string]any{"service": "billing"}, "explanation": "x"})),
		"No service named billing was seen in this datasource")
	everything := w.draft(model, tempoAsk, submitted(map[string]any{"query": "{ }", "explanation": "Every trace."}))
	wantIn(t, everything, `"language":"traceql"`, "This query matches every trace.")

	for _, tc := range []struct {
		name   string
		submit map[string]any
		text   string
	}{
		{"query and filters", map[string]any{"query": "{}", "trace_filters": map[string]any{}, "explanation": "x"}, "send either query or trace_filters, not both"},
		{"an inverted duration", map[string]any{"trace_filters": map[string]any{"min": "2s", "max": "1s"}, "explanation": "x"}, "min must not be greater than max"},
		{"a bad minimum", map[string]any{"trace_filters": map[string]any{"min": "soon"}, "explanation": "x"}, "trace_filters.min must be a duration"},
		{"a bad maximum", map[string]any{"trace_filters": map[string]any{"max": "1 day"}, "explanation": "x"}, "trace_filters.max must be a duration"},
		{"a control character", map[string]any{"trace_filters": map[string]any{"span": "a\u0007"}, "explanation": "x"}, "must not contain control characters"},
		{"a long service", map[string]any{"trace_filters": map[string]any{"service": strings.Repeat("s", 201)}, "explanation": "x"}, "must be at most 200 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.draft(model, tempoAsk, submitted(tc.submit))
			wantCode(t, o, "cannot_translate")
			wantIn(t, o, tc.text)
		})
	}

	jaegerAsk := map[string]any{"datasource": "jaeger", "question": "slow payment charges"}
	o = w.draft(model, jaegerAsk, submitted(map[string]any{"trace_filters": map[string]any{"service": "payments", "span": "charge", "min": "100ms", "max": "1s"}, "explanation": "Slow charges."}))
	wantIn(t, o, `"language":"filters","trace_filters":{"service":"payments","span":"charge","min":"100ms","max":"1s"}`)
	wantContext(t, model, "answer: trace_filters in submit_query; this datasource takes no query.", `values of service: "checkout", "frontend"`)
	wantIn(t, w.draft(model, jaegerAsk, submitted(map[string]any{"query": "service=payments", "explanation": "x"})), "this datasource takes trace_filters, not a query")
	wantIn(t, w.draft(model, jaegerAsk, submitted(map[string]any{"explanation": "x"})), "trace_filters is required")
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "jaeger", "question": "x", "signal": "logs"}), "jaeger is a Jaeger datasource, which holds traces")
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "tempo", "question": "x", "signal": "metrics"}), "tempo is a Tempo datasource, which holds traces")
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "prom", "question": "x", "signal": "traces"}), "prom is a Prometheus datasource, which holds metrics")
}

func TestDraftQueryNarrowsAPrometheusWithManyMetricsToTheQuestionsWords(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	eventually(t, "more metric names than a draft lists", func() bool {
		o := w.call(w.viewer, "list_metrics", map[string]any{"datasource": "prom", "search": "_"})
		return !o.IsError && len(o.list("metrics")) >= 100 && o.body["truncated"] == true
	})

	o := w.draft(model, map[string]any{"datasource": "prom", "question": "What is the rate of the HTTP requests and the HTTP requests over the tsdb head?"},
		submitted(map[string]any{"query": "sum(rate(prometheus_http_requests_total[5m]))", "explanation": "Requests per second."}))
	if o.IsError {
		t.Fatalf("draft = %s", o.raw)
	}
	facts := model.lastContext()
	metrics := lineOf(facts, "metrics:")
	if !strings.Contains(metrics, "prometheus_http_requests_total counter") || !strings.Contains(metrics, "prometheus_tsdb_head_series gauge") || strings.Contains(metrics, "go_gc_duration_seconds") {
		t.Errorf("the metrics shown are not those the question names: %s", metrics)
	}
	wantContext(t, model, "answer: a PromQL query in submit_query's query", `values of job: "prometheus"`)

	w.draft(model, map[string]any{"datasource": "prom", "question": "zzzqqq xxyyzz"}, submitted(map[string]any{"query": "vector(1)", "explanation": "x"}))
	if all := lineOf(model.lastContext(), "metrics:"); !strings.Contains(all, "go_gc_duration_seconds") || !strings.HasSuffix(all, "(more not shown)") {
		t.Errorf("a question naming no metric does not show the first metrics: %s", all)
	}
}

func lineOf(text, prefix string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	return ""
}

func TestDraftQueryGivesTheModelTheTablesOfClickHouseAndTheStreamsOfLoki(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, []datasource.Instance{clickhouseSource(t), lokiSource(t)}, model.option)

	logs := w.draft(model, map[string]any{"datasource": "ch", "question": "declined payments", "signal": "logs"},
		submitted(map[string]any{"query": "SELECT Body FROM otel_logs WHERE ServiceName = 'checkout'", "explanation": "Checkout lines."}))
	wantIn(t, logs, `"language":"clickhouse_sql"`, "This query has no $__timeFilter, so it reads the whole table.", "This query has no LIMIT")
	wantContext(t, model, "datasource: ch (clickhouse), signal: logs", "answer: a ClickHouse SQL query in submit_query's query.", "tables: otel_logs, otel_traces",
		"columns of otel_logs: ", "Body String", `values of ServiceName in otel_logs: "cart", "checkout"`)
	wantIn(t, w.draft(model, map[string]any{"datasource": "ch", "question": "x", "signal": "logs"},
		submitted(map[string]any{"query": "SELECT Body FROM otel_logs WHERE $__timeFilter(Timestamp) LIMIT 5", "explanation": "x"})), `"warnings":[]`)

	traces := w.draft(model, map[string]any{"datasource": "ch", "question": "slow checkout traces", "signal": "traces"},
		submitted(map[string]any{"trace_filters": map[string]any{"service": "checkout", "min": "1.5s"}, "explanation": "Slow checkouts."}))
	wantIn(t, traces, `"language":"filters","trace_filters":{"service":"checkout","min":"1.5s"}`)
	wantContext(t, model, "datasource: ch (clickhouse), signal: traces", "answer: trace_filters in submit_query; this datasource takes no query.", "columns of otel_traces: ", "values of ServiceName in otel_traces: ")
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "ch", "question": "x"}), "signal is required on a ClickHouse datasource")
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "ch", "question": "x", "signal": "metrics"}), "ch is a ClickHouse datasource; signal must be logs or traces")

	w.draft(model, map[string]any{"datasource": "loki", "question": "errors in checkout"}, submitted(map[string]any{"query": `{service_name="checkout"}`, "explanation": "Checkout lines."}))
	wantContext(t, model, "datasource: loki (loki), signal: logs", "answer: a LogQL log query", "labels: level, service_name", `values of service_name: "cart", "checkout"`, `values of level: "error", "info"`)
	wantIn(t, w.call(w.viewer, "draft_query", map[string]any{"datasource": "loki", "question": "x", "signal": "traces"}), "loki is a Loki datasource, which holds logs")
}
