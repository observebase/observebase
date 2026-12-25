package auth

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestAnEmailAddressGivesAProvisionedUserNothingBeforeTheySignIn(t *testing.T) {
	t.Parallel()
	const standing = `SELECT coalesce(m.role || '/' || m.role_source, 'none') || ' ' || coalesce(u.install_admin_source, '-') FROM users u LEFT JOIN workspace_members m ON m.user_id = u.id WHERE u.email = $1`
	for name, c := range map[string]struct {
		invite string
		before string
		want   string
	}{
		"listed@example.com":  {"", "editor/default -", "admin/admin_emails admin_emails"},
		"invited@example.com": {"admin", "none -", "admin/manual -"},
		"viewer@example.com":  {"viewer", "none -", "viewer/manual -"},
		"nobody@example.com":  {"", "editor/default -", "editor/default -"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, sso := newSSOEnv(t, func(c *Config, _ *fakeIssuer) { c.RolePolicy = RolePolicy{AdminEmails: []string{"listed@example.com"}} })
			if c.invite != "" {
				e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, role, state, email) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'invited', $2)`, c.invite, name)
			}
			user := ProvisionedUser{Issuer: e.idp.issuer, Subject: "one", Email: name, Name: "One"}
			if err := e.svc.inTx(t.Context(), func(q *dbsqlc.Queries) error {
				_, err := e.svc.CreateProvisioned(t.Context(), q, user)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.ReconcileRoles(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := e.one(standing, name); got != c.before {
				t.Errorf("before the first sign-in = %s, want %s", got, c.before)
			}
			sso.answers["one"] = SignInIdentity{Issuer: user.Issuer, Subject: user.Subject, Email: name, EmailVerified: true, Name: "One"}
			state, login := e.startSSO("/")
			e.answerSSO(state, "one", login)
			if got := e.one(standing, name); got != c.want {
				t.Errorf("after the sign-in = %s, want %s", got, c.want)
			}
		})
	}
}
