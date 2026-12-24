package discoveryhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
)

const slowTrace = "4bf92f3577b34da6a3ce929d0e0e4736"

type gate struct {
	full bool
	held int
	ids  []string
}

func (g *gate) AcquireQuery(principalID string) (func(), bool) {
	if g.full {
		return nil, false
	}
	g.ids = append(g.ids, principalID)
	g.held++
	return func() { g.held-- }, true
}

type measured struct{ store }

func (measured) QueryInstant(context.Context, datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
	return []datasource.Frame{{
		Labels: map[string]string{"service": "checkout"},
		Fields: []datasource.Field{
			{Name: "Time", Type: datasource.FieldTime, Values: []any{time.Now()}},
			{Name: "Value", Type: datasource.FieldNumber, Values: []any{42.0}},
		},
	}}, nil
}

type traced struct{ store }

func (traced) ListTraces(context.Context, datasource.TraceListRequest) (datasource.TraceList, error) {
	return datasource.TraceList{Complete: true, Traces: []datasource.TraceSummary{{ID: slowTrace, RootService: "web", Route: "GET /cart", Start: time.Now(), Duration: 3 * time.Second}}}, nil
}

func (traced) Trace(context.Context, string, datasource.TimeRange, int) (datasource.Frame, error) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	column := func(name string, values ...any) datasource.Field {
		return datasource.Field{Name: name, Type: datasource.FieldString, Values: values}
	}
	return datasource.Frame{Fields: []datasource.Field{
		column("SpanId", "a", "b"), column("ParentSpanId", "", "a"), column("SpanName", "GET /cart", "SELECT"), column("ServiceName", "web", "db"),
		column("StartTime", at, at), column("Duration", float64(3*time.Second), float64(2*time.Second)), column("StatusCode", "Error", "Error"), column("StatusMessage", "", "lock timeout"),
	}}, nil
}

func analysisInstances() []datasource.Instance {
	return []datasource.Instance{
		{UID: "metrics", Datasource: measured{store{typ: "prometheus"}}},
		{UID: "spans", Datasource: traced{store{typ: "jaeger"}}},
		{UID: "hidden", Datasource: traced{store{typ: "jaeger"}}, Audience: datasource.AudienceAdmins},
	}
}

func (e *env) post(role auth.Role, path, body string) (int, map[string]any, http.Header) {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), http.MethodPost, "/api/v1/datasources/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return e.send(role, req)
}

func first(t *testing.T, body map[string]any, list string) map[string]any {
	t.Helper()
	items, _ := body[list].([]any)
	if len(items) == 0 {
		t.Fatalf("%v has no %s", body, list)
	}
	return items[0].(map[string]any)
}

func TestAnalysesAnswerWhatTheAgentToolsMeasure(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	status, body, _ := e.post(auth.RoleViewer, "metrics/measure-window", `{"query":"up","stat":"avg"}`)
	if status != http.StatusOK || body["query"] != "avg_over_time(up[3600s])" || first(t, body, "values")["value"] != 42.0 {
		t.Errorf("measure-window = %d %v", status, body)
	}
	status, body, _ = e.post(auth.RoleViewer, "metrics/measure-aggregate", `{"query":"http_requests_total","op":"total","by":["service"]}`)
	if status != http.StatusOK || body["query"] != "sum by (service) (increase(http_requests_total[3600s]))" || first(t, body, "values")["value"] != 42.0 {
		t.Errorf("measure-aggregate = %d %v", status, body)
	}
	status, body, _ = e.post(auth.RoleViewer, "spans/trace-slow-path", `{"service":"web","threshold_ms":1000}`)
	if status != http.StatusOK {
		t.Fatalf("trace-slow-path = %d %v", status, body)
	}
	if top := first(t, first(t, body, "routes"), "top_self_time"); top["service"] != "db" || top["self_time_ms"] != 2000.0 {
		t.Errorf("the slow path starts at %v, want the db span with 2000 ms", top)
	}
	status, body, _ = e.post(auth.RoleViewer, "spans/trace-error-origins", `{"service":"web","by_route":true}`)
	if status != http.StatusOK {
		t.Fatalf("trace-error-origins = %d %v", status, body)
	}
	if origin := first(t, body, "groups"); origin["service"] != "db" || origin["status_message"] != "lock timeout" || origin["route"] != "GET /cart" {
		t.Errorf("the failures start at %v, want the db span", origin)
	}
	if e.gate.held != 0 || len(e.gate.ids) != 4 || e.gate.ids[0] != "11111111-1111-4111-8111-111111111111" {
		t.Errorf("the caller's query slots: %d held, taken by %v", e.gate.held, e.gate.ids)
	}
}

func TestAnalysesRefuseWhatTheAgentToolsRefuse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct {
		path, body string
		status     int
		code, says string
	}{
		{"metrics/measure-window", `{"query":"up","stat":"p99"}`, 400, "invalid_request", "stat must be one of"},
		{"metrics/measure-window", `{"query":"up","stat":"avg","datasource":"hidden"}`, 400, "invalid_request", "datasource"},
		{"metrics/measure-window", `{`, 400, "invalid_request", ""},
		{"spans/measure-window", `{"query":"up","stat":"avg"}`, 400, "invalid_request", "Prometheus datasources only"},
		{"metrics/measure-aggregate", `{"query":"up","op":"ratio"}`, 400, "invalid_request", "ratio needs one"},
		{"metrics/trace-slow-path", `{}`, 400, "invalid_request", "reads Tempo, Jaeger and ClickHouse"},
		{"spans/trace-slow-path", `{"from":"now","to":"now-1h"}`, 400, "invalid_request", "from must be before to"},
		{"hidden/trace-error-origins", `{}`, 404, "not_found", "unknown datasource"},
		{"nope/measure-aggregate", `{"query":"up","op":"total"}`, 404, "not_found", "unknown datasource"},
	} {
		status, body, _ := e.post(auth.RoleViewer, tc.path, tc.body)
		if says, _ := body["error"].(string); status != tc.status || body["code"] != tc.code || !strings.Contains(says, tc.says) {
			t.Errorf("POST %s %s = %d %v, want %d %s %q", tc.path, tc.body, status, body, tc.status, tc.code, tc.says)
		}
	}
	if status, _, _ := e.post(auth.RoleAdmin, "hidden/trace-error-origins", `{}`); status != http.StatusOK {
		t.Errorf("an Admin on an Admins-only datasource = %d", status)
	}
	if status, _, _ := e.post("", "metrics/measure-window", `{"query":"up","stat":"avg"}`); status != http.StatusForbidden {
		t.Errorf("no principal = %d", status)
	}
	e.gate.full = true
	status, body, header := e.post(auth.RoleViewer, "metrics/measure-window", `{"query":"up","stat":"avg"}`)
	if status != http.StatusTooManyRequests || body["code"] != "too_many_requests" || header.Get("Retry-After") != "1" {
		t.Errorf("over the caller's limit = %d %v %v", status, body, header)
	}
}
