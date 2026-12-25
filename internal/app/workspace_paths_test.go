package app

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/internal/app/apptest"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/extension"
)

const workspaceNotFound = `{"code":"not_found","error":"not found"}`

type pathServer struct {
	t      *testing.T
	d      *dbtest.Database
	base   string
	client *http.Client
}

type sent struct {
	method, path, bearer, body string
	cookie, lastWorkspace      string
}

func (p pathServer) send(s sent) (int, string, http.Header) {
	p.t.Helper()
	req, err := http.NewRequestWithContext(p.t.Context(), cmpOr(s.method, http.MethodGet), p.base+s.path, strings.NewReader(s.body))
	if err != nil {
		p.t.Fatal(err)
	}
	if s.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+s.bearer)
	}
	if s.cookie != "" {
		req.Header.Set("Cookie", "observebase_session="+s.cookie)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	if s.lastWorkspace != "" {
		req.Header.Add("Cookie", "observebase_last_workspace="+s.lastWorkspace)
	}
	if s.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := p.client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return resp.StatusCode, string(raw), resp.Header
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (p pathServer) user(email string, in ...workspace.Workspace) string {
	p.t.Helper()
	token, hash, err := opaquetoken.New("")
	if err != nil {
		p.t.Fatal(err)
	}
	var id string
	users := p.d.SQLDB(p.t)
	defer func() { _ = users.Close() }()
	if err := users.QueryRowContext(p.t.Context(), `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('http://127.0.0.1:1', $1, $1, $1) RETURNING id::text`, email).Scan(&id); err != nil {
		p.t.Fatal(err)
	}
	for _, w := range in {
		p.d.Exec(p.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, w.ID, id)
	}
	p.d.Exec(p.t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 hour')`, hash, id)
	return token
}

func (p pathServer) key(in workspace.Workspace) string {
	p.t.Helper()
	token, hash, err := opaquetoken.New("obk_")
	if err != nil {
		p.t.Fatal(err)
	}
	var account string
	if err := p.d.SQLDB(p.t).QueryRowContext(p.t.Context(), `INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci-'||$1::text, 'editor', $1::uuid) RETURNING id::text`, in.ID).Scan(&account); err != nil {
		p.t.Fatal(err)
	}
	p.d.Exec(p.t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, $3)`, account, hash, in.ID)
	return token
}

func severalWorkspacesEdition() extension.Set {
	return extension.Set{Name: "test-edition", Configure: func(context.Context, extension.ConfigureEnv) (extension.Edition, error) {
		return extension.Edition{MultiWorkspace: true}, nil
	}}
}

func runPathServer(t *testing.T, set extension.Set, prepare func(*dbtest.Database), more ...map[string]string) pathServer {
	t.Helper()
	d := dbtest.New(t)
	prepare(d)
	dir := t.TempDir()
	t.Setenv("PATH", fakeHarnessDir(t, filepath.Join(dir, "harness.token"))+":"+os.Getenv("PATH"))
	addr := apptest.FreeAddr(t)
	settings := map[string]string{
		"OBSERVEBASE_DATABASE_URL": d.URL(),
		"OBSERVEBASE_PUBLIC_URL":   "http://" + addr,
		"OBSERVEBASE_HTTP_ADDR":    addr,
		"OBSERVEBASE_SECRET_KEY":   strings.Repeat("ab", 32),
		"OBSERVEBASE_LLM_PROVIDER": "anthropic",
		"OBSERVEBASE_LLM_API_KEY":  "sk-test",
	}
	for _, m := range more {
		maps.Copy(settings, m)
	}
	setSettings(t, settings)
	t.Setenv("OBSERVEBASE_OIDC_ISSUER_URL", "http://127.0.0.1:1")
	t.Setenv("OBSERVEBASE_OIDC_CLIENT_ID", "observebase")
	t.Setenv("OBSERVEBASE_OIDC_CLIENT_SECRET", "client-secret-value")
	t.Setenv("OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS", "*")
	t.Setenv("OBSERVEBASE_ADMIN_EMAILS", "admin@example.com")
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, set) }()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the server stopped with %v", err)
			}
		case <-time.After(time.Minute):
			t.Error("the server did not stop")
		}
	})
	p := pathServer{t: t, d: d, base: "http://" + addr, client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	eventually(t, "readiness", done, func() bool {
		resp, err := http.Get(p.base + "/readyz") //nolint:noctx // a probe loop
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	return p
}

type documentedOperation struct {
	method, path string
	template     string
	install      bool
	anonymous    bool
	enterprise   bool
	multiOnly    bool
}

var pathParameter = regexp.MustCompile(`\{[^}]+\}`)

func documentedOperations(t *testing.T) []documentedOperation {
	t.Helper()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ops []documentedOperation
	for path, item := range doc.Paths.Map() {
		filled := pathParameter.ReplaceAllStringFunc(path, func(string) string { return uuid.NewString() })
		for method, op := range item.Operations() {
			ops = append(ops, documentedOperation{
				method:    method,
				path:      filled + requiredQuery(slices.Concat(item.Parameters, op.Parameters)),
				template:  path,
				install:   op.Extensions["x-scope"] == "install",
				anonymous: op.Security != nil && len(*op.Security) == 0,

				enterprise: op.Extensions["x-edition"] == "enterprise",
				multiOnly:  op.Extensions["x-workspaces"] == "multi",
			})
		}
	}
	slices.SortFunc(ops, func(a, b documentedOperation) int { return strings.Compare(a.method+a.path, b.method+b.path) })
	return ops
}

const fixedQueryUUID = "0190a0a0-0000-7000-8000-000000000001"

func requiredQuery(params openapi3.Parameters) string {
	query := url.Values{}
	for _, ref := range params {
		p := ref.Value
		if p.In != openapi3.ParameterInQuery || !p.Required {
			continue
		}
		query.Set(p.Name, validQueryValue(p.Schema.Value))
	}
	if len(query) == 0 {
		return ""
	}
	return "?" + query.Encode()
}

func validQueryValue(s *openapi3.Schema) string {
	switch {
	case len(s.Enum) > 0:
		return fmt.Sprint(s.Enum[0])
	case s.Format == "uuid":
		return fixedQueryUUID
	case s.Example != nil:
		return fmt.Sprint(s.Example)
	case s.Type.Is(openapi3.TypeInteger), s.Type.Is(openapi3.TypeNumber):
		return "1"
	}
	return "x"
}

func TestInstallWideOperationsAnswerOnlyAtTheRoot(t *testing.T) {
	t.Parallel()
	install := map[string]bool{}
	for _, op := range documentedOperations(t) {
		install[op.method+" "+op.template] = op.install
	}
	for _, op := range []string{
		"DELETE /users/{id}/sessions", "POST /users/{id}/deactivate", "POST /users/{id}/reactivate", "DELETE /users/{id}",
		"GET /install/audit/events", "GET /install/audit/events/{id}",
	} {
		if marked, found := install[op]; !found || !marked {
			t.Errorf("%s is documented %v with x-scope install %v, want an install operation", op, found, marked)
		}
	}
}

func TestAWorkspaceTheCallerIsNotAMemberOfIsNotFoundOnEveryRoute(t *testing.T) {
	var payments workspace.Workspace
	p := runPathServer(t, extension.Set{}, func(d *dbtest.Database) {
		payments = workspace.Workspace{ID: dbtest.AddWorkspace(t, d, "payments")}
	})
	first := workspace.Default()
	outsider := p.user("pat@example.com", first)
	member := p.user("mo@example.com", first, payments)
	firstKey := p.key(first)

	for _, op := range documentedOperations(t) {
		if strings.HasPrefix(op.template, "/public/") {
			continue
		}
		body := ""
		if op.method != http.MethodGet && op.method != http.MethodDelete {
			body = "{}"
		}
		for _, slug := range []string{"payments", "no-such"} {
			path := "/w/" + slug + "/api/v1" + op.path
			if status, got, _ := p.send(sent{method: op.method, path: path, cookie: outsider, body: body}); status != http.StatusNotFound || got != workspaceNotFound {
				t.Errorf("%s %s for a non-member = %d %s", op.method, path, status, got)
			}
			if op.install {
				if status, got, _ := p.send(sent{method: op.method, path: path, cookie: member, body: body}); slug == "payments" && (status != http.StatusNotFound || got != workspaceNotFound) {
					t.Errorf("install %s %s for a member = %d %s", op.method, path, status, got)
				}
			}
			missing := op.install || op.enterprise
			if status, got, _ := p.send(sent{method: op.method, path: path, body: body}); missing && status != http.StatusNotFound || !missing && !op.anonymous && status != http.StatusUnauthorized {
				t.Errorf("%s %s with no credential = %d %s", op.method, path, status, got)
			}
		}
	}

	realStatus, realBody, realHeader := p.send(sent{path: "/w/payments/api/v1/agents/runs", cookie: outsider})
	unknownStatus, unknownBody, unknownHeader := p.send(sent{path: "/w/no-such/api/v1/agents/runs", cookie: outsider})
	if realStatus != http.StatusBadRequest || unknownStatus != realStatus || unknownBody != realBody || unknownHeader.Get("Content-Type") != realHeader.Get("Content-Type") {
		t.Errorf("a missing required parameter under a real and an unknown workspace = %d %s and %d %s, want the same 400", realStatus, realBody, unknownStatus, unknownBody)
	}

	if status, got, _ := p.send(sent{path: "/w/default/api/v1/dashboards", bearer: firstKey}); status != http.StatusOK {
		t.Errorf("a key in its own workspace = %d %s", status, got)
	}
	for _, path := range []string{"/w/payments/api/v1/dashboards", "/w/no-such/api/v1/dashboards"} {
		if status, got, _ := p.send(sent{path: path, bearer: firstKey}); status != http.StatusUnauthorized {
			t.Errorf("a key of another workspace at %s = %d %s", path, status, got)
		}
	}
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"probe","version":"1"}}}`
	if status, got, _ := p.send(sent{method: http.MethodPost, path: "/w/default/mcp", bearer: firstKey, body: initialize}); status != http.StatusOK {
		t.Errorf("a key on its workspace's MCP URL = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{method: http.MethodPost, path: "/w/payments/mcp", bearer: firstKey, body: initialize}); status != http.StatusUnauthorized {
		t.Errorf("a key on another workspace's MCP URL = %d %s", status, got)
	}

	if status, got, _ := p.send(sent{path: "/api/v1/me/workspaces", cookie: outsider}); status != http.StatusOK || !strings.Contains(got, `"slug":"default"`) || strings.Contains(got, `"slug":"payments"`) {
		t.Errorf("my workspaces at the root = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{path: "/api/v1/me", cookie: outsider}); status != http.StatusOK || !strings.Contains(got, `"role":""`) {
		t.Errorf("me at the root = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{path: "/api/v1/dashboards", cookie: outsider}); status != http.StatusForbidden {
		t.Errorf("a workspace route at the root for a session = %d %s", status, got)
	}
	if status, _, header := p.send(sent{path: "/d/abc?from=now-1h", cookie: outsider}); status != http.StatusFound || header.Get("Location") != "/w/default/d/abc?from=now-1h" {
		t.Errorf("a root page for a session = %d to %q", status, header.Get("Location"))
	}
	if status, _, header := p.send(sent{method: http.MethodPost, path: "/w/default/api/v1/dashboards/", bearer: firstKey, body: "{}"}); status != http.StatusTemporaryRedirect || header.Get("Location") != "/w/default/api/v1/dashboards" {
		t.Errorf("a trailing-slash POST = %d to %q", status, header.Get("Location"))
	}
}

func TestOneSessionHoldsADifferentRoleInEachWorkspaceAndLandsInTheLastOne(t *testing.T) {
	var payments workspace.Workspace
	p := runPathServer(t, extension.Set{}, func(d *dbtest.Database) {
		payments = workspace.Workspace{ID: dbtest.AddWorkspace(t, d, "payments")}
	})
	session := p.user("pat@example.com", workspace.Default(), payments)
	role := func(w workspace.Workspace, role string) {
		p.d.Exec(t, `UPDATE workspace_members SET role = $1 WHERE workspace_id = $2 AND user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`, role, w.ID)
	}
	role(workspace.Default(), "admin")
	role(payments, "viewer")

	for slug, want := range map[string]string{"default": `"role":"admin"`, "payments": `"role":"viewer"`} {
		if status, got, _ := p.send(sent{path: "/w/" + slug + "/api/v1/me", cookie: session}); status != http.StatusOK || !strings.Contains(got, want) {
			t.Errorf("me in %s = %d %s, want %s", slug, status, got, want)
		}
	}
	folder := `{"title":"Shared"}`
	if status, got, _ := p.send(sent{method: http.MethodPost, path: "/w/default/api/v1/folders", cookie: session, body: folder}); status != http.StatusCreated {
		t.Errorf("an Admin's folder in default = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{method: http.MethodPost, path: "/w/payments/api/v1/folders", cookie: session, body: folder}); status != http.StatusForbidden {
		t.Errorf("a Viewer's folder in payments = %d %s", status, got)
	}

	_, _, header := p.send(sent{path: "/w/payments/d/abc", cookie: session})
	var last string
	for _, c := range (&http.Response{Header: header}).Cookies() {
		if c.Name == "observebase_last_workspace" {
			last = c.Value
		}
	}
	if last != "payments" {
		t.Fatalf("a payments page remembered %q", last)
	}
	if status, _, header := p.send(sent{path: "/d/abc", cookie: session, lastWorkspace: last}); status != http.StatusFound || header.Get("Location") != "/w/payments/d/abc" {
		t.Errorf("a root page after payments = %d to %q", status, header.Get("Location"))
	}
	if status, _, header := p.send(sent{path: "/d/abc", cookie: session}); status != http.StatusFound || header.Get("Location") != "/w/default/d/abc" {
		t.Errorf("a root page without a last workspace = %d to %q", status, header.Get("Location"))
	}

	p.d.Exec(t, `DELETE FROM workspace_members WHERE workspace_id = $1`, payments.ID)
	if status, got, _ := p.send(sent{path: "/w/payments/api/v1/me", cookie: session}); status != http.StatusNotFound || got != workspaceNotFound {
		t.Errorf("me in payments after leaving it = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{path: "/w/default/api/v1/me", cookie: session}); status != http.StatusOK || !strings.Contains(got, `"role":"admin"`) {
		t.Errorf("me in default after leaving payments = %d %s", status, got)
	}
	if status, _, header := p.send(sent{path: "/d/abc", cookie: session, lastWorkspace: last}); status != http.StatusFound || header.Get("Location") != "/w/default/d/abc" {
		t.Errorf("a root page after leaving payments = %d to %q", status, header.Get("Location"))
	}

	p.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE email = 'pat@example.com'`)
	newcomer := p.user("lee@example.com")
	if status, got, _ := p.send(sent{path: "/api/v1/me/workspaces", cookie: newcomer}); status != http.StatusOK || got != `{"ask":[{"name":"pat@example.com","email":"pat@example.com"}],"workspaces":[]}` {
		t.Errorf("a newcomer's workspaces = %d %s", status, got)
	}
}

func TestAServerWithOneWorkspaceServesTheRootAndTheFirstWorkspacesBase(t *testing.T) {
	p := runPathServer(t, extension.Set{}, func(*dbtest.Database) {})
	first := workspace.Default()
	user := p.user("pat@example.com", first)
	key := p.key(first)
	rootStatus, rootBody, _ := p.send(sent{path: "/api/v1/dashboards", cookie: user})
	if rootStatus != http.StatusOK {
		t.Fatalf("dashboards at the root = %d %s", rootStatus, rootBody)
	}
	if status, got, _ := p.send(sent{path: "/w/default/api/v1/dashboards", cookie: user}); status != rootStatus || got != rootBody {
		t.Errorf("dashboards under the first workspace's base = %d %s, want the root's answer", status, got)
	}
	if status, got, _ := p.send(sent{path: "/w/other/api/v1/dashboards", cookie: user}); status != http.StatusNotFound || got != workspaceNotFound {
		t.Errorf("dashboards under another slug = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{path: "/api/v1/dashboards", bearer: key}); status != http.StatusOK {
		t.Errorf("a key at the root = %d %s", status, got)
	}
	if status, _, header := p.send(sent{path: "/w/default/d/abc", cookie: user}); status != http.StatusFound || header.Get("Location") != "/d/abc" {
		t.Errorf("a page under the first workspace's base = %d to %q", status, header.Get("Location"))
	}
	if status, _, _ := p.send(sent{path: "/d/abc", cookie: user}); status == http.StatusFound {
		t.Error("a server with one workspace sent a root page elsewhere")
	}
}

func TestAnOpenServerServesTheTwoWorkspacesItFindsAndRefusesAThird(t *testing.T) {
	var payments workspace.Workspace
	p := runPathServer(t, extension.Set{}, func(d *dbtest.Database) {
		payments = workspace.Workspace{ID: dbtest.AddWorkspace(t, d, "payments")}
	}, map[string]string{"OBSERVEBASE_API_CONTRACT_CHECK": "true"})
	session := p.user("pat@example.com", workspace.Default(), payments)
	p.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE email = 'pat@example.com'`)

	for _, slug := range []string{"default", "payments"} {
		if status, got, _ := p.send(sent{path: "/w/" + slug + "/api/v1/dashboards", cookie: session}); status != http.StatusOK {
			t.Errorf("dashboards in %s = %d %s", slug, status, got)
		}
	}
	if status, got, _ := p.send(sent{path: "/api/v1/instance", cookie: session}); status != http.StatusOK || !strings.Contains(got, `"workspace_mode":"multi"`) {
		t.Errorf("instance = %d %s", status, got)
	}
	if status, got, _ := p.send(sent{method: http.MethodPost, path: "/api/v1/workspaces", cookie: session, body: `{"slug":"third","name":"Third"}`}); status != http.StatusNotFound {
		t.Errorf("a Superuser creating a third workspace = %d %s", status, got)
	}
	if n := countRows(t, p.d, "workspaces", "true"); n != 2 {
		t.Errorf("the install has %d workspaces, want 2", n)
	}
}

func TestAnAdminReachesAPrivateAddressOnlyOnAServerThatHoldsToOneWorkspace(t *testing.T) {
	second := func(d *dbtest.Database) { dbtest.AddWorkspace(t, d, "payments") }
	for name, tc := range map[string]struct {
		set     extension.Set
		prepare func(*dbtest.Database)
		admin   int
	}{
		"an open server with one workspace":               {prepare: func(*dbtest.Database) {}, admin: http.StatusOK},
		"an open server that finds two workspaces":        {prepare: second, admin: http.StatusForbidden},
		"an edition with several, still on its first one": {set: severalWorkspacesEdition(), prepare: func(*dbtest.Database) {}, admin: http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			p := runPathServer(t, tc.set, tc.prepare, map[string]string{"OBSERVEBASE_API_CONTRACT_CHECK": "true"})
			admin, superuser := p.user("admin@example.org", workspace.Default()), p.user("root@example.org", workspace.Default())
			p.d.Exec(t, `UPDATE workspace_members SET role = 'admin'`)
			p.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE email = 'root@example.org'`)
			try := func(session string) (int, string) {
				status, body, _ := p.send(sent{method: http.MethodPost, path: "/w/default/api/v1/datasources/test", cookie: session, body: `{"uid":"loop","type":"prometheus","address":"http://127.0.0.1:9"}`})
				return status, body
			}
			status, body := try(admin)
			if refused := strings.Contains(body, "private_address_refused"); status != tc.admin || refused != (tc.admin == http.StatusForbidden) {
				t.Errorf("an Admin's private address = %d %s, want %d", status, body, tc.admin)
			}
			if status, body := try(superuser); status != http.StatusOK {
				t.Errorf("a Superuser's private address = %d %s", status, body)
			}
		})
	}
}
