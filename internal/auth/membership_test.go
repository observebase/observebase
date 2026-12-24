package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAUserWithoutAMembershipIsSignedInButHasNoRole(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	pat := e.signIn("pat@example.com")
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`)

	for _, path := range []string{"/api/v1/me", "/api/v1/instance"} {
		if w := e.do(req{path: path, cookies: []*http.Cookie{pat}}); w.Code != http.StatusOK {
			t.Errorf("%s without a role = %d %s, want it answered for a signed-in user", path, w.Code, w.Body)
		}
	}
	if body := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{pat}})); body["role"] != "" {
		t.Errorf("/me reports role %v for a user with no membership, want none", body["role"])
	}
}

func TestEveryFloorButSignedInRefusesAUserWithNoRole(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	for _, c := range []struct {
		floor Role
		want  int
	}{{RoleSignedIn, http.StatusOK}, {RoleViewer, http.StatusForbidden}, {RoleEditor, http.StatusForbidden}, {RoleAdmin, http.StatusForbidden}} {
		r := gin.New()
		r.GET("/", func(ctx *gin.Context) {
			ctx.Request = ctx.Request.WithContext(WithPrincipal(ctx.Request.Context(), Principal{Kind: KindUser, ID: "u"}))
		}, RequireRole(c.floor), func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Code != c.want {
			t.Errorf("floor %q for a user with no role = %d, want %d", c.floor, w.Code, c.want)
		}
	}
}

func TestAUserWithoutAMembershipHasNoPrincipal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	e.signIn("pat@example.com")
	id := e.one(`SELECT id::text FROM users WHERE email = 'pat@example.com'`)
	if _, err := e.svc.Principal(t.Context(), KindUser, id); err != nil {
		t.Fatalf("a member has no principal: %v", err)
	}
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, id)
	if _, err := e.svc.Principal(t.Context(), KindUser, id); !errors.Is(err, ErrPrincipalGone) {
		t.Errorf("a removed member's principal = %v, want ErrPrincipalGone", err)
	}
}

func TestSigningInWritesTheUserAndTheMembershipTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	e.d.Exec(t, `CREATE FUNCTION refuse_membership() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no membership'; END $$`)
	e.d.Exec(t, `CREATE TRIGGER refuse_membership BEFORE INSERT ON workspace_members FOR EACH ROW EXECUTE FUNCTION refuse_membership()`)

	l := e.startLogin("/")
	w := e.callback(l, e.idp.grant(l.challenge, e.claims(l, "late@example.com")))
	if w.Code == http.StatusFound && cookie(w, "observebase_session") != nil {
		t.Errorf("a sign-in whose membership could not be written got a session")
	}
	if got := e.one(`SELECT count(*)::text FROM users WHERE email = 'late@example.com'`); got != "0" {
		t.Errorf("a failed sign-in left %s user rows, want none", got)
	}
}
