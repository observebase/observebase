package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/opaquetoken"
)

type adminSession struct {
	e      *env
	cookie *http.Cookie
}

func (a adminSession) do(method, path, body string) (int, map[string]any) {
	a.e.t.Helper()
	w := a.e.do(req{method: method, path: path, body: body, header: map[string]string{"Origin": "http://observebase.test"}, cookies: []*http.Cookie{a.cookie}})
	if w.Body.Len() == 0 {
		return w.Code, nil
	}
	return w.Code, decode(a.e.t, w)
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func TestAnAdminManagesServiceAccountsAndTheirKeysWhichAreStoredOnlyAsHashes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := adminSession{e, e.signIn("root@example.com")}

	code, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci-bot","description":"CI","role":"viewer"}`)
	if code != http.StatusCreated || account["role"] != "viewer" || account["presence"] != "offline" || account["provisioned"] != false || account["created_by"] == nil {
		t.Fatalf("create = %d %v", code, account)
	}
	id := account["id"].(string)
	if code, body := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci-bot"}`); code != http.StatusConflict || body["code"] != "conflict" {
		t.Errorf("duplicate = %d %v", code, body)
	}

	code, created := admin.do(http.MethodPost, "/api/v1/service-accounts/"+id+"/keys", `{"name":"deploy"}`)
	token, _ := created["token"].(string)
	key, _ := created["key"].(map[string]any)
	if code != http.StatusCreated || !opaquetoken.Shaped(token, "obk_") || key["display_prefix"] != token[:12] || key["state"] != "active" || key["expires_at"] != nil {
		t.Fatalf("create key = %d %v", code, created)
	}
	if got := e.one(`SELECT encode(token_hash, 'hex') FROM service_account_keys`); got != sha(token) {
		t.Errorf("key stored as %s, want only its SHA-256", got)
	}

	w := e.do(req{path: "/api/v1/me", header: bearer(token)})
	if w.Code != http.StatusOK || decode(t, w)["kind"] != "service_account" {
		t.Fatalf("/me with the key = %d %s", w.Code, w.Body)
	}
	if e.one(`SELECT (last_used_at IS NOT NULL)::text FROM service_account_keys`) != "true" {
		t.Error("using the key did not record last_used_at")
	}
	if w := e.do(req{method: http.MethodPost, path: "/api/v1/probe", header: map[string]string{"Authorization": "Bearer " + token, "Sec-Fetch-Site": "cross-site"}}); w.Code != http.StatusOK {
		t.Errorf("a key is held to the browser's origin check: %d", w.Code)
	}
	e.d.Exec(t, `UPDATE service_accounts SET role = 'admin' WHERE id = $1`, id)
	for _, r := range []req{{path: "/api/v1/service-accounts"}, {method: http.MethodPost, path: "/api/v1/admin-probe"}} {
		r.header = bearer(token)
		path := r.path
		if w := e.do(r); w.Code != http.StatusForbidden || decode(t, w)["code"] != "forbidden" {
			t.Errorf("an Admin key on %s = %d %s, want 403", path, w.Code, w.Body)
		}
	}

	code, patched := admin.do(http.MethodPatch, "/api/v1/service-accounts/"+id, `{"role":"editor","takes_runs":true}`)
	if code != http.StatusOK || patched["role"] != "editor" || patched["takes_runs"] != true || patched["takes_a2a_tasks"] != false {
		t.Errorf("patch = %d %v", code, patched)
	}
	if takes, err := e.svc.TakesA2ATasks(t.Context(), id); takes || err != nil {
		t.Errorf("an account with the switch off takes A2A tasks = %v, %v", takes, err)
	}
	code, patched = admin.do(http.MethodPatch, "/api/v1/service-accounts/"+id, `{"takes_a2a_tasks":true}`)
	if code != http.StatusOK || patched["role"] != "editor" || patched["takes_runs"] != true || patched["takes_a2a_tasks"] != true {
		t.Errorf("patch = %d %v", code, patched)
	}
	if takes, err := e.svc.TakesA2ATasks(t.Context(), id); !takes || err != nil {
		t.Errorf("an account with the switch on takes A2A tasks = %v, %v", takes, err)
	}
	for _, other := range []string{"not-an-id", "6f0c1f2e-2a7b-4f7e-9a5c-1b2c3d4e5f60"} {
		if takes, err := e.svc.TakesA2ATasks(t.Context(), other); takes || err != nil {
			t.Errorf("account %s takes A2A tasks = %v, %v", other, takes, err)
		}
	}
	code, list := admin.do(http.MethodGet, "/api/v1/service-accounts", "")
	if items, _ := list["items"].([]any); code != http.StatusOK || len(items) != 1 {
		t.Errorf("list = %d %v", code, list)
	}

	expires := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	_, soon := admin.do(http.MethodPost, "/api/v1/service-accounts/"+id+"/keys", `{"name":"soon","expires_at":"`+expires+`"}`)
	if k := soon["key"].(map[string]any); k["state"] != "expiring" || k["expires_at"] == nil {
		t.Errorf("expiring key = %v", k)
	}
	keyID := key["id"].(string)
	if code, _ := admin.do(http.MethodDelete, "/api/v1/service-accounts/"+id+"/keys/"+keyID, ""); code != http.StatusNoContent {
		t.Fatalf("revoke = %d", code)
	}
	if code, _ := admin.do(http.MethodDelete, "/api/v1/service-accounts/"+id+"/keys/"+keyID, ""); code != http.StatusNoContent {
		t.Errorf("revoking twice = %d, want 204", code)
	}
	w = e.do(req{path: "/api/v1/probe", header: bearer(token)})
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") != `Bearer realm="observebase"` {
		t.Errorf("a revoked key = %d %v", w.Code, w.Header())
	}
	code, keys := admin.do(http.MethodGet, "/api/v1/service-accounts/"+id+"/keys", "")
	states := map[string]any{}
	for _, it := range keys["items"].([]any) {
		k := it.(map[string]any)
		states[k["name"].(string)] = k["state"]
	}
	if code != http.StatusOK || states["deploy"] != "revoked" || states["soon"] != "expiring" {
		t.Errorf("keys = %d %v", code, states)
	}

	if code, _ := admin.do(http.MethodDelete, "/api/v1/service-accounts/"+id, ""); code != http.StatusNoContent {
		t.Errorf("delete = %d", code)
	}
	if code, body := admin.do(http.MethodDelete, "/api/v1/service-accounts/"+id, ""); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("delete again = %d %v", code, body)
	}
	e.logs.AssertAbsent(t, token, admin.cookie.Value)
}

func TestAnAdminReadsRenamesAndDescribesAServiceAccount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := adminSession{e, e.signIn("root@example.com")}
	_, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci-bot","description":"CI"}`)
	_, other := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"deployer"}`)
	id := account["id"].(string)
	path := "/api/v1/service-accounts/" + id

	if code, got := admin.do(http.MethodGet, path, ""); code != http.StatusOK || got["name"] != "ci-bot" || got["description"] != "CI" || got["presence"] != "offline" {
		t.Errorf("get = %d %v", code, got)
	}
	code, patched := admin.do(http.MethodPatch, path, `{"name":"ci-runner","description":"nightly builds"}`)
	if code != http.StatusOK || patched["id"] != id || patched["name"] != "ci-runner" || patched["description"] != "nightly builds" || patched["role"] != "editor" {
		t.Errorf("rename = %d %v", code, patched)
	}
	if code, patched := admin.do(http.MethodPatch, path, `{"description":""}`); code != http.StatusOK || patched["description"] != "" || patched["name"] != "ci-runner" {
		t.Errorf("clear the description = %d %v", code, patched)
	}
	for _, c := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{http.MethodGet, "/api/v1/service-accounts/nope", ``, 400, "invalid_request"},
		{http.MethodGet, "/api/v1/service-accounts/0190a0a0-0000-7000-8000-000000000001", ``, 404, "not_found"},
		{http.MethodPatch, path, `{"name":"deployer"}`, 409, "conflict"},
		{http.MethodPatch, path, `{"name":"Bad Name"}`, 400, "invalid_request"},
		{http.MethodPatch, path, `{"description":"` + strings.Repeat("d", 257) + `"}`, 400, "invalid_request"},
		{http.MethodPatch, path, `{"description":"a\u200bb"}`, 400, "invalid_request"},
	} {
		if status, body := admin.do(c.method, c.path, c.body); status != c.status || body["code"] != c.code {
			t.Errorf("%s %s %s = %d %v, want %d %s", c.method, c.path, c.body, status, body, c.status, c.code)
		}
	}
	if got := e.one(`SELECT name FROM service_accounts WHERE id = $1`, other["id"]); got != "deployer" {
		t.Errorf("the other account = %s", got)
	}

	_, created := admin.do(http.MethodPost, path+"/keys", `{"name":"deploy"}`)
	e.d.Exec(t, `UPDATE service_accounts SET role = 'admin' WHERE id = $1`, id)
	token := created["token"].(string)
	for _, r := range []req{{path: path}, {method: http.MethodPatch, path: path, body: `{"name":"x"}`}} {
		r.header = bearer(token)
		if w := e.do(r); w.Code != http.StatusForbidden || decode(t, w)["code"] != "forbidden" {
			t.Errorf("an Admin key on %s %s = %d %s, want 403", r.method, r.path, w.Code, w.Body)
		}
	}
}

func TestAnAdminRenamesAKeyAndChangesWhenItExpires(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := adminSession{e, e.signIn("root@example.com")}
	_, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci-bot"}`)
	id := account["id"].(string)
	_, created := admin.do(http.MethodPost, "/api/v1/service-accounts/"+id+"/keys", `{"name":"deploy"}`)
	token := created["token"].(string)
	keyID := created["key"].(map[string]any)["id"].(string)
	path := "/api/v1/service-accounts/" + id + "/keys/" + keyID
	inDays := func(n int) string { return time.Now().AddDate(0, 0, n).UTC().Format(time.RFC3339) }

	code, key := admin.do(http.MethodPatch, path, `{"name":"release"}`)
	if code != http.StatusOK || key["name"] != "release" || key["expires_at"] != nil || key["state"] != "active" || key["token"] != nil {
		t.Fatalf("rename = %d %v", code, key)
	}
	code, key = admin.do(http.MethodPatch, path, `{"expires_at":"`+inDays(3)+`"}`)
	if code != http.StatusOK || key["name"] != "release" || key["expires_at"] == nil || key["state"] != "expiring" {
		t.Fatalf("expire = %d %v", code, key)
	}
	code, key = admin.do(http.MethodPatch, path, `{"name":"deploy","expires_at":null}`)
	if code != http.StatusOK || key["name"] != "deploy" || key["expires_at"] != nil || key["state"] != "active" {
		t.Fatalf("no expiry = %d %v", code, key)
	}

	e.d.Exec(t, `UPDATE service_account_keys SET expires_at = now() - interval '1 hour' WHERE id = $1`, keyID)
	if w := e.do(req{path: "/api/v1/me", header: bearer(token)}); w.Code != http.StatusUnauthorized {
		t.Fatalf("an expired key = %d", w.Code)
	}
	if code, key = admin.do(http.MethodPatch, path, `{"expires_at":"`+inDays(30)+`"}`); code != http.StatusOK || key["state"] != "active" {
		t.Fatalf("revive = %d %v", code, key)
	}
	if w := e.do(req{path: "/api/v1/me", header: bearer(token)}); w.Code != http.StatusOK {
		t.Errorf("the revived key = %d", w.Code)
	}

	unknown := "0190a0a0-0000-7000-8000-000000000001"
	for _, c := range []struct {
		path, body string
		status     int
		code       string
	}{
		{path, `{}`, 400, "invalid_request"},
		{path, `{"name":""}`, 400, "invalid_request"},
		{path, `{"name":"` + strings.Repeat("k", 65) + `"}`, 400, "invalid_request"},
		{path, `{"expires_at":"2001-01-01T00:00:00Z"}`, 400, "invalid_request"},
		{path, `{"expires_at":"` + inDays(400) + `"}`, 400, "invalid_request"},
		{path, `{"expires_at":"soon"}`, 400, "invalid_request"},
		{path, `{"token":"x"}`, 400, "invalid_request"},
		{"/api/v1/service-accounts/" + id + "/keys/" + unknown, `{"name":"x"}`, 404, "not_found"},
		{"/api/v1/service-accounts/" + unknown + "/keys/" + keyID, `{"name":"x"}`, 404, "not_found"},
		{"/api/v1/service-accounts/" + id + "/keys/nope", `{"name":"x"}`, 400, "invalid_request"},
	} {
		if status, body := admin.do(http.MethodPatch, c.path, c.body); status != c.status || body["code"] != c.code {
			t.Errorf("PATCH %s %s = %d %v, want %d %s", c.path, c.body, status, body, c.status, c.code)
		}
	}

	if status, _ := admin.do(http.MethodDelete, path, ""); status != http.StatusNoContent {
		t.Fatalf("revoke = %d", status)
	}
	if status, body := admin.do(http.MethodPatch, path, `{"name":"again"}`); status != http.StatusConflict || body["code"] != "key_revoked" {
		t.Errorf("a revoked key = %d %v", status, body)
	}

	_, second := admin.do(http.MethodPost, "/api/v1/service-accounts/"+id+"/keys", `{"name":"second"}`)
	e.d.Exec(t, `UPDATE service_accounts SET role = 'admin' WHERE id = $1`, id)
	secondPath := path[:strings.LastIndex(path, "/")+1] + second["key"].(map[string]any)["id"].(string)
	r := req{method: http.MethodPatch, path: secondPath, body: `{"name":"mine"}`, header: bearer(second["token"].(string))}
	if w := e.do(r); w.Code != http.StatusForbidden || decode(t, w)["code"] != "forbidden" {
		t.Errorf("an Admin key changing a key = %d %s, want 403", w.Code, w.Body)
	}
	e.logs.AssertAbsent(t, token, second["token"].(string))
}

func TestServiceAccountRequestsAreValidated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := adminSession{e, e.signIn("root@example.com")}
	_, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"ci"}`)
	id := account["id"].(string)
	unknown := "0190a0a0-0000-7000-8000-000000000001"
	cases := []struct {
		method, path, body string
		status             int
		code               string
	}{
		{http.MethodPost, "/api/v1/service-accounts", `{"name":"Bad Name"}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts", `{"name":"ok","role":"owner"}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts", `{"name":"ok","description":"a\u200bb"}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts", `{"name":"ok","description":"` + strings.Repeat("d", 257) + `"}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts", `{"name":"ok","extra":1}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts", `{"name":"ok"} {}`, 400, "invalid_request"},
		{http.MethodPatch, "/api/v1/service-accounts/" + id, `{}`, 400, "invalid_request"},
		{http.MethodPatch, "/api/v1/service-accounts/" + id, `{"role":"root"}`, 400, "invalid_request"},
		{http.MethodPatch, "/api/v1/service-accounts/nope", `{"role":"viewer"}`, 400, "invalid_request"},
		{http.MethodPatch, "/api/v1/service-accounts/" + unknown, `{"role":"viewer"}`, 404, "not_found"},
		{http.MethodPost, "/api/v1/service-accounts/" + id + "/keys", `{"name":""}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts/" + id + "/keys", `{"name":"k","expires_at":"2001-01-01T00:00:00Z"}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts/" + id + "/keys", `{"name":"k","expires_at":"` + time.Now().AddDate(2, 0, 0).Format(time.RFC3339) + `"}`, 400, "invalid_request"},
		{http.MethodPost, "/api/v1/service-accounts/" + unknown + "/keys", `{"name":"k"}`, 404, "not_found"},
		{http.MethodGet, "/api/v1/service-accounts/" + unknown + "/keys", ``, 404, "not_found"},
		{http.MethodDelete, "/api/v1/service-accounts/" + id + "/keys/" + unknown, ``, 404, "not_found"},
		{http.MethodDelete, "/api/v1/service-accounts/" + unknown + "/keys/" + unknown, ``, 404, "not_found"},
		{http.MethodDelete, "/api/v1/service-accounts/" + id + "/keys/nope", ``, 400, "invalid_request"},
	}
	for _, c := range cases {
		if status, body := admin.do(c.method, c.path, c.body); status != c.status || body["code"] != c.code {
			t.Errorf("%s %s %s = %d %v, want %d %s", c.method, c.path, c.body, status, body, c.status, c.code)
		}
	}
	viewer := adminSession{e, e.signIn("vera@example.com")}
	e.d.Exec(t, `UPDATE workspace_members SET role = 'viewer' WHERE user_id = (SELECT id FROM users WHERE email = 'vera@example.com')`)
	if status, body := viewer.do(http.MethodGet, "/api/v1/service-accounts", ""); status != http.StatusForbidden || body["code"] != "forbidden_role" {
		t.Errorf("a viewer = %d %v", status, body)
	}
}

type fileKey string

func (k fileKey) Reveal() string { return string(k) }

func newFileKey(t *testing.T) fileKey {
	t.Helper()
	token, _, err := opaquetoken.New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	return fileKey(token)
}

func TestProvisioningCreatesAndUpdatesOnlyItsOwnAccountsAndTheAPIRefusesToChangeThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	first, second := newFileKey(t), newFileKey(t)
	account := FileAccount{Name: "deployer", Role: "editor", Description: "from file", TakesRuns: true, TakesA2A: true, Key: first}
	for range 2 {
		if err := e.svc.EnsureProvisioned(ctx, []FileAccount{account}); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.one(`SELECT name || ':' || role || ':' || provisioned || ':' || takes_runs || ':' || takes_a2a_tasks FROM service_accounts`); got != "deployer:editor:true:true:true" {
		t.Errorf("account = %s", got)
	}
	if w := e.do(req{path: "/api/v1/me", header: bearer(string(first))}); w.Code != http.StatusOK {
		t.Errorf("the file key = %d", w.Code)
	}

	account.Role, account.Key = "viewer", second
	if err := e.svc.EnsureProvisioned(ctx, []FileAccount{account}); err != nil {
		t.Fatal(err)
	}
	if w := e.do(req{path: "/api/v1/me", header: bearer(string(first))}); w.Code != http.StatusUnauthorized {
		t.Errorf("the replaced key still works: %d", w.Code)
	}
	if body := decode(t, e.do(req{path: "/api/v1/me", header: bearer(string(second))})); body["role"] != "viewer" {
		t.Errorf("after an update /me = %v", body)
	}

	var refused *ProvisionRefusedError
	if err := e.svc.EnsureProvisioned(ctx, []FileAccount{account, {Name: "other", Role: "editor", Key: second}}); !errors.As(err, &refused) || !strings.Contains(err.Error(), "used before") {
		t.Errorf("a reused key = %v", err)
	}
	if err := e.svc.EnsureProvisioned(ctx, []FileAccount{account, {Name: "x", Role: "owner", Key: second}}); !errors.As(err, &refused) || refused.Reason != reasonUnknownRole {
		t.Errorf("an unknown role = %v", err)
	}

	admin := adminSession{e, e.signIn("root@example.com")}
	_, manual := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"manual"}`)
	if err := e.svc.EnsureProvisioned(ctx, []FileAccount{account, {Name: "manual", Role: "admin", Key: newFileKey(t)}}); !errors.As(err, &refused) || refused.Reason != reasonNotProvisioned {
		t.Errorf("adopting an account made by hand = %v", err)
	}
	if got := e.one(`SELECT role FROM service_accounts WHERE id = $1`, manual["id"]); got != "editor" {
		t.Errorf("the hand-made account became %s", got)
	}

	id := e.one(`SELECT id FROM service_accounts WHERE name = 'deployer'`)
	keyID := e.one(`SELECT id FROM service_account_keys WHERE revoked_at IS NULL AND service_account_id = $1`, id)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPatch, "/api/v1/service-accounts/" + id, `{"role":"admin"}`},
		{http.MethodPatch, "/api/v1/service-accounts/" + id, `{"name":"renamed"}`},
		{http.MethodPatch, "/api/v1/service-accounts/" + id, `{"description":"changed"}`},
		{http.MethodPatch, "/api/v1/service-accounts/" + id + "/keys/" + keyID, `{"name":"renamed"}`},
		{http.MethodDelete, "/api/v1/service-accounts/" + id, ``},
		{http.MethodPost, "/api/v1/service-accounts/" + id + "/keys", `{"name":"k"}`},
		{http.MethodDelete, "/api/v1/service-accounts/" + id + "/keys/" + keyID, ``},
	} {
		if status, body := admin.do(c.method, c.path, c.body); status != http.StatusConflict || body["code"] != "provisioned" {
			t.Errorf("%s %s = %d %v, want 409 provisioned", c.method, c.path, status, body)
		}
	}
	e.logs.AssertAbsent(t, string(first), string(second))
}

func TestProvisioningPlansFromWhatIsStored(t *testing.T) {
	t.Parallel()
	want := provisionTarget{Role: RoleEditor, Description: "d", TakesRuns: true, TakesA2A: true, KeyHash: []byte("k")}
	cases := []struct {
		current provisionedState
		plan    provisionPlan
		err     error
	}{
		{provisionedState{}, provisionPlan{accountCreate, keyAdd}, nil},
		{provisionedState{Exists: true}, provisionPlan{}, errNotProvisioned},
		{provisionedState{Exists: true, Provisioned: true, Role: RoleEditor, Description: "d", TakesRuns: true, TakesA2A: true, KeyHash: []byte("k")}, provisionPlan{accountKeep, keyKeep}, nil},
		{provisionedState{Exists: true, Provisioned: true, Role: RoleEditor, Description: "d", TakesRuns: true, KeyHash: []byte("k")}, provisionPlan{accountUpdate, keyKeep}, nil},
		{provisionedState{Exists: true, Provisioned: true, Role: RoleViewer, Description: "d", TakesRuns: true, TakesA2A: true}, provisionPlan{accountUpdate, keyAdd}, nil},
		{provisionedState{Exists: true, Provisioned: true, Role: RoleEditor, Description: "d", KeyHash: []byte("old")}, provisionPlan{accountUpdate, keyReplace}, nil},
	}
	for _, c := range cases {
		plan, err := planProvision(c.current, want)
		if plan != c.plan || !errors.Is(err, c.err) {
			t.Errorf("planProvision(%+v) = %+v, %v; want %+v, %v", c.current, plan, err, c.plan, c.err)
		}
	}
}

func TestBearerCredentialsThatAreNotLiveKeysAreRejectedAndNeverLogged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	runToken, _, _ := opaquetoken.New("obt_")
	unknownKey, _, _ := opaquetoken.New("obk_")
	account := e.one(`INSERT INTO service_accounts (name, workspace_id) VALUES ('ci', '00000000-0000-0000-0000-000000000001') RETURNING id`)
	expired, hash, _ := opaquetoken.New("obk_")
	e.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, expires_at, workspace_id) VALUES ($1, 'old', 'obk_x', $2, now() - interval '1 second', '00000000-0000-0000-0000-000000000001')`, account, hash)
	cases := []struct{ header, reason string }{
		{"Bearer " + runToken, "unknown_credential"},
		{"Bearer " + unknownKey, "unknown_credential"},
		{"Bearer " + expired, "unknown_credential"},
		{"Basic " + unknownKey, "malformed_credential"},
		{"Bearer obk_short", "malformed_credential"},
	}
	for _, c := range cases {
		w := e.do(req{path: "/api/v1/probe", header: map[string]string{"Authorization": c.header}})
		if w.Code != http.StatusUnauthorized || decode(t, w)["code"] != "unauthenticated" {
			t.Errorf("%q = %d %s", c.header, w.Code, w.Body)
		}
	}
	e.flush()
	events := e.d.AuditEvents(t, "auth.credential_rejected")
	if len(events) != len(cases) {
		t.Fatalf("%d credential_rejected events, want %d", len(events), len(cases))
	}
	for i, ev := range events {
		if ev.Reason != cases[i].reason {
			t.Errorf("event %d reason %s, want %s", i, ev.Reason, cases[i].reason)
		}
	}
	if events[0].TargetID != "" {
		t.Errorf("a rejected credential is stored as a target id: %+v", events[0])
	}
	var stored int
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events WHERE target_name = $1`, runToken[:12]).Scan(&stored); err != nil || stored != 1 {
		t.Errorf("run token prefix stored %d times, want once as the target name", stored)
	}
	var leaked int
	if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events WHERE row_to_json(audit_events)::text LIKE '%' || $1 || '%'`, runToken[12:]).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("a rejected token reached the audit trail %d times", leaked)
	}
	e.logs.AssertAbsent(t, runToken, unknownKey, expired)
	if CredentialKind("Bearer "+runToken) != "api_key" || CredentialKind("Bearer oba_x") != "oauth" || CredentialKind("Basic x") != "none" {
		t.Error("credential kinds are misread")
	}
}

func TestValidAndRequestPrincipalReadTheSameCredentials(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("ada@example.com")
	token, hash, _ := opaquetoken.New("obk_")
	account := e.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'viewer', '00000000-0000-0000-0000-000000000001') RETURNING id`)
	e.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, '00000000-0000-0000-0000-000000000001')`, account, hash)
	e.d.Exec(t, `ALTER TABLE service_accounts DROP CONSTRAINT service_accounts_role_check`)
	e.d.Exec(t, `UPDATE service_accounts SET role = 'nonsense'`)

	withCookie := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	withCookie.AddCookie(session)
	withKey := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	withKey.Header.Set("Authorization", "Bearer "+token)
	empty := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	for _, c := range []struct {
		r    *http.Request
		ok   bool
		kind PrincipalKind
	}{{withCookie, true, KindUser}, {withKey, true, KindServiceAccount}, {empty, false, ""}} {
		valid, err := e.svc.Valid(c.r)
		p, ok, perr := e.svc.RequestPrincipal(c.r)
		if err != nil || perr != nil || valid != c.ok || ok != c.ok || p.Kind != c.kind {
			t.Errorf("Valid = %v %v, RequestPrincipal = %+v %v %v", valid, err, p, ok, perr)
		}
	}
	p, ok, err := e.svc.BearerPrincipal(t.Context(), "Bearer "+token)
	if err != nil || !ok || p.Role != RoleViewer {
		t.Errorf("a key with an unknown stored role = %+v %v %v, want it read as a viewer", p, ok, err)
	}
	if !strings.Contains(e.logs.String(), "stored role is not a known role; using viewer") {
		t.Error("an unknown stored role was read silently")
	}
}

func TestPrincipalReloadsAUserOrAccountAndReportsOnesThatAreGone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("ada@example.com")
	user := e.one(`SELECT id FROM users`)
	account := e.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'viewer', '00000000-0000-0000-0000-000000000001') RETURNING id`)
	ctx := t.Context()
	if p, err := e.svc.Principal(ctx, KindUser, user); err != nil || p.Role != RoleAdmin || p.Email != "ada@example.com" {
		t.Errorf("user = %+v %v", p, err)
	}
	if p, err := e.svc.Principal(ctx, KindServiceAccount, account); err != nil || p.Role != RoleViewer || p.Name != "ci" {
		t.Errorf("account = %+v %v", p, err)
	}
	unknown := "0190a0a0-0000-7000-8000-000000000001"
	for _, c := range []struct {
		kind PrincipalKind
		id   string
	}{{KindUser, unknown}, {KindServiceAccount, unknown}, {KindUser, "nope"}} {
		if _, err := e.svc.Principal(ctx, c.kind, c.id); !errors.Is(err, ErrPrincipalGone) {
			t.Errorf("Principal(%s, %s) = %v", c.kind, c.id, err)
		}
	}
	if _, err := e.svc.Principal(ctx, "robot", user); err == nil {
		t.Error("an unknown kind resolved")
	}
}

type changeLog struct {
	unrecorded
	roles []RoleChange
}

func (c *changeLog) RoleChanged(_ context.Context, _ *dbsqlc.Queries, _ Principal, ch RoleChange) error {
	c.roles = append(c.roles, ch)
	return nil
}

func TestManualRolesRespectLockedSourcesAndTheLastAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, _ *fakeIssuer) {
		c.RolePolicy = RolePolicy{GroupRoles: []GroupRole{{Group: "ops", Role: RoleCommenter}}}
	})
	log := &changeLog{}
	e.svc.RecordChanges(e.d.DB, log)
	e.signIn("root@example.com")
	e.signIn("pat@example.com")
	e.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"ops"} })
	id := func(email string) pgtype.UUID {
		var u pgtype.UUID
		if err := u.Scan(e.one(`SELECT id FROM users WHERE email = $1`, email)); err != nil {
			t.Fatal(err)
		}
		return u
	}
	root := Principal{Kind: KindUser, ID: id("root@example.com").String(), Name: "root", Role: RoleAdmin}
	set := func(email string, role *Role) error {
		return e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error { return e.svc.SetManualRole(t.Context(), q, root, id(email), role) })
	}
	viewer, admin := RoleViewer, RoleAdmin
	var locked *RoleLockedError
	if err := set("root@example.com", &viewer); !errors.As(err, &locked) || locked.Source != SourceFirstUser || !errors.Is(err, ErrRoleLocked) {
		t.Errorf("first user = %v", err)
	}
	if err := set("grp@example.com", &viewer); !errors.As(err, &locked) || locked.Source != SourceGroup {
		t.Errorf("group role = %v", err)
	}
	if err := set("pat@example.com", &admin); err != nil {
		t.Fatal(err)
	}
	if err := set("pat@example.com", &admin); err != nil {
		t.Fatal(err)
	}
	if err := set("pat@example.com", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		return e.svc.SetManualRole(t.Context(), q, root, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, &viewer)
	}); !errors.Is(err, ErrNoUser) {
		t.Errorf("unknown user = %v", err)
	}
	if got := fmt.Sprintf("%d %s %v %s %v", len(log.roles), log.roles[0].To, log.roles[0].Manual, log.roles[1].To, log.roles[1].Manual); got != "2 admin true editor false" {
		t.Errorf("role changes = %s", got)
	}
	if got := e.one(`SELECT m.role || ':' || m.role_source || ':' || coalesce(m.manual_role_by_name, '-') FROM users u JOIN workspace_members m ON m.user_id = u.id WHERE u.email = 'pat@example.com'`); got != "editor:default:-" {
		t.Errorf("pat = %s", got)
	}

	e.d.Exec(t, `UPDATE workspace_members SET role_source = 'manual', manual_role = 'admin' WHERE user_id = (SELECT id FROM users WHERE email = 'root@example.com')`)
	e.d.Exec(t, `UPDATE users SET first_user = false`)
	if err := set("root@example.com", &viewer); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("demoting the last Admin = %v", err)
	}
}

func TestDeactivationEndsSessionsAndGrantsButNeverTheCallerOrTheLastAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	pat := e.signIn("pat@example.com")
	ids := map[string]pgtype.UUID{}
	for _, email := range []string{"root@example.com", "pat@example.com"} {
		var u pgtype.UUID
		_ = u.Scan(e.one(`SELECT id FROM users WHERE email = $1`, email))
		ids[email] = u
	}
	client := e.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ('c', '{http://127.0.0.1/cb}') RETURNING id`)
	e.d.Exec(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'r', now() + interval '1 day')`, client, ids["pat@example.com"])
	root := Principal{Kind: KindUser, ID: ids["root@example.com"].String(), Name: "root", Role: RoleAdmin}
	run := func(fn func(q *dbsqlc.Queries) error) error { return e.d.InTx(t.Context(), fn) }

	var done Deactivation
	if err := run(func(q *dbsqlc.Queries) (err error) {
		done, err = e.svc.Deactivate(t.Context(), q, root, ids["pat@example.com"])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !done.Changed || done.Sessions != 1 || done.Name != "pat" {
		t.Errorf("deactivation = %+v", done)
	}
	if n, err := CountUserOAuthGrants(t.Context(), e.d.DB, ids["pat@example.com"]); err != nil || n != 1 {
		t.Errorf("live grants before revoking = %d, %v", n, err)
	}
	if n, err := RevokeUserOAuth(t.Context(), e.d.DB, ids["root@example.com"], ids["pat@example.com"]); err != nil || n != 1 {
		t.Errorf("revoked grants = %d, %v", n, err)
	}
	if w := e.do(req{path: "/api/v1/probe", cookies: []*http.Cookie{pat}}); w.Code != http.StatusUnauthorized {
		t.Errorf("a deactivated session = %d", w.Code)
	}
	if err := run(func(q *dbsqlc.Queries) (err error) {
		done, err = e.svc.Deactivate(t.Context(), q, root, ids["pat@example.com"])
		return err
	}); err != nil || done.Changed {
		t.Errorf("deactivating twice = %+v %v", done, err)
	}
	if err := run(func(q *dbsqlc.Queries) error {
		_, err := e.svc.Deactivate(t.Context(), q, root, ids["root@example.com"])
		return err
	}); !errors.Is(err, ErrDeactivateSelf) {
		t.Errorf("self = %v", err)
	}
	other := Principal{Kind: KindUser, ID: ids["pat@example.com"].String(), Role: RoleAdmin}
	if err := run(func(q *dbsqlc.Queries) error {
		_, err := e.svc.Deactivate(t.Context(), q, other, ids["root@example.com"])
		return err
	}); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("last admin = %v", err)
	}
	if err := run(func(q *dbsqlc.Queries) error {
		_, err := e.svc.Deactivate(t.Context(), q, root, pgtype.UUID{Valid: true})
		return err
	}); !errors.Is(err, ErrNoUser) {
		t.Errorf("unknown = %v", err)
	}

	var back Reactivation
	for _, want := range []bool{true, false} {
		if err := run(func(q *dbsqlc.Queries) (err error) {
			back, err = e.svc.Reactivate(t.Context(), q, ids["pat@example.com"])
			return err
		}); err != nil || back.Changed != want {
			t.Errorf("reactivate = %+v %v, want changed %v", back, err, want)
		}
	}
	if err := run(func(q *dbsqlc.Queries) error {
		_, err := e.svc.Reactivate(t.Context(), q, pgtype.UUID{Valid: true})
		return err
	}); !errors.Is(err, ErrNoUser) {
		t.Errorf("reactivate unknown = %v", err)
	}
}

func TestReconcilingRolesAppliesTheCurrentPolicyToEveryone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	log := &changeLog{}
	e.svc.RecordChanges(e.d.DB, log)
	e.signIn("root@example.com")
	e.signIn("ops@example.com", func(c map[string]any) { c["groups"] = []any{"ops"} })
	e.signIn("pat@example.com")
	e.d.Exec(t, `UPDATE workspace_members SET role_source = 'admin_emails' WHERE user_id = (SELECT id FROM users WHERE email = 'root@example.com')`)
	e.svc.cfg.RolePolicy = RolePolicy{AdminEmails: []string{"root@example.com"}, GroupRoles: []GroupRole{{Group: "ops", Role: RoleViewer}}}
	if err := e.svc.ReconcileRoles(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := e.one(`SELECT string_agg(u.email || ':' || m.role || ':' || m.role_source, ' ' ORDER BY u.email) FROM users u JOIN workspace_members m ON m.user_id = u.id`)
	if got != "ops@example.com:viewer:group pat@example.com:editor:default root@example.com:admin:admin_emails" {
		t.Errorf("users = %s", got)
	}
	if len(log.roles) != 1 || log.roles[0].To != RoleViewer {
		t.Errorf("role changes = %+v", log.roles)
	}
	if r := e.logs.Find(t, "roles reconciled"); r["changed"] != float64(1) {
		t.Errorf("reconcile log = %v", r)
	}
}

func TestResolveRoleOrdersAdminEmailsFirstUserGroupsManualThenDefault(t *testing.T) {
	t.Parallel()
	viewer := RoleViewer
	policy := RolePolicy{AdminEmails: []string{"boss@example.com"}, GroupRoles: []GroupRole{{"a", RoleViewer, ""}, {"b", RoleEditor, ""}, {"c", RoleCommenter, ""}, {"pay", RoleAdmin, "payments"}}}
	payments := Place{Slug: "payments", Other: true, NoDefault: true}
	elsewhere := Place{Slug: "search", Other: true, NoDefault: true}
	cases := []struct {
		in     RoleInputs
		policy RolePolicy
		want   RoleDecision
	}{
		{RoleInputs{Email: "BOSS@example.com", EmailTrusted: true, Manual: &viewer}, policy, RoleDecision{RoleAdmin, SourceAdminEmails, ""}},
		{RoleInputs{Email: "boss@example.com", Groups: []string{"a"}}, policy, RoleDecision{RoleViewer, SourceGroup, "a"}},
		{RoleInputs{FirstUser: true}, policy, RoleDecision{RoleEditor, SourceDefault, ""}},
		{RoleInputs{FirstUser: true}, RolePolicy{}, RoleDecision{RoleAdmin, SourceFirstUser, ""}},
		{RoleInputs{Groups: []string{"a", "c", "b"}, Manual: &viewer}, policy, RoleDecision{RoleEditor, SourceGroup, "b"}},
		{RoleInputs{Groups: []string{"z"}, Manual: &viewer}, policy, RoleDecision{RoleViewer, SourceManual, ""}},
		{RoleInputs{Groups: []string{"pay", "b"}}, policy, RoleDecision{RoleEditor, SourceGroup, "b"}},
		{RoleInputs{Groups: []string{"pay", "b"}, Place: payments}, policy, RoleDecision{RoleAdmin, SourceGroup, "pay"}},
		{RoleInputs{Groups: []string{"pay", "b"}, Place: elsewhere}, policy, RoleDecision{}},
		{RoleInputs{Email: "boss@example.com", EmailTrusted: true, Place: payments}, policy, RoleDecision{}},
		{RoleInputs{FirstUser: true, Place: payments}, RolePolicy{}, RoleDecision{}},
		{RoleInputs{Manual: &viewer, Place: elsewhere}, policy, RoleDecision{RoleViewer, SourceManual, ""}},
		{RoleInputs{FirstUser: true, Place: Place{NoDefault: true}}, RolePolicy{}, RoleDecision{RoleAdmin, SourceFirstUser, ""}},
		{RoleInputs{Email: "new@example.com", Place: Place{NoDefault: true}}, policy, RoleDecision{}},
	}
	for _, c := range cases {
		if got := ResolveRole(c.in, c.policy); got != c.want {
			t.Errorf("ResolveRole(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
	for _, r := range []Role{RoleViewer, RoleCommenter, RoleEditor, RoleAdmin} {
		if parsed, ok := ParseRole(string(r)); !ok || parsed != r || !r.AtLeast(RoleViewer) || !RoleAdmin.AtLeast(r) {
			t.Errorf("role %s misordered", r)
		}
	}
	if _, ok := ParseRole("owner"); ok || Role("owner").AtLeast(RoleViewer) {
		t.Error("an unknown role is a role")
	}
	if !SourceGroup.Locked() || SourceManual.Locked() {
		t.Error("locked sources are wrong")
	}
}

func TestKeyStatesFollowRevocationAndExpiry(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(d time.Duration) pgtype.Timestamptz { return pgtype.Timestamptz{Time: now.Add(d), Valid: true} }
	cases := []struct {
		revoked, expires pgtype.Timestamptz
		want             string
	}{
		{at(-time.Hour), at(time.Hour), KeyStateRevoked},
		{pgtype.Timestamptz{}, pgtype.Timestamptz{}, KeyStateActive},
		{pgtype.Timestamptz{}, at(0), KeyStateExpired},
		{pgtype.Timestamptz{}, at(keyExpiringWithin - time.Second), KeyStateExpiring},
		{pgtype.Timestamptz{}, at(keyExpiringWithin), KeyStateActive},
	}
	for _, c := range cases {
		if got := keyState(c.revoked, c.expires, now); got != c.want {
			t.Errorf("keyState(%v, %v) = %s, want %s", c.revoked, c.expires, got, c.want)
		}
	}
}

func TestInstanceDescribesSignInWithoutSecrets(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, _ *fakeIssuer) { c.AllowAnyEmailDomain = true })
	token, hash, _ := opaquetoken.New("obk_")
	account := e.one(`INSERT INTO service_accounts (name, workspace_id) VALUES ('ci', '00000000-0000-0000-0000-000000000001') RETURNING id`)
	e.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, '00000000-0000-0000-0000-000000000001')`, account, hash)
	e.svc.cfg.IssuerURL = "https://user:pass@idp.example/realm"
	body := decode(t, e.do(req{path: "/api/v1/instance", header: bearer(token)}))
	if body["oidc_issuer_url"] != "https://idp.example/realm" || body["mcp_url"] != "http://observebase.test/mcp" || body["any_email_domain"] != true ||
		len(body["allowed_email_domains"].([]any)) != 0 || body["session_ttl_seconds"] != float64(3600) || body["version"] != "test" || body["workspace_mode"] != "single" {
		t.Errorf("instance = %v", body)
	}
	if !e.svc.EmailMaySignIn("x@anything.example") || e.svc.SignInURL(t.Context()) != "http://observebase.test/login" {
		t.Error("any domain is not allowed")
	}
	for email, problem := range map[string]bool{"a@b.c": false, "a b@c.d": true, "@b.c": true, "a@": true, "": true} {
		if (InviteEmailProblem(email) != "") != problem {
			t.Errorf("InviteEmailProblem(%q) = %q", email, InviteEmailProblem(email))
		}
	}
}

func TestInstanceNamesDomainsOnlyWhileAProviderSignsIn(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t, withoutProvider, func(c *Config, _ *fakeIssuer) {
		c.AllowedEmailDomains, c.ProviderName = []string{"example.com"}, "Okta"
	})
	token, hash, _ := opaquetoken.New("obk_")
	account := e.one(`INSERT INTO service_accounts (name, workspace_id) VALUES ('ci', '00000000-0000-0000-0000-000000000001') RETURNING id`)
	e.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, '00000000-0000-0000-0000-000000000001')`, account, hash)
	for offered, want := range map[bool]string{true: "Okta [example.com] false", false: " [] false"} {
		sso.offered = offered
		body := decode(t, e.do(req{path: "/api/v1/instance", header: bearer(token)}))
		if got := fmt.Sprint(body["oidc_provider_name"], " ", body["allowed_email_domains"], " ", body["any_email_domain"]); got != want || body["oidc_issuer_url"] != "" {
			t.Errorf("offered %v: instance = %v, want %q", offered, body, want)
		}
	}
}

func TestNewRefusesAConfigurationItCannotServe(t *testing.T) {
	t.Parallel()
	if _, err := New(Config{IssuerURL: "http://idp"}, nil, nil); err == nil {
		t.Error("no public URL was accepted")
	}
	if _, err := New(Config{IssuerURL: "http://%zz"}, nil, nil); err == nil {
		t.Error("an unparsable issuer was accepted")
	}
}
