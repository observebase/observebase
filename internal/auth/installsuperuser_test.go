package auth

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestInstallSuperusersComeFromAdminEmailsTheFirstUserOrAManualGrant(t *testing.T) {
	t.Parallel()
	listed := RolePolicy{AdminEmails: []string{"boss@example.com"}}
	for _, c := range []struct {
		name   string
		in     InstallSuperuserInputs
		policy RolePolicy
		want   RoleSource
	}{
		{"listed and verified", InstallSuperuserInputs{Email: "Boss@example.com", EmailTrusted: true}, listed, SourceAdminEmails},
		{"listed but unverified", InstallSuperuserInputs{Email: "boss@example.com"}, listed, ""},
		{"listed over manual", InstallSuperuserInputs{Email: "boss@example.com", EmailTrusted: true, Current: SourceManual}, listed, SourceAdminEmails},
		{"first user without a list", InstallSuperuserInputs{Email: "a@example.com", FirstUser: true}, RolePolicy{}, SourceFirstUser},
		{"first user with a list", InstallSuperuserInputs{Email: "a@example.com", FirstUser: true}, listed, ""},
		{"manual is kept", InstallSuperuserInputs{Email: "a@example.com", Current: SourceManual}, listed, SourceManual},
		{"dropped from the list", InstallSuperuserInputs{Email: "a@example.com", EmailTrusted: true, Current: SourceAdminEmails}, listed, ""},
		{"nobody", InstallSuperuserInputs{Email: "a@example.com", EmailTrusted: true}, RolePolicy{}, ""},
	} {
		if got := ResolveInstallSuperuser(c.in, c.policy); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestTheInstallFloorsReadTheirOwnFact(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	for _, c := range []struct {
		p      Principal
		floor  Role
		want   int
		needed string
	}{
		{Principal{Kind: KindUser, Role: RoleSuperuser, InstallSuperuser: true, ManagesInstall: true}, RoleInstallSuperuser, http.StatusOK, ""},
		{Principal{Kind: KindUser, Role: RoleAdmin, ManagesInstall: true}, RoleInstallSuperuser, http.StatusForbidden, "superuser"},
		{Principal{Kind: KindServiceAccount, Role: RoleSuperuser}, RoleInstallSuperuser, http.StatusForbidden, "superuser"},
		{Principal{Kind: KindUser, Role: RoleAdmin, ManagesInstall: true}, RoleInstallManager, http.StatusOK, ""},
		{Principal{Kind: KindUser, Role: RoleAdmin}, RoleInstallManager, http.StatusForbidden, "superuser"},
		{Principal{Kind: KindUser, Role: RoleEditor}, RoleInstallManager, http.StatusForbidden, "admin"},
		{Principal{Kind: KindServiceAccount, Role: RoleSuperuser}, RoleAdmin, http.StatusOK, ""},
	} {
		r := gin.New()
		r.GET("/", func(ctx *gin.Context) {
			ctx.Request = ctx.Request.WithContext(WithPrincipal(ctx.Request.Context(), c.p))
		}, RequireRole(c.floor), func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != c.want {
			t.Errorf("%+v on %s = %d, want %d", c.p, c.floor, w.Code, c.want)
		}
		if w.Code == http.StatusForbidden {
			var body map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body["needed_role"] != c.needed || body["code"] != "forbidden_role" {
				t.Errorf("%+v on %s refusal = %s", c.p, c.floor, w.Body)
			}
		}
	}
}

func TestOnlyTheFlagMakesASuperuserAndASingleWorkspaceAdminStillManagesTheInstall(t *testing.T) {
	t.Parallel()
	for _, multi := range []bool{false, true} {
		e := newEnv(t, func(c *Config, _ *fakeIssuer) {
			c.Multi = multi
			c.RolePolicy = RolePolicy{AdminEmails: []string{"boss@example.com"}}
		})
		boss := e.signIn("boss@example.com")
		pat := e.signIn("pat@example.com")
		if got := e.one(`SELECT string_agg(email || ':' || coalesce(install_admin_source, '-'), ' ' ORDER BY email) FROM users`); got != "boss@example.com:admin_emails pat@example.com:-" {
			t.Errorf("multi=%v Superusers = %s", multi, got)
		}
		e.d.Exec(t, `UPDATE workspace_members SET role = 'admin' WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`)
		e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE email = 'boss@example.com')`)
		me := func(cookie *http.Cookie) string {
			body := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{cookie}}))
			return fmt.Sprint(body["role"], " superuser=", body["install_superuser"], " manages=", body["manages_install"])
		}
		if got, want := me(boss), "superuser superuser=true manages=true"; got != want {
			t.Errorf("multi=%v boss, listed and no longer a member: %s, want %s", multi, got, want)
		}
		wantPat := "admin superuser=<nil> manages=true"
		if multi {
			wantPat = " superuser=<nil> manages=<nil>"
		}
		if got := me(pat); got != wantPat {
			t.Errorf("multi=%v pat, a workspace Admin by hand: %s, want %s", multi, got, wantPat)
		}

		e.svc.cfg.RolePolicy = RolePolicy{AdminEmails: []string{"other@example.com"}}
		if err := e.svc.ReconcileRoles(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := e.one(`SELECT coalesce(install_admin_source, '-') FROM users WHERE email = 'boss@example.com'`); got != "-" {
			t.Errorf("multi=%v boss is still a Superuser by %s after leaving the list", multi, got)
		}
	}
}
