package datasourceadmin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasourceadmin"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

const (
	sealedA = "tok-XQZ-0001"
	sealedB = "pw-XQZ-0002"
	sealedC = "hdr-XQZ-0003"
)

var (
	admin  = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000001", Name: "Ada", Email: "ada@example.com", Role: auth.RoleAdmin}
	editor = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000002", Name: "Ed", Email: "ed@example.com", Role: auth.RoleEditor}
	viewer = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000003", Email: "vi@example.com", Role: auth.RoleViewer}
	robot  = auth.Principal{Kind: auth.KindServiceAccount, ID: "0190a0a0-0000-7000-8000-000000000004", Name: "ci", Role: auth.RoleAdmin}
)

type slots struct {
	mu    sync.Mutex
	total map[string]int
}

func (s *slots) SetTotal(_ context.Context, uid string, total int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total[uid] = total
}

func (s *slots) get(uid string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.total[uid]
	return n, ok
}

type prom struct {
	*httptest.Server
	mu      sync.Mutex
	status  int
	headers []http.Header
}

func newProm(t *testing.T) *prom {
	t.Helper()
	p := &prom{status: http.StatusOK}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.headers = append(p.headers, r.Header.Clone())
		status := p.status
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusOK {
			_, _ = w.Write([]byte(`{"status":"error","errorType":"internal","error":"boom ` + sealedA + `"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[1,"1"]}}`))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *prom) seen() []http.Header {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.headers
}

type env struct {
	db       *dbtest.Database
	svc      *datasourceadmin.Service
	registry *datasource.Registry
	slots    *slots
	domains  *allowlist.Store
	router   *gin.Engine
	logs     *logtest.Capture
}

type options struct {
	key       sealed.Key
	lock      allowlist.Lock
	instances []datasource.Instance
	served    []workspace.Workspace
	settings  datasourceadmin.Settings
	private   egress.PrivateTargets
}

func newEnv(t *testing.T, o options) *env {
	t.Helper()
	return newEnvOn(t, dbtest.New(t), o)
}

func newEnvOn(t *testing.T, d *dbtest.Database, o options) *env {
	t.Helper()
	for _, p := range []auth.Principal{admin, editor, viewer} {
		d.Exec(t, `WITH u AS (INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1::uuid, 'iss', $1::text, $2, $3) RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $4 FROM u`, p.ID, p.Email, p.Name, string(p.Role))
	}
	if o.key == nil {
		o.key = sealed.Key(bytes.Repeat([]byte{7}, 32))
	}
	if o.served == nil {
		o.served = []workspace.Workspace{workspace.Default()}
	}
	logger, logs := logtest.New()
	reg, err := datasource.NewRegistry(logger, o.instances...)
	if err != nil {
		t.Fatal(err)
	}
	s := &slots{total: map[string]int{}}
	store := allowlist.New(d.DB, o.lock, logger)
	svc := datasourceadmin.New(datasourceadmin.Deps{DB: d.DB, Registry: reg, Slots: s, Key: o.key, Domains: store, OutboundLocked: o.lock.Locked, Access: folders.NewAccess(d.DB), Served: workspace.NewServed(o.served...), Settings: o.settings, Private: o.private, Logger: logger})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		var p auth.Principal
		if err := json.Unmarshal([]byte(c.GetHeader("X-Principal")), &p); err == nil {
			ctx := datasource.WithAccess(auth.WithPrincipal(c.Request.Context(), p), datasource.Access{By: p})
			c.Request = c.Request.WithContext(ctx)
		}
	})
	datasourceadmin.NewHandler(svc, logger).Register(auth.NewRoutes(g))
	return &env{db: d, svc: svc, registry: reg, slots: s, domains: store, router: r, logs: logs}
}

func (e *env) do(t *testing.T, p auth.Principal, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		var err error
		if raw, err = json.Marshal(b); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1"+target, bytes.NewReader(raw))
	who, _ := json.Marshal(p)
	req.Header.Set("X-Principal", string(who))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "XQZ") {
		t.Errorf("%s %s answered a credential: %s", method, target, rec.Body)
	}
	return rec
}

func (e *env) noSecretsStored(t *testing.T) {
	t.Helper()
	if strings.Contains(e.logs.String(), "XQZ") {
		t.Errorf("a credential was logged: %s", e.logs.String())
	}
	var leaked int
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `
		SELECT (SELECT count(*) FROM activity WHERE data::text LIKE '%XQZ%')
		     + (SELECT count(*) FROM datasources WHERE config::text LIKE '%XQZ%' OR position('XQZ'::bytea in coalesce(secrets, ''::bytea)) > 0)
		     + (SELECT count(*) FROM audit_events WHERE data::text LIKE '%XQZ%')`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Errorf("%d rows hold a credential in plain text", leaked)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %d %q: %v", rec.Code, rec.Body, err)
	}
	return v
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) map[string]any {
	t.Helper()
	got := decode[map[string]any](t, rec)
	if rec.Code != status || got["code"] != code || (message != "" && got["error"] != message) {
		t.Errorf("got %d %v, want %d %s %q", rec.Code, got, status, code, message)
	}
	return got
}

func (e *env) activity(t *testing.T) []string {
	t.Helper()
	rows, err := e.db.SQLDB(t).QueryContext(t.Context(), `SELECT type || ' ' || data::text FROM activity ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func promBody(uid, address string) map[string]any {
	return map[string]any{"uid": uid, "type": "prometheus", "address": address, "name": "Metrics " + uid}
}

type recordBody struct {
	UID        string   `json:"uid"`
	Type       string   `json:"type"`
	Name       string   `json:"name"`
	Audience   string   `json:"audience"`
	Address    string   `json:"address"`
	Username   string   `json:"username"`
	Source     string   `json:"source"`
	SecretsSet []string `json:"secrets_set"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
}

func admins(ctx context.Context) context.Context {
	return datasource.WithAccess(ctx, datasource.Access{By: admin})
}

func TestAnAdminAddsADatasourceWhoseCredentialsAreSealedAndNeverShown(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	p := newProm(t)
	body := promBody("metrics", p.URL)
	body["username"] = "reader"
	body["secrets"] = map[string]any{"password": sealedB, "headers": map[string]string{"X-Scope": sealedC}}
	body["limits"] = map[string]any{"timeout": "5s", "max_concurrent_queries": 4}
	rec := e.do(t, admin, http.MethodPost, "/datasources", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	got := decode[recordBody](t, rec)
	if got.UID != "metrics" || got.Source != "app" || got.Audience != "everyone" || got.Username != "reader" || !reflect.DeepEqual(got.SecretsSet, []string{"password", "header:X-Scope"}) || got.CreatedAt == "" {
		t.Errorf("record = %+v", got)
	}
	read := e.do(t, admin, http.MethodGet, "/datasources/metrics/config", nil)
	if read.Code != http.StatusOK || decode[recordBody](t, read).Address != p.URL {
		t.Errorf("config = %d %s", read.Code, read.Body)
	}
	in, err := e.registry.For(admins(t.Context()), "metrics")
	if err != nil || in.Source != datasource.SourceApp || in.Name != "Metrics metrics" {
		t.Fatalf("registry = %+v, %v", in, err)
	}
	if n, _ := e.slots.get("metrics"); n != 4 {
		t.Errorf("slots = %d", n)
	}
	if err := in.Datasource.CheckHealth(t.Context()); err != nil {
		t.Fatalf("health = %v", err)
	}
	h := p.seen()[0]
	if h.Get("X-Scope") != sealedC || !strings.HasPrefix(h.Get("Authorization"), "Basic ") {
		t.Errorf("the stored credentials did not reach the datasource: %v", h)
	}
	if got := e.activity(t); len(got) != 1 || !strings.HasPrefix(got[0], `datasource.created {"uid": "metrics", "host": "127.0.0.1:`) {
		t.Errorf("activity = %q", got)
	}
	e.noSecretsStored(t)
}

func TestOnlyAnAdminManagesDatasources(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	for _, c := range []struct{ method, target string }{
		{http.MethodPost, "/datasources"},
		{http.MethodPost, "/datasources/test"},
		{http.MethodGet, "/datasources/x/config"},
		{http.MethodPatch, "/datasources/x"},
		{http.MethodDelete, "/datasources/x"},
		{http.MethodGet, "/datasources/x/access-requests"},
	} {
		wantError(t, e.do(t, editor, c.method, c.target, "{}"), http.StatusForbidden, "forbidden_role", "")
	}
}

func TestADefinitionIsCheckedBeforeAnythingIsStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{instances: []datasource.Instance{{UID: "file", Datasource: datasource.NewUnavailable("loki", datasource.Errorf(datasource.ErrUnavailable, "x")), GrafanaUIDs: []string{"graf-1"}}}})
	cases := []struct {
		name  string
		body  map[string]any
		field string
	}{
		{"no address", promBody("a", ""), "address"},
		{"ftp", promBody("a", "ftp://example.com"), "address"},
		{"login", promBody("a", "http://u:p@example.com"), "address"},
		{"metadata", promBody("a", "http://169.254.169.254"), "address"},
		{"multicast", map[string]any{"uid": "a", "type": "clickhouse", "address": "[ff02::1]:9000"}, "address"},
		{"clickhouse port", map[string]any{"uid": "a", "type": "clickhouse", "address": "db.example.com"}, "address"},
		{"timeout", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"limits": map[string]any{"timeout": "soon"}}), "limits.timeout"},
		{"scrape", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"scrape_interval": "x"}), "scrape_interval"},
		{"name", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"name": strings.Repeat("n", 101)}), "name"},
		{"audience", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"audience": "friends"}), "audience"},
		{"alias", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"grafana_uids": []string{"graf-1"}}), "grafana_uids[0]"},
		{"alias of uid", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"grafana_uids": []string{"file"}}), "grafana_uids[0]"},
		{"secret", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"secrets": map[string]any{"bearer_token": "a\nb"}}), "secrets.bearer_token"},
		{"header", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"secrets": map[string]any{"headers": map[string]string{"": "v"}}}), "secrets.headers"},
		{"big", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"secrets": map[string]any{"password": strings.Repeat("p", 4097)}}), "secrets.password"},
	}
	for _, c := range cases {
		got := wantError(t, e.do(t, admin, http.MethodPost, "/datasources", c.body), http.StatusUnprocessableEntity, "invalid_datasource", "")
		fields, _ := got["fields"].([]any)
		found := false
		for _, f := range fields {
			found = found || f.(map[string]any)["field"] == c.field
		}
		if !found {
			t.Errorf("%s: fields = %v, want %s", c.name, fields, c.field)
		}
	}
	many := map[string]string{}
	for i := range 21 {
		many[strings.Repeat("h", i+1)] = "v"
	}
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"secrets": map[string]any{"headers": many}})), http.StatusUnprocessableEntity, "invalid_datasource", "secrets.headers: at most 20 headers")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", `{"uid":"a","bogus":1}`), http.StatusBadRequest, "invalid_request", "")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("file", "http://10.0.0.1:9090")), http.StatusConflict, "uid_taken", "a datasource with this uid already exists")
	if got := e.activity(t); got != nil {
		t.Errorf("activity = %q", got)
	}
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func TestCredentialsNeedASecretKeyAndTheUIDMustBeFree(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{key: sealed.Key{}})
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", merge(promBody("a", "http://10.0.0.1:9090"), map[string]any{"secrets": map[string]any{"bearer_token": sealedA}})), http.StatusConflict, "secret_key_missing", "OBSERVEBASE_SECRET_KEY must be set to store credentials")
	if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "http://10.0.0.1:9090")); rec.Code != http.StatusCreated {
		t.Fatalf("create without credentials = %d %s", rec.Code, rec.Body)
	}
	e.registry.Remove(t.Context(), "a")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "http://10.0.0.1:9090")), http.StatusConflict, "uid_taken", "")
	e.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, workspace_id) SELECT 'd' || g, 'prometheus', 'd', '{"address":"http://10.0.0.1"}', '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 99) g`)
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("b", "http://10.0.0.1:9090")), http.StatusUnprocessableEntity, "too_many_datasources", "at most 100 datasources can be added in the app")
}

func TestADomainAddressIsAllowedOutboundInTheSameSave(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "https://prom.example.com")); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	allowed, err := e.domains.Allowed(t.Context())
	if err != nil || !allowed.Allows("prom.example.com") {
		t.Errorf("allowed = %v, %v", allowed, err)
	}
	e.logs.Find(t, "allowed an outbound domain")
	rec := e.do(t, admin, http.MethodPatch, "/datasources/a", `{"address":"https://other.example.com"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("move = %d %s", rec.Code, rec.Body)
	}
	allowed, _ = e.domains.Allowed(t.Context())
	if allowed.Allows("prom.example.com") || !allowed.Allows("other.example.com") {
		t.Errorf("the old host was not released: %v", allowed)
	}
	if rec := e.do(t, admin, http.MethodDelete, "/datasources/a", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if allowed, _ = e.domains.Allowed(t.Context()); len(allowed) != 0 {
		t.Errorf("delete kept the domain: %v", allowed)
	}
	e.db.Exec(t, `INSERT INTO outbound_domains (domain, created_by_name, workspace_id) SELECT 'd' || g || '.example.net', 'x', '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 100) g`)
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("b", "https://new.example.com")), http.StatusUnprocessableEntity, "too_many_domains", "at most 100 outbound domains can be allowed")
}

func TestAConfiguredAllowlistRefusesAddressesOffIt(t *testing.T) {
	t.Parallel()
	listed, _ := domains.ParsePattern("ok.example.com")
	e := newEnv(t, options{lock: allowlist.Lock{Locked: true, Domains: domains.List{listed}}})
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "https://no.example.com")), http.StatusForbidden, "outbound_domain_not_allowed", "no.example.com is not on the outbound allowlist.")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "http://10.0.0.1:9090")), http.StatusForbidden, "outbound_domain_not_allowed", datasourceadmin.ErrAddressRefused.Error())
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources/test", promBody("a", "https://no.example.com")), http.StatusForbidden, "outbound_domain_not_allowed", "no.example.com is not on the outbound allowlist.")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources/test", promBody("a", "http://10.0.0.1:9090")), http.StatusForbidden, "outbound_domain_not_allowed", "")
	if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "https://ok.example.com")); rec.Code != http.StatusCreated {
		t.Errorf("listed = %d %s", rec.Code, rec.Body)
	}
}

func TestChangingADatasourceKeepsOrReplacesItsCredentials(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	p := newProm(t)
	create := merge(promBody("m", p.URL), map[string]any{"secrets": map[string]any{"bearer_token": sealedA, "headers": map[string]string{"X-A": sealedC}}})
	if rec := e.do(t, admin, http.MethodPost, "/datasources", create); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	rec := e.do(t, admin, http.MethodPatch, "/datasources/m", `{"name":"Renamed"}`)
	got := decode[recordBody](t, rec)
	if rec.Code != http.StatusOK || got.Name != "Renamed" || !reflect.DeepEqual(got.SecretsSet, []string{"bearer_token", "header:X-A"}) {
		t.Errorf("rename = %d %+v", rec.Code, got)
	}
	in, _ := e.registry.For(admins(t.Context()), "m")
	if err := in.Datasource.CheckHealth(t.Context()); err != nil || p.seen()[0].Get("Authorization") != "Bearer "+sealedA {
		t.Errorf("a rename dropped the stored token: %v %v", err, p.seen())
	}

	moved := newProm(t)
	wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/m", `{"address":"`+moved.URL+`"}`), http.StatusUnprocessableEntity, "secret_required", datasourceadmin.ErrSecretRequired.Error())
	rec = e.do(t, admin, http.MethodPatch, "/datasources/m", `{"address":"`+moved.URL+`","clear_secrets":["bearer_token","header:X-A"]}`)
	if got := decode[recordBody](t, rec); rec.Code != http.StatusOK || len(got.SecretsSet) != 0 {
		t.Errorf("move and clear = %d %+v", rec.Code, got)
	}
	rec = e.do(t, admin, http.MethodPatch, "/datasources/m", `{"secrets":{"api_key":"k"},"clear_secrets":["nope"]}`)
	wantError(t, rec, http.StatusUnprocessableEntity, "invalid_datasource", `clear_secrets: "nope" is not a credential name: use password, bearer_token, api_key or header:<name>`)
	wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/m", `{"type":"loki"}`), http.StatusUnprocessableEntity, "invalid_datasource", datasourceadmin.ErrIdentityChanged.Error())
	wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/m", `{"audience":"friends"}`), http.StatusUnprocessableEntity, "invalid_datasource", "audience: must be everyone or admins")
	wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/nope", `{}`), http.StatusNotFound, "not_found", "datasource not found")
	if rec := e.do(t, admin, http.MethodPatch, "/datasources/m", `{}`); rec.Code != http.StatusOK {
		t.Errorf("no change = %d", rec.Code)
	}
	var kinds []string
	for _, a := range e.activity(t) {
		kinds = append(kinds, strings.Fields(a)[0])
	}
	if want := []string{"datasource.created", "datasource.updated", "datasource.updated"}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("activity = %q", e.activity(t))
	}
	e.noSecretsStored(t)
}

func TestServerOwnedDatasourcesAreReadOnly(t *testing.T) {
	t.Parallel()
	unavailable := datasource.NewUnavailable("prometheus", datasource.Errorf(datasource.ErrUnavailable, "x"))
	e := newEnv(t, options{instances: []datasource.Instance{{UID: "file", Datasource: unavailable}}})
	if err := e.registry.AddBuiltIn(datasource.Instance{UID: "audit", Datasource: unavailable}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ uid, message string }{{"file", datasourceadmin.ErrReadOnly.Error()}, {"audit", datasourceadmin.ErrBuiltIn.Error()}} {
		wantError(t, e.do(t, admin, http.MethodGet, "/datasources/"+c.uid+"/config", nil), http.StatusConflict, "datasource_read_only", c.message)
		wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/"+c.uid, `{}`), http.StatusConflict, "datasource_read_only", c.message)
		wantError(t, e.do(t, admin, http.MethodDelete, "/datasources/"+c.uid, nil), http.StatusConflict, "datasource_read_only", c.message)
	}
	wantError(t, e.do(t, admin, http.MethodDelete, "/datasources/nope", nil), http.StatusNotFound, "not_found", "datasource not found")
}

func (e *env) dashboardUsing(t *testing.T, uid, folderSQL string) string {
	t.Helper()
	var id string
	err := e.db.SQLDB(t).QueryRowContext(t.Context(), `
		WITH d AS (
			INSERT INTO dashboards (workspace_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via, folder_id)
			VALUES ('00000000-0000-0000-0000-000000000001', 'Uses '||$1, 1, 'user', $2, 'Ada', 'direct', `+folderSQL+`) RETURNING id
		)
		INSERT INTO dashboard_versions (workspace_id, dashboard_id, version, spec, summary, author_kind, author_id, author_name)
		SELECT '00000000-0000-0000-0000-000000000001', id, 1, jsonb_build_object('specVersion','0','title','Uses','panels',jsonb_build_array(jsonb_build_object('id','p','type','stat','title','t','datasource',$1::text,'gridPos',jsonb_build_object('x',0,'y',0,'w',6,'h',4),'queries',jsonb_build_array(jsonb_build_object('query','up'))))), 'v1', 'user', $2, 'Ada'
		FROM d RETURNING dashboard_id::text`, uid, admin.ID).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestADatasourceInUseIsNeitherRemovedNorHiddenFromItsReaders(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody("m", "http://10.0.0.1:9090")); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	id := e.dashboardUsing(t, "m", "general_folder_id()")
	got := wantError(t, e.do(t, admin, http.MethodDelete, "/datasources/m", nil), http.StatusConflict, "datasource_in_use", "This datasource is used by dashboards or saved searches; change them to another datasource first.")
	if used := got["used_by"].([]any); len(used) != 1 || used[0].(map[string]any)["id"] != id || used[0].(map[string]any)["kind"] != "dashboard" || got["hidden"] != 0.0 {
		t.Errorf("in use = %v", got)
	}
	got = wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/m", `{"audience":"admins"}`), http.StatusConflict, folders.CodeRestrictedContent, "")
	if got["datasource"] != "m" || len(got["items"].([]any)) != 1 {
		t.Errorf("restricted = %v", got)
	}
	e.db.Exec(t, `UPDATE dashboards SET folder_id = (SELECT id FROM folders WHERE personal AND owner_id = $1) WHERE id = $2`, editor.ID, id)
	got = wantError(t, e.do(t, admin, http.MethodDelete, "/datasources/m", nil), http.StatusConflict, "datasource_in_use", "")
	if got["hidden"] != 1.0 || len(got["used_by"].([]any)) != 0 {
		t.Errorf("a personal dashboard = %v", got)
	}
	e.db.Exec(t, `DELETE FROM dashboards`)
	if rec := e.do(t, admin, http.MethodDelete, "/datasources/m", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, err := e.registry.For(admins(t.Context()), "m"); err == nil {
		t.Error("the deleted datasource is still served")
	}
	if n, ok := e.slots.get("m"); !ok || n != 0 {
		t.Errorf("slots = %d, %v", n, ok)
	}
	if got := e.activity(t); len(got) != 2 || !strings.HasPrefix(got[1], "datasource.deleted") {
		t.Errorf("activity = %q", got)
	}
}

func TestTestingADefinitionProbesItWithoutStoringIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	p := newProm(t)
	body := merge(promBody("new", p.URL), map[string]any{"secrets": map[string]any{"bearer_token": sealedA}})
	rec := e.do(t, admin, http.MethodPost, "/datasources/test", body)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"healthy":true}` {
		t.Errorf("test = %d %s", rec.Code, rec.Body)
	}
	if h := p.seen(); len(h) != 1 || h[0].Get("Authorization") != "Bearer "+sealedA {
		t.Errorf("headers = %v", h)
	}
	p.mu.Lock()
	p.status = http.StatusInternalServerError
	p.mu.Unlock()
	rec = e.do(t, admin, http.MethodPost, "/datasources/test", body)
	got := decode[map[string]any](t, rec)
	if rec.Code != http.StatusOK || got["healthy"] != false || got["message"] == "" || got["failure_kind"] == "" {
		t.Errorf("unhealthy = %d %v", rec.Code, got)
	}

	if rec := e.do(t, admin, http.MethodPost, "/datasources", body); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	p.mu.Lock()
	p.status = http.StatusOK
	p.mu.Unlock()
	rec = e.do(t, admin, http.MethodPost, "/datasources/test?base=new", `{"name":"Probe"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"healthy":true}` {
		t.Errorf("test of a stored datasource = %d %s", rec.Code, rec.Body)
	}
	if h := p.seen(); h[len(h)-1].Get("Authorization") != "Bearer "+sealedA {
		t.Errorf("the stored token was not used: %v", h[len(h)-1])
	}
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources/test?base=nope", `{}`), http.StatusNotFound, "not_found", "")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources/test?base=", `{}`), http.StatusBadRequest, "invalid_request", "")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources/test", promBody("x", "")), http.StatusUnprocessableEntity, "invalid_datasource", "")
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources/test", `{"secrets":{"headers":{"":"x"}},"uid":"x","type":"prometheus","address":"http://10.0.0.1"}`), http.StatusUnprocessableEntity, "invalid_datasource", "")
	if got := e.activity(t); len(got) != 1 {
		t.Errorf("a test wrote activity: %q", got)
	}
	e.noSecretsStored(t)
}

func TestStoredRowsAreLoadedAndAFaultyRowIsServedAsUnavailable(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	ctx := workspace.With(t.Context(), workspace.Default())
	if rec := e.do(t, admin, http.MethodPost, "/datasources", merge(promBody("sealed", "http://10.0.0.1:9090"), map[string]any{"secrets": map[string]any{"bearer_token": sealedA}})); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	e.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, workspace_id) VALUES
		('notjson', 'prometheus', 'a', '{"address":5}', '00000000-0000-0000-0000-000000000001'),
		('invalid', 'prometheus', 'b', '{"uid":"invalid","type":"prometheus","address":"http://10.0.0.1","limits":{"max_rows":-1}}', '00000000-0000-0000-0000-000000000001'),
		('blocked', 'loki', 'c', '{"uid":"blocked","type":"loki","address":"https://blocked.example.com"}', '00000000-0000-0000-0000-000000000001'),
		('fine', 'loki', 'd', '{"uid":"fine","type":"loki","address":"http://10.0.0.2:3100","limits":{"max_concurrent_queries":3}}', '00000000-0000-0000-0000-000000000001')`)
	e.db.Exec(t, `UPDATE datasources SET secrets = '\x00'::bytea || secrets, updated_at = clock_timestamp() WHERE uid = 'sealed'`)
	if err := e.svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"notjson": "datasource_definition_not_json", "invalid": "datasource_definition_invalid", "sealed": "datasource_credentials_unreadable"}
	for _, r := range e.logs.Records(t) {
		if r["msg"] == "stored datasource cannot be used" {
			if code := want[r["uid"].(string)]; code != r["error_code"] {
				t.Errorf("%v logged %v", r["uid"], r["error_code"])
			}
			delete(want, r["uid"].(string))
		}
	}
	if len(want) != 0 {
		t.Errorf("not logged: %v", want)
	}
	for uid, kind := range map[string]error{"notjson": datasource.ErrNotLoadable, "invalid": datasource.ErrNotLoadable, "sealed": datasource.ErrUnreadable, "blocked": datasource.ErrOutboundBlocked} {
		in, err := e.registry.For(admins(ctx), uid)
		if err != nil {
			t.Fatalf("%s: %v", uid, err)
		}
		if err := in.Datasource.CheckHealth(ctx); !errors.Is(err, kind) {
			t.Errorf("%s health = %v", uid, err)
		}
	}
	if n, _ := e.slots.get("fine"); n != 3 {
		t.Errorf("fine slots = %d", n)
	}
	e.db.Exec(t, `DELETE FROM datasources WHERE uid = 'fine'`)
	if err := e.svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.registry.For(admins(ctx), "fine"); err == nil {
		t.Error("a deleted row is still served")
	}
	runCtx, cancel := context.WithCancel(ctx)
	cancel()
	e.svc.Run(runCtx)

	wantError(t, e.do(t, admin, http.MethodGet, "/datasources/notjson/config", nil), http.StatusInternalServerError, "internal", "internal error")
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "read datasource"), "internal")
	e.noSecretsStored(t)
}

func TestEveryServedWorkspaceHasItsOwnStoredDatasourcesLoaded(t *testing.T) {
	t.Parallel()
	other := workspace.Workspace{ID: uuid.New()}
	unserved := workspace.Workspace{ID: uuid.New()}
	e := newEnv(t, options{served: []workspace.Workspace{workspace.Default(), other}})
	e.db.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'other', 'Other'), ($2, 'unserved', 'Unserved')`, other.ID, unserved.ID)
	const config = `{"address":"http://10.0.0.2:3100","limits":{"max_concurrent_queries":3}}`
	e.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, workspace_id) VALUES ('shared', 'loki', 'd', $1, $2), ('mine', 'loki', 'd', $1, $2), ('shared', 'loki', 'd', $1, $3), ('theirs', 'loki', 'd', $1, $3), ('lost', 'loki', 'd', $1, $4)`, config, workspace.DefaultID, other.ID, unserved.ID)
	if err := e.svc.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	loaded := func(w workspace.Workspace, uid string) bool {
		_, err := e.registry.For(admins(workspace.With(t.Context(), w)), uid)
		return err == nil
	}
	for _, c := range []struct {
		w    workspace.Workspace
		uid  string
		want bool
	}{
		{workspace.Default(), "shared", true}, {workspace.Default(), "mine", true}, {workspace.Default(), "theirs", false},
		{other, "shared", true}, {other, "theirs", true}, {other, "mine", false},
		{unserved, "shared", false}, {unserved, "lost", false},
	} {
		if got := loaded(c.w, c.uid); got != c.want {
			t.Errorf("workspace %s has %q loaded = %v, want %v", c.w.ID, c.uid, got, c.want)
		}
	}
}

func TestAStoredRowCannotShadowAServerDatasource(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{instances: []datasource.Instance{{UID: "file", Datasource: datasource.NewUnavailable("loki", datasource.Errorf(datasource.ErrUnavailable, "x"))}}})
	e.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, workspace_id) VALUES ('file', 'loki', 'shadow', '{"address":"http://10.0.0.2:3100"}', '00000000-0000-0000-0000-000000000001')`)
	if err := e.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.logs.Find(t, "stored datasource not loaded"); got["error_code"] != "datasource_server_owned" {
		t.Errorf("log = %v", got)
	}
	in, _ := e.registry.For(admins(t.Context()), "file")
	if in.Source != datasource.SourceFile {
		t.Errorf("source = %s", in.Source)
	}
	logged := len(e.logs.Records(t))
	if err := e.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.logs.Records(t)); n != logged {
		t.Errorf("an unchanged row was loaded again: %d records", n)
	}
}

func TestReconcileReportsAnUnreadableTable(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	e.db.Close()
	if err := e.svc.Reconcile(context.Background()); err == nil {
		t.Error("reconcile on a closed pool")
	}
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("a", "http://10.0.0.1:9090")), http.StatusInternalServerError, "internal", "internal error")
}

type flakyKey struct {
	sealed.Key
	failing *atomic.Bool
}

func (k flakyKey) Open(ctx context.Context, purpose string, id pgtype.UUID, data []byte) ([]byte, error) {
	if k.failing.Load() {
		return nil, fmt.Errorf("%w: connection reset", sealed.ErrKeyLookup)
	}
	return k.Key.Open(ctx, purpose, id, data)
}

func TestAFailedKeyLookupIsNotRememberedAsUnreadableCredentials(t *testing.T) {
	t.Parallel()
	failing := &atomic.Bool{}
	e := newEnv(t, options{key: nil})
	p := newProm(t)
	body := promBody("metrics", p.URL)
	body["secrets"] = map[string]any{"bearer_token": sealedA}
	if rec := e.do(t, admin, http.MethodPost, "/datasources", body); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	logger, _ := logtest.New()
	reg, err := datasource.NewRegistry(logger)
	if err != nil {
		t.Fatal(err)
	}
	svc := datasourceadmin.New(datasourceadmin.Deps{DB: e.db.DB, Registry: reg, Slots: &slots{total: map[string]int{}}, Key: flakyKey{sealed.Key(bytes.Repeat([]byte{7}, 32)), failing}, Domains: e.domains, Access: folders.NewAccess(e.db.DB), Served: workspace.NewServed(workspace.Default()), Logger: logger})
	ctx := workspace.With(t.Context(), workspace.Default())
	failing.Store(true)
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	in, err := reg.For(admins(ctx), "metrics")
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Datasource.CheckHealth(ctx); err == nil || errors.Is(err, datasource.ErrUnreadable) {
		t.Errorf("a failed lookup showed as %v", err)
	}
	failing.Store(false)
	if err := svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	in, err = reg.For(admins(ctx), "metrics")
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Datasource.CheckHealth(ctx); err != nil {
		t.Errorf("the datasource stayed unavailable after the lookup recovered: %v", err)
	}
}

func TestTheWorkspaceLimitHoldsTheDatasourcesAddedInTheApp(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, _ := logtest.New()
	settings := workspacesettings.New(d.DB, logger, nil)
	ctx := workspace.With(t.Context(), workspace.Default())
	limit := "2"
	if _, err := settings.Apply(ctx, nil, []workspacesettings.Change{{Key: config.KeyLimitDatasources, Value: &limit}}); err != nil {
		t.Fatal(err)
	}
	e := newEnvOn(t, d, options{settings: settings})
	for _, uid := range []string{"a", "b"} {
		if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody(uid, "http://10.0.0.1:9090")); rec.Code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", uid, rec.Code, rec.Body)
		}
	}
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("c", "http://10.0.0.1:9090")), http.StatusUnprocessableEntity, "datasource_limit", "this workspace may have at most 2 datasources added in the app")
	var none *string
	if _, err := settings.Apply(ctx, nil, []workspacesettings.Change{{Key: config.KeyLimitDatasources, Value: none}}); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(t, admin, http.MethodPost, "/datasources", promBody("c", "http://10.0.0.1:9090")); rec.Code != http.StatusCreated {
		t.Errorf("create after the limit was removed = %d %s", rec.Code, rec.Body)
	}
}

func TestOnAServerWithSeveralWorkspacesOnlyASuperuserSavesAPrivateAddress(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	e := newEnvOn(t, d, options{private: egress.PrivateTargets{Limited: true}})
	p := newProm(t)
	superuser := admin
	superuser.Role = auth.RoleSuperuser
	healthy := func(uid string) error {
		in, err := e.registry.For(datasource.WithAccess(t.Context(), datasource.Access{By: viewer}), uid)
		if err != nil {
			t.Fatalf("%s: %v", uid, err)
		}
		return in.Datasource.CheckHealth(t.Context())
	}

	for _, target := range []string{"/datasources", "/datasources/test"} {
		wantError(t, e.do(t, admin, http.MethodPost, target, promBody("a", p.URL)), http.StatusForbidden, "private_address_refused", egress.ErrPrivateAddress.Error())
	}
	wantError(t, e.do(t, admin, http.MethodPost, "/datasources", promBody("a", strings.Replace(p.URL, "127.0.0.1", "localhost", 1))), http.StatusForbidden, "private_address_refused", "")
	if len(p.seen()) != 0 {
		t.Fatal("a refused address was called")
	}

	if rec := e.do(t, superuser, http.MethodPost, "/datasources", promBody("shared", p.URL)); rec.Code != http.StatusCreated {
		t.Fatalf("a Superuser's datasource = %d %s", rec.Code, rec.Body)
	}
	if err := healthy("shared"); err != nil {
		t.Errorf("a Viewer cannot use the datasource a Superuser saved: %v", err)
	}
	renamed := map[string]any{"name": "Shared"}
	if rec := e.do(t, admin, http.MethodPatch, "/datasources/shared", renamed); rec.Code != http.StatusOK {
		t.Errorf("an Admin's rename = %d %s", rec.Code, rec.Body)
	}
	if err := healthy("shared"); err != nil {
		t.Errorf("an Admin's rename took the address away: %v", err)
	}
	wantError(t, e.do(t, admin, http.MethodPatch, "/datasources/shared", map[string]any{"address": "http://127.0.0.1:1"}), http.StatusForbidden, "private_address_refused", "")

	d.Exec(t, `UPDATE datasources SET private_granted = false, updated_at = clock_timestamp() WHERE uid = 'shared'`)
	if err := e.svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := len(p.seen())
	if err := healthy("shared"); !errors.Is(err, datasource.ErrPrivateAddress) || !errors.Is(err, datasource.ErrUnavailable) || len(p.seen()) != before {
		t.Errorf("an address nobody granted answered %v", err)
	}
	if rec := e.do(t, superuser, http.MethodPatch, "/datasources/shared", renamed); rec.Code != http.StatusOK || healthy("shared") != nil {
		t.Errorf("a Superuser saving it again = %d %s", rec.Code, rec.Body)
	}
}
