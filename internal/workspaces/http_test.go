package workspaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func init() { gin.SetMode(gin.TestMode) }

type api struct {
	env
	router *gin.Engine
}

func (e env) as(caller auth.Principal, in uuid.UUID, before ...gin.HandlerFunc) api {
	router := gin.New()
	router.Use(before...)
	routes := auth.NewRoutes(router.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(In(auth.WithPrincipal(c.Request.Context(), caller), in))
	}))
	e.svc.OwnMembership().Register(routes)
	e.svc.SuperuserGrants().Register(routes)
	return api{env: e, router: router}
}

func (a api) expect(method, path string, status int, code string) {
	a.t.Helper()
	w := httptest.NewRecorder()
	a.router.ServeHTTP(w, httptest.NewRequestWithContext(a.t.Context(), method, "/api/v1"+path, nil))
	var out struct {
		Code string `json:"code"`
	}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			a.t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
		}
	}
	if w.Code != status || out.Code != code {
		a.t.Fatalf("%s %s = %d %s, want %d %s", method, path, w.Code, out.Code, status, code)
	}
}

func user(name string, id uuid.UUID, role auth.Role) auth.Principal {
	return auth.Principal{Kind: auth.KindUser, ID: id.String(), Name: name, Role: role}
}

func TestAWorkspaceAdminRemovesAMemberFromTheirOwnWorkspaceOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pay := dbtest.AddWorkspace(t, e.d, "payments")
	pat, sam, kim := e.user("pat"), e.user("sam"), e.user("kim")
	e.member(pay, pat, auth.RoleAdmin)
	e.member(pay, sam, auth.RoleViewer)
	patAdmin := e.as(user("pat", pat, auth.RoleAdmin), pay)
	samViewer := e.as(user("sam", sam, auth.RoleViewer), pay)
	adminKey := e.as(auth.Principal{Kind: auth.KindServiceAccount, ID: uuid.NewString(), Name: "ci", Role: auth.RoleAdmin}, pay)
	membership := func(id uuid.UUID) string { return "/users/" + id.String() + "/membership" }

	samViewer.expect(http.MethodDelete, membership(pat), http.StatusForbidden, "forbidden_role")
	adminKey.expect(http.MethodDelete, membership(sam), http.StatusForbidden, "forbidden")
	patAdmin.expect(http.MethodDelete, membership(kim), http.StatusNotFound, "not_found")
	patAdmin.expect(http.MethodDelete, membership(pat), http.StatusConflict, "last_admin")
	patAdmin.expect(http.MethodDelete, membership(sam), http.StatusNoContent, "")

	if got := e.one(`SELECT string_agg(w.slug, ' ') FROM workspace_members m JOIN workspaces w ON w.id = m.workspace_id WHERE m.user_id = $1`, sam); got != "default" {
		t.Errorf("sam's memberships = %s, want only the first workspace", got)
	}
	removed := e.d.AuditEvents(t, "member.remove")
	if len(removed) != 1 || removed[0].TargetKind != "workspace" || removed[0].TargetID != pay.String() || removed[0].Data["user_id"] != sam.String() || removed[0].Data["from_role"] != "viewer" {
		t.Errorf("member.remove events = %+v", removed)
	}

	locked := e.user("lee")
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role, role_source) VALUES ($1, $2, 'viewer', 'admin_emails')`, pay, locked)
	patAdmin.expect(http.MethodDelete, membership(locked), http.StatusConflict, "role_locked")

	e.d.Exec(t, `UPDATE workspaces SET state = 'deleting' WHERE id = $1`, pay)
	patAdmin.expect(http.MethodDelete, membership(locked), http.StatusConflict, "workspace_deleting")
}

func TestARefusedMembershipRemovalIsRecordedAgainstTheRequestWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pay := dbtest.AddWorkspace(t, e.d, "payments")
	pat, sam := e.user("pat"), e.user("sam")
	e.member(pay, pat, auth.RoleAdmin)
	e.member(pay, sam, auth.RoleViewer)

	rec := audit.New(audit.Config{DB: e.d.DB, Multi: true})
	mw, err := rec.Middleware()
	if err != nil {
		t.Fatal(err)
	}
	path := "/users/" + pat.String() + "/membership"
	e.as(user("sam", sam, auth.RoleViewer), pay, mw).expect(http.MethodDelete, path, http.StatusForbidden, "forbidden_role")
	e.as(user("pat", pat, auth.RoleAdmin), pay, mw).expect(http.MethodDelete, path, http.StatusConflict, "last_admin")
	stopped, stop := context.WithCancel(context.Background())
	stop()
	rec.Run(stopped)

	got := e.one(`SELECT coalesce(string_agg(concat_ws(':', outcome, reason, target_kind, target_id), ' ' ORDER BY outcome), '') FROM audit_events WHERE scope = 'install' AND action = 'member.remove'`)
	if want := "denied:forbidden_role:workspace:" + pay.String() + " failed:last_admin:workspace:" + pay.String(); got != want {
		t.Errorf("member.remove in the install trail = %q, want %q", got, want)
	}
}

func TestInstallSuperuserGrantsAreManualAndTheLastInstallSuperuserStays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pat, boss := e.user("pat"), e.user("boss")
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'admin_emails' WHERE id = $1`, boss)
	a := e.as(e.root, workspace.Default().ID)
	grant := func(id uuid.UUID) string { return "/install-superusers/" + id.String() }

	a.expect(http.MethodPut, grant(pat), http.StatusNoContent, "")
	a.expect(http.MethodPut, grant(pat), http.StatusNoContent, "")
	if got := e.one(`SELECT install_admin_source FROM users WHERE id = $1`, pat); got != "manual" {
		t.Errorf("granted source = %s", got)
	}
	a.expect(http.MethodDelete, grant(boss), http.StatusConflict, "role_locked")
	a.expect(http.MethodDelete, grant(pat), http.StatusNoContent, "")
	a.expect(http.MethodDelete, grant(pat), http.StatusNoContent, "")
	a.expect(http.MethodPut, grant(uuid.New()), http.StatusNotFound, "not_found")
	if got := len(e.d.AuditEvents(t, "install_superuser.grant")) + len(e.d.AuditEvents(t, "install_superuser.revoke")); got != 2 {
		t.Errorf("%d Superuser events, want one grant and one revoke", got)
	}

	e.d.Exec(t, `UPDATE users SET install_admin_source = NULL WHERE id = $1`, boss)
	a.expect(http.MethodDelete, grant(uuid.MustParse(e.root.ID)), http.StatusConflict, "last_admin")
}
