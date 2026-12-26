package users

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(dbtest.Main(m))
}

type env struct {
	t    *testing.T
	d    *dbtest.Database
	auth *auth.Service
}

func newEnv(t *testing.T, multi ...bool) env {
	t.Helper()
	d := dbtest.New(t)
	svc, err := auth.New(auth.Config{
		PublicURL:           &url.URL{Scheme: "http", Host: "observebase.test"},
		AllowedEmailDomains: []string{"example.com"},
		Multi:               len(multi) > 0 && multi[0],
	}, d.Queries(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return env{t: t, d: d, auth: svc}
}

func (e env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e env) user(name string, role auth.Role) auth.Principal {
	e.t.Helper()
	id := e.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, $2 FROM u) SELECT id FROM u`, name, string(role))
	return auth.Principal{Kind: auth.KindUser, ID: id, Name: name, Email: name + "@example.com", Role: role, ManagesInstall: role == auth.RoleAdmin}
}

func (e env) do(p auth.Principal, method, path, body string) (int, map[string]any) {
	e.t.Helper()
	return e.doIn(workspace.Default(), p, method, path, body)
}

func (e env) doIn(w workspace.Workspace, p auth.Principal, method, path, body string) (int, map[string]any) {
	e.t.Helper()
	r := gin.New()
	g := r.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(workspace.With(c.Request.Context(), w), p))
	})
	NewHandler(e.d.DB, e.auth, folders.NewAccess(e.d.DB), slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(g))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequestWithContext(e.t.Context(), method, path, strings.NewReader(body)))
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			e.t.Fatalf("%s %s: %d %q", method, path, rec.Code, rec.Body)
		}
	}
	return rec.Code, out
}

func (e env) activity() []string {
	e.t.Helper()
	got := e.one(`SELECT coalesce(string_agg(type, ',' ORDER BY seq), '') FROM activity`)
	if got == "" {
		return nil
	}
	return strings.Split(got, ",")
}

func actions(v any) []string {
	var out []string
	for _, a := range v.([]any) {
		out = append(out, a.(string))
	}
	return out
}

const unknownID = "0190a0a0-0000-7000-8000-000000000001"

func TestOnlyASignedInAdminReachesTheUsersRoutes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	editor := e.user("ed", auth.RoleEditor)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: e.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'admin', '00000000-0000-0000-0000-000000000001') RETURNING id`), Role: auth.RoleAdmin, ManagesInstall: true}
	for _, path := range []string{"/api/v1/users", "/api/v1/invites", "/api/v1/teams"} {
		if code, body := e.do(editor, http.MethodGet, path, ""); code != http.StatusForbidden || body["code"] != "forbidden_role" {
			t.Errorf("an editor on %s = %d %v", path, code, body)
		}
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodPatch, "/api/v1/users/" + editor.ID},
		{http.MethodDelete, "/api/v1/users/" + editor.ID + "/sessions"},
		{http.MethodPost, "/api/v1/users/" + editor.ID + "/deactivate"},
		{http.MethodPost, "/api/v1/users/" + editor.ID + "/reactivate"},
		{http.MethodDelete, "/api/v1/users/" + editor.ID},
	} {
		if code, body := e.do(key, c.method, c.path, `{"role":"viewer"}`); code != http.StatusForbidden || body["code"] != "forbidden" {
			t.Errorf("an Admin key on %s %s = %d %v", c.method, c.path, code, body)
		}
	}
	if code, _ := e.do(key, http.MethodGet, "/api/v1/users", ""); code != http.StatusOK {
		t.Errorf("an Admin key cannot list users: %d", code)
	}
}

func TestTheUsersListIsPagedAndOffersOnlyTheMovesEachUserAllows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	locked := e.user("grp", auth.RoleCommenter)
	gone := e.user("gone", auth.RoleEditor)
	e.d.Exec(t, `UPDATE workspace_members SET role_source = 'group', role_group = 'ops' WHERE user_id = $1`, locked.ID)
	e.d.Exec(t, `UPDATE users SET deactivated_at = now(), deactivated_by_name = 'root' WHERE id = $1`, gone.ID)
	e.d.Exec(t, `INSERT INTO dashboards (workspace_id, title, latest_version, created_by_kind, created_by_id, created_by_name, created_via, folder_id)
		VALUES ('00000000-0000-0000-0000-000000000001', 'Mine', 1, 'user', $1, 'gone', 'direct', (SELECT id FROM folders WHERE owner_id = $1))`, gone.ID)
	e.d.Exec(t, `UPDATE users SET created_at = now() - (interval '1 minute' * (SELECT count(*) FROM users u2 WHERE u2.name > users.name))`)

	byName := map[string]map[string]any{}
	var cursor string
	pages, firstCursor := 0, ""
	for {
		path := "/api/v1/users?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		code, body := e.do(root, http.MethodGet, path, "")
		if code != http.StatusOK {
			t.Fatalf("GET %s = %d %v", path, code, body)
		}
		pages++
		for _, u := range body["users"].([]any) {
			p := u.(map[string]any)
			byName[p["name"].(string)] = p
		}
		next, _ := body["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor, firstCursor = next, next
	}
	if pages != 2 || len(byName) != 3 {
		t.Fatalf("%d pages with %d users", pages, len(byName))
	}
	code, offsetPage := e.do(root, http.MethodGet, "/api/v1/users?limit=2&offset=2", "")
	if code != http.StatusOK || len(offsetPage["users"].([]any)) != 1 || offsetPage["next_cursor"] != nil || offsetPage["total_count"] != float64(3) {
		t.Errorf("an offset page = %d %v", code, offsetPage)
	}
	if code, beyond := e.do(root, http.MethodGet, "/api/v1/users?limit=2&offset=4", ""); code != http.StatusOK || len(beyond["users"].([]any)) != 0 || beyond["total_count"] != float64(3) {
		t.Errorf("a page past the end = %d %v", code, beyond)
	}
	e.d.Exec(t, `UPDATE users SET last_login_at = now() - CASE name WHEN 'gone' THEN interval '3 days' WHEN 'root' THEN interval '2 days' ELSE interval '1 day' END`)
	for offset, want := range []string{"root", "grp", "gone"} {
		_, body := e.do(root, http.MethodGet, fmt.Sprintf("/api/v1/users?limit=1&sort=last_sign_in&offset=%d", offset), "")
		if got := body["users"].([]any)[0].(map[string]any)["name"]; got != want || body["next_cursor"] != nil {
			t.Errorf("user %d by last sign-in = %v, %v, want %s", offset, got, body["next_cursor"], want)
		}
	}
	if got := actions(byName["root"]["allowed_actions"]); !slices.Equal(got, []string{"set_role", "sign_out"}) {
		t.Errorf("the caller's own moves = %v", got)
	}
	if p := byName["grp"]; p["role_locked"] != true || p["role_group"] != "ops" || slices.Contains(actions(p["allowed_actions"]), "set_role") {
		t.Errorf("a group-role user = %v", p)
	}
	if p := byName["gone"]; p["state"] != "deactivated" || p["deactivated_by"] != "root" || p["personal_items"].(map[string]any)["dashboards"] != float64(1) ||
		!slices.Equal(actions(p["allowed_actions"]), []string{"set_role", "reactivate", "remove"}) {
		t.Errorf("a deactivated user = %v", p)
	}
	for _, q := range []string{"limit=0", "limit=251", "cursor=nope", "offset=-1", "offset=1&cursor=abc", "sort=name", "sort=last_sign_in&cursor=" + firstCursor} {
		if code, _ := e.do(root, http.MethodGet, "/api/v1/users?"+q, ""); code != http.StatusBadRequest {
			t.Errorf("?%s = %d", q, code)
		}
	}
}

func TestAnAdminSetsAManualRoleUnlessItIsLockedOrLeavesNoAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	first := e.user("first", auth.RoleAdmin)
	e.d.Exec(t, `UPDATE workspace_members SET role_source = 'first_user' WHERE user_id = $1`, first.ID)

	code, body := e.do(root, http.MethodPatch, "/api/v1/users/"+pat.ID, `{"role":"viewer"}`)
	if code != http.StatusOK || body["role"] != "viewer" || body["role_source"] != "manual" || body["role_set_by"] != "root" {
		t.Errorf("set viewer = %d %v", code, body)
	}
	if code, body = e.do(root, http.MethodPatch, "/api/v1/users/"+pat.ID, `{"role":null}`); code != http.StatusOK || body["role"] != "editor" || body["role_set_by"] != nil {
		t.Errorf("reset = %d %v", code, body)
	}
	code, body = e.do(root, http.MethodPatch, "/api/v1/users/"+first.ID, `{"role":"viewer"}`)
	if code != http.StatusConflict || body["code"] != "role_locked" || body["error"] != "this role comes from being the first user to sign in and cannot be changed here" || body["state"] != "active" {
		t.Errorf("locked = %d %v", code, body)
	}
	e.d.Exec(t, `UPDATE workspace_members SET role = 'editor', role_source = 'default' WHERE user_id = $1`, first.ID)
	code, body = e.do(root, http.MethodPatch, "/api/v1/users/"+root.ID, `{"role":"editor"}`)
	if code != http.StatusConflict || body["code"] != "last_admin" || !slices.Equal(actions(body["allowed_actions"]), []string{"set_role", "sign_out"}) {
		t.Errorf("last admin = %d %v", code, body)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/v1/users/" + pat.ID, `{"role":"owner"}`},
		{"/api/v1/users/" + pat.ID, `{"role":3}`},
		{"/api/v1/users/" + pat.ID, `{}`},
		{"/api/v1/users/nope", `{"role":"viewer"}`},
	} {
		if code, body := e.do(root, http.MethodPatch, c.path, c.body); code != http.StatusBadRequest || body["code"] != "invalid_request" {
			t.Errorf("PATCH %s %s = %d %v", c.path, c.body, code, body)
		}
	}
	if code, body := e.do(root, http.MethodPatch, "/api/v1/users/"+unknownID, `{"role":"viewer"}`); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("unknown = %d %v", code, body)
	}
	for source, want := range map[string]string{"admin_emails": "OBSERVEBASE_ADMIN_EMAILS", "group": "an identity provider group"} {
		if msg := lockedMessage(auth.RoleSource(source)); !strings.Contains(msg, want) {
			t.Errorf("lockedMessage(%s) = %q", source, msg)
		}
	}
}

func TestSigningSomeoneOutEndsTheirSessionsAndConnectedAgents(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	e.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at, kind) VALUES (sha256('a'), $1, now() + interval '1 hour', 'browser'), (sha256('c'), $1, now() + interval '1 hour', 'cli'), (sha256('b'), $2, now() + interval '1 hour', 'browser')`, pat.ID, root.ID)
	client := e.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ('c', '{http://127.0.0.1/cb}') RETURNING id`)
	e.d.Exec(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'r', now() + interval '1 day')`, client, pat.ID)

	if code, _ := e.do(root, http.MethodDelete, "/api/v1/users/"+pat.ID+"/sessions", ""); code != http.StatusNoContent {
		t.Fatalf("sign out = %d", code)
	}
	if got := e.one(`SELECT (SELECT count(*) FROM sessions WHERE user_id = $1) || ':' || (SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL)`, pat.ID); got != "0:0" {
		t.Errorf("sessions:grants left = %s", got)
	}
	if got := e.one(`SELECT data::text FROM activity`); got != `{"name": "pat", "grants": 1, "sessions": 2}` {
		t.Errorf("activity data = %s", got)
	}
	if code, body := e.do(root, http.MethodDelete, "/api/v1/users/"+unknownID+"/sessions", ""); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("unknown = %d %v", code, body)
	}
	if code, _ := e.do(root, http.MethodDelete, "/api/v1/users/"+root.ID+"/sessions", ""); code != http.StatusNoContent {
		t.Errorf("signing oneself out = %d", code)
	}
}

func TestDeactivateReactivateAndRemoveFollowTheUserLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	userPath := "/api/v1/users/" + pat.ID

	if code, body := e.do(root, http.MethodDelete, userPath, ""); code != http.StatusConflict || body["code"] != "not_deactivated" || body["state"] != "active" {
		t.Errorf("removing an active user = %d %v", code, body)
	}
	if code, body := e.do(root, http.MethodPost, "/api/v1/users/"+root.ID+"/deactivate", ""); code != http.StatusConflict || body["code"] != "cannot_deactivate_self" {
		t.Errorf("self = %d %v", code, body)
	}
	other := auth.Principal{Kind: auth.KindUser, ID: pat.ID, Name: "pat", Role: auth.RoleAdmin, ManagesInstall: true}
	if code, body := e.do(other, http.MethodPost, "/api/v1/users/"+root.ID+"/deactivate", ""); code != http.StatusConflict || body["code"] != "last_admin" {
		t.Errorf("last admin = %d %v", code, body)
	}
	for range 2 {
		if code, body := e.do(root, http.MethodPost, userPath+"/deactivate", ""); code != http.StatusOK || body["state"] != "deactivated" || body["deactivated_by"] != "root" {
			t.Fatalf("deactivate = %d %v", code, body)
		}
	}
	for range 2 {
		if code, body := e.do(root, http.MethodPost, userPath+"/reactivate", ""); code != http.StatusOK || body["state"] != "active" {
			t.Fatalf("reactivate = %d %v", code, body)
		}
	}
	e.do(root, http.MethodPost, userPath+"/deactivate", "")
	if code, _ := e.do(root, http.MethodDelete, userPath, ""); code != http.StatusNoContent {
		t.Fatalf("remove = %d", code)
	}
	if n := e.one(`SELECT count(*)::text FROM users WHERE id = $1`, pat.ID); n != "0" {
		t.Error("the removed user is still stored")
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, userPath},
		{http.MethodPost, userPath + "/deactivate"},
		{http.MethodPost, userPath + "/reactivate"},
	} {
		if code, body := e.do(root, c.method, c.path, ""); code != http.StatusNotFound || body["code"] != "not_found" {
			t.Errorf("%s %s after removal = %d %v", c.method, c.path, code, body)
		}
	}
	want := []string{"user.deactivated", "user.reactivated", "user.deactivated", "user.removed"}
	if got := e.activity(); !slices.Equal(got, want) {
		t.Errorf("activity = %v, want %v", got, want)
	}
}

func TestInvitesAreSavedOncePerEmailAndRefusedForMembersAndDisallowedDomains(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	code, created := e.do(root, http.MethodPost, "/api/v1/invites", `{"email":" vera@example.com ","role":"viewer"}`)
	if code != http.StatusCreated || created["email"] != "vera@example.com" || created["sign_in_url"] != "http://observebase.test/login" || created["invited_by"] != "root" {
		t.Fatalf("invite = %d %v", code, created)
	}
	if code, body := e.do(root, http.MethodPost, "/api/v1/invites", `{"email":"vera@example.com","role":"editor"}`); code != http.StatusOK || body["role"] != "editor" || body["id"] != created["id"] {
		t.Errorf("re-invite = %d %v", code, body)
	}
	if code, _ := e.do(root, http.MethodPost, "/api/v1/invites", `{"email":"vera@example.com","role":"editor"}`); code != http.StatusOK {
		t.Errorf("same invite = %d", code)
	}
	e.do(root, http.MethodPost, "/api/v1/invites", `{"email":"olga@example.com","role":"admin"}`)
	cases := []struct {
		body   string
		status int
		code   string
	}{
		{`{"email":"root@example.com","role":"viewer"}`, http.StatusConflict, "already_member"},
		{`{"email":"eve@other.example","role":"viewer"}`, http.StatusUnprocessableEntity, "email_domain_not_allowed"},
		{`{"email":"not an email","role":"viewer"}`, http.StatusBadRequest, "invalid_request"},
		{`{"email":"vera@example.com"}`, http.StatusBadRequest, "invalid_request"},
		{`{"email":"vera@example.com","role":"owner"}`, http.StatusBadRequest, "invalid_request"},
	}
	for _, c := range cases {
		if code, body := e.do(root, http.MethodPost, "/api/v1/invites", c.body); code != c.status || body["code"] != c.code {
			t.Errorf("%s = %d %v, want %d %s", c.body, code, body, c.status, c.code)
		}
	}

	code, page := e.do(root, http.MethodGet, "/api/v1/invites?limit=1", "")
	if code != http.StatusOK || len(page["invites"].([]any)) != 1 || page["next_cursor"] == nil {
		t.Fatalf("first page = %d %v", code, page)
	}
	_, rest := e.do(root, http.MethodGet, "/api/v1/invites?limit=1&cursor="+page["next_cursor"].(string), "")
	if len(rest["invites"].([]any)) != 1 || rest["next_cursor"] != nil || rest["total_count"] != page["total_count"] {
		t.Errorf("second page = %v", rest)
	}
	if _, offsetPage := e.do(root, http.MethodGet, "/api/v1/invites?limit=1&offset=1", ""); len(offsetPage["invites"].([]any)) != 1 || offsetPage["total_count"] != float64(2) {
		t.Errorf("an offset page = %v", offsetPage)
	}
	if code, _ := e.do(root, http.MethodGet, "/api/v1/invites?offset=1&cursor="+page["next_cursor"].(string), ""); code != http.StatusBadRequest {
		t.Errorf("an offset with a cursor = %d", code)
	}
	if code, _ := e.do(root, http.MethodGet, "/api/v1/invites?cursor=zz", ""); code != http.StatusBadRequest {
		t.Errorf("bad cursor = %d", code)
	}

	path := "/api/v1/invites/" + created["id"].(string)
	if code, _ := e.do(root, http.MethodDelete, path, ""); code != http.StatusNoContent {
		t.Errorf("withdraw = %d", code)
	}
	if code, body := e.do(root, http.MethodDelete, path, ""); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("withdraw again = %d %v", code, body)
	}
	want := []string{"user.invited", "user.invite_updated", "user.invited", "user.invite_withdrawn"}
	if got := e.activity(); !slices.Equal(got, want) {
		t.Errorf("activity = %v, want %v", got, want)
	}
}

func TestAnInviteIsNotAMemberInAnyCountOrList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	if code, _ := e.do(root, http.MethodPost, "/api/v1/invites", `{"email":"vera@example.com","role":"viewer"}`); code != http.StatusCreated {
		t.Fatalf("invite = %d", code)
	}
	ctx := t.Context()
	q := e.d.Queries()
	if n, err := q.CountUsers(ctx); err != nil || n != 1 {
		t.Errorf("CountUsers = %d, %v, want the one signed-in user", n, err)
	}
	if rows, err := q.ListUsers(ctx, dbsqlc.ListUsersParams{RowLimit: 10}); err != nil || len(rows) != 1 {
		t.Errorf("ListUsers = %d rows, %v", len(rows), err)
	}
	if n, err := q.CountInvites(ctx); err != nil || n != 1 {
		t.Errorf("CountInvites = %d, %v", n, err)
	}
}

func TestTeamsAndTheirMembersAreRecordedInTheAuditTrail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	code, team := e.do(root, http.MethodPost, "/api/v1/teams", `{"name":"  SRE  "}`)
	if code != http.StatusCreated || team["name"] != "SRE" || team["created_by"] != "root" || len(team["members"].([]any)) != 0 {
		t.Fatalf("create = %d %v", code, team)
	}
	teamPath := "/api/v1/teams/" + team["id"].(string)
	for _, c := range []struct {
		body   string
		status int
		code   string
	}{
		{`{"name":"sre"}`, http.StatusConflict, "team_exists"},
		{`{"name":"  "}`, http.StatusBadRequest, "invalid_request"},
		{`{"name":"a\u0007b"}`, http.StatusBadRequest, "invalid_request"},
		{`{"name":"` + strings.Repeat("n", 101) + `"}`, http.StatusBadRequest, "invalid_request"},
	} {
		if code, body := e.do(root, http.MethodPost, "/api/v1/teams", c.body); code != c.status || body["code"] != c.code {
			t.Errorf("%s = %d %v", c.body, code, body)
		}
	}

	for range 2 {
		code, body := e.do(root, http.MethodPut, teamPath+"/members/"+pat.ID, "")
		if members := body["members"].([]any); code != http.StatusOK || len(members) != 1 || members[0].(map[string]any)["email"] != "pat@example.com" {
			t.Fatalf("add member = %d %v", code, body)
		}
	}
	if code, body := e.do(root, http.MethodPut, teamPath+"/members/"+unknownID, ""); code != http.StatusNotFound || body["error"] != "user not found" {
		t.Errorf("unknown user = %d %v", code, body)
	}
	if code, body := e.do(root, http.MethodPut, "/api/v1/teams/"+unknownID+"/members/"+pat.ID, ""); code != http.StatusNotFound || body["error"] != "user group not found" {
		t.Errorf("unknown team = %d %v", code, body)
	}
	_, list := e.do(root, http.MethodGet, "/api/v1/teams", "")
	if teams := list["teams"].([]any); len(teams) != 1 || len(teams[0].(map[string]any)["members"].([]any)) != 1 {
		t.Errorf("list = %v", list)
	}
	if code, body := e.do(root, http.MethodDelete, teamPath+"/members/"+pat.ID, ""); code != http.StatusOK || len(body["members"].([]any)) != 0 {
		t.Errorf("remove member = %d %v", code, body)
	}
	if code, _ := e.do(root, http.MethodDelete, "/api/v1/teams/"+unknownID+"/members/"+pat.ID, ""); code != http.StatusNotFound {
		t.Errorf("remove from an unknown team = %d", code)
	}
	if code, _ := e.do(root, http.MethodDelete, teamPath, ""); code != http.StatusNoContent {
		t.Errorf("delete = %d", code)
	}
	if code, body := e.do(root, http.MethodDelete, teamPath, ""); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("delete again = %d %v", code, body)
	}

	adds := e.d.AuditEvents(t, "team.member_add")
	if len(adds) != 2 || adds[0].Reason != "" || adds[1].Reason != "no_change" || adds[0].TargetKind != "team" || adds[0].Data["user_name"] != "pat" {
		t.Errorf("member_add events = %+v", adds)
	}
	for _, action := range []string{"team.create", "team.member_remove", "team.delete"} {
		if ev := e.d.AuditEvents(t, action); len(ev) != 1 || ev[0].TargetID != team["id"] {
			t.Errorf("%s events = %+v", action, ev)
		}
	}
}

func TestATeamIsReadAndRenamedWithoutLosingItsMembers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	_, team := e.do(root, http.MethodPost, "/api/v1/teams", `{"name":"SRE"}`)
	_, other := e.do(root, http.MethodPost, "/api/v1/teams", `{"name":"Ops"}`)
	path := "/api/v1/teams/" + team["id"].(string)
	e.do(root, http.MethodPut, path+"/members/"+pat.ID, "")

	if code, body := e.do(root, http.MethodGet, path, ""); code != http.StatusOK || body["name"] != "SRE" || len(body["members"].([]any)) != 1 {
		t.Errorf("get = %d %v", code, body)
	}
	if code, body := e.do(root, http.MethodGet, "/api/v1/teams/"+unknownID, ""); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("get unknown = %d %v", code, body)
	}
	if code, body := e.do(pat, http.MethodGet, path, ""); code != http.StatusForbidden {
		t.Errorf("get as an editor = %d %v", code, body)
	}
	if code, body := e.do(pat, http.MethodPatch, path, `{"name":"x"}`); code != http.StatusForbidden {
		t.Errorf("rename as an editor = %d %v", code, body)
	}

	code, body := e.do(root, http.MethodPatch, path, `{"name":"  Platform  "}`)
	if members := body["members"].([]any); code != http.StatusOK || body["name"] != "Platform" || body["id"] != team["id"] || len(members) != 1 {
		t.Fatalf("rename = %d %v", code, body)
	}
	if code, body := e.do(root, http.MethodPatch, path, `{"name":"PLATFORM"}`); code != http.StatusOK || body["name"] != "PLATFORM" {
		t.Errorf("change only the case = %d %v", code, body)
	}
	if code, _ := e.do(root, http.MethodPatch, path, `{"name":"PLATFORM"}`); code != http.StatusOK {
		t.Errorf("the same name = %d", code)
	}
	for _, c := range []struct {
		path, body string
		status     int
		code       string
	}{
		{path, `{"name":"ops"}`, http.StatusConflict, "team_exists"},
		{path, `{"name":"  "}`, http.StatusBadRequest, "invalid_request"},
		{path, `{"name":"a\u0007b"}`, http.StatusBadRequest, "invalid_request"},
		{path, `{"name":"` + strings.Repeat("n", 101) + `"}`, http.StatusBadRequest, "invalid_request"},
		{path, `{"name":"x","extra":1}`, http.StatusBadRequest, "invalid_request"},
		{"/api/v1/teams/" + unknownID, `{"name":"x"}`, http.StatusNotFound, "not_found"},
	} {
		if code, body := e.do(root, http.MethodPatch, c.path, c.body); code != c.status || body["code"] != c.code {
			t.Errorf("%s %s = %d %v", c.path, c.body, code, body)
		}
	}
	if _, kept := e.do(root, http.MethodGet, "/api/v1/teams/"+other["id"].(string), ""); kept["name"] != "Ops" {
		t.Errorf("the other team = %v", kept)
	}

	renames := e.d.AuditEvents(t, "team.rename")
	if len(renames) != 2 || renames[0].TargetID != team["id"] || renames[0].Data["from_name"] != "SRE" || renames[1].Data["from_name"] != "Platform" {
		t.Errorf("team.rename events = %+v", renames)
	}
}

func TestATeamCountCapsNewTeams(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	e.d.Exec(t, `INSERT INTO teams (name, workspace_id) SELECT 'team-' || n, '00000000-0000-0000-0000-000000000001' FROM generate_series(1, $1::int) n`, maxTeams)
	if code, body := e.do(root, http.MethodPost, "/api/v1/teams", `{"name":"one more"}`); code != http.StatusUnprocessableEntity || body["code"] != "too_many_teams" {
		t.Errorf("past the cap = %d %v", code, body)
	}
}

func TestTheUserMachineOffersMovesOnlyToSignedInAdmins(t *testing.T) {
	t.Parallel()
	admin := auth.Principal{Kind: auth.KindUser, ID: "a", Role: auth.RoleAdmin, ManagesInstall: true}
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: "k", Role: auth.RoleAdmin, ManagesInstall: true}
	if got := allowedActions(facts{state: StateActive, caller: key}); len(got) != 0 {
		t.Errorf("a key is offered %v", got)
	}
	workspaceAdmin := auth.Principal{Kind: auth.KindUser, ID: "w", Role: auth.RoleAdmin}
	if got := allowedActions(facts{state: StateActive, caller: workspaceAdmin}); !slices.Equal(got, []Action{ActionSetRole}) {
		t.Errorf("a workspace Admin who is not a Superuser is offered %v, want only set_role", got)
	}
	if got := allowedActions(facts{state: StateDeactivated, caller: workspaceAdmin}); !slices.Equal(got, []Action{ActionSetRole}) {
		t.Errorf("a workspace Admin is offered %v on a deactivated user, want only set_role", got)
	}
	if got := allowedActions(facts{state: StateActive, caller: admin}); !slices.Equal(got, []Action{ActionSetRole, ActionSignOut, ActionDeactivate}) {
		t.Errorf("active = %v", got)
	}
	if got := allowedActions(facts{state: StateRemoved, caller: admin}); len(got) != 0 {
		t.Errorf("removed = %v", got)
	}
}

func TestRemovingAUserRecordsItInTheWorkspaceOfTheRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	b := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, b.ID)
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, b.ID, pat.ID)
	userPath := "/api/v1/users/" + pat.ID
	e.doIn(b, root, http.MethodPost, userPath+"/deactivate", "")
	if code, _ := e.doIn(b, root, http.MethodDelete, userPath, ""); code != http.StatusNoContent {
		t.Fatalf("remove in workspace B = %d", code)
	}
	if got := e.one(`SELECT workspace_id::text FROM activity WHERE type = 'user.removed'`); got != b.ID.String() {
		t.Errorf("the removal was recorded in %s, want workspace B", got)
	}
}

func inSecondWorkspaceOf(e env, userID string) workspace.Workspace {
	e.t.Helper()
	b := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(e.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'B')`, b.ID)
	e.d.Exec(e.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, b.ID, userID)
	client := e.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ('c', '{http://127.0.0.1/cb}') RETURNING id`)
	for _, w := range []string{workspace.DefaultID, b.ID.String()} {
		e.d.Exec(e.t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'r', now() + interval '1 day')`, w, client, userID)
		e.d.Exec(e.t, `INSERT INTO oauth_codes (workspace_id, code_hash, client_id, user_id, redirect_uri, code_challenge, resource, expires_at) VALUES ($1::uuid, sha256(convert_to($1::text, 'UTF8')), $2, $3, 'http://127.0.0.1/cb', 'c', 'r', now() + interval '1 minute')`, w, client, userID)
	}
	return b
}

func TestSigningSomeoneOutEndsTheirConnectedAgentsInEveryWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	b := inSecondWorkspaceOf(e, pat.ID)

	if code, _ := e.doIn(b, root, http.MethodDelete, "/api/v1/users/"+pat.ID+"/sessions", ""); code != http.StatusNoContent {
		t.Fatalf("sign out = %d", code)
	}
	if got := e.one(`SELECT (SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL) || ':' || (SELECT count(*) FROM oauth_codes WHERE used_at IS NULL)`); got != "0:0" {
		t.Errorf("live grants:codes left across workspaces = %s", got)
	}
	if got := e.one(`SELECT data::text FROM activity`); got != `{"name": "pat", "grants": 2, "sessions": 0}` {
		t.Errorf("activity data = %s", got)
	}
}

func TestDeactivatingSomeoneEndsTheirConnectedAgentsInEveryWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	b := inSecondWorkspaceOf(e, pat.ID)

	if code, body := e.doIn(b, root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", ""); code != http.StatusOK {
		t.Fatalf("deactivate = %d %v", code, body)
	}
	if got := e.one(`SELECT (SELECT count(*) FROM oauth_grants WHERE revoked_at IS NULL) || ':' || (SELECT count(*) FROM oauth_codes WHERE used_at IS NULL)`); got != "0:0" {
		t.Errorf("live grants:codes left across workspaces = %s", got)
	}
	if got := e.one(`SELECT data::text FROM activity WHERE type = 'user.deactivated'`); got != `{"name": "pat", "grants": 2, "sessions": 0}` {
		t.Errorf("activity data = %s", got)
	}
}

func TestARevokeThatFailsIsReportedAndLeavesTheGrantsToBeRevokedAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	inSecondWorkspaceOf(e, pat.ID)
	e.d.Exec(t, `CREATE FUNCTION refuse_revoke() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'revoke refused'; END $$`)
	e.d.Exec(t, `CREATE TRIGGER refuse_revoke BEFORE UPDATE ON oauth_grants FOR EACH ROW EXECUTE FUNCTION refuse_revoke()`)

	if code, _ := e.do(root, http.MethodDelete, "/api/v1/users/"+pat.ID+"/sessions", ""); code != http.StatusInternalServerError {
		t.Errorf("sign out with a failing revoke = %d", code)
	}
	if code, _ := e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", ""); code != http.StatusInternalServerError {
		t.Errorf("deactivate with a failing revoke = %d", code)
	}
	e.d.Exec(t, `DROP TRIGGER refuse_revoke ON oauth_grants`)
	if code, body := e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", ""); code != http.StatusOK {
		t.Fatalf("deactivate again = %d %v", code, body)
	}
	if got := e.one(`SELECT count(*)::text FROM oauth_grants WHERE revoked_at IS NULL`); got != "0" {
		t.Errorf("%s live grants left after the retry", got)
	}
}

func TestOnlyAMemberOfTheWorkspaceIsRefusedAnInviteOrShownAsJoined(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	away := e.user("away", auth.RoleEditor)
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, away.ID)
	if code, body := e.do(root, http.MethodPost, "/api/v1/invites", `{"email":"away@example.com","role":"viewer"}`); code != http.StatusCreated || body["member"] != false {
		t.Fatalf("inviting someone who signed in but is not a member = %d %v", code, body)
	}
	listed := func() any {
		_, page := e.do(root, http.MethodGet, "/api/v1/invites", "")
		return page["invites"].([]any)[0].(map[string]any)["member"]
	}
	if got := listed(); got != false {
		t.Errorf("an invite of a non-member is listed with member %v", got)
	}
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'viewer')`, away.ID)
	if got := listed(); got != true {
		t.Errorf("an invite of someone who joined is listed with member %v", got)
	}
}

func TestInMultiModeOnlyAnInstallSuperuserEndsOrRestoresSomeonesAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	workspaceAdmin := root
	workspaceAdmin.ManagesInstall = false
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/users/" + pat.ID + "/sessions"},
		{http.MethodPost, "/api/v1/users/" + pat.ID + "/deactivate"},
		{http.MethodPost, "/api/v1/users/" + pat.ID + "/reactivate"},
		{http.MethodDelete, "/api/v1/users/" + pat.ID},
	} {
		if code, body := e.do(workspaceAdmin, c.method, c.path, ""); code != http.StatusForbidden || body["code"] != "forbidden_role" || body["needed_role"] != "superuser" {
			t.Errorf("a workspace Admin on %s %s = %d %v", c.method, c.path, code, body)
		}
	}
	if code, body := e.do(workspaceAdmin, http.MethodPatch, "/api/v1/users/"+pat.ID, `{"role":"viewer"}`); code != http.StatusOK {
		t.Errorf("a workspace Admin setting a role = %d %v", code, body)
	}
	if code, body := e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", ""); code != http.StatusOK || body["state"] != "deactivated" {
		t.Errorf("A Superuser deactivating = %d %v", code, body)
	}
}

func TestInMultiModeAnInstallSuperuserReachesSomeoneWhoIsOnlyInAnotherWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	root := e.user("root", auth.RoleAdmin)
	other := uuid.New()
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'b', 'b')`, other)
	bob := e.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', 'bob', 'bob@example.com', 'bob') RETURNING id) INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, 'admin' FROM u RETURNING user_id`, other)
	e.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256('bob'), $1, now() + interval '1 hour')`, bob)
	users := "/api/v1/users/" + bob

	if code, body := e.do(root, http.MethodPost, users+"/deactivate", ""); code != http.StatusConflict || body["code"] != "last_admin" || body["state"] != "active" || !slices.Equal(actions(body["allowed_actions"]), []string{"sign_out", "deactivate"}) {
		t.Errorf("deactivating the only Admin of another workspace = %d %v", code, body)
	}
	e.d.Exec(t, `UPDATE workspace_members SET role = 'editor' WHERE user_id = $1`, bob)
	if code, body := e.do(root, http.MethodDelete, users+"/sessions", ""); code != http.StatusNoContent {
		t.Errorf("signing out = %d %v", code, body)
	}
	if got := e.one(`SELECT count(*)::text FROM sessions WHERE user_id = $1`, bob); got != "0" {
		t.Errorf("sessions left after signing out = %s", got)
	}
	for _, step := range []string{"/deactivate", "/reactivate", "/deactivate"} {
		if code, body := e.do(root, http.MethodPost, users+step, ""); code != http.StatusNoContent {
			t.Errorf("%s = %d %v", step, code, body)
		}
	}
	if code, body := e.do(root, http.MethodDelete, users+"/sessions", ""); code != http.StatusNotFound {
		t.Errorf("signing out a deactivated user = %d %v", code, body)
	}
	if code, body := e.do(root, http.MethodDelete, users, ""); code != http.StatusNoContent {
		t.Errorf("deleting = %d %v", code, body)
	}
	if got := e.activity(); len(got) != 0 {
		t.Errorf("a change to a user across workspaces wrote workspace activity %v", got)
	}
	if code, body := e.do(root, http.MethodPost, users+"/deactivate", ""); code != http.StatusNotFound {
		t.Errorf("deactivating someone deleted = %d %v", code, body)
	}
}

func (e env) auditActions(scope string) string {
	e.t.Helper()
	return e.one(`SELECT coalesce(string_agg(action, ',' ORDER BY occurred_at, seq), '') FROM audit_events WHERE scope = '` + scope + `' AND action LIKE 'user.%'`)
}

func (e env) changeAcrossWorkspaces(in workspace.Workspace, by auth.Principal, user string) {
	e.t.Helper()
	users := "/api/v1/users/" + user
	for _, step := range []struct{ method, path string }{
		{http.MethodDelete, users + "/sessions"},
		{http.MethodPost, users + "/deactivate"},
		{http.MethodPost, users + "/reactivate"},
		{http.MethodPost, users + "/deactivate"},
		{http.MethodDelete, users},
	} {
		if code, body := e.doIn(in, by, step.method, step.path, ""); code < 200 || code > 299 {
			e.t.Errorf("%s %s = %d %v", step.method, step.path, code, body)
		}
	}
}

const userChanges = "user.sign_out_everywhere,user.deactivate,user.reactivate,user.deactivate,user.remove"

func TestInMultiModeAUserChangeAtTheRootIsAnInstallAuditEventOnly(t *testing.T) {
	e := newEnv(t, true)
	audit.Install(audit.New(audit.Config{DB: e.d.DB, Multi: true}))
	t.Cleanup(func() { audit.Install(nil) })
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	e.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256('pat'), $1, now() + interval '1 hour')`, pat.ID)
	workspaceAdmin := root
	workspaceAdmin.ManagesInstall = false
	users := "/api/v1/users/" + pat.ID
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, users + "/sessions"},
		{http.MethodPost, users + "/deactivate"},
		{http.MethodPost, users + "/reactivate"},
		{http.MethodDelete, users},
	} {
		if code, body := e.doIn(workspace.Nowhere(), workspaceAdmin, c.method, c.path, ""); code != http.StatusForbidden || body["code"] != "forbidden_role" {
			t.Errorf("a workspace-only Admin at the root on %s %s = %d %v", c.method, c.path, code, body)
		}
	}

	e.changeAcrossWorkspaces(workspace.Nowhere(), root, pat.ID)
	if got := e.activity(); len(got) != 0 {
		t.Errorf("a change at the root wrote workspace activity %v", got)
	}
	if got := e.auditActions("install"); got != userChanges {
		t.Errorf("install audit = %q, want %q", got, userChanges)
	}
	if got := e.auditActions("workspace"); got != "" {
		t.Errorf("a workspace's audit trail holds %q", got)
	}
}

func TestInSingleModeAUserChangeStaysInTheWorkspaceLog(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	e.changeAcrossWorkspaces(workspace.Default(), root, pat.ID)
	if got := e.activity(); !slices.Equal(got, []string{"user.signed_out_everywhere", "user.deactivated", "user.reactivated", "user.deactivated", "user.removed"}) {
		t.Errorf("activity = %v", got)
	}
	if got := e.one(`SELECT string_agg(DISTINCT workspace_id::text, ',') FROM activity`); got != workspace.DefaultID {
		t.Errorf("activity recorded in %s, want the default workspace", got)
	}
	if got := e.auditActions("workspace"); got != userChanges {
		t.Errorf("workspace audit = %q, want %q", got, userChanges)
	}
	if got := e.auditActions("install"); got != "" {
		t.Errorf("single mode wrote install audit %q", got)
	}
}

func TestInSingleModeAUserOutsideTheWorkspaceIsNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	bob := e.one(`INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', 'bob', 'bob@example.com', 'bob') RETURNING id`)
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/users/" + bob + "/sessions"},
		{http.MethodPost, "/api/v1/users/" + bob + "/deactivate"},
		{http.MethodPost, "/api/v1/users/" + bob + "/reactivate"},
	} {
		if code, body := e.do(root, c.method, c.path, ""); code != http.StatusNotFound {
			t.Errorf("%s %s = %d %v", c.method, c.path, code, body)
		}
	}
}

func TestDeactivationRefusesTheLastAdminOfAnyOfTheirWorkspaces(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	soleAdmin := func(slug, state string) workspace.Workspace {
		w := workspace.Workspace{ID: uuid.New()}
		e.d.Exec(t, `INSERT INTO workspaces (id, slug, name, state) VALUES ($1, $2, $2, $3)`, w.ID, slug, state)
		e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, w.ID, pat.ID)
		return w
	}
	for _, w := range []workspace.Workspace{soleAdmin("b", "active"), soleAdmin("paused", "suspended")} {
		if code, body := e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", ""); code != http.StatusConflict || body["code"] != "last_admin" {
			t.Errorf("deactivating the only Admin of an active or suspended workspace from the first workspace = %d %v", code, body)
		}
		e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, w.ID, root.ID)
	}
	soleAdmin("gone", "deleting")
	if code, body := e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", ""); code != http.StatusOK || body["state"] != "deactivated" {
		t.Errorf("deactivating once only a deleting workspace has no other Admin = %d %v", code, body)
	}
}

func TestRemovingAUserDropsTheirDatasourceRequestsFromTheListAndTheInbox(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.user("root", auth.RoleAdmin)
	pat := e.user("pat", auth.RoleEditor)
	source := e.one(`INSERT INTO datasources (workspace_id, uid, type, name, config, audience) VALUES ('00000000-0000-0000-0000-000000000001', 'secret', 'loki', 'Logs', '{}', 'admins') RETURNING id::text`)
	seq := e.one(`INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name) VALUES ('00000000-0000-0000-0000-000000000001', 'datasource_access.requested', 'datasource_access', '0190a0a0-0000-7000-8000-0000000000aa', 'user', $1, 'pat') RETURNING seq::text`, pat.ID)
	e.d.Exec(t, `INSERT INTO access_requests (workspace_id, id, datasource_id, requester_kind, requester_id, requester_name, granters, activity_seq)
		VALUES ('00000000-0000-0000-0000-000000000001', '0190a0a0-0000-7000-8000-0000000000aa', $1, 'user', $2, 'pat', '{}', $3::bigint)`, source, pat.ID, seq)
	shown := func() string {
		return e.one(`SELECT (SELECT count(*) FROM access_requests r JOIN datasources d ON d.id = r.target_id WHERE d.uid = 'secret' AND access_request_open(r))::text || ',' ||
			coalesce((SELECT inbox_reason(a, $1, '{}', '') FROM activity a WHERE a.seq = $2::bigint), '-')`, root.ID, seq)
	}
	if got := shown(); got != "1,datasource_access" {
		t.Fatalf("before removal the request is %s, want listed and in the Admin's inbox", got)
	}
	e.do(root, http.MethodPost, "/api/v1/users/"+pat.ID+"/deactivate", "")
	if code, _ := e.do(root, http.MethodDelete, "/api/v1/users/"+pat.ID, ""); code != http.StatusNoContent {
		t.Fatalf("remove = %d", code)
	}
	if got := shown(); got != "0,-" {
		t.Errorf("after removal the request is %s, want gone from the list and the inbox", got)
	}
}

func TestOnlyASuperuserEndsOrRestoresASuperusersAccess(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("pat", auth.RoleAdmin)
	boss := e.user("boss", auth.RoleAdmin)
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, boss.ID)
	second := e.user("second", auth.RoleViewer)
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, second.ID)
	superuser := boss
	superuser.Role, superuser.InstallSuperuser = auth.RoleSuperuser, true

	_, listed := e.do(admin, http.MethodGet, "/api/v1/users", "")
	for _, item := range listed["users"].([]any) {
		u := item.(map[string]any)
		if u["id"] != second.ID {
			continue
		}
		if got := actions(u["allowed_actions"]); u["superuser"] != true || u["superuser_source"] != "manual" || !slices.Equal(got, []string{"set_role"}) {
			t.Errorf("a Superuser as an Admin sees them = %v, moves %v", u, got)
		}
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, "/api/v1/users/" + second.ID + "/sessions"},
		{http.MethodPost, "/api/v1/users/" + second.ID + "/deactivate"},
		{http.MethodPost, "/api/v1/users/" + second.ID + "/reactivate"},
		{http.MethodDelete, "/api/v1/users/" + second.ID},
	} {
		if code, body := e.do(admin, c.method, c.path, ""); code != http.StatusForbidden || body["needed_role"] != "superuser" {
			t.Errorf("an Admin on %s %s of a Superuser = %d %v", c.method, c.path, code, body)
		}
	}
	if code, body := e.do(superuser, http.MethodPost, "/api/v1/users/"+second.ID+"/deactivate", ""); code != http.StatusOK || body["state"] != "deactivated" {
		t.Errorf("a Superuser deactivating a Superuser = %d %v", code, body)
	}
	if code, body := e.do(admin, http.MethodPost, "/api/v1/users/"+boss.ID+"/deactivate", ""); code != http.StatusForbidden {
		t.Errorf("an Admin deactivating the last Superuser = %d %v", code, body)
	}
}
