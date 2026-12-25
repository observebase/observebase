package inboundmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/gin-gonic/gin"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/api/apitest"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/audittest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.MainOnDemand(m))
}

const (
	toolsURL  = "https://tools.example/mcp"
	apiKey    = "k3y-s3cret-value"
	secretKey = "a test secret key of enough length"
)

type upstream struct {
	mcp     *server.MCPServer
	stream  http.Handler
	sse     http.Handler
	mu      sync.Mutex
	key     string
	status  int
	seen    []string
	args    []map[string]any
	started chan struct{}
	release chan struct{}
}

func newUpstream() *upstream {
	u := &upstream{mcp: server.NewMCPServer("upstream", "1.0.0", server.WithToolCapabilities(true)), key: apiKey, started: make(chan struct{}, 8), release: make(chan struct{})}
	u.stream = server.NewStreamableHTTPServer(u.mcp, server.WithStateLess(true), server.WithAllowedHosts("tools.example", "tools.internal"))
	u.sse = server.NewSSEServer(u.mcp, server.WithBaseURL("https://tools.example"), server.WithSSEAllowedHosts("tools.example"))
	return u
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	status, key := u.status, u.key
	u.seen = append(u.seen, r.Header.Get("X-Api-Key"))
	u.mu.Unlock()
	switch {
	case status != 0:
		http.Error(w, "<html>not here</html>", status)
	case key != "" && r.Header.Get("X-Api-Key") != key:
		w.WriteHeader(http.StatusUnauthorized)
	case strings.HasPrefix(r.URL.Path, "/sse") || strings.HasPrefix(r.URL.Path, "/message"):
		u.sse.ServeHTTP(w, r)
	default:
		u.stream.ServeHTTP(w, r)
	}
}

func (u *upstream) answer(status int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.status = status
}

func (u *upstream) requireKey(key string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.key = key
}

func (u *upstream) calledWith() []map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.args
}

func (u *upstream) keysSeen() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seen
}

func (u *upstream) handle(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	u.mu.Lock()
	u.args = append(u.args, req.GetArguments())
	u.mu.Unlock()
	switch req.Params.Name {
	case "fail_check":
		return mcp.NewToolResultError("check failed"), nil
	case "snapshot":
		return &mcp.CallToolResult{Content: []mcp.Content{
			mcp.NewTextContent("before"),
			mcp.NewImageContent("aGk=", "image/png"),
			mcp.NewEmbeddedResource(mcp.TextResourceContents{URI: "file:///main.go", MIMEType: "text/plain", Text: "package main"}),
			mcp.NewEmbeddedResource(mcp.BlobResourceContents{URI: "file:///logo.png", MIMEType: "image/png", Blob: "aGk="}),
		}}, nil
	case "stats":
		return &mcp.CallToolResult{Content: []mcp.Content{}, StructuredContent: map[string]any{"up": 3}}, nil
	case "slow":
		u.started <- struct{}{}
		select {
		case <-ctx.Done():
		case <-u.release:
		}
		return mcp.NewToolResultText("late"), nil
	}
	raw, err := json.Marshal(req.GetArguments())
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText("echo " + string(raw)), nil
}

func (u *upstream) set(tools ...mcp.Tool) {
	served := make([]server.ServerTool, len(tools))
	for i, t := range tools {
		served[i] = server.ServerTool{Tool: t, Handler: u.handle}
	}
	u.mcp.SetTools(served...)
}

const logsSchema = `{"type":"object","properties":{"query":{"type":"string","x-mcp-header":"query"},"limit":{"type":"integer","minimum":1},"token":{"type":"string","format":"password"}},"required":["query"]}`

func readLogs(description string) mcp.Tool {
	return marked(mcp.NewToolWithRawSchema("read_logs", description, json.RawMessage(logsSchema)), new(true), nil)
}

func plain(name, description string) mcp.Tool {
	return mcp.NewToolWithRawSchema(name, description, json.RawMessage(`{"type":"object"}`))
}

func marked(t mcp.Tool, readOnly, destructive *bool) mcp.Tool {
	t.Annotations = mcp.ToolAnnotation{ReadOnlyHint: readOnly, DestructiveHint: destructive}
	return t
}

func standardTools() []mcp.Tool {
	return []mcp.Tool{
		readLogs("Read recent log lines.\nSecond line is left out."),
		plain("write_note", "Write a note on the incident."),
		marked(plain("restart_pod", "Restart a pod."), nil, new(true)),
		plain("bad name!", "An unusable name."),
	}
}

type options struct {
	key     sealed.Key
	limits  Limits
	locked  bool
	connect func(*testing.T, *upstream, egress.Allowlist) Connector
}

type env struct {
	t        *testing.T
	d        *dbtest.Database
	svc      *Service
	engine   *gin.Engine
	users    map[string]auth.Principal
	logs     *logtest.Capture
	up       *upstream
	outbound *allowlist.Store
	flush    func()
}

func newEnv(t *testing.T, change ...func(*options)) *env {
	t.Helper()
	o := options{key: sealed.Key(secretKey), connect: tlsConnector}
	for _, c := range change {
		c(&o)
	}
	d := dbtest.New(t)
	logger, logs := logtest.New()
	lock := allowlist.Lock{Locked: o.locked}
	if o.locked {
		lock.Domains = domains.List{mustPattern(t, "other.example")}
	}
	e := &env{t: t, d: d, engine: gin.New(), users: map[string]auth.Principal{}, logs: logs, up: newUpstream(), outbound: allowlist.New(d.DB, lock, logger)}
	e.up.set(standardTools()...)
	e.svc = New(Deps{Limits: o.limits, DB: d.DB, Key: o.key, Domains: e.outbound, Connector: o.connect(t, e.up, e.outbound), Logger: logger})
	mw, flush := audittest.Middleware(t, d)
	e.flush = flush
	e.engine.Use(mw)
	api := e.engine.Group("/api/v1", func(c *gin.Context) {
		if p, ok := e.users[c.GetHeader("X-As")]; ok {
			auth.Authenticated(c.Request.Context(), p, audit.AuthSession, "")
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		}
	})
	NewHandler(e.svc, logger).Register(auth.NewRoutes(api))
	e.user("Root", auth.RoleAdmin)
	e.user("Vic", auth.RoleViewer)
	return e
}

func tlsConnector(t *testing.T, up *upstream, allow egress.Allowlist) Connector {
	client := egresstest.NewClient(t, allow, up, "tools.example", "other.example")
	return MCPConnector{Trip: client.CallTripper(egress.ReachPublic), PrivateTrip: client.CallTripper(egress.ReachPrivate), Version: "test"}
}

func plainConnector(t *testing.T, up *upstream, allow egress.Allowlist) Connector {
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	client := egress.NewDialingTo(allow, egress.Options{UserAgent: "TestAgent/1"}, srv.Listener.Addr().String(), nil)
	return MCPConnector{Trip: client.CallTripper(egress.ReachPublic), PrivateTrip: client.CallTripper(egress.ReachPrivate), Version: "test"}
}

func mustPattern(t *testing.T, s string) domains.Pattern {
	t.Helper()
	p, err := domains.ParsePattern(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	id := e.scalar(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, lower($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`, name, string(role))
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Role: role}
	e.users[name] = p
	return p
}

func (e *env) scalar(query string, args ...any) string {
	e.t.Helper()
	var v string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), query, args...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (e *env) api(as, method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.apiIn(e.t.Context(), as, method, path, body)
}

func (e *env) apiIn(ctx context.Context, as, method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequestWithContext(ctx, method, "/api/v1/mcp-sources"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("X-As", as)
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, r)
	checkContract(e.t, r, body, rec)
	return rec
}

func (e *env) add(uid, url string, extra string) sourceJSON {
	e.t.Helper()
	return decode[sourceJSON](e.t, e.api("Root", http.MethodPost, "", `{"uid":"`+uid+`","url":"`+url+`"`+extra+`}`), http.StatusCreated)
}

func (e *env) addTools() {
	e.t.Helper()
	e.add("tools", toolsURL, `,"name":"Tools","description":"Cluster tools","secret_header":"X-Api-Key","secret":"`+apiKey+`"`)
}

func (e *env) discover(uid string) discoveryJSON {
	e.t.Helper()
	return decode[discoveryJSON](e.t, e.api("Root", http.MethodPost, "/"+uid+"/discover", ""), http.StatusOK)
}

func (e *env) tools(uid string) map[string]toolJSON {
	e.t.Helper()
	list := decode[struct {
		Tools []toolJSON `json:"tools"`
	}](e.t, e.api("Root", http.MethodGet, "/"+uid+"/tools", ""), http.StatusOK)
	out := map[string]toolJSON{}
	for _, t := range list.Tools {
		out[t.Name] = t
	}
	return out
}

func (e *env) approve(uid, name, hash string) *httptest.ResponseRecorder {
	return e.api("Root", http.MethodPost, "/"+uid+"/tools/"+name+"/approve", `{"hash":"`+hash+`"}`)
}

func (e *env) approved(uid, name string) toolJSON {
	e.t.Helper()
	return decode[toolJSON](e.t, e.approve(uid, name, e.tools(uid)[name].Hash), http.StatusOK)
}

func (e *env) ready() {
	e.t.Helper()
	e.addTools()
	e.discover("tools")
	e.approved("tools", "read_logs")
}

func (e *env) as(name string) context.Context {
	p := e.users[name]
	return datasource.WithAccess(auth.WithPrincipal(e.t.Context(), p), datasource.Access{By: p})
}

type discoveryJSON struct {
	Source     sourceJSON `json:"source"`
	Tally      Tally      `json:"tally"`
	Superseded bool       `json:"superseded"`
}

func failureOf(t *testing.T, err error) *tools.ContextFailure {
	t.Helper()
	var failure *tools.ContextFailure
	if !errors.As(err, &failure) {
		t.Fatalf("error %v is not a context failure", err)
	}
	return failure
}

var contractRouter = sync.OnceValues(func() (routers.Router, error) {
	openapi3.DefineStringFormatValidator("uuid", openapi3.NewRegexpFormatValidator(openapi3.FormatOfStringForUUIDOfRFC9562))
	doc, err := apitest.Document(context.Background())
	if err != nil {
		return nil, err
	}
	return legacy.NewRouter(doc)
})

func checkContract(t *testing.T, r *http.Request, body string, rec *httptest.ResponseRecorder) {
	t.Helper()
	router, err := contractRouter()
	if err != nil {
		t.Fatal(err)
	}
	clone := r.Clone(context.Background())
	clone.Body = io.NopCloser(strings.NewReader(body))
	route, params, err := router.FindRoute(clone)
	if err != nil {
		t.Errorf("%s %s: no documented operation", r.Method, r.URL.Path)
		return
	}
	options := &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, IncludeResponseStatus: true, SkipSettingDefaults: true}
	input := &openapi3filter.RequestValidationInput{Request: clone, PathParams: params, Route: route, Options: options}
	if rec.Code < 300 {
		if err := openapi3filter.ValidateRequest(context.Background(), input); err != nil {
			t.Errorf("%s %s breaks the document: %v", r.Method, r.URL.Path, err)
		}
	}
	response := &openapi3filter.ResponseValidationInput{RequestValidationInput: input, Status: rec.Code, Header: rec.Header(), Options: options}
	response.SetBodyBytes(rec.Body.Bytes())
	if err := openapi3filter.ValidateResponse(context.Background(), response); err != nil {
		var schemaErr *openapi3.SchemaError
		if errors.As(err, &schemaErr) {
			err = errors.New("/" + strings.Join(schemaErr.JSONPointer(), "/") + ": " + schemaErr.Reason)
		}
		t.Errorf("answer %d to %s %s breaks the document: %v\n%s", rec.Code, r.Method, r.URL.Path, err, rec.Body)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var v T
	if rec.Code != status {
		t.Fatalf("status %d %s, want %d", rec.Code, rec.Body, status)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%s: %v", rec.Body, err)
	}
	return v
}

func wantBody(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != status {
		t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body, status, body)
	}
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatalf("want %s: %v", body, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %s\nwant   %s", strings.TrimSpace(rec.Body.String()), body)
	}
}

func installAudit(t *testing.T, d *dbtest.Database) func() {
	t.Helper()
	recorder := audit.New(audit.Config{DB: d.DB})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		recorder.Run(ctx)
	}()
	audit.Install(recorder)
	return func() {
		audit.Install(nil)
		stop()
		<-done
	}
}

func (e *env) recorded(action string) []dbtest.AuditEvent {
	e.t.Helper()
	var out []dbtest.AuditEvent
	for _, ev := range e.d.AuditEvents(e.t, action) {
		if ev.Data != nil && ev.Outcome != "denied" {
			out = append(out, ev)
		}
	}
	return out
}
