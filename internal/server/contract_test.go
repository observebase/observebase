package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/httpapi"
)

const validStatus = `{"uid":"prom","type":"prometheus","name":"Prom","source":"file","healthy":true,"health_state":"healthy","checked_at":"2026-01-02T03:04:05Z","dashboard_count":0}`

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("reset") }

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func respond(status int, contentType, body string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Handler", "yes")
		c.Data(status, contentType, []byte(body))
	}
}

func TestTheContractCheckPassesDocumentedExchangesAndRefusesTheRest(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	ct, err := newContract(t.Context(), logger)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	g := engine.Group(apiPrefix, ct.middleware)
	const jsonType = "application/json; charset=utf-8"
	g.GET("/datasources", func(c *gin.Context) {
		switch c.GetHeader("X-Answer") {
		case "extra":
			respond(200, jsonType, `{"datasources":[],"next_cursor":null,"total_count":0,"zeta":1,"alpha":2}`)(c)
		case "refuse":
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "no")
		default:
			respond(200, jsonType, `{"datasources":[],"next_cursor":null,"total_count":0}`)(c)
		}
	})
	g.GET("/undocumented", respond(200, jsonType, `{}`))
	g.POST("/datasources/:uid/recheck", respond(200, jsonType, validStatus))
	g.GET("/dashboards/:id/events", respond(200, "text/event-stream", "event: ready\n\n"))

	violation := `{"error":"api contract violation","code":"contract_violation"}`
	cases := []struct {
		name, method, target string
		answer               string
		body                 io.Reader
		status               int
		response             string
		reason               string
	}{
		{"documented", "GET", "/api/v1/datasources", "", nil, 200, `{"datasources":[],"next_cursor":null,"total_count":0}`, ""},
		{"undocumented fields", "GET", "/api/v1/datasources", "extra", nil, 500, violation, "response body doesn't match schema ../openapi.yaml#/components/schemas/DatasourceList: /: properties: undocumented fields alpha, zeta"},
		{"no operation", "GET", "/api/v1/undocumented", "", nil, 500, violation, "no documented operation"},
		{"body on a GET", "GET", "/api/v1/datasources", "", strings.NewReader("{}"), 500, violation, "request breaks the document but was accepted with status 200: request does not match the document"},
		{"body on a GET refused", "GET", "/api/v1/datasources", "refuse", strings.NewReader("{}"), 400, `{"code":"invalid_request","error":"no"}`, ""},
		{"undocumented query", "POST", "/api/v1/datasources/prom/recheck?zzz=1", "", nil, 500, violation, "request breaks the document but was accepted with status 200: a query parameter the document does not list"},
		{"unreadable body", "POST", "/api/v1/datasources/prom/recheck", "", errReader{}, 500, violation, "request body is unreadable"},
		{"too large", "POST", "/api/v1/datasources/prom/recheck", "", io.LimitReader(zeros{}, maxContractBodyBytes+1), 413, `{"code":"too_large","error":"request body is too large"}`, ""},
		{"stream with a bad id", "GET", "/api/v1/dashboards/not-a-uuid/events", "", nil, 200, "event: ready\n\n", "parameter path id: request does not match the document (*openapi3.SchemaError): /: format"},
		{"stream", "GET", "/api/v1/dashboards/0190a0a0-0000-7000-8000-000000000001/events", "", nil, 200, "event: ready\n\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(lines.withMessage(t, contractViolation))
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.target, tc.body)
			req.Header.Set("X-Answer", tc.answer)
			engine.ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Body.String() != tc.response {
				t.Errorf("= %d %q, want %d %q", rec.Code, rec.Body, tc.status, tc.response)
			}
			logged := lines.withMessage(t, contractViolation)[before:]
			switch {
			case tc.reason == "" && len(logged) != 0:
				t.Errorf("logged %v", logged)
			case tc.reason != "" && (len(logged) != 1 || logged[0]["reason"] != tc.reason || logged[0]["level"] != "ERROR"):
				t.Errorf("logged %v, want reason %q", logged, tc.reason)
			}
		})
	}
	if rec := serveRecorded(engine, httptest.NewRequest("GET", "/api/v1/datasources", nil)); rec.Header().Get("X-Handler") != "yes" || rec.Header().Get("Content-Type") != jsonType {
		t.Errorf("headers = %v", rec.Header())
	}

	ctx, cancel := context.WithCancel(context.Background())
	g.GET("/datasources/:uid/config", func(c *gin.Context) {
		cancel()
		c.Status(http.StatusNoContent)
		_, _ = c.Writer.WriteString("dropped")
	})
	rec := serveRecorded(engine, httptest.NewRequestWithContext(ctx, "GET", "/api/v1/datasources/prom/config", nil))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("cancelled = %d %q", rec.Code, rec.Body)
	}
}

func serveRecorded(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestNewWithTheContractCheckRefusesUnimplementedOperations(t *testing.T) {
	t.Parallel()
	logger, lines := newLogger()
	_, err := New(testOptions(Options{Logger: logger, ContractCheck: true}))
	if err == nil || !strings.HasPrefix(err.Error(), "api contract: undocumented routes [], unimplemented operations [") {
		t.Fatalf("err = %v", err)
	}
	for _, served := range []string{"GET /api/v1/datasources ", "POST /api/v1/datasources/{uid}/recheck ", "GET /api/v1/workspaces ", "GET /api/v1/install/users "} {
		if strings.Contains(err.Error()+" ", served) {
			t.Errorf("%q reported unimplemented", served)
		}
	}
	if len(lines.withMessage(t, "api contract check enabled")) != 1 {
		t.Errorf("no warning: %s", lines)
	}
}

func TestNewContractReportsAnUnloadableDocument(t *testing.T) {
	loaded := loadAPIDocument
	t.Cleanup(func() { loadAPIDocument = loaded })
	loadAPIDocument = func(context.Context) (*openapi3.T, error) { return nil, errors.New("no file") }
	_, err := New(testOptions(Options{ContractCheck: true}))
	if err == nil || err.Error() != "load api document: no file" {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckRoutesComparesRegisteredRoutesWithTheDocument(t *testing.T) {
	t.Parallel()
	doc := &openapi3.T{Paths: openapi3.NewPaths(
		openapi3.WithPath("/a", &openapi3.PathItem{Get: &openapi3.Operation{}}),
		openapi3.WithPath("/b/{id}", &openapi3.PathItem{Post: &openapi3.Operation{}, Delete: &openapi3.Operation{}}),
	)}
	ct := &contract{doc: doc}
	engine := gin.New()
	engine.GET("/api/v1/a", ok)
	engine.POST("/api/v1/b/:id", ok)
	engine.DELETE("/api/v1/b/:id", ok)
	engine.GET("/elsewhere", ok)
	if err := ct.checkRoutes(engine, false); err != nil {
		t.Fatalf("matching routes: %v", err)
	}
	engine.GET("/api/v1/c/:name/d", ok)
	engine.PUT("/api/v1/a", ok)
	partial := gin.New()
	partial.GET("/api/v1/a", ok)
	partial.GET("/api/v1/c/:name/d", ok)
	for _, tc := range []struct {
		engine *gin.Engine
		want   string
	}{
		{engine, "api contract: undocumented routes [GET /api/v1/c/{name}/d PUT /api/v1/a], unimplemented operations []"},
		{partial, "api contract: undocumented routes [GET /api/v1/c/{name}/d], unimplemented operations [DELETE /api/v1/b/{id} POST /api/v1/b/{id}]"},
	} {
		if err := ct.checkRoutes(tc.engine, false); err == nil || err.Error() != tc.want {
			t.Errorf("err = %v, want %s", err, tc.want)
		}
	}
}

func TestCheckRoutesRequiresMultiWorkspaceOperationsOnlyInMultiMode(t *testing.T) {
	t.Parallel()
	multiOnlyOp := &openapi3.Operation{Extensions: map[string]any{workspacesExtension: multiOnly}}
	doc := &openapi3.T{Paths: openapi3.NewPaths(
		openapi3.WithPath("/a", &openapi3.PathItem{Get: &openapi3.Operation{}}),
		openapi3.WithPath("/workspaces", &openapi3.PathItem{Get: multiOnlyOp}),
	)}
	ct := &contract{doc: doc}
	single := gin.New()
	single.GET("/api/v1/a", ok)
	if err := ct.checkRoutes(single, false); err != nil {
		t.Errorf("single mode: %v", err)
	}
	if err := ct.checkRoutes(single, true); err == nil || err.Error() != "api contract: undocumented routes [], unimplemented operations [GET /api/v1/workspaces]" {
		t.Errorf("multi mode without the route: %v", err)
	}
	multi := gin.New()
	multi.GET("/api/v1/a", ok)
	multi.GET("/api/v1/workspaces", ok)
	if err := ct.checkRoutes(multi, true); err != nil {
		t.Errorf("multi mode: %v", err)
	}
	if err := ct.checkRoutes(multi, false); err == nil || err.Error() != "api contract: undocumented routes [GET /api/v1/workspaces], unimplemented operations []" {
		t.Errorf("single mode with the route: %v", err)
	}
}

func TestCheckRoutesAllowsAnEnterpriseOperationToBeMissing(t *testing.T) {
	t.Parallel()
	enterpriseOp := &openapi3.Operation{Extensions: map[string]any{editionExtension: enterpriseOnly}}
	doc := &openapi3.T{Paths: openapi3.NewPaths(openapi3.WithPath("/workspaces", &openapi3.PathItem{Get: enterpriseOp}))}
	ct := &contract{doc: doc}
	open, enterprise := gin.New(), gin.New()
	enterprise.GET("/api/v1/workspaces", ok)
	for name, engine := range map[string]*gin.Engine{"open": open, "enterprise": enterprise} {
		if err := ct.checkRoutes(engine, false); err != nil {
			t.Errorf("%s server: %v", name, err)
		}
	}
}

func TestDescribeWithholdsRequestValuesAndNamesUndocumentedResponseFields(t *testing.T) {
	t.Parallel()
	many := map[string]any{"kept": 1}
	for _, k := range strings.Split("a b c d e f g h i j k l", " ") {
		many[k] = true
	}
	objectSchema := &openapi3.Schema{Properties: openapi3.Schemas{"kept": nil}}
	cases := []struct {
		err  error
		want string
	}{
		{errors.New("raw"), "validation failed"},
		{&openapi3filter.ResponseError{Reason: "status is not supported"}, "status is not supported"},
		{&openapi3filter.ResponseError{Err: errors.New("x")}, "response does not match the document (*errors.errorString)"},
		{&openapi3filter.ResponseError{}, "response does not match the document"},
		{&openapi3filter.RequestError{Parameter: &openapi3.Parameter{In: "query", Name: "limit"}, Err: errors.New("secret value 42")}, "parameter query limit: request does not match the document (*errors.errorString)"},
		{&openapi3filter.RequestError{Err: errUndocumentedQuery}, "a query parameter the document does not list"},
		{&openapi3filter.RequestError{Err: &openapi3.SchemaError{SchemaField: "properties", Value: many, Schema: objectSchema}}, "request does not match the document (*openapi3.SchemaError): /: properties"},
		{&openapi3filter.ResponseError{Err: &openapi3.SchemaError{SchemaField: "properties", Value: many, Schema: objectSchema}}, "response does not match the document (*openapi3.SchemaError): /: properties: undocumented fields a, b, c, d, e, f, g, h, i, j"},
		{&openapi3filter.ResponseError{Err: &openapi3.SchemaError{SchemaField: "type", Value: many, Schema: objectSchema}}, "response does not match the document (*openapi3.SchemaError): /: type"},
		{&openapi3filter.ResponseError{Err: &openapi3.SchemaError{SchemaField: "properties", Value: "text", Schema: objectSchema}}, "response does not match the document (*openapi3.SchemaError): /: properties"},
	}
	for _, tc := range cases {
		if got := describe(tc.err); got != tc.want {
			t.Errorf("describe(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestBufferedWriterHoldsTheResponseUntilChecked(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	w := &bufferedWriter{ResponseWriter: c.Writer, header: http.Header{}, status: http.StatusOK}
	if w.Written() || w.Status() != 200 {
		t.Fatalf("fresh writer written=%v status=%d", w.Written(), w.Status())
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write([]byte("ab"))
	w.WriteHeader(http.StatusTeapot)
	_, _ = w.WriteString("cd")
	w.Flush()
	w.Header().Set("X-Kept", "1")
	if w.Status() != http.StatusCreated || w.Size() != 4 || !w.Written() || w.body.String() != "abcd" || w.header.Get("X-Kept") != "1" {
		t.Errorf("status %d size %d body %q", w.Status(), w.Size(), w.body.String())
	}
	if rec.Body.Len() != 0 || rec.Header().Get("X-Kept") != "" {
		t.Errorf("leaked %q %v", rec.Body, rec.Header())
	}
	if _, _, err := w.Hijack(); err == nil {
		t.Error("hijack allowed")
	}
	headerOnly := &bufferedWriter{ResponseWriter: c.Writer, header: http.Header{}, status: http.StatusOK}
	headerOnly.WriteHeaderNow()
	headerOnly.WriteHeader(http.StatusAccepted)
	if headerOnly.Status() != http.StatusOK {
		t.Errorf("status after WriteHeaderNow = %d", headerOnly.Status())
	}
}
