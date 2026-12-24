package auth

import (
	"net/http"
	"testing"

	"github.com/observebase/observebase/internal/workspace"
)

func TestOnlyAServiceAccountMayBeNamedSuperuser(t *testing.T) {
	t.Parallel()
	if _, ok := ParseRole("superuser"); ok {
		t.Error("a member role parses superuser")
	}
	if r, ok := ParseAnyRole("superuser"); !ok || !r.AtLeast(RoleAdmin) || RoleAdmin.AtLeast(r) {
		t.Errorf("superuser = %q %v, want a role above admin", r, ok)
	}
	if got := RoleSuperuser.Delegated(); got != RoleAdmin {
		t.Errorf("delegated superuser = %q", got)
	}
	if got := RoleEditor.Delegated(); got != RoleEditor {
		t.Errorf("delegated editor = %q", got)
	}
}

func TestASuperuserReachesAWorkspaceTheyAreNotAMemberOf(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	root := w.signIn("root@example.com")
	payments := &workspace.Name{Slug: "payments", Workspace: w.payments}
	got := w.do(req{path: "/api/v1/me", cookies: []*http.Cookie{root}, named: payments})
	if body := decode(t, got); got.Code != http.StatusOK || body["role"] != "superuser" {
		t.Fatalf("/me in a workspace without a membership = %d %v", got.Code, body)
	}
	listed := decode(t, w.do(req{path: "/api/v1/me/workspaces", cookies: []*http.Cookie{root}}))
	roles := map[string]any{}
	for _, item := range listed["workspaces"].([]any) {
		ws := item.(map[string]any)
		roles[ws["slug"].(string)] = ws["role"]
	}
	if roles["payments"] != "superuser" || roles["default"] != "superuser" {
		t.Errorf("my workspaces = %v", roles)
	}
}

func TestWorkDoneLaterInASuperusersNameIsCappedAtAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	id := e.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`)
	p, err := e.svc.Principal(workspace.With(t.Context(), workspace.Default()), KindUser, id)
	if err != nil {
		t.Fatal(err)
	}
	if p.Role != RoleAdmin || p.InstallSuperuser || p.ManagesInstall {
		t.Errorf("delegated principal = %+v", p)
	}
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, id)
	if p, err = e.svc.Principal(workspace.With(t.Context(), workspace.Default()), KindUser, id); err != nil || p.Role != RoleAdmin {
		t.Errorf("delegated principal of a Superuser without a membership = %+v, %v", p, err)
	}
}

func TestOnlyASuperuserMakesOrTouchesASuperuserServiceAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := adminSession{e, e.signIn("root@example.com")}
	admin := adminSession{e, e.signIn("pat@example.com")}
	e.d.Exec(t, `UPDATE workspace_members SET role = 'admin' WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`)

	refused := func(what string, code int, body map[string]any) {
		t.Helper()
		if code != http.StatusForbidden || body["code"] != "forbidden_role" || body["needed_role"] != "superuser" {
			t.Errorf("an Admin %s = %d %v", what, code, body)
		}
	}
	code, body := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"all-seeing","role":"superuser"}`)
	refused("creating a Superuser account", code, body)

	code, account := root.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"all-seeing","role":"superuser"}`)
	if code != http.StatusCreated || account["role"] != "superuser" {
		t.Fatalf("a Superuser creating one = %d %v", code, account)
	}
	id := account["id"].(string)
	code, key := root.do(http.MethodPost, "/api/v1/service-accounts/"+id+"/keys", `{"name":"k"}`)
	if code != http.StatusCreated {
		t.Fatalf("a Superuser creating its key = %d %v", code, key)
	}
	keyID := key["key"].(map[string]any)["id"].(string)

	code, body = admin.do(http.MethodPatch, "/api/v1/service-accounts/"+id, `{"description":"mine now"}`)
	refused("changing it", code, body)
	code, body = admin.do(http.MethodPost, "/api/v1/service-accounts/"+id+"/keys", `{"name":"mine"}`)
	refused("creating its key", code, body)
	code, body = admin.do(http.MethodGet, "/api/v1/service-accounts/"+id+"/keys", "")
	refused("listing its keys", code, body)
	code, body = admin.do(http.MethodPatch, "/api/v1/service-accounts/"+id+"/keys/"+keyID, `{"name":"renamed"}`)
	refused("changing its key", code, body)
	code, body = admin.do(http.MethodDelete, "/api/v1/service-accounts/"+id+"/keys/"+keyID, "")
	refused("revoking its key", code, body)
	code, body = admin.do(http.MethodDelete, "/api/v1/service-accounts/"+id, "")
	refused("deleting it", code, body)

	code, other := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci","role":"admin"}`)
	if code != http.StatusCreated {
		t.Fatalf("an Admin creating an Admin account = %d %v", code, other)
	}
	code, body = admin.do(http.MethodPatch, "/api/v1/service-accounts/"+other["id"].(string), `{"role":"superuser"}`)
	refused("raising an account to Superuser", code, body)

	ci := other["id"].(string)
	code, held := admin.do(http.MethodPost, "/api/v1/service-accounts/"+ci+"/keys", `{"name":"kept by the Admin"}`)
	if code != http.StatusCreated {
		t.Fatalf("an Admin creating a key = %d %v", code, held)
	}
	if code, body = root.do(http.MethodPatch, "/api/v1/service-accounts/"+ci, `{"role":"superuser"}`); code != http.StatusConflict || body["code"] != "has_keys" {
		t.Errorf("a Superuser raising an account whose key an Admin holds = %d %v, want 409 has_keys", code, body)
	}
	if code, body = root.do(http.MethodDelete, "/api/v1/service-accounts/"+ci+"/keys/"+held["key"].(map[string]any)["id"].(string), ""); code >= 300 {
		t.Fatalf("revoking the key = %d %v", code, body)
	}
	if code, body = root.do(http.MethodPatch, "/api/v1/service-accounts/"+ci, `{"role":"superuser"}`); code != http.StatusOK || body["role"] != "superuser" {
		t.Errorf("raising it once no key works = %d %v", code, body)
	}

	token := key["token"].(string)
	got := e.do(req{path: "/api/v1/me", header: bearer(token)})
	if me := decode(t, got); got.Code != http.StatusOK || me["role"] != "superuser" || me["install_superuser"] != nil {
		t.Errorf("/me with a Superuser key = %d %v", got.Code, me)
	}
}
