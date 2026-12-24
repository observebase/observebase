package allowlist_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/logtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

var (
	admin  = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000001", Name: "Ada", Email: "ada@example.com", Role: auth.RoleAdmin}
	editor = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000002", Email: "ed@example.com", Role: auth.RoleEditor}
	viewer = auth.Principal{Kind: auth.KindUser, ID: "0190a0a0-0000-7000-8000-000000000003", Role: auth.RoleViewer}
	robot  = auth.Principal{Kind: auth.KindServiceAccount, ID: "0190a0a0-0000-7000-8000-000000000004", Name: "ci", Role: auth.RoleAdmin}
)

type env struct {
	db     *dbtest.Database
	store  *allowlist.Store
	router *gin.Engine
	logs   *logtest.Capture
}

func newEnv(t *testing.T, lock allowlist.Lock) *env {
	t.Helper()
	d := dbtest.New(t)
	for _, p := range []auth.Principal{admin, editor, viewer} {
		d.Exec(t, `WITH u AS (INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1::uuid, 'iss', $1::text, $2, $3) RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $4 FROM u`, p.ID, p.Email, p.Name, string(p.Role))
	}
	logger, logs := logtest.New()
	store := allowlist.New(d.DB, lock, logger)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		var p auth.Principal
		if err := json.Unmarshal([]byte(c.GetHeader("X-Principal")), &p); err == nil {
			c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), p))
		}
	})
	store.Register(auth.NewRoutes(g))
	return &env{db: d, store: store, router: r, logs: logs}
}

func (e *env) do(t *testing.T, p auth.Principal, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/outbound-domains"+target, strings.NewReader(body))
	raw, _ := json.Marshal(p)
	req.Header.Set("X-Principal", string(raw))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

type entry struct {
	Domain         string  `json:"domain"`
	AddedAt        *string `json:"added_at"`
	AddedBy        *string `json:"added_by"`
	FromConnection bool    `json:"from_connection"`
	UsedBy         []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"used_by"`
}

type listBody struct {
	ManagedBy string  `json:"managed_by"`
	Domains   []entry `json:"domains"`
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return v
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	got := decode[map[string]any](t, rec)
	if rec.Code != status || got["code"] != code || (message != "" && got["error"] != message) {
		t.Errorf("got %d %v, want %d %s %q", rec.Code, got, status, code, message)
	}
}

func (e *env) activity(t *testing.T) []string {
	t.Helper()
	rows, err := e.db.SQLDB(t).QueryContext(t.Context(), `SELECT type || ' ' || actor_name || ' ' || (data->>'domain') FROM activity ORDER BY seq`)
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

func domainNames(body listBody) []string {
	var out []string
	for _, d := range body.Domains {
		out = append(out, d.Domain)
	}
	return out
}

func TestAnAdminAllowsListsAndRemovesADomainWithActivity(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	rec := e.do(t, admin, http.MethodPost, "", `{"domain":" *.Example.COM "}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	added := decode[entry](t, rec)
	if added.Domain != "*.example.com" || added.AddedBy == nil || *added.AddedBy != "Ada" || added.AddedAt == nil || added.FromConnection || added.UsedBy == nil {
		t.Errorf("added = %+v", added)
	}
	if rec := e.do(t, editor, http.MethodPost, "", `{"domain":"b.example.org"}`); rec.Code != http.StatusForbidden {
		t.Errorf("an editor added a domain: %d", rec.Code)
	}
	e.do(t, auth.Principal{Kind: auth.KindUser, ID: editor.ID, Email: "ed@example.com", Role: auth.RoleAdmin}, http.MethodPost, "", `{"domain":"api.example.org"}`)

	list := decode[listBody](t, e.do(t, editor, http.MethodGet, "", ""))
	if list.ManagedBy != "settings" || !reflect.DeepEqual(domainNames(list), []string{"*.example.com", "api.example.org"}) {
		t.Errorf("list = %+v", list)
	}
	if by := list.Domains[1].AddedBy; by == nil || *by != "ed@example.com" {
		t.Errorf("a nameless author is shown by email: %v", by)
	}
	allowed, err := e.store.Allowed(t.Context())
	if err != nil || !allowed.Allows("a.example.com") || allowed.Allows("example.com") || !allowed.Allows("api.example.org") {
		t.Errorf("allowed = %v, %v", allowed, err)
	}

	if rec := e.do(t, admin, http.MethodDelete, "/*.example.com", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.do(t, admin, http.MethodDelete, "/*.example.com", ""), http.StatusNotFound, "not_found", "domain is not allowed")
	want := []string{"outbound_domain.added Ada *.example.com", "outbound_domain.added ed@example.com api.example.org", "outbound_domain.removed Ada *.example.com"}
	if got := e.activity(t); !reflect.DeepEqual(got, want) {
		t.Errorf("activity = %q", got)
	}
}

func TestOnlySignedInUsersWithTheRoleReachTheRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	cases := []struct {
		who    auth.Principal
		method string
		target string
		body   string
		code   string
	}{
		{viewer, http.MethodGet, "", "", "forbidden_role"},
		{editor, http.MethodDelete, "/example.com", "", "forbidden_role"},
		{robot, http.MethodGet, "", "", "forbidden"},
		{robot, http.MethodPost, "", `{"domain":"example.com"}`, "forbidden"},
		{robot, http.MethodDelete, "/example.com", "", "forbidden"},
	}
	for _, c := range cases {
		wantError(t, e.do(t, c.who, c.method, c.target, c.body), http.StatusForbidden, c.code, "")
	}
	if got := e.activity(t); got != nil {
		t.Errorf("a refused call wrote activity: %q", got)
	}
}

func TestAddingRefusesABadBodyADuplicateAndTheHundredAndFirstDomain(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"localhost"}`), http.StatusUnprocessableEntity, "invalid_domain", "a domain needs at least two parts separated by a dot, like example.com; localhost and bare names are not allowed")
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"x.com","extra":1}`), http.StatusBadRequest, "invalid_request", "")
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"`+strings.Repeat("a", 5000)+`"}`), http.StatusRequestEntityTooLarge, "too_large", "")
	wantError(t, e.do(t, admin, http.MethodDelete, "/*.com", ""), http.StatusUnprocessableEntity, "invalid_domain", "")
	e.do(t, admin, http.MethodPost, "", `{"domain":"example.com"}`)
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"EXAMPLE.com"}`), http.StatusConflict, "domain_exists", "that domain is already allowed")

	e.db.Exec(t, `INSERT INTO outbound_domains (domain, created_by_name, workspace_id) SELECT 'd' || g || '.example.net', 'x', '00000000-0000-0000-0000-000000000001' FROM generate_series(1, 99) g`)
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"one-more.example.net"}`), http.StatusUnprocessableEntity, "too_many_domains", "at most 100 outbound domains can be allowed")
	if _, err := e.store.Add(t.Context(), admin, mustPattern(t, "again.example.net")); !errors.Is(err, allowlist.ErrTooMany) {
		t.Errorf("add past the cap = %v", err)
	}
}

func mustPattern(t *testing.T, s string) domains.Pattern {
	t.Helper()
	p, err := domains.ParsePattern(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUsersOfADomainAreShownOnlyToAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	e.do(t, admin, http.MethodPost, "", `{"domain":"*.corp.example"}`)
	e.do(t, admin, http.MethodPost, "", `{"domain":"other.example"}`)
	e.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, workspace_id) VALUES
		('ch', 'clickhouse', 'Clicks', '{"address":"db.corp.example:9000"}', '00000000-0000-0000-0000-000000000001'),
		('prom', 'prometheus', 'Metrics', '{"address":"https://PROM.corp.example/x"}', '00000000-0000-0000-0000-000000000001'),
		('loki', 'loki', 'Logs', '{"address":"https://elsewhere.example"}', '00000000-0000-0000-0000-000000000001'),
		('bad', 'tempo', 'Broken', '{"address":"http://%zz"}', '00000000-0000-0000-0000-000000000001')`)
	list := decode[listBody](t, e.do(t, admin, http.MethodGet, "", ""))
	used := list.Domains[0].UsedBy
	if len(used) != 2 || used[0].Kind != "datasource" || used[0].Name != "Clicks" || used[1].Name != "Metrics" || len(list.Domains[1].UsedBy) != 0 {
		t.Errorf("admin list = %+v", list.Domains)
	}
	forEditor := decode[listBody](t, e.do(t, editor, http.MethodGet, "", ""))
	if len(forEditor.Domains[0].UsedBy) != 0 {
		t.Errorf("an editor saw users: %+v", forEditor.Domains[0])
	}
	users, err := e.store.Users(t.Context(), mustPattern(t, "*.corp.example"))
	if err != nil || len(users) != 2 {
		t.Errorf("users = %+v, %v", users, err)
	}
}

func TestAConnectionAddsItsHostInTheSaveTransactionAndReleasesItWhenUnused(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	ctx := t.Context()
	boom := errors.New("save failed")
	if _, err := e.store.SaveOnAllowedHost(ctx, admin, "grafana.example.com", func(*dbsqlc.Queries) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("failing save = %v", err)
	}
	if got := decode[listBody](t, e.do(t, admin, http.MethodGet, "", "")); len(got.Domains) != 0 {
		t.Errorf("a failed save kept its domain: %+v", got)
	}
	if _, err := e.store.SaveOnAllowedHost(ctx, admin, "10.0.0.1", func(*dbsqlc.Queries) error { return nil }); !errors.Is(err, allowlist.ErrNotADomain) {
		t.Errorf("an address host = %v", err)
	}

	saved := false
	added, err := e.store.SaveOnAllowedHost(ctx, admin, "grafana.example.com", func(*dbsqlc.Queries) error { saved = true; return nil })
	if err != nil || added != "grafana.example.com" || !saved {
		t.Fatalf("save = %q, %v, saved %v", added, err, saved)
	}
	again, err := e.store.SaveOnAllowedHost(ctx, admin, "grafana.example.com", func(*dbsqlc.Queries) error { return nil })
	if err != nil || again != "" {
		t.Errorf("an allowed host is not added again: %q, %v", again, err)
	}
	list := decode[listBody](t, e.do(t, admin, http.MethodGet, "", ""))
	if len(list.Domains) != 1 || !list.Domains[0].FromConnection {
		t.Errorf("list = %+v", list)
	}

	e.db.Exec(t, `INSERT INTO datasources (uid, type, name, config, workspace_id) VALUES ('g', 'prometheus', 'G', '{"address":"https://grafana.example.com"}', '00000000-0000-0000-0000-000000000001')`)
	if err := e.store.Release(ctx, admin, "grafana.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := decode[listBody](t, e.do(t, admin, http.MethodGet, "", "")); len(got.Domains) != 1 {
		t.Errorf("a used domain was released: %+v", got)
	}
	e.db.Exec(t, `DELETE FROM datasources`)
	if err := e.store.Release(ctx, admin, "grafana.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Release(ctx, admin, "not a host"); err != nil {
		t.Errorf("an unparsable host is ignored: %v", err)
	}
	if got := decode[listBody](t, e.do(t, admin, http.MethodGet, "", "")); len(got.Domains) != 0 {
		t.Errorf("an unused connection domain stayed: %+v", got)
	}
	want := []string{"outbound_domain.added Ada grafana.example.com", "outbound_domain.removed Ada grafana.example.com"}
	if got := e.activity(t); !reflect.DeepEqual(got, want) {
		t.Errorf("activity = %q", got)
	}
}

func TestAnAdminKeepsAConnectionDomainByAddingItOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	if _, err := e.store.SaveOnAllowedHost(t.Context(), admin, "hooks.example.com", func(*dbsqlc.Queries) error { return nil }); err != nil {
		t.Fatal(err)
	}
	rec := e.do(t, admin, http.MethodPost, "", `{"domain":"hooks.example.com"}`)
	if got := decode[entry](t, rec); rec.Code != http.StatusOK || got.FromConnection || got.Domain != "hooks.example.com" {
		t.Errorf("claim = %d %+v", rec.Code, got)
	}
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"hooks.example.com"}`), http.StatusConflict, "domain_exists", "")
	if err := e.store.Release(t.Context(), admin, "hooks.example.com"); err != nil {
		t.Fatal(err)
	}
	if got := decode[listBody](t, e.do(t, admin, http.MethodGet, "", "")); len(got.Domains) != 1 {
		t.Errorf("release removed a domain an admin kept: %+v", got)
	}
}

func TestConfiguredDomainsAreReadOnly(t *testing.T) {
	t.Parallel()
	lock := allowlist.Lock{Locked: true, Domains: domains.List{mustPattern(t, "z.example.com"), mustPattern(t, "*.a.example.com")}}
	e := newEnv(t, lock)
	list := decode[listBody](t, e.do(t, editor, http.MethodGet, "", ""))
	if list.ManagedBy != "config" || !reflect.DeepEqual(domainNames(list), []string{"*.a.example.com", "z.example.com"}) || list.Domains[0].AddedAt != nil || list.Domains[0].UsedBy == nil {
		t.Errorf("list = %+v", list)
	}
	msg := "the outbound domains are set by OBSERVEBASE_OUTBOUND_DOMAINS and cannot be changed here"
	wantError(t, e.do(t, admin, http.MethodPost, "", `{"domain":"new.example.com"}`), http.StatusConflict, "managed_by_config", msg)
	wantError(t, e.do(t, admin, http.MethodDelete, "/z.example.com", ""), http.StatusConflict, "managed_by_config", msg)

	ctx := t.Context()
	if _, err := e.store.Add(ctx, admin, mustPattern(t, "new.example.com")); !errors.Is(err, allowlist.ErrLocked) {
		t.Errorf("add = %v", err)
	}
	allowed, err := e.store.Allowed(ctx)
	if err != nil || !reflect.DeepEqual(allowed, lock.Domains) {
		t.Errorf("allowed = %v, %v", allowed, err)
	}
	if _, err := e.store.SaveOnAllowedHost(ctx, admin, "new.example.com", func(*dbsqlc.Queries) error { return nil }); !errors.Is(err, allowlist.ErrLocked) {
		t.Errorf("save on an unlisted host = %v", err)
	}
	saved := false
	if _, err := e.store.SaveOnAllowedHost(ctx, admin, "b.a.example.com", func(*dbsqlc.Queries) error { saved = true; return nil }); err != nil || !saved {
		t.Errorf("save on a listed host = %v, saved %v", err, saved)
	}
	if err := e.store.Release(ctx, admin, "z.example.com"); err != nil {
		t.Errorf("release = %v", err)
	}
	e.logs.Find(t, "outbound domains managed by configuration")
	if got := e.activity(t); got != nil {
		t.Errorf("activity = %q", got)
	}
}

func TestAStoredDomainThatNoLongerParsesFailsTheAllowedList(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	e.db.Exec(t, `INSERT INTO outbound_domains (domain, created_by_name, workspace_id) VALUES ('not a domain', 'x', '00000000-0000-0000-0000-000000000001')`)
	if _, err := e.store.Allowed(t.Context()); err == nil || !strings.Contains(err.Error(), "stored outbound domain is invalid") {
		t.Errorf("allowed = %v", err)
	}
	list := decode[listBody](t, e.do(t, admin, http.MethodGet, "", ""))
	if len(list.Domains) != 1 || list.Domains[0].AddedBy != nil {
		t.Errorf("list = %+v", list)
	}
}

func TestADatabaseFailureAnswersInternalWithoutItsText(t *testing.T) {
	t.Parallel()
	e := newEnv(t, allowlist.Lock{})
	e.db.Close()
	for _, c := range []struct{ method, target, body, msg string }{
		{http.MethodGet, "", "", "list outbound domains"},
		{http.MethodPost, "", `{"domain":"x.example.com"}`, "allow outbound domain"},
		{http.MethodDelete, "/x.example.com", "", "remove outbound domain"},
	} {
		wantError(t, e.do(t, admin, c.method, c.target, c.body), http.StatusInternalServerError, "internal", "internal error")
		e.logs.AssertSafeFailure(t, e.logs.Find(t, c.msg), "internal")
	}
	if _, err := e.store.Users(context.Background(), mustPattern(t, "x.example.com")); err == nil {
		t.Error("users read from a closed pool")
	}
	if err := e.store.Release(context.Background(), admin, "x.example.com"); err == nil {
		t.Error("release on a closed pool")
	}
	if _, _, err := e.store.Claim(context.Background(), mustPattern(t, "x.example.com")); err == nil {
		t.Error("claim on a closed pool")
	}
}
