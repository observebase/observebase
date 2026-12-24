package mcpauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/api/apitest"
	"github.com/observebase/observebase/internal/audit/audittest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

const (
	publicURL   = "http://observebase.test"
	resourceURL = "http://observebase.test/mcp"
	callback    = "http://127.0.0.1:43110/callback"
	verifier    = "a-verifier-long-enough-for-pkce-0123456789.abc~_"
	state       = "st-7f3a"
	clientName  = "Probe Agent 7"
)

func challengeOf(v string) string {
	sum := sha256.Sum256([]byte(v))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func sha(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

type env struct {
	t      *testing.T
	d      *dbtest.Database
	srv    *Server
	engine *gin.Engine
	users  map[string]auth.Principal
	logs   *logtest.Capture
	flush  func()
	audit  gin.HandlerFunc
}

const workspaceHeader = "X-Workspace"

func newEnv(t *testing.T) *env { return newEnvAt(t, publicURL) }

func newEnvAt(t *testing.T, public string) *env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	u, err := url.Parse(public)
	if err != nil {
		t.Fatal(err)
	}
	users, err := auth.New(auth.Config{PublicURL: u, IssuerURL: "https://idp.invalid"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	mw, flush := audittest.Middleware(t, d)
	e := &env{t: t, d: d, users: map[string]auth.Principal{}, logs: logs, flush: flush, audit: mw}
	e.route(New(Config{PublicURL: u, Logger: logger, Served: workspace.NewServed(workspace.Default())}, d.DB, users))
	return e
}

func (e *env) route(srv *Server) {
	e.srv, e.engine = srv, gin.New()
	e.engine.Use(e.audit)
	for _, path := range e.srv.Paths() {
		e.engine.Any(path, gin.WrapH(e.srv))
	}
	api := e.engine.Group("/api/v1", func(c *gin.Context) {
		ctx := c.Request.Context()
		if slug := c.GetHeader(workspaceHeader); slug != "" {
			w, ok := e.srv.served.BySlug(slug)
			if !ok {
				w = workspace.Nowhere()
			}
			ctx = workspace.WithNamed(ctx, workspace.Name{Slug: slug, Workspace: w})
		}
		if p, ok := e.users[c.GetHeader("X-As")]; ok {
			ctx = auth.WithPrincipal(ctx, p)
		}
		c.Request = c.Request.WithContext(ctx)
	})
	e.srv.Register(auth.NewRoutes(api))
}

func (e *env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	var id string
	err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(),
		`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('t', $1, lower($1) || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id::text FROM u`,
		name, string(role)).Scan(&id)
	if err != nil {
		e.t.Fatal(err)
	}
	p := auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Email: strings.ToLower(name) + "@example.com", Role: role}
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

func (e *env) serve(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, r)
	return rec
}

func (e *env) post(path, contentType, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(e.t.Context(), http.MethodPost, path, strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	return e.serve(r)
}

func (e *env) form(path string, values url.Values) *httptest.ResponseRecorder {
	return e.post(path, "application/x-www-form-urlencoded", values.Encode())
}

func (e *env) api(as, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.apiIn("", as, method, path, body, cookies...)
}

func (e *env) apiIn(slug, as, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequestWithContext(e.t.Context(), method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if slug != "" {
		r.Header.Set(workspaceHeader, slug)
	}
	r.Header.Set("X-As", as)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	rec := e.serve(r)
	checkContract(e.t, r, body, rec)
	return rec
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

func recent(t *testing.T, raw any) {
	t.Helper()
	s, _ := raw.(string)
	at, err := time.Parse(time.RFC3339, s)
	if err != nil || !strings.HasSuffix(s, "Z") {
		t.Fatalf("time %v is not RFC 3339 UTC", raw)
	}
	if d := time.Until(at); d < -time.Hour || d > 91*24*time.Hour {
		t.Errorf("time %s is far from now", s)
	}
}

func (e *env) register(name string, redirects ...string) string {
	e.t.Helper()
	body, err := json.Marshal(map[string]any{"client_name": name, "redirect_uris": redirects})
	if err != nil {
		e.t.Fatal(err)
	}
	got := decode[map[string]any](e.t, e.post("/oauth/register", "application/json", string(body)), http.StatusCreated)
	return got["client_id"].(string)
}

func authorizeQuery(clientID string) url.Values {
	return url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {callback}, "state": {state},
		"code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}, "resource": {resourceURL},
	}
}

func (e *env) authorize(q url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(e.t.Context(), http.MethodGet, "/oauth/authorize?"+q.Encode(), nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	return e.serve(r)
}

func browserCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if strings.HasSuffix(c.Name, "observebase_connect") {
			return c
		}
	}
	t.Fatalf("no browser cookie in %v", rec.Header())
	return nil
}

func (e *env) pending(clientID string, cookies ...*http.Cookie) (string, *http.Cookie) {
	e.t.Helper()
	rec := e.authorize(authorizeQuery(clientID), cookies...)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/connect/") {
		e.t.Fatalf("authorize answered %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	return strings.TrimPrefix(rec.Header().Get("Location"), "/connect/"), browserCookie(e.t, rec)
}

func redirected(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func (e *env) approve(as, id string, cookie *http.Cookie) string {
	e.t.Helper()
	got := decode[redirectJSON](e.t, e.api(as, http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie), http.StatusOK)
	return redirected(e.t, got.RedirectTo).Get("code")
}

func exchangeForm(clientID, code string) url.Values {
	return url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "redirect_uri": {callback}, "code_verifier": {verifier}, "resource": {resourceURL}}
}

func refreshForm(clientID, token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {clientID}}
}

type connection struct {
	clientID string
	code     string
	tokens   tokenResponse
	grantID  string
}

func (e *env) connectClient(as, clientID string) connection {
	e.t.Helper()
	id, cookie := e.pending(clientID)
	code := e.approve(as, id, cookie)
	tokens := decode[tokenResponse](e.t, e.form("/oauth/token", exchangeForm(clientID, code)), http.StatusOK)
	grant := e.scalar(`SELECT grant_id::text FROM oauth_tokens WHERE token_hash = $1`, sha(tokens.AccessToken))
	return connection{clientID: clientID, code: code, tokens: tokens, grantID: grant}
}

func (e *env) connect(as string) connection {
	return e.connectClient(as, e.register(clientName, callback))
}

func (e *env) bearer(token string) (Access, bool) {
	e.t.Helper()
	access, ok, err := e.srv.Authenticate(e.t.Context(), "Bearer "+token)
	if err != nil {
		e.t.Fatal(err)
	}
	return access, ok
}

func (e *env) activity(grantID string) string {
	return e.scalar(`SELECT coalesce(string_agg(type || ':' || coalesce(data->>'reason', '') || ':' || actor_name, ' ' ORDER BY seq), '') FROM activity WHERE target_id = $1`, grantID)
}
