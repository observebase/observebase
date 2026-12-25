package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	mcplib "github.com/mark3labs/mcp-go/mcp"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/auditsource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/homedash"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/mcpauth"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runsession"
	"github.com/observebase/observebase/internal/stars"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) { os.Exit(dbtest.MainOnDemand(m)) }

const (
	harnessToken = "obb_harness"
	brokenToken  = "broken"
	instanceID   = "server-1"
	panelHTML    = "<!doctype html><title>panel</title>"
)

var publicURL = &url.URL{Scheme: "https", Host: "observebase.example"}

type credentials struct {
	keys  *auth.Service
	runs  *claims.Service
	oauth *mcpauth.Server
}

func (c credentials) Authenticate(ctx context.Context, header string) (Credential, bool, error) {
	switch header {
	case "Bearer " + harnessToken:
		return Credential{Claimer: &claims.Claimer{Kind: revisions.AssignBuiltin, ID: instanceID}, ClaimOnly: true, Loopback: true}, true, nil
	case "Bearer " + brokenToken:
		if ctx.Err() != nil {
			return Credential{}, false, ctx.Err()
		}
		return Credential{}, false, errors.New("key store down")
	}
	if p, ok, err := c.keys.BearerPrincipal(ctx, header); err != nil || ok {
		cred := Credential{Principal: p}
		if ok && p.Kind == auth.KindServiceAccount {
			cred.Claimer = &claims.Claimer{Kind: revisions.AssignServiceAccount, ID: p.ID}
		}
		return cred, ok, err
	}
	if run, ok, err := c.runs.Authenticate(ctx, header); err != nil || ok {
		return Credential{Principal: run.Request.RequestedBy, Run: &run.Request, Agent: run.Agent, Mode: run.Mode, Workspace: &run.Workspace}, ok, err
	}
	access, ok, err := c.oauth.Authenticate(ctx, header)
	if err != nil || !ok {
		return Credential{}, ok, err
	}
	claimer := &claims.Claimer{Kind: revisions.AssignMCP, ID: access.GrantID, User: access.Principal.ID, Client: access.Client}
	return Credential{Principal: access.Principal, OAuth: true, Client: access.Client, Claimer: claimer, Mode: access.Mode}, true, nil
}

type sessions struct {
	*runsession.Service
	mu       sync.Mutex
	scopeErr error
	hold     chan struct{}
	held     chan struct{}
}

func (s *sessions) failScope(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scopeErr = err
}

func (s *sessions) holdCalls() (held <-chan struct{}, release chan<- struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold, s.held = make(chan struct{}), make(chan struct{}, maxTotalInFlight)
	return s.held, s.hold
}

func (s *sessions) Scope(ctx context.Context, req revisions.Request) (tools.Run, error) {
	s.mu.Lock()
	err := s.scopeErr
	s.mu.Unlock()
	if err != nil {
		return tools.Run{}, err
	}
	return s.Service.Scope(ctx, req)
}

func (s *sessions) Call(ctx context.Context, req revisions.Request, call runsession.Call, dispatch func(context.Context) (tools.Result, error)) (runsession.Answer, error) {
	s.mu.Lock()
	hold, held := s.hold, s.held
	s.mu.Unlock()
	if hold != nil {
		held <- struct{}{}
		select {
		case <-hold:
		case <-ctx.Done():
			return runsession.Answer{}, ctx.Err()
		}
	}
	return s.Service.Call(ctx, req, call, dispatch)
}

type world struct {
	t        *testing.T
	d        *dbtest.Database
	engine   *gin.Engine
	handler  *handler
	srv      *httptest.Server
	logs     *logtest.Capture
	flush    func()
	users    *auth.Service
	runs     *revisions.Service
	claims   *claims.Service
	sessions *sessions
	registry *tools.Registry
	dash     *dashboards.Service
	creds    credentials
	served   *workspace.Served
	general  pgtype.UUID
}

type options struct {
	panel     []byte
	noRuns    bool
	noRunner  bool
	noMetaURL bool
	audit     bool
	stuck     bool
	served    []workspace.Workspace
	builtin   func(context.Context) bool
	public    func(context.Context) bool
	sources   func(context.Context) bool
	on        func(context.Context) bool
	anywhere  func(context.Context) bool
}

func recorder(t *testing.T, d *dbtest.Database, install, stuck bool) (gin.HandlerFunc, func()) {
	t.Helper()
	rec := audit.New(audit.Config{DB: d.DB})
	mw, err := rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	if install {
		audit.Install(rec)
	}
	if stuck {
		t.Cleanup(func() { audit.Install(nil) })
		return mw, func() {}
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rec.Run(ctx)
	}()
	var once sync.Once
	flush := func() {
		once.Do(func() {
			stop()
			<-done
			if install {
				audit.Install(nil)
			}
		})
	}
	t.Cleanup(flush)
	return mw, flush
}

func newWorld(t *testing.T, o options) *world {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	users, err := auth.New(auth.Config{PublicURL: publicURL, IssuerURL: "https://idp.example"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	access := folders.NewAccess(d.DB)
	access.RecordChanges(activity.FolderChanges{})
	source, err := auditsource.Instance(trail.NewReader(d.DB, logger), logger)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := datasource.NewRegistry(logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.AddBuiltIn(source); err != nil {
		t.Fatal(err)
	}
	runner := queryproxy.NewRunner(registry, logger)
	dash := dashboards.New(d.DB, runner, access, logger)
	props := proposals.New(d.DB, access, dash, knowledge.New(d.DB, access), logger)
	dash.SetProposer(props.Propose)
	props.LoadPrincipalsWith(users.Principal)
	runs := revisions.NewService(d.DB, logger, revisions.WithPrincipals(users), revisions.WithAccess(access), revisions.WithConversations(conversations.NewRuns()), revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true }), revisions.WithClaimSweepEvery(0), revisions.WithSpecs(dash))
	served := workspace.NewServed(append([]workspace.Workspace{workspace.Default()}, o.served...)...)
	cl := claims.New(claims.Config{DB: d.DB, Runs: runs, Listen: d.Listen, Served: served, Links: links.NewBase(publicURL, nil, false), InstanceID: instanceID, Logger: logger})
	sess := &sessions{Service: runsession.New(runsession.Config{DB: d.DB, Runs: runs, Claims: cl, Builds: dash, Dashboards: dash, Statuses: registry, Datasources: registry, Steps: cl, Logger: logger})}
	deps := tools.Deps{Datasources: registry, Runner: runner, Dashboards: dash, Proposals: props, Folders: access, Activity: activity.NewStore(d.DB, access), Claims: cl, RunSessions: sess.Service, Stars: stars.New(d.DB, access), Home: homedash.New(d.DB, access), PublicLinks: public.New(d.DB, access, dash, registry, links.NewBase(publicURL, nil, false), logger), Links: links.NewBase(publicURL, nil, false), Logger: logger}
	deps.BuiltinAgent, deps.PublicLinksOn, deps.MCPSourcesOn = o.builtin, o.public, o.sources
	if o.noRunner {
		deps.Runner = nil
	}
	reg := tools.New(deps)
	creds := credentials{keys: users, runs: cl, oauth: mcpauth.New(mcpauth.Config{PublicURL: publicURL, Logger: logger, Served: served}, d.DB, users)}
	opts := Options{PublicURL: publicURL, ResourceMetadataURL: creds.oauth.ResourceMetadataURL, Version: "test", Logger: logger, Runs: sess, PanelApp: o.panel, On: o.on, OnAnywhere: o.anywhere}
	if o.noRuns {
		opts.Runs = nil
	}
	if o.noMetaURL {
		opts.ResourceMetadataURL = nil
	}
	recordRequests, flush := recorder(t, d, o.audit, o.stuck)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	h := NewHandler(reg, creds, opts).(*handler)
	engine.Any("/mcp", recordRequests, gin.WrapH(h))
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	w := &world{t: t, d: d, engine: engine, handler: h, srv: srv, logs: logs, flush: flush, users: users, runs: runs, claims: cl, sessions: sess, registry: reg, dash: dash, creds: creds, served: served}
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT general_folder_id()`).Scan(&w.general); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) user(name string, role auth.Role) auth.Principal {
	w.t.Helper()
	row, err := w.d.Queries().UpsertUser(w.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example", OidcSubject: name, Email: name + "@example.com", Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT id, $1, $2 FROM workspaces ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Email: row.Email, Role: role}
}

func (w *world) key(name string, role auth.Role, takesRuns bool) (auth.Principal, string) {
	w.t.Helper()
	token, hash, err := opaquetoken.New("obk_")
	if err != nil {
		w.t.Fatal(err)
	}
	var id string
	db := w.d.SQLDB(w.t)
	if err := db.QueryRowContext(w.t.Context(), `INSERT INTO service_accounts (name, role, takes_runs, workspace_id) VALUES ($1, $2, $3, '00000000-0000-0000-0000-000000000001') RETURNING id`, name, string(role), takesRuns).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, '00000000-0000-0000-0000-000000000001')`, id, hash)
	return auth.Principal{Kind: auth.KindServiceAccount, ID: id, Name: name, Role: role}, token
}

func (w *world) oauthGrant(p auth.Principal, client, mode string) (grantID, token string) {
	w.t.Helper()
	return w.oauthGrantIn(workspace.Default(), p, client, mode)
}

func (w *world) oauthGrantIn(in workspace.Workspace, p auth.Principal, client, mode string) (grantID, token string) {
	w.t.Helper()
	token, hash, err := opaquetoken.New("oba_")
	if err != nil {
		w.t.Fatal(err)
	}
	db := w.d.SQLDB(w.t)
	var clientID string
	if err := db.QueryRowContext(w.t.Context(), `INSERT INTO oauth_clients (name, redirect_uris) VALUES ($1, ARRAY['http://127.0.0.1/cb']) RETURNING id`, client).Scan(&clientID); err != nil {
		w.t.Fatal(err)
	}
	if err := db.QueryRowContext(w.t.Context(), `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at, mode) VALUES ($5, $1, $2, $3, now() + interval '1 day', $4) RETURNING id`,
		clientID, p.ID, publicURL.JoinPath("mcp").String(), mode, in.ID).Scan(&grantID); err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO oauth_tokens (workspace_id, token_hash, grant_id, kind, expires_at) VALUES ($3, $1, $2, 'access', now() + interval '1 hour')`, hash, grantID, in.ID)
	return grantID, token
}

func (w *world) start(by auth.Principal, prompt string) string {
	w.t.Helper()
	started, err := w.runs.Start(w.t.Context(), by, revisions.StartRequest{Prompt: &prompt})
	if err != nil {
		w.t.Fatal(err)
	}
	return started.ID.String()
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

type session struct {
	t *testing.T
	c *mcpclient.Client
}

func (w *world) connect(token string, init func(*mcplib.InitializeRequest), headers ...string) *session {
	w.t.Helper()
	h := map[string]string{"Authorization": "Bearer " + token}
	for i := 0; i+1 < len(headers); i += 2 {
		h[headers[i]] = headers[i+1]
	}
	c, err := mcpclient.NewStreamableHttpClient(w.srv.URL+"/mcp", transport.WithHTTPHeaders(h))
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = c.Close() })
	if err := c.Start(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
	req := mcplib.InitializeRequest{}
	req.Params.ProtocolVersion = mcplib.LATEST_PROTOCOL_VERSION
	req.Params.ClientInfo = mcplib.Implementation{Name: "Test Client", Version: "1"}
	if init != nil {
		init(&req)
	}
	if _, err := c.Initialize(w.t.Context(), req); err != nil {
		w.t.Fatalf("initialize: %v", err)
	}
	return &session{t: w.t, c: c}
}

func (s *session) names() map[string]mcplib.Tool {
	s.t.Helper()
	listed, err := s.c.ListTools(s.t.Context(), mcplib.ListToolsRequest{})
	if err != nil {
		s.t.Fatal(err)
	}
	out := map[string]mcplib.Tool{}
	for _, tool := range listed.Tools {
		out[tool.Name] = tool
	}
	return out
}

func (s *session) call(name string, args any, meta map[string]any) *mcplib.CallToolResult {
	s.t.Helper()
	req := mcplib.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	if meta != nil {
		req.Params.Meta = mcplib.NewMetaFromMap(meta)
	}
	res, err := s.c.CallTool(s.t.Context(), req)
	if err != nil {
		s.t.Fatalf("%s: %v", name, err)
	}
	return res
}

func body(t *testing.T, res *mcplib.CallToolResult) map[string]any {
	t.Helper()
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content %s: %v", raw, err)
	}
	return out
}

func text(res *mcplib.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(mcplib.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

type raw struct {
	method string
	header string
	body   string
	remote string
	origin string
	ctx    context.Context
	extra  http.Header
}

type reply struct {
	StatusCode int
	Header     http.Header
	body       []byte
}

func (w *world) raw(r raw) reply {
	w.t.Helper()
	ctx := r.ctx
	if ctx == nil {
		ctx = w.t.Context()
	}
	req := httptest.NewRequestWithContext(ctx, cmpOr(r.method, http.MethodPost), "/mcp", strings.NewReader(r.body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if r.header != "" {
		req.Header.Set("Authorization", r.header)
	}
	if r.origin != "" {
		req.Header.Set("Origin", r.origin)
	}
	for k, v := range r.extra {
		req.Header[k] = v
	}
	if r.remote != "" {
		req.RemoteAddr = r.remote
	}
	rec := httptest.NewRecorder()
	w.engine.ServeHTTP(rec, req)
	return reply{StatusCode: rec.Code, Header: rec.Header(), body: rec.Body.Bytes()}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func readAll(t *testing.T, res reply) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(res.body, &out); err != nil {
		t.Fatalf("body %q: %v", res.body, err)
	}
	return out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}
