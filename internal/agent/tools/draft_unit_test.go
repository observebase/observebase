package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

func TestADraftAnswerIsShapedByItsDatasourceAndSignal(t *testing.T) {
	t.Parallel()
	tempo := draftRun{dsType: spec.Tempo, signal: signalTraces, facts: draftFacts{Services: []string{"cart"}, ServicesComplete: true}}
	jaeger := draftRun{dsType: spec.Jaeger, signal: signalTraces}
	es := draftRun{dsType: spec.OpenSearch, signal: signalLogs}
	long := strings.Repeat("s", maxFilterRunes+1)
	for _, tc := range []struct {
		name string
		run  draftRun
		in   string
		want string
	}{
		{"an empty explanation", es, `{"query":"x","explanation":" "}`, "explanation must be 1 to 300 characters"},
		{"a two-line explanation", es, `{"query":"x","explanation":"a\nb"}`, "explanation must be one line of plain text"},
		{"a query where only filters go", jaeger, `{"query":"x","explanation":"e"}`, "this datasource takes trace_filters, not a query"},
		{"no query on a logs store", es, `{"explanation":"e"}`, "query is required"},
		{"filters left out", jaeger, `{"explanation":"e"}`, "trace_filters is required"},
		{"a query and filters together", es, `{"query":"x","trace_filters":{},"explanation":"e"}`, "send either query or trace_filters, not both"},
		{"a long service", tempo, `{"trace_filters":{"service":"` + long + `"},"explanation":"e"}`, "trace_filters.service must be at most 200 characters"},
		{"a control character in a span", tempo, `{"trace_filters":{"span":"a\u0007"},"explanation":"e"}`, "trace_filters.span must not contain control characters"},
		{"a minimum that is not a duration", tempo, `{"trace_filters":{"min":"soon"},"explanation":"e"}`, "trace_filters.min must be a duration such as 250ms"},
		{"a maximum that is not a duration", tempo, `{"trace_filters":{"max":"2"},"explanation":"e"}`, "trace_filters.max must be a duration such as 2s"},
		{"a minimum above the maximum", tempo, `{"trace_filters":{"min":"1.5s","max":"900ms"},"explanation":"e"}`, "trace_filters.min must not be greater than max"},
		{"an input that is not an object", tempo, `[1]`, "input must be a JSON object"},
		{"Tempo filters for an unseen service", tempo, `{"trace_filters":{"service":" web ","min":"1µs","max":"1h"},"explanation":" slow web "}`,
			`filters {"service":"web","min":"1µs","max":"1h"} "slow web" [No service named web was seen in this datasource; the search may be empty.]`},
		{"Tempo filters for a seen service", tempo, `{"trace_filters":{"service":"cart","errors":true},"explanation":"e"}`, `filters {"service":"cart","errors":true} "e" []`},
		{"Jaeger filters without a service list", jaeger, `{"trace_filters":{"service":"web"},"explanation":"e"}`, `filters {"service":"web"} "e" []`},
	} {
		draft, err := (*Registry)(nil).checkSubmit(context.Background(), tc.run, json.RawMessage(tc.in))
		got := ""
		if err != nil {
			got = strings.TrimSuffix(strings.TrimPrefix(err.Error(), "The model's answer broke a rule: "), ".")
		} else {
			filters, _ := json.Marshal(draft.TraceFilters)
			got = fmt.Sprintf("%s %s %q %v", draft.Language, filters, draft.Explanation, draft.Warnings)
		}
		if got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	if d, err := es.shape(submitInput{Query: " level:error ", Explanation: "e"}); err != nil || d.Language != languageKQL || d.Query != "level:error" {
		t.Errorf("shape = %+v, %v", d, err)
	}
	if _, err := es.shape(submitInput{Query: strings.Repeat("q", maxQueryBytes+1), Explanation: "e"}); err == nil || !strings.Contains(err.Error(), "query must be at most") {
		t.Errorf("a long query: %v", err)
	}
	for _, tc := range []struct {
		dsType   spec.DatasourceType
		signal   string
		hasQuery bool
		want     string
		rule     string
		required string
	}{
		{spec.Loki, signalLogs, true, languageLogQL, "answer: a LogQL log query in submit_query's query.", `"query","explanation"`},
		{spec.ClickHouse, signalLogs, true, languageClickHouseSQL, "answer: a ClickHouse SQL query in submit_query's query.", `"query","explanation"`},
		{spec.Elasticsearch, signalLogs, true, languageKQL, "answer: a KQL query in submit_query's query (Kibana query language, such as service.name:checkout and log.level:error); prefix lucene: only when KQL cannot express it.", `"query","explanation"`},
		{spec.Prometheus, signalMetrics, true, languagePromQL, "answer: a PromQL query in submit_query's query; it is evaluated at the end of the time range.", `"query","explanation"`},
		{spec.ClickHouse, signalTraces, false, languageFilters, "answer: trace_filters in submit_query; this datasource takes no query.", `"trace_filters","explanation"`},
		{spec.Jaeger, signalTraces, true, "", "answer: trace_filters in submit_query; this datasource takes no query.", `"trace_filters","explanation"`},
		{spec.Tempo, signalTraces, true, languageTraceQL, "answer: trace_filters in submit_query, or a TraceQL query in query only when the filters cannot express the question.", `"explanation"`},
		{spec.Tempo, signalTraces, false, languageFilters, "answer: trace_filters in submit_query, or a TraceQL query in query only when the filters cannot express the question.", `"explanation"`},
	} {
		got, _ := languageFor(tc.dsType, tc.signal, tc.hasQuery)
		var schema struct {
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(submitSchema(tc.dsType, tc.signal), &schema); err != nil {
			t.Fatal(err)
		}
		required, _ := json.Marshal(schema.Required)
		if got != tc.want || languageRule(tc.dsType, tc.signal) != tc.rule || string(required) != "["+tc.required+"]" {
			t.Errorf("%s %s: language %q rule %q required %s", tc.dsType, tc.signal, got, languageRule(tc.dsType, tc.signal), required)
		}
	}
	if emptySampleWarning(spec.Prometheus) != warnNoSampleSeries || emptySampleWarning(spec.Loki) != warnNoSampleMatches || (&checkFailure{text: "t"}).Error() != "t" {
		t.Error("emptySampleWarning or checkFailure")
	}
}

func TestADraftTurnEndsInAQueryOrAReasonItCannot(t *testing.T) {
	t.Parallel()
	tempo := draftRun{dsType: spec.Tempo, signal: signalTraces}
	call := func(name, input string) []DraftCall {
		return []DraftCall{{ID: "c1", Name: name, Input: json.RawMessage(input)}}
	}
	for _, tc := range []struct {
		turn DraftTurn
		want string
	}{
		{DraftTurn{Stop: DraftStopRefusal}, reasonDeclined},
		{DraftTurn{Stop: DraftStopMaxTokens}, reasonCutOff},
		{DraftTurn{Stop: DraftStopEndTurn}, reasonNoQuery},
		{DraftTurn{ToolCalls: call("other", `{}`)}, reasonNoQuery},
		{DraftTurn{ToolCalls: call(nameCannotTranslate, `{"reason":"No traces are kept."}`)}, "No traces are kept."},
		{DraftTurn{ToolCalls: call(nameCannotTranslate, `{"reason":7}`)}, reasonNoQuery},
		{DraftTurn{ToolCalls: call(nameCannotTranslate, `{"reason":"`+strings.Repeat("r", maxReasonRunes+1)+`"}`)}, reasonNoQuery},
		{DraftTurn{ToolCalls: call(nameSubmitQuery, `{"trace_filters":{"span":"GET"},"explanation":"e"}`)}, "filters c1"},
	} {
		draft, id, err := (*Registry)(nil).readTurn(context.Background(), tempo, tc.turn)
		got := draft.Language + " " + id
		var cannot *CannotTranslate
		if errors.As(err, &cannot) {
			got = cannot.Error()
		}
		if got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.turn, got, tc.want)
		}
	}
	for _, tc := range []struct {
		dsType       spec.DatasourceType
		signal, want string
	}{
		{spec.Loki, "", signalLogs},
		{spec.Loki, signalTraces, "u is a Loki datasource, which holds logs; signal must be logs"},
		{spec.Jaeger, "", signalTraces},
		{spec.Jaeger, signalLogs, "u is a Jaeger datasource, which holds traces; signal must be traces"},
		{spec.Tempo, signalMetrics, "u is a Tempo datasource, which holds traces; signal must be traces"},
		{spec.ClickHouse, "", "signal is required on a ClickHouse datasource: logs or traces"},
		{spec.ClickHouse, signalMetrics, "u is a ClickHouse datasource; signal must be logs or traces"},
		{spec.ClickHouse, signalTraces, signalTraces},
		{spec.Prometheus, signalLogs, "u is a Prometheus datasource, which holds metrics; signal must be metrics"},
		{spec.OpenSearch, signalTraces, "u is an OpenSearch datasource, which holds logs; signal must be logs"},
		{spec.Elasticsearch, "", signalLogs},
		{"graphite", "", "draft_query works on Loki, ClickHouse, Tempo, Jaeger, Prometheus, Elasticsearch and OpenSearch datasources; u is a graphite datasource"},
	} {
		got, err := draftSignal(tc.dsType, "u", tc.signal)
		if err != nil {
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("draftSignal(%s, %q) = %q", tc.dsType, tc.signal, got)
		}
	}
	plain := errors.New("plain")
	for _, tc := range []struct {
		err  error
		code string
		msg  string
	}{
		{modelFailure(&DraftModelError{Failure: DraftFailureNoFixture}), CodeCannotTranslate, reasonNoReplay},
		{modelFailure(&DraftModelError{Failure: DraftFailureRateLimited}), "provider_error", "the model provider failed: rate limited; try again shortly"},
		{modelFailure(&DraftModelError{Failure: DraftFailureCallTimeout}), "provider_error", "the model provider failed"},
		{modelFailure(&DraftModelError{Failure: DraftFailureProviderAuth}), "provider_auth", "the model provider refused the server's API key; it may have expired or been revoked"},
		{modelFailure(&DraftModelError{Failure: DraftFailureError}), "", ""},
		{modelFailure(plain), "", ""},
		{&DatasourceError{Code: "bad_query", Message: "m"}, "bad_query", "m"},
		{ErrDraftUnavailable, "agent_unavailable", draftUnavailableMessage},
		{&DraftBudgetError{ResetsIn: 90 * time.Second}, "too_many_requests", "you have used all the questions this hour allows; try again in 2 minutes"},
		{ErrDraftTimeout, "draft_timeout", ErrDraftTimeout.Error()},
		{revisions.ErrModelUnpriced, "model_unpriced", revisions.ErrModelUnpriced.Error()},
	} {
		code, msg, ok := DraftFailure(tc.err)
		if code != tc.code || msg != tc.msg || ok != (tc.code != "") {
			t.Errorf("DraftFailure(%v) = %q %q %v", tc.err, code, msg, ok)
		}
	}
	if (&DatasourceError{Code: "c", Message: "m"}).Error() != "c: m" || !errors.Is(modelFailure(plain), plain) {
		t.Error("DatasourceError text or a plain model error")
	}
}
