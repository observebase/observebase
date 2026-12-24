package workspaces

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

const first = "00000000-0000-0000-0000-000000000001"

type api struct {
	env
	routes http.Handler
	root   string
}

func newAPI(t *testing.T) api {
	t.Helper()
	e := newEnv(t)
	a := api{env: e}
	a.root = a.user("root")
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, a.root)
	service := extensiontest.Workspaces(t, e.d, e.svc.logger)
	a.routes = extensiontest.Serve(extensiontest.Superuser(a.root, "root"), NewHandler(New(e.d.DB, service, e.svc.admit, e.svc.logger), e.d.DB, service))
	return a
}

func (a api) user(name string) string {
	a.t.Helper()
	return a.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $2, id, 'viewer' FROM u) SELECT id::text FROM u`, name, first)
}

func (a api) do(method, path, body string) (int, map[string]any) {
	a.t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequestWithContext(a.t.Context(), method, "/api/v1"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	a.routes.ServeHTTP(w, r)
	var out map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			a.t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
		}
	}
	return w.Code, out
}

func (a api) expect(method, path, body string, status int, code string) map[string]any {
	a.t.Helper()
	got, out := a.do(method, path, body)
	var wantCode any
	if code != "" {
		wantCode = code
	}
	if got != status || out["code"] != wantCode {
		a.t.Fatalf("%s %s %s = %d %v, want %d %s", method, path, body, got, out, status, code)
	}
	return out
}

func TestInstallSuperusersCreateRenameSuspendAndDeleteWorkspaces(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	created := a.expect(http.MethodPost, "/workspaces", `{"slug":"payments","name":" Payments "}`, http.StatusCreated, "")
	if created["slug"] != "payments" || created["name"] != "Payments" || created["state"] != "active" || created["first"] != false || created["member_count"] != 0.0 {
		t.Errorf("created = %v", created)
	}
	id := created["id"].(string)
	a.expect(http.MethodPost, "/workspaces", `{"slug":"payments","name":"Again"}`, http.StatusConflict, "slug_taken")
	a.expect(http.MethodPost, "/workspaces", `{"slug":"Pay","name":"Pay"}`, http.StatusBadRequest, "invalid_request")

	_, listed := a.do(http.MethodGet, "/workspaces", "")
	all := listed["workspaces"].([]any)
	if len(all) != 2 || all[0].(map[string]any)["first"] != true || all[1].(map[string]any)["id"] != id {
		t.Fatalf("listed = %v", listed)
	}
	if got := all[0].(map[string]any)["allowed_actions"]; !equalJSON(got, []string{"rename"}) {
		t.Errorf("the first workspace allows %v", got)
	}

	changed := a.expect(http.MethodPatch, "/workspaces/"+id, `{"name":"Pay","state":"suspended"}`, http.StatusOK, "")
	if changed["name"] != "Pay" || changed["state"] != "suspended" || !equalJSON(changed["allowed_actions"], []string{"rename", "resume", "delete"}) {
		t.Errorf("changed = %v", changed)
	}
	a.expect(http.MethodPatch, "/workspaces/"+id, `{"state":"suspended"}`, http.StatusOK, "")
	a.expect(http.MethodPatch, "/workspaces/"+id, `{"state":"deleting"}`, http.StatusBadRequest, "invalid_request")
	a.expect(http.MethodPatch, "/workspaces/"+id, `{"state":"active"}`, http.StatusOK, "")

	a.expect(http.MethodPatch, "/workspaces/"+first, `{"state":"suspended"}`, http.StatusConflict, "first_workspace")
	if renamed := a.expect(http.MethodPatch, "/workspaces/"+first, `{"name":"Main"}`, http.StatusOK, ""); renamed["name"] != "Main" || renamed["state"] != "active" {
		t.Errorf("renamed first = %v", renamed)
	}
	a.expect(http.MethodDelete, "/workspaces/"+first, "", http.StatusConflict, "first_workspace")

	if deleted := a.expect(http.MethodDelete, "/workspaces/"+id, "", http.StatusOK, ""); deleted["state"] != "deleting" || !equalJSON(deleted["allowed_actions"], []string{}) {
		t.Errorf("deleted = %v", deleted)
	}
	a.expect(http.MethodDelete, "/workspaces/"+id, "", http.StatusConflict, "invalid_transition")
	a.expect(http.MethodPatch, "/workspaces/"+id, `{"name":"Late"}`, http.StatusConflict, "invalid_transition")
	a.expect(http.MethodPatch, "/workspaces/"+uuid.NewString(), `{"name":"Nobody"}`, http.StatusNotFound, "not_found")
	if got := a.one(`SELECT name FROM workspaces WHERE id = $1`, id); got != "Pay" {
		t.Errorf("a deleting workspace was renamed to %s", got)
	}
}

func TestRemovingAMemberTakesTheirTeamsFolderGrantsAndConnectionsInThatWorkspaceOnly(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	pay := a.add("payments").String()
	pat := a.user("pat")
	members := "/workspaces/" + pay + "/members/"

	added := a.expect(http.MethodPut, members+pat, `{"role":"editor"}`, http.StatusOK, "")
	if added["role"] != "editor" || added["role_source"] != "manual" || added["role_locked"] != false {
		t.Errorf("added = %v", added)
	}
	a.expect(http.MethodPut, members+pat, `{"role":"viewer"}`, http.StatusOK, "")
	a.expect(http.MethodPut, members+pat, `{"role":"owner"}`, http.StatusBadRequest, "invalid_request")
	a.expect(http.MethodPut, members+uuid.NewString(), `{"role":"viewer"}`, http.StatusNotFound, "not_found")
	for action, want := range map[string]string{"member.add": "editor", "member.set_role": "viewer"} {
		events := a.d.AuditEvents(t, action)
		if len(events) != 1 || events[0].TargetID != pay || events[0].Data["user_id"] != pat || events[0].Data["role"] != want {
			t.Errorf("%s events = %+v", action, events)
		}
	}

	for _, ws := range []string{first, pay} {
		team := a.one(`INSERT INTO teams (workspace_id, name, created_by_name) VALUES ($1, 'oncall', 'root') RETURNING id::text`, ws)
		a.d.Exec(t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ($1, $2, $3)`, ws, team, pat)
		folder := a.one(`INSERT INTO folders (workspace_id, title) VALUES ($1, 'Shared') RETURNING id::text`, ws)
		a.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ($1, $2, $3, 'edit')`, ws, folder, pat)
		client := a.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ($1, '{http://127.0.0.1/cb}') RETURNING id::text`, "agent-"+ws)
		a.d.Exec(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'https://observebase.example/mcp', now() + interval '1 day')`, ws, client, pat)
	}

	a.expect(http.MethodDelete, members+pat, "", http.StatusNoContent, "")
	held := func(ws string) string {
		return a.one(`SELECT (SELECT count(*) FROM workspace_members WHERE workspace_id = $1 AND user_id = $2) || ':' ||
			(SELECT count(*) FROM team_members WHERE workspace_id = $1 AND user_id = $2) || ':' ||
			(SELECT count(*) FROM folder_permissions WHERE workspace_id = $1 AND user_id = $2) || ':' ||
			(SELECT count(*) FROM oauth_grants WHERE workspace_id = $1 AND user_id = $2 AND revoked_at IS NULL)`, ws, pat)
	}
	if got := held(pay); got != "0:0:0:0" {
		t.Errorf("in the workspace pat keeps membership:teams:folders:grants %s", got)
	}
	if got := held(first); got != "1:1:1:1" {
		t.Errorf("in the first workspace pat keeps %s, want everything", got)
	}
	removed := a.d.AuditEvents(t, "member.remove")
	if len(removed) != 1 || removed[0].Data["from_role"] != "viewer" || removed[0].Data["teams"] != 1.0 || removed[0].Data["grants"] != 1.0 || removed[0].Data["folder_grants"] != 1.0 {
		t.Errorf("member.remove events = %+v", removed)
	}
	a.expect(http.MethodDelete, members+pat, "", http.StatusNotFound, "not_found")

	sam := a.user("sam")
	a.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role, role_source) VALUES ($1, $2, 'admin', 'admin_emails')`, pay, sam)
	a.expect(http.MethodPut, members+sam, `{"role":"viewer"}`, http.StatusConflict, "role_locked")
	a.expect(http.MethodDelete, members+sam, "", http.StatusConflict, "role_locked")

	a.expect(http.MethodPut, members+pat, `{"role":"viewer"}`, http.StatusOK, "")
	_, page := a.do(http.MethodGet, "/workspaces/"+pay+"/members?limit=1", "")
	next, _ := page["next_cursor"].(string)
	if got := page["members"].([]any); len(got) != 1 || got[0].(map[string]any)["id"] != sam || next == "" || page["total_count"] != 2.0 {
		t.Fatalf("first page = %v", page)
	}
	_, page = a.do(http.MethodGet, "/workspaces/"+pay+"/members?limit=1&cursor="+url.QueryEscape(next), "")
	if got := page["members"].([]any); len(got) != 1 || got[0].(map[string]any)["id"] != pat || page["next_cursor"] != nil || page["total_count"] != 2.0 {
		t.Errorf("second page = %v", page)
	}
	_, page = a.do(http.MethodGet, "/workspaces/"+pay+"/members?limit=1&offset=1", "")
	if got := page["members"].([]any); len(got) != 1 || got[0].(map[string]any)["id"] != pat || page["next_cursor"] != nil || page["total_count"] != 2.0 {
		t.Errorf("an offset page = %v", page)
	}
	a.expect(http.MethodGet, "/workspaces/"+pay+"/members?offset=1&cursor="+url.QueryEscape(next), "", http.StatusBadRequest, "invalid_request")

	a.expect(http.MethodDelete, "/workspaces/"+pay, "", http.StatusOK, "")
	a.expect(http.MethodPut, members+pat, `{"role":"editor"}`, http.StatusConflict, "workspace_deleting")
	a.expect(http.MethodGet, "/workspaces/"+uuid.NewString()+"/members", "", http.StatusNotFound, "not_found")
}

func TestInvitedPeopleAreNeitherListedNorCountedAsMembers(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.d.Exec(t, `INSERT INTO workspace_members (workspace_id, state, email, role, invited_by_kind, invited_by_id, invited_by_name) VALUES ($1, 'invited', 'vera@example.com', 'viewer', 'user', $2, 'root')`, first, a.root)
	_, listed := a.do(http.MethodGet, "/workspaces", "")
	if got := listed["workspaces"].([]any)[0].(map[string]any)["member_count"]; got != 1.0 {
		t.Errorf("member_count = %v, want only root", got)
	}
	if _, members := a.do(http.MethodGet, "/workspaces/"+first+"/members", ""); members["total_count"] != 1.0 || len(members["members"].([]any)) != 1 {
		t.Errorf("members = %v, want only root", members)
	}
}

func TestInstallUsersPageWithTheirSuperuserSourceAndWorkspaceCount(t *testing.T) {
	t.Parallel()
	a := newAPI(t)
	a.user("pat")
	a.user("boss")
	_, listed := a.do(http.MethodGet, "/install/users?limit=250", "")
	if listed["total_count"] != float64(len(listed["users"].([]any))) {
		t.Errorf("total_count = %v for %d users", listed["total_count"], len(listed["users"].([]any)))
	}
	_, offsetPage := a.do(http.MethodGet, "/install/users?limit=1&offset=1", "")
	if len(offsetPage["users"].([]any)) != 1 || offsetPage["total_count"] != listed["total_count"] {
		t.Errorf("an offset page = %v", offsetPage)
	}
	a.expect(http.MethodGet, "/install/users?limit=251", "", http.StatusBadRequest, "invalid_request")
	byName := map[string]map[string]any{}
	for _, u := range listed["users"].([]any) {
		byName[u.(map[string]any)["name"].(string)] = u.(map[string]any)
	}
	if root := byName["root"]; root["install_superuser"] != true || root["install_superuser_source"] != "manual" || root["workspace_count"] != 1.0 || root["state"] != "active" {
		t.Errorf("root = %v", root)
	}
	if pat := byName["pat"]; pat["install_superuser"] != false || pat["install_superuser_source"] != nil {
		t.Errorf("pat = %v", pat)
	}
}

func equalJSON(got any, want []string) bool {
	list, ok := got.([]any)
	return ok && slices.EqualFunc(list, want, func(v any, w string) bool { return v == w })
}
