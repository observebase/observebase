package datasourceaccess

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	licensed "github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/extensiontest"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }

type env struct {
	*Service
	t       *testing.T
	d       *extensiontest.Database
	db      *extension.DB
	refusal error
	asked   int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, d: extensiontest.NewDatabaseWith(t, Migrations())}
	e.db = extensiontest.OpenMigrated(t, e.d.URL(), Migrations())
	e.restart()
	return e
}

func (e *env) restart() {
	e.Service = New(e.db, func(context.Context) error {
		e.asked++
		return e.refusal
	})
}

func (e *env) ctx() context.Context { return workspaces.In(e.t.Context(), workspaces.First) }

func (e *env) datasource(workspace uuid.UUID, uid, audience string) {
	e.t.Helper()
	e.d.Exec(e.t, `INSERT INTO datasources (workspace_id, uid, type, name, config, audience) VALUES ($1, $2, 'prometheus', $2, '{}', $3)`, workspace, uid, audience)
}

func (e *env) group(workspace uuid.UUID, name string, members ...uuid.UUID) uuid.UUID {
	e.t.Helper()
	id := uuid.New()
	e.d.Exec(e.t, `INSERT INTO teams (workspace_id, id, name) VALUES ($1, $2, $3)`, workspace, id, name)
	for _, m := range members {
		e.d.Exec(e.t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ($1, $2, $3)`, workspace, id, m)
	}
	return id
}

func (e *env) user(name string) uuid.UUID {
	e.t.Helper()
	id := uuid.New()
	e.d.Exec(e.t, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'https://idp.example.com', $2, $2 || '@example.com', $2)`, id, name)
	return id
}

func (e *env) set(uid string, groups ...uuid.UUID) {
	e.t.Helper()
	if _, err := e.SetGroups(e.ctx(), uid, groups); err != nil {
		e.t.Fatalf("set the groups of %s: %v", uid, err)
	}
}

func (e *env) expect(when string, user uuid.UUID, want ...string) {
	e.t.Helper()
	got, err := e.Grants(e.ctx(), user)
	slices.Sort(got)
	if err != nil || !slices.Equal(got, want) {
		e.t.Errorf("%s: grants = %v, %v, want %v", when, got, err, want)
	}
}

func TestOnlyMembersOfAChosenGroupAreGrantedTheDatasource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	kim, pat := e.user("kim"), e.user("pat")
	payments, search := e.group(workspaces.First, "payments", kim), e.group(workspaces.First, "search", kim, pat)
	e.datasource(workspaces.First, "orders", "admins")
	e.datasource(workspaces.First, "logs", "admins")
	e.expect("before a group is chosen", kim)

	e.set("orders", payments, search, payments)
	e.set("logs", payments)
	e.expect("in both groups", kim, "logs", "orders")
	e.expect("in one group", pat, "orders")

	e.set("orders", payments)
	e.expect("after the group is taken off", pat)
	e.d.Exec(t, `DELETE FROM team_members WHERE user_id = $1`, kim)
	e.expect("after leaving the group", kim)
	e.set("orders", search)
	e.d.Exec(t, `DELETE FROM teams WHERE id = $1`, search)
	if got, err := e.Groups(e.ctx(), "orders"); err != nil || len(got) != 0 {
		t.Errorf("groups after the group is deleted = %v, %v", got, err)
	}
}

func TestOpeningADatasourceToEveryoneForgetsItsGroups(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	kim := e.user("kim")
	e.datasource(workspaces.First, "orders", "admins")
	e.set("orders", e.group(workspaces.First, "payments", kim))
	e.d.Exec(t, `UPDATE datasources SET name = 'Orders', audience = 'admins'`)
	e.expect("after another change", kim, "orders")
	e.d.Exec(t, `UPDATE datasources SET audience = 'everyone'`)
	e.d.Exec(t, `UPDATE datasources SET audience = 'admins'`)
	e.expect("when it is Admins only again", kim)
}

func TestALapsedLicenseLeavesTheDatasourceToAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	kim := e.user("kim")
	e.datasource(workspaces.First, "orders", "admins")
	payments := e.group(workspaces.First, "payments", kim)
	e.set("orders", payments)

	refusal := &licensed.NotAdmittedError{Code: "license_read_only", Message: "The license ended."}
	e.refusal = refusal
	e.restart()
	e.asked = 0
	e.expect("a lapsed license", kim)
	e.expect("a lapsed license again", kim)
	if e.asked != 1 {
		t.Errorf("the license was read %d times within a minute, want 1", e.asked)
	}
	search := e.group(workspaces.First, "search", kim)
	if _, err := e.SetGroups(e.ctx(), "orders", []uuid.UUID{payments, search}); !errors.Is(err, refusal) {
		t.Errorf("a group added under a lapsed license = %v", err)
	}

	e.refusal = errors.New("no database")
	e.restart()
	if got, err := e.Grants(e.ctx(), kim); err == nil || got != nil {
		t.Errorf("grants without an answer about the license = %v, %v", got, err)
	}
	e.refusal = nil
	e.expect("a new license", kim, "orders")

	e.refusal = refusal
	e.set("orders")
	e.refusal = nil
	e.expect("a group taken off under a lapsed license, after a new one", kim)
}

func TestAnotherWorkspaceNeitherGrantsNorIsChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := extensiontest.AddWorkspace(t, e.d, "other")
	kim := e.user("kim")
	e.datasource(other, "orders", "admins")
	e.datasource(workspaces.First, "logs", "admins")
	theirs := e.group(other, "payments", kim)
	if _, err := e.SetGroups(e.ctx(), "orders", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("a datasource of another workspace = %v", err)
	}
	if _, err := e.SetGroups(e.ctx(), "logs", []uuid.UUID{theirs}); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("a group of another workspace = %v", err)
	}
	if _, err := e.SetGroups(workspaces.In(t.Context(), other), "orders", []uuid.UUID{theirs}); err != nil {
		t.Fatal(err)
	}
	e.expect("in the first workspace", kim)
	if problems := extensiontest.IsolationProblems(t, e.d); len(problems) > 0 {
		t.Error(problems)
	}
}

func TestAnAdminReadsAndReplacesTheGroupsOverTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	logger, _ := extensiontest.NewLogger()
	routes := func(p extension.Principal) http.Handler {
		return extensiontest.Serve(p, NewHandler(e.Service, extensiontest.Workspaces(t, e.d, logger)))
	}
	admin := routes(extension.Principal{Kind: "user", Role: extension.RoleAdmin})
	e.datasource(workspaces.First, "orders", "admins")
	e.datasource(workspaces.First, "open", "everyone")
	payments, search := e.group(workspaces.First, "payments"), e.group(workspaces.First, "search")
	send := func(h http.Handler, method, uid, body string) (int, string) {
		r := httptest.NewRequestWithContext(e.ctx(), method, "/api/v1/datasources/"+uid+"/user-groups", strings.NewReader(body))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	ids := func(groups ...uuid.UUID) string {
		quoted := make([]string, len(groups))
		for i, g := range groups {
			quoted[i] = `"` + g.String() + `"`
		}
		return `{"user_group_ids":[` + strings.Join(quoted, ",") + `]}`
	}
	many := make([]uuid.UUID, MaxGroups+1)
	for i := range many {
		many[i] = uuid.New()
	}
	for _, c := range []struct {
		uid, body, want string
		status          int
	}{
		{"orders", ids(search, payments), fmt.Sprintf(`{"user_groups":[{"id":"%s","name":"payments"},{"id":"%s","name":"search"}]}`, payments, search), http.StatusOK},
		{"orders", ids(search), `"name":"search"`, http.StatusOK},
		{"orders", ids(uuid.New()), "unknown_user_group", http.StatusUnprocessableEntity},
		{"orders", ids(many...), "invalid_request", http.StatusBadRequest},
		{"orders", `{"user_group_ids":["payments"]}`, "invalid_request", http.StatusBadRequest},
		{"orders", `{}`, "invalid_request", http.StatusBadRequest},
		{"open", ids(search), "datasource_not_restricted", http.StatusConflict},
		{"missing", ids(search), "not_found", http.StatusNotFound},
	} {
		if status, body := send(admin, http.MethodPut, c.uid, c.body); status != c.status || !strings.Contains(body, c.want) {
			t.Errorf("PUT %s %.80s = %d %s, want %d %s", c.uid, c.body, status, body, c.status, c.want)
		}
	}
	if status, body := send(admin, http.MethodGet, "orders", ""); status != http.StatusOK || !strings.Contains(body, search.String()) || strings.Contains(body, payments.String()) {
		t.Errorf("GET = %d %s", status, body)
	}
	if status, _ := send(admin, http.MethodGet, "missing", ""); status != http.StatusNotFound {
		t.Errorf("GET an unknown datasource = %d", status)
	}
	e.refusal = &licensed.NotAdmittedError{Code: "license_read_only", Message: "The license ended."}
	if status, body := send(admin, http.MethodPut, "orders", ids(payments)); status != http.StatusConflict || !strings.Contains(body, "license_read_only") {
		t.Errorf("PUT under a lapsed license = %d %s", status, body)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if status, _ := send(routes(extension.Principal{Kind: "user", Role: extension.RoleEditor}), method, "orders", ids()); status != http.StatusForbidden {
			t.Errorf("%s for an Editor = %d", method, status)
		}
	}
	if status, body := send(routes(extension.Principal{Kind: "service_account", Role: extension.RoleAdmin}), http.MethodPut, "orders", ids()); status != http.StatusForbidden || !strings.Contains(body, "service accounts cannot") {
		t.Errorf("PUT with the key of an Admin = %d %s", status, body)
	}
	changes := e.d.AuditEvents(t, actionChange)
	if len(changes) != 2 || changes[0].Outcome != "success" || changes[0].Data["uid"] != "orders" {
		t.Fatalf("audit events = %+v, want one for each change", changes)
	}
	if got := fmt.Sprint(changes[0].Data["added"], changes[1].Data["removed"]); !strings.Contains(got, search.String()) || !strings.Contains(got, payments.String()) {
		t.Errorf("the audit events name the groups %s", got)
	}
}
