package auth

import (
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

type twoWorkspaces struct {
	*env
	log      *changeLog
	payments workspace.Workspace
	bare     *gin.Engine
}

func newTwoWorkspaces(t *testing.T, policy RolePolicy) twoWorkspaces {
	t.Helper()
	payments := workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed()
	served.Serve(workspace.Default(), "default")
	served.Serve(payments, "payments")
	e := newEnv(t, func(c *Config, _ *fakeIssuer) {
		c.Multi = true
		c.Served = served
		c.RolePolicy = policy
	})
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'payments', 'Payments')`, payments.ID)
	log := &changeLog{}
	e.svc.RecordChanges(e.d.DB, log)
	bare := gin.New()
	e.svc.Mount(bare.Group("/api/v1")).GET("/probe", RoleViewer, Read, func(c *gin.Context) { c.Status(http.StatusOK) })
	return twoWorkspaces{env: e, log: log, payments: payments, bare: bare}
}

func (w twoWorkspaces) memberships() string {
	w.t.Helper()
	return w.one(`SELECT coalesce(string_agg(u.email || '@' || ws.slug || ':' || m.role || ':' || m.role_source, ' ' ORDER BY u.email, ws.slug), '')
		FROM workspace_members m JOIN users u ON u.id = m.user_id JOIN workspaces ws ON ws.id = m.workspace_id`)
}

func TestReconcilingRolesLeavesARemovedMemberRemoved(t *testing.T) {
	t.Parallel()
	for _, multi := range []bool{false, true} {
		e := newEnv(t, func(c *Config, _ *fakeIssuer) { c.Multi = multi })
		e.signIn("root@example.com")
		e.signIn("pat@example.com")
		e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`)
		if err := e.svc.ReconcileRoles(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := e.one(`SELECT count(*)::text FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`); got != "0" {
			t.Errorf("multi=%v reconcile brought back %s membership rows for a removed member", multi, got)
		}
	}
}

func TestMultiSignInJoinsOnlyWhereThePolicyOrAnInvitePlacesTheUser(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleAdmin, Workspace: "payments"}, {Group: "ops", Role: RoleCommenter}}})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	w.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	w.signIn("ops@example.com", func(c map[string]any) { c["groups"] = []any{"ops"} })
	if got := w.memberships(); got != "grp@example.com@payments:admin:group ops@example.com@default:commenter:group root@example.com@default:admin:first_user" {
		t.Errorf("memberships = %s, want the first user an Admin of the first workspace only, the group mappings honoured per workspace and nobody joined by default", got)
	}
	if got := w.one(`SELECT string_agg(email || ':' || coalesce(install_admin_source, '-'), ' ' ORDER BY email) FROM users`); got != "grp@example.com:- ops@example.com:- pat@example.com:- root@example.com:first_user" {
		t.Errorf("Superusers = %s", got)
	}

	w.signIn("pat@example.com")
	if got := w.one(`SELECT count(*)::text FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`); got != "0" {
		t.Errorf("a second sign-in gave pat %s memberships, want none", got)
	}
}

func TestAMultiGroupMembershipThatLapsesEndsTheMembership(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	w.signIn("root@example.com")
	w.signIn("grp@example.com")
	w.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	if got := w.memberships(); got != "grp@example.com@payments:viewer:group root@example.com@default:admin:first_user" {
		t.Fatalf("memberships after the group was granted = %s", got)
	}
	w.signIn("grp@example.com")
	if got := w.memberships(); got != "root@example.com@default:admin:first_user" {
		t.Errorf("memberships after the group lapsed = %s, want grp's payments membership gone", got)
	}
	if len(w.log.roles) != 2 || w.log.roles[0].From != "" || w.log.roles[0].To != RoleViewer || w.log.roles[1].From != RoleViewer || w.log.roles[1].To != "" {
		t.Errorf("role changes = %+v, want a join from no role to viewer, then viewer to no role", w.log.roles)
	}
}

func TestAnExistingUserAcceptsAPendingInviteAtSignIn(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	w.d.Exec(t, `INSERT INTO workspace_members (workspace_id, state, email, role, invited_by_kind, invited_by_id, invited_by_name)
		SELECT $1, 'invited', 'Pat@example.com', 'editor', 'user', id, 'root' FROM users WHERE email = 'root@example.com'`, w.payments.ID)
	w.signIn("pat@example.com")
	if got := w.memberships(); got != "pat@example.com@payments:editor:manual root@example.com@default:admin:first_user" {
		t.Errorf("memberships = %s, want pat in payments by the invite", got)
	}
	if got := w.one(`SELECT count(*)::text FROM workspace_members WHERE state = 'invited'`); got != "0" {
		t.Errorf("%s invites left, want the accepted one gone", got)
	}
}

func TestInSingleModeOnlyAFirstSignInAcceptsAnInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	e.signIn("pat@example.com")
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, state, email, role, invited_by_kind, invited_by_id, invited_by_name)
		SELECT $1, 'invited', 'pat@example.com', 'viewer', 'user', id, 'root' FROM users WHERE email = 'root@example.com'`, workspace.Default().ID)
	e.signIn("pat@example.com")
	if got := e.one(`SELECT m.role || ':' || m.role_source FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE u.email = 'pat@example.com'`); got != "editor:default" {
		t.Errorf("pat = %s, want the role of the first sign-in kept as before", got)
	}
	if got := e.one(`SELECT count(*)::text FROM workspace_members WHERE state = 'invited'`); got != "1" {
		t.Errorf("%s invites left, want the invite of an existing user left pending", got)
	}
}

func TestOneWorkspaceFailingToSettleStillSignsTheUserIn(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleEditor, Workspace: "payments"}, {Group: "pay", Role: RoleViewer}}})
	w.signIn("root@example.com")
	w.d.Exec(t, `CREATE FUNCTION refuse_payments() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.workspace_id <> '00000000-0000-0000-0000-000000000001' THEN RAISE EXCEPTION 'no payments'; END IF; RETURN NEW; END $$`)
	w.d.Exec(t, `CREATE TRIGGER refuse_payments BEFORE INSERT ON workspace_members FOR EACH ROW EXECUTE FUNCTION refuse_payments()`)
	session := w.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	if code := w.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}).Code; code != http.StatusOK {
		t.Errorf("/me after a partial settle = %d", code)
	}
	if got := w.memberships(); got != "grp@example.com@default:viewer:group root@example.com@default:admin:first_user" {
		t.Errorf("memberships = %s, want the first workspace settled though payments failed", got)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "workspace membership not settled at sign-in"), "membership_settle_failed")

	w.d.Exec(t, `DROP TRIGGER refuse_payments ON workspace_members`)
	w.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	if got := w.memberships(); got != "grp@example.com@default:viewer:group grp@example.com@payments:editor:group root@example.com@default:admin:first_user" {
		t.Errorf("memberships after the next sign-in = %s, want payments repaired", got)
	}
}

func TestAJoinIsRecordedFromNoRoleRatherThanAPlaceholder(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, _ *fakeIssuer) {
		c.RolePolicy = RolePolicy{GroupRoles: []GroupRole{{Group: "readers", Role: RoleViewer}}}
	})
	log := &changeLog{}
	e.svc.RecordChanges(e.d.DB, log)
	e.signIn("root@example.com")
	e.signIn("pat@example.com")
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = (SELECT id FROM users WHERE email = 'pat@example.com')`)
	e.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"readers"} })
	if len(log.roles) != 1 || log.roles[0].From != "" || log.roles[0].To != RoleViewer {
		t.Errorf("role changes = %+v, want one from no role to viewer", log.roles)
	}
}

func TestInMultiModeTheLastActiveInstallSuperuserIsNotDeactivated(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, _ *fakeIssuer) {
		c.Multi = true
		c.RolePolicy = RolePolicy{AdminEmails: []string{"a@example.com", "b@example.com"}}
	})
	e.signIn("a@example.com")
	e.signIn("b@example.com")
	e.signIn("c@example.com")
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT '00000000-0000-0000-0000-000000000001', id, 'admin' FROM users WHERE email = 'c@example.com'`)
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE email = 'b@example.com'`)
	var a pgtype.UUID
	if err := a.Scan(e.one(`SELECT id::text FROM users WHERE email = 'a@example.com'`)); err != nil {
		t.Fatal(err)
	}
	b := Principal{Kind: KindUser, ID: e.one(`SELECT id::text FROM users WHERE email = 'b@example.com'`), Name: "b", InstallSuperuser: true}
	deactivate := func() error {
		return e.d.InOwnerTx(t.Context(), func(q *dbsqlc.Queries) error {
			_, err := e.svc.Deactivate(t.Context(), q, b, a)
			return err
		})
	}
	if err := deactivate(); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("deactivating the last active Superuser = %v, want ErrLastAdmin", err)
	}
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE email = 'c@example.com'`)
	if err := deactivate(); err != nil {
		t.Errorf("deactivating once another Superuser is active = %v", err)
	}
}

func TestAnUnnamedMultiRequestRunsInItsKeysWorkspaceOrNowhere(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	token, hash, _ := opaquetoken.New("obk_")
	account := w.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'viewer', $1) RETURNING id`, w.payments.ID)
	w.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, $3)`, account, hash, w.payments.ID)
	unknown, _, _ := opaquetoken.New("obk_")
	w.signIn("pat@example.com")
	user, userHash, _ := opaquetoken.New(opaquetoken.CLITokenPrefix)
	w.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at, kind) SELECT $1, id, now() + interval '1 hour', 'cli' FROM users WHERE email = 'pat@example.com'`, userHash)
	pick := func(header string) workspace.Workspace {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/me", nil)
		if header != "" {
			c.Request.Header.Set("Authorization", header)
		}
		return w.svc.KeyWorkspace(c)
	}
	nowhere := workspace.Nowhere()
	for _, c := range []struct {
		name   string
		header string
		want   workspace.Workspace
	}{
		{"no credentials", "", nowhere},
		{"a payments key", "Bearer " + token, w.payments},
		{"an unknown key", "Bearer " + unknown, nowhere},
		{"a user token", "Bearer " + user, nowhere},
	} {
		if got := pick(c.header); got != c.want {
			t.Errorf("%s: picked %v, want %v", c.name, got.ID, c.want.ID)
		}
	}
	for range keyMissesPerAddressPerMinute {
		pick("Bearer " + unknown)
	}
	if got := pick("Bearer " + token); got != nowhere {
		t.Errorf("an address that spent its key misses on unknown keys still walks to %v", got.ID)
	}
	if signIn := w.do(req{path: "/api/v1/auth/login"}); signIn.Header().Get("Location") == "/login?error=too_many_sign_ins" {
		t.Error("key misses spent the address's sign-in limit")
	}
}

func (w twoWorkspaces) key(in workspace.Workspace, columns string) string {
	w.t.Helper()
	token, hash, _ := opaquetoken.New("obk_")
	account := w.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci-' || left(gen_random_uuid()::text, 8), 'viewer', $1) RETURNING id`, in.ID)
	w.d.Exec(w.t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id, last_used_at) VALUES ($1, 'k', 'obk_', $2, $3, now())`, account, hash, in.ID)
	if columns != "" {
		w.d.Exec(w.t, `UPDATE service_account_keys SET `+columns+` WHERE token_hash = $1`, hash)
	}
	return token
}

func (w twoWorkspaces) askWith(token string, named *workspace.Name) (*httptest.ResponseRecorder, int64) {
	w.t.Helper()
	r := httptest.NewRequestWithContext(w.t.Context(), http.MethodGet, "/api/v1/probe", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = r
	before := w.d.Statements()
	if named == nil {
		r = r.WithContext(workspace.With(r.Context(), w.svc.KeyWorkspace(c)))
	} else {
		r = r.WithContext(workspace.WithNamed(r.Context(), *named))
	}
	answer := httptest.NewRecorder()
	w.bare.ServeHTTP(answer, r)
	return answer, w.d.Statements() - before
}

func TestARefusedKeyNeverTellsWhyItWasRefused(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	unknown, _, _ := opaquetoken.New("obk_")
	deleted := workspace.Workspace{ID: uuid.New()}
	w.d.Exec(t, `INSERT INTO workspaces (id, slug, name, state) VALUES ($1, 'gone', 'Gone', 'deleting')`, deleted.ID)
	named := func(slug string, id workspace.Workspace) *workspace.Name {
		return &workspace.Name{Workspace: id, Slug: slug}
	}
	atDefault := named("default", workspace.Default())
	valid := w.key(w.payments, "")
	for _, place := range []struct {
		name  string
		at    *workspace.Name
		reads int64
		keys  map[string]string
	}{
		{"without a workspace in the path", nil, 2, map[string]string{
			"expired": w.key(w.payments, "expires_at = now() - interval '1 minute'"), "revoked": w.key(w.payments, "revoked_at = now()"),
			"in a deleted workspace": w.key(deleted, ""),
		}},
		{"under a workspace's path", atDefault, 1, map[string]string{
			"expired": w.key(workspace.Default(), "expires_at = now() - interval '1 minute'"), "revoked": w.key(workspace.Default(), "revoked_at = now()"),
			"in a deleted workspace": w.key(deleted, ""), "of another workspace": valid,
		}},
	} {
		want, reads := w.askWith(unknown, place.at)
		if want.Code != http.StatusUnauthorized || reads != place.reads {
			t.Fatalf("an unknown key %s = %d %s after %d reads, want 401 after %d", place.name, want.Code, want.Body, reads, place.reads)
		}
		for name, token := range place.keys {
			got, gotReads := w.askWith(token, place.at)
			if got.Code != want.Code || got.Body.String() != want.Body.String() || !maps.EqualFunc(got.Header(), want.Header(), slices.Equal) {
				t.Errorf("a key %s, %s = %d %s %v, want the answer of an unknown key", name, place.name, got.Code, got.Body, got.Header())
			}
			if gotReads != reads {
				t.Errorf("a key %s, %s took %d reads and an unknown one %d", name, place.name, gotReads, reads)
			}
		}
	}
	if got, reads := w.askWith(valid, nil); got.Code != http.StatusOK || reads != 2 {
		t.Errorf("a payments key = %d %s after %d reads, want 200 after 2", got.Code, got.Body, reads)
	}
	if got, reads := w.askWith(valid, named("payments", w.payments)); got.Code != http.StatusOK || reads != 1 {
		t.Errorf("a payments key under its own path = %d %s after %d reads, want 200 after 1", got.Code, got.Body, reads)
	}
}

func TestAUsersHomeSkipsASuspendedMembership(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	root := w.signIn("root@example.com")
	pat := w.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	home := func(cookie *http.Cookie) string {
		r := httptest.NewRequestWithContext(workspace.With(t.Context(), workspace.Nowhere()), http.MethodGet, "/d/x", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		slug, found := w.svc.Home(r)
		if found == (slug == "") {
			t.Errorf("Home = %q %v", slug, found)
		}
		return slug
	}
	if got := home(nil); got != "" {
		t.Errorf("no session has home %q", got)
	}
	if got := home(root); got != "default" {
		t.Errorf("a member of the first workspace has home %q", got)
	}
	if got := home(pat); got != "payments" {
		t.Errorf("a member of payments only has home %q", got)
	}
	w.d.Exec(t, `UPDATE workspaces SET state = 'suspended' WHERE id = $1`, w.payments.ID)
	if got := home(pat); got != "" {
		t.Errorf("a member of a suspended workspace only has home %q", got)
	}
}

func TestANamedWorkspaceIsNotFoundForAUserWhoIsNotAMember(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	w.signIn("root@example.com")
	sam := w.signIn("sam@example.com")
	pat := w.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	payments := &workspace.Name{Slug: "payments", Workspace: w.payments}
	unknown := &workspace.Name{Slug: "no-such", Workspace: workspace.Nowhere()}
	var bodies []string
	for _, named := range []*workspace.Name{payments, unknown} {
		for _, r := range []req{{path: "/api/v1/me"}, {path: "/api/v1/instance"}, {path: "/api/v1/probe"}, {method: http.MethodPost, path: "/api/v1/probe"}} {
			r.named, r.cookies = named, []*http.Cookie{sam}
			got := w.do(r)
			if got.Code != http.StatusNotFound {
				t.Errorf("%s %s in %s = %d %s, want 404", r.method, r.path, named.Slug, got.Code, got.Body)
			}
			bodies = append(bodies, got.Body.String())
			r.cookies = nil
			if got := w.do(r); got.Code != http.StatusUnauthorized {
				t.Errorf("anonymous %s %s in %s = %d, want 401", r.method, r.path, named.Slug, got.Code)
			}
		}
	}
	for _, body := range bodies[1:] {
		if body != bodies[0] {
			t.Errorf("a refusal body differs: %q and %q", body, bodies[0])
		}
	}
	if got := w.do(req{path: "/api/v1/probe", named: payments, cookies: []*http.Cookie{pat}}); got.Code != http.StatusOK {
		t.Errorf("a member of payments = %d %s", got.Code, got.Body)
	}
	crossSite := w.do(req{method: http.MethodPost, path: "/api/v1/probe", named: unknown, cookies: []*http.Cookie{sam}, header: map[string]string{"Sec-Fetch-Site": "cross-site"}})
	if crossSite.Code != http.StatusForbidden || decode(t, crossSite)["code"] != "csrf_rejected" {
		t.Errorf("a cross-site write to an unknown workspace = %d %s, want the CSRF refusal first", crossSite.Code, crossSite.Body)
	}
	w.flush()
	if got := w.one(`SELECT count(*)::text FROM audit_events WHERE action = 'auth.workspace_refused' AND outcome = 'denied' AND reason = 'not_a_member'`); got == "0" {
		t.Error("no refusal was recorded")
	}
}

func TestAKeyUnderAWorkspaceThisServerStoppedServingIsNotFound(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	token, hash, _ := opaquetoken.New("obk_")
	account := w.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'viewer', $1) RETURNING id`, w.payments.ID)
	w.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, $3)`, account, hash, w.payments.ID)
	probe := req{path: "/api/v1/probe", named: &workspace.Name{Slug: "payments", Workspace: w.payments}, header: map[string]string{"Authorization": "Bearer " + token}}
	if got := w.do(probe); got.Code != http.StatusOK {
		t.Fatalf("a payments key under payments = %d %s", got.Code, got.Body)
	}
	w.svc.cfg.Served.Retire(w.payments)
	if got := w.do(probe); got.Code != http.StatusNotFound || decode(t, got)["code"] != "not_found" {
		t.Errorf("a key under a workspace no longer served = %d %s, want 404", got.Code, got.Body)
	}
}

func TestAStreamEndsWhenItsUserLeavesOrItsWorkspaceIsSuspended(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	w.signIn("root@example.com")
	pat := w.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	payments := workspace.Name{Slug: "payments", Workspace: w.payments}
	still := func() bool {
		r := httptest.NewRequestWithContext(workspace.WithNamed(t.Context(), payments), http.MethodGet, "/api/v1/activity", nil)
		r.AddCookie(pat)
		_, ok, err := w.svc.RequestPrincipal(r)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !still() {
		t.Fatal("a member's stream was refused")
	}
	w.svc.cfg.Served.Retire(w.payments)
	if still() {
		t.Error("a stream in a workspace no longer served goes on")
	}
	w.svc.cfg.Served.Serve(w.payments, "payments")
	w.d.Exec(t, `DELETE FROM workspace_members WHERE workspace_id = $1`, w.payments.ID)
	if still() {
		t.Error("a stream goes on after its user left the workspace")
	}
}

func TestOnlyAnActiveMemberIsRememberedInAWorkspace(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	w.signIn("root@example.com")
	sam := w.signIn("sam@example.com")
	pat := w.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	remembered := func(cookie *http.Cookie) string {
		named := workspace.Name{Slug: "payments", Workspace: w.payments}
		r := httptest.NewRequestWithContext(workspace.With(workspace.WithNamed(t.Context(), named), w.payments), http.MethodGet, "/d/x", nil)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		w.svc.RememberWorkspace(rec, r, "payments")
		return rec.Header().Get("Set-Cookie")
	}
	if got := remembered(pat); !strings.HasPrefix(got, lastWorkspaceCookie+"=payments;") {
		t.Errorf("a member of payments set %q", got)
	}
	for name, cookie := range map[string]*http.Cookie{"signed out": nil, "a non-member": sam} {
		if got := remembered(cookie); got != "" {
			t.Errorf("%s set %q", name, got)
		}
	}
	w.d.Exec(t, `UPDATE workspaces SET state = 'suspended' WHERE id = $1`, w.payments.ID)
	if got := remembered(pat); got != "" {
		t.Errorf("a member of a suspended workspace set %q", got)
	}
}

func TestMyWorkspacesListsAUsersMembershipsAndAKeysOneWorkspace(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	w.signIn("root@example.com")
	pat := w.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	got := w.do(req{path: "/api/v1/me/workspaces", cookies: []*http.Cookie{pat}})
	if got.Code != http.StatusOK {
		t.Fatalf("my workspaces = %d %s", got.Code, got.Body)
	}
	if want := `{"ask":[],"workspaces":[{"slug":"payments","name":"Payments","role":"viewer","state":"active","url":"http://observebase.test/w/payments"}]}`; got.Body.String() != want {
		t.Errorf("my workspaces = %s, want %s", got.Body, want)
	}
	lee := w.signIn("lee@example.com")
	if want := `{"ask":[{"name":"root","email":"root@example.com"}],"workspaces":[]}`; w.do(req{path: "/api/v1/me/workspaces", cookies: []*http.Cookie{lee}}).Body.String() != want {
		t.Errorf("a user without a membership was not given %s", want)
	}
	token, hash, _ := opaquetoken.New("obk_")
	account := w.one(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci', 'editor', $1) RETURNING id`, workspace.DefaultID)
	w.d.Exec(t, `INSERT INTO service_account_keys (service_account_id, name, display_prefix, token_hash, workspace_id) VALUES ($1, 'k', 'obk_', $2, $3)`, account, hash, workspace.DefaultID)
	got = w.do(req{path: "/api/v1/me/workspaces", header: map[string]string{"Authorization": "Bearer " + token}})
	if want := `{"ask":[],"workspaces":[{"slug":"default","name":"Default","role":"editor","state":"active","url":"http://observebase.test/w/default"}]}`; got.Body.String() != want {
		t.Errorf("a key's workspaces = %d %s, want %s", got.Code, got.Body, want)
	}
}

func TestAUserTokenUnderAWorkspaceActsOnlyThroughItsUsersMembership(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleViewer, Workspace: "payments"}}})
	w.signIn("root@example.com")
	w.signIn("pat@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	user, hash, _ := opaquetoken.New(opaquetoken.CLITokenPrefix)
	w.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at, kind) SELECT $1, id, now() + interval '1 hour', 'cli' FROM users WHERE email = 'pat@example.com'`, hash)
	under := func(name workspace.Name, path string) *httptest.ResponseRecorder {
		ctx := workspace.With(workspace.WithNamed(t.Context(), name), name.Workspace)
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer "+user)
		rec := httptest.NewRecorder()
		w.router.ServeHTTP(rec, r)
		return rec
	}
	first := workspace.Name{Slug: "default", Workspace: workspace.Default()}
	payments := workspace.Name{Slug: "payments", Workspace: w.payments}
	seen := func() string {
		return w.one(`SELECT (last_seen_at > now() - interval '1 hour')::text FROM users WHERE email = 'pat@example.com'`)
	}
	w.d.Exec(t, `UPDATE users SET last_seen_at = now() - interval '1 day' WHERE email = 'pat@example.com'`)
	if got := under(first, "/api/v1/me"); got.Code != http.StatusNotFound || decode(t, got)["code"] != "not_found" {
		t.Errorf("a user token under a workspace its user is not in = %d %s, want 404", got.Code, got.Body)
	}
	if got := seen(); got != "false" {
		t.Errorf("a refused user token marked its user seen: %s", got)
	}
	if got := under(payments, "/api/v1/me"); got.Code != http.StatusOK || decode(t, got)["role"] != string(RoleViewer) {
		t.Errorf("a user token under its user's workspace reads /me as %d %s", got.Code, got.Body)
	}
	if got := seen(); got != "true" {
		t.Errorf("an admitted user token left its user unseen: %s", got)
	}
	if got := under(payments, "/api/v1/probe"); got.Code != http.StatusOK || decode(t, got)["role"] != string(RoleViewer) {
		t.Errorf("a user token on a Viewer route of its user's workspace = %d %s", got.Code, got.Body)
	}
	if got := under(first, "/api/v1/probe"); got.Code != http.StatusNotFound {
		t.Errorf("a user token on a Viewer route of a workspace its user is not in = %d %s", got.Code, got.Body)
	}
}
