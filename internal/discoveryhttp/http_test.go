package discoveryhttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/api/apitest"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/queryproxy"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	m.Run()
}

const upstreamDetail = "dial db.internal:9000 as reader hunter2"

var errPanic = errors.New("panic")

type store struct {
	typ  string
	fail error
}

func (s store) Type() string                      { return s.typ }
func (s store) CheckHealth(context.Context) error { return nil }
func (s store) Close() error                      { return nil }
func (s store) Lint(context.Context, string) ([]datasource.Diagnostic, error) {
	return nil, nil
}
func (s store) VariableValues(context.Context, datasource.Query, datasource.TimeRange) ([]string, error) {
	return nil, nil
}
func (s store) QueryRange(context.Context, datasource.Query, datasource.TimeRange, time.Duration) ([]datasource.Frame, error) {
	return nil, nil
}
func (s store) QueryInstant(context.Context, datasource.Query, datasource.TimeRange) ([]datasource.Frame, error) {
	return nil, nil
}

func (s store) Discover(ctx context.Context, req datasource.DiscoverRequest) (*datasource.Catalog, error) {
	switch {
	case errors.Is(s.fail, errPanic):
		panic(upstreamDetail)
	case errors.Is(s.fail, context.Canceled):
		return nil, ctx.Err()
	case s.fail != nil:
		return nil, s.fail
	}
	switch {
	case s.typ == "tempo":
		return &datasource.Catalog{Labels: []string{"http.route"}, Sample: &datasource.Frame{Fields: []datasource.Field{
			{Name: "service", Type: datasource.FieldString, Values: []any{"checkout"}},
			{Name: "span", Type: datasource.FieldString, Values: []any{"GET /cart"}},
			{Name: "error", Type: datasource.FieldString, Values: []any{nil}},
		}}}, nil
	case req.Kind == datasource.DiscoverTables:
		tables := make([]datasource.Table, 3)
		for i := range tables {
			tables[i] = datasource.Table{Name: fmt.Sprintf("t%d", i), Kind: "table"}
		}
		return &datasource.Catalog{Tables: tables}, nil
	case req.Kind == datasource.DiscoverColumns:
		return &datasource.Catalog{Columns: []datasource.Column{{Name: "Timestamp", Type: "DateTime64(9)"}, {Name: "Body", Type: "String"}}}, nil
	}
	return &datasource.Catalog{Sample: &datasource.Frame{Fields: []datasource.Field{
		{Name: "Body", Type: datasource.FieldString, Values: []any{"a", "b", "c", "d"}},
		{Name: "At", Type: datasource.FieldTime, Values: []any{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), 2.5, true, nil}},
	}}}, nil
}

type env struct {
	t      *testing.T
	engine *gin.Engine
	logs   *logtest.Capture
	gate   *gate
}

func newEnv(t *testing.T) *env {
	t.Helper()
	failures := map[string]error{
		"down":     datasource.Errorf(datasource.ErrUnavailable, "connect: %s", upstreamDetail),
		"slow":     datasource.Errorf(datasource.ErrTimeout, "no answer"),
		"refused":  datasource.Errorf(datasource.ErrInvalidQuery, "table is not readable"),
		"guarded":  datasource.Errorf(datasource.ErrForbiddenQuery, "system tables are off limits"),
		"huge":     datasource.Errorf(datasource.ErrLimitExceeded, "too many columns"),
		"gone":     datasource.Errorf(datasource.ErrNotFound, "no such table"),
		"busy":     queryproxy.ErrUpstreamBusy,
		"empty":    queryproxy.ErrVariableEmpty,
		"broken":   errors.New(upstreamDetail),
		"panics":   errPanic,
		"canceled": context.Canceled,
	}
	instances := []datasource.Instance{
		{UID: "ch", Datasource: store{typ: "clickhouse"}},
		{UID: "logs", Datasource: store{typ: "loki"}},
		{UID: "traces", Datasource: store{typ: "tempo"}},
		{UID: "prom", Datasource: store{typ: "prometheus"}},
		{UID: "admins", Datasource: store{typ: "clickhouse"}, Audience: datasource.AudienceAdmins},
	}
	instances = append(instances, analysisInstances()...)
	for uid, err := range failures {
		instances = append(instances, datasource.Instance{UID: uid, Datasource: store{typ: "clickhouse", fail: err}})
	}
	quiet := slog.New(slog.DiscardHandler)
	reg, err := datasource.NewRegistry(quiet, instances...)
	if err != nil {
		t.Fatal(err)
	}
	logger, logs := logtest.New()
	registry := tools.New(tools.Deps{Datasources: reg, Runner: queryproxy.NewRunner(reg, quiet), Logger: quiet})
	engine := gin.New()
	group := engine.Group("/api/v1", func(c *gin.Context) {
		ctx := c.Request.Context()
		if role := auth.Role(c.GetHeader("X-Role")); role != "" {
			p := auth.Principal{Kind: auth.KindUser, ID: "11111111-1111-4111-8111-111111111111", Name: "Vi", Role: role}
			ctx = datasource.WithAccess(auth.WithPrincipal(ctx, p), datasource.Access{By: p})
		}
		c.Request = c.Request.WithContext(ctx)
	})
	callers := &gate{}
	NewHandler(registry, callers, logger).Register(auth.NewRoutes(group))
	return &env{t: t, engine: engine, logs: logs, gate: callers}
}

var contractRouter = sync.OnceValues(func() (routers.Router, error) {
	doc, err := apitest.Document(context.Background())
	if err != nil {
		return nil, err
	}
	return legacy.NewRouter(doc)
})

func (e *env) get(ctx context.Context, role auth.Role, path string) (int, map[string]any, http.Header) {
	e.t.Helper()
	return e.send(role, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/datasources/"+path, nil))
}

func (e *env) send(role auth.Role, req *http.Request) (int, map[string]any, http.Header) {
	e.t.Helper()
	if role != "" {
		req.Header.Set("X-Role", string(role))
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden && rec.Code != 499 {
		checkContract(e.t, req, rec)
	}
	var body map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			e.t.Fatalf("%s = %d %q: %v", req.URL, rec.Code, rec.Body, err)
		}
	}
	return rec.Code, body, rec.Header()
}

func checkContract(t *testing.T, req *http.Request, rec *httptest.ResponseRecorder) {
	t.Helper()
	router, err := contractRouter()
	if err != nil {
		t.Fatal(err)
	}
	route, params, err := router.FindRoute(req)
	if err != nil {
		t.Fatalf("%s: no documented operation: %v", req.URL, err)
	}
	options := &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, IncludeResponseStatus: true}
	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, PathParams: params, Route: route, Options: options},
		Status:                 rec.Code, Header: rec.Header(), Options: options,
	}
	in.SetBodyBytes(rec.Body.Bytes())
	if err := openapi3filter.ValidateResponse(req.Context(), in); err != nil {
		t.Errorf("%s answered %d %s, which breaks the document: %v", req.URL, rec.Code, rec.Body, err)
	}
}

func TestSchemaAndSampleAnswerWhatTheAgentToolsRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct {
		path string
		want string
	}{
		{"ch/schema", `{"tables":[{"name":"t0","kind":"table"},{"name":"t1","kind":"table"},{"name":"t2","kind":"table"}],"truncated":false}`},
		{"ch/schema?offset=2", `{"tables":[{"name":"t2","kind":"table"}],"truncated":false}`},
		{"ch/schema?table=logs", `{"table":"logs","columns":[{"name":"Timestamp","type":"DateTime64(9)"},{"name":"Body","type":"String"}],"truncated":false}`},
		{"traces/schema", `{"datasource":"traces","columns":["service","span","error"],"rows":[["checkout","GET /cart",null]],"attributes":["http.route"]}`},
		{"ch/sample?table=logs&limit=2", `{"table":"logs","columns":["Body","At"],"rows":[["a","2026-01-02T03:04:05Z"],["b",2.5]]}`},
		{"logs/sample", `{"table":"","columns":["Body","At"],"rows":[["a","2026-01-02T03:04:05Z"],["b",2.5],["c",true],["d",null]]}`},
	} {
		status, body, _ := e.get(t.Context(), auth.RoleViewer, tc.path)
		var want map[string]any
		if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
			t.Fatal(err)
		}
		if status != http.StatusOK || !reflect.DeepEqual(body, want) {
			t.Errorf("GET %s = %d %v\nwant %s", tc.path, status, body, tc.want)
		}
	}
}

func TestBadParametersAndUnreadableDatasourcesAreRefusedWithTheirCodes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{"ch/schema?limit=1", 400, `{"code":"invalid_request","error":"unknown query parameter \"limit\"; this route takes \"table\" and \"offset\""}`},
		{"ch/sample?offset=1", 400, `{"code":"invalid_request","error":"unknown query parameter \"offset\"; this route takes \"table\" and \"limit\""}`},
		{"ch/schema?table=a&table=b", 400, `{"code":"invalid_request","error":"table must be given once"}`},
		{"ch/schema?offset=two", 400, `{"code":"invalid_request","error":"offset must be a whole number"}`},
		{"ch/sample?table=x&limit=2.5", 400, `{"code":"invalid_request","error":"limit must be a whole number"}`},
		{"ch/schema?table=%zz", 400, `{"code":"invalid_request","error":"the query string is malformed"}`},
		{"ch/sample", 400, `{"code":"invalid_request","error":"table is required"}`},
		{"traces/schema?table=spans", 400, `{"code":"invalid_request","error":"tempo has no tables; leave out table and offset"}`},
		{"nope/schema", 404, `{"code":"not_found","error":"unknown datasource \"nope\"; call list_datasources"}`},
		{"admins/sample?table=x", 404, `{"code":"not_found","error":"unknown datasource \"admins\"; call list_datasources"}`},
		{"down/schema", 502, `{"code":"datasource_unavailable","error":"datasource unavailable: connect: ` + upstreamDetail + `"}`},
		{"slow/schema?table=x", 504, `{"code":"query_timeout","error":"query timed out: no answer"}`},
		{"refused/schema", 422, `{"code":"query_invalid","error":"invalid query: table is not readable"}`},
		{"guarded/sample?table=x", 422, `{"code":"query_forbidden","error":"query not allowed: system tables are off limits"}`},
		{"huge/schema", 422, `{"code":"limit_exceeded","error":"query limit exceeded: too many columns"}`},
		{"gone/schema?table=x", 404, `{"code":"not_found","error":"not found: no such table"}`},
		{"empty/schema", 502, `{"code":"variable_empty","error":"` + queryproxy.ErrVariableEmpty.Error() + `"}`},
		{"broken/schema", 502, `{"code":"tool_failed","error":"get_schema failed: the datasource did not answer"}`},
		{"panics/schema", 500, `{"code":"internal","error":"internal error"}`},
	} {
		status, body, _ := e.get(t.Context(), auth.RoleViewer, tc.path)
		var want map[string]any
		if err := json.Unmarshal([]byte(tc.body), &want); err != nil {
			t.Fatal(err)
		}
		if status != tc.status || !reflect.DeepEqual(body, want) {
			t.Errorf("GET %s = %d %v\nwant %d %s", tc.path, status, body, tc.status, tc.body)
		}
	}
	if status, body, _ := e.get(t.Context(), auth.RoleViewer, "prom/schema"); status != 400 || body["code"] != "invalid_request" || !strings.Contains(body["error"].(string), "list_labels reads its label names") {
		t.Errorf("Prometheus schema = %d %v", status, body)
	}
	status, body, header := e.get(t.Context(), auth.RoleViewer, "busy/schema")
	if status != http.StatusTooManyRequests || body["code"] != "too_many_requests" || header.Get("Retry-After") != "1" {
		t.Errorf("busy = %d %v %v", status, body, header)
	}

	failed := e.logs.Find(t, "datasource schema failed")
	e.logs.AssertSafeFailure(t, failed, "internal", "hunter2")
}

func TestOnlySignedInViewersReachDiscovery(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if status, body, _ := e.get(t.Context(), "", "ch/schema"); status != http.StatusForbidden || body["code"] != "forbidden_role" {
		t.Errorf("no principal = %d %v", status, body)
	}
	for _, role := range []auth.Role{auth.RoleViewer, auth.RoleCommenter, auth.RoleEditor, auth.RoleAdmin} {
		if status, _, _ := e.get(t.Context(), role, "ch/sample?table=x&limit=1"); status != http.StatusOK {
			t.Errorf("%s sample = %d", role, status)
		}
	}
	if status, _, _ := e.get(t.Context(), auth.RoleAdmin, "admins/schema"); status != http.StatusOK {
		t.Errorf("an Admin reading an Admins-only datasource = %d", status)
	}
}

func TestAClientThatWentAwayIsNotAnsweredOrLoggedAsAFailure(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if status, body, _ := e.get(ctx, auth.RoleViewer, "canceled/sample?table=x"); status != 499 || body != nil {
		t.Errorf("gone = %d %v", status, body)
	}
	if strings.Contains(e.logs.String(), "failed") {
		t.Errorf("a client that went away was logged as a failure: %s", e.logs)
	}
}
