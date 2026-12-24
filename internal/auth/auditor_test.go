package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestOnlyASuperuserGivesOrTakesTheAuditorRole(t *testing.T) {
	t.Parallel()
	w := newEnv(t)
	w.signIn("root@example.com")
	session := w.signIn("pat@example.com")
	id := func(email string) (id pgtype.UUID) {
		_ = id.Scan(w.one(`SELECT id FROM users WHERE email = $1`, email))
		return id
	}
	pat := id("pat@example.com")
	root := Principal{Kind: KindUser, ID: id("root@example.com").String(), InstallSuperuser: true}
	admin := Principal{Kind: KindUser, ID: root.ID, Role: RoleAdmin, ManagesInstall: true}
	auditor, viewer := RoleAuditor, RoleViewer
	set := func(by Principal, role *Role) error {
		return w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			return w.svc.SetManualRole(t.Context(), q, by, pat, role)
		})
	}
	refused := func(what string, err error) {
		t.Helper()
		var refusal *RoleRefusedError
		if !errors.As(err, &refusal) || refusal.Answer(admin).NeededRole != string(RoleSuperuser) {
			t.Errorf("%s = %v, want a refusal that names the Superuser role", what, err)
		}
	}
	refused("an Admin gives it", set(admin, &auditor))
	refused("an Admin gives it as a membership", w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := w.svc.SetMember(t.Context(), q, admin, "default", pat, auditor)
		return err
	}))
	if err := set(root, &auditor); err != nil {
		t.Fatal(err)
	}
	refused("an Admin takes it", set(admin, &viewer))
	refused("an Admin clears it", set(admin, nil))

	again := w.signIn("pat@example.com")
	me := decode(t, w.do(req{path: "/api/v1/me", cookies: []*http.Cookie{again}}))
	if me["role"] != "auditor" || me["manages_install"] == true {
		t.Errorf("after signing in again = %v", me)
	}
	if got := w.do(req{path: "/api/v1/probe", cookies: []*http.Cookie{session}}).Code; got != http.StatusForbidden {
		t.Errorf("a route for Viewers = %d", got)
	}
	if err := w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := w.svc.Deactivate(t.Context(), q, admin, pat)
		return err
	}); err != nil {
		t.Errorf("an Admin deactivates an auditor = %v", err)
	}
}

func TestAnAuditorsListOpensNoRouteOnTheSuperuserFloor(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	for floor, want := range map[Role]int{RoleAdmin: http.StatusNoContent, RoleInstallSuperuser: http.StatusForbidden} {
		router := gin.New()
		api := router.Group("/api/v1", func(c *gin.Context) {
			c.Request = c.Request.WithContext(WithPrincipal(c.Request.Context(), Principal{Kind: KindUser, Role: RoleAuditor}))
		})
		NewRoutes(api).GET("/audit/checkpoints", floor, Read, func(c *gin.Context) { c.Status(http.StatusNoContent) })
		answer := httptest.NewRecorder()
		router.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/audit/checkpoints", nil))
		if answer.Code != want {
			t.Errorf("on the floor %s = %d, want %d", floor, answer.Code, want)
		}
	}
}

func TestAnAuditorKeepsNoPreferencesFromAnEarlierRole(t *testing.T) {
	t.Parallel()
	got := (&Service{}).preferencesOf(t.Context(), Principal{Kind: KindUser, Role: RoleAuditor})
	if got == nil || got.TimeZone != nil || got.Model != nil {
		t.Errorf("an auditor's preferences = %+v, want both unset", got)
	}
}

func TestTheAuditorRoleIsParsedOnlyWhereAnEditionOffersIt(t *testing.T) {
	t.Parallel()
	s := &Service{}
	if _, ok := s.ParseGrantedRole("auditor"); ok {
		t.Error("the open server grants the auditor role")
	}
	s.OfferAuditor(true)
	for name, want := range map[string]bool{"auditor": true, "admin": true, "superuser": false, "": false} {
		if _, ok := s.ParseGrantedRole(name); ok != want {
			t.Errorf("%q is granted = %v", name, ok)
		}
	}
	for _, parse := range []func(string) (Role, bool){ParseRole, ParseAnyRole} {
		if _, ok := parse("auditor"); ok {
			t.Error("an invite, a group or a service account can hold the auditor role")
		}
	}
	for _, floor := range []Role{RoleViewer, RoleAdmin, RoleSuperuser} {
		if RoleAuditor.AtLeast(floor) {
			t.Errorf("an auditor passes the %s floor", floor)
		}
	}
}
