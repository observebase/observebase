package users

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

func TestProvisioningFollowsTheRulesOfTheUsersPage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := workspace.With(t.Context(), workspace.Default())
	provisioning := NewAccounts(e.d.DB, e.auth).Provisioning()
	directory := auth.Principal{Kind: auth.KindServiceAccount, ID: uuid.NewString(), Name: "directory", Role: auth.RoleAdmin}
	admin := e.user("ada", auth.RoleAdmin)
	leaver := e.user("bo", auth.RoleEditor)
	superuser := e.user("cy", auth.RoleEditor)
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, superuser.ID)
	e.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256('a session'), $1, now() + interval '1 hour')`, leaver.ID)
	deactivate := func(id string) error { return provisioning.Deactivate(ctx, directory, uuid.MustParse(id)) }
	reactivate := func(id string) error { return provisioning.Reactivate(ctx, directory, uuid.MustParse(id)) }

	for range 2 {
		if err := deactivate(leaver.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.one(`SELECT coalesce(deactivated_by_name, '') || ':' || (SELECT count(*) FROM sessions WHERE user_id = $1)::text FROM users WHERE id = $1`, leaver.ID); got != "directory:0" {
		t.Errorf("the leaver is deactivated by, with sessions left = %s", got)
	}
	for range 2 {
		if err := reactivate(leaver.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.activity(); len(got) != 2 || got[0] != "user.deactivated" || got[1] != "user.reactivated" {
		t.Errorf("activity = %v, want one entry for each change", got)
	}

	if err := deactivate(admin.ID); !errors.Is(err, auth.ErrLastAdmin) {
		t.Errorf("the last Admin = %v", err)
	}
	if err := deactivate(superuser.ID); !errors.Is(err, auth.ErrLastAdmin) {
		t.Errorf("the last Superuser = %v", err)
	}
	if err := deactivate(uuid.NewString()); !errors.Is(err, auth.ErrNoUser) {
		t.Errorf("an unknown account = %v", err)
	}
	e.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, admin.ID)
	if err := deactivate(superuser.ID); err != nil {
		t.Errorf("a Superuser who is not the last = %v", err)
	}
	if err := reactivate(superuser.ID); !errors.Is(err, ErrSuperuser) {
		t.Errorf("bringing a Superuser back = %v", err)
	}
	if got := e.one(`SELECT (deactivated_at IS NOT NULL)::text FROM users WHERE id = $1`, superuser.ID); got != "true" {
		t.Error("the refused reactivation was kept")
	}
	if err := reactivate(uuid.NewString()); !errors.Is(err, auth.ErrNoUser) {
		t.Errorf("reactivating an unknown account = %v", err)
	}
}

func TestARoleChangeTheGuardRefusesAnswersTheRoleItNeeds(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("ada", auth.RoleAdmin)
	other := e.user("bo", auth.RoleEditor)
	e.auth.GuardRolesWith(func(context.Context, auth.RoleGrant) error {
		return &auth.RoleRefusedError{NeededRole: auth.RoleSuperuser}
	})
	if code, body := e.do(admin, http.MethodPatch, "/api/v1/users/"+other.ID, `{"role":"viewer"}`); code != http.StatusForbidden || body["needed_role"] != "superuser" {
		t.Errorf("a refused role = %d %v", code, body)
	}
	if got := e.one(`SELECT role FROM workspace_members WHERE user_id = $1`, other.ID); got != "editor" {
		t.Errorf("the role is now %s", got)
	}
}

func TestAnInviteAsksTheRoleGuard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := e.user("ada", auth.RoleAdmin)
	var asked auth.RoleGrant
	var refusal error
	e.auth.GuardRolesWith(func(_ context.Context, grant auth.RoleGrant) error {
		asked = grant
		return refusal
	})
	refused := &auth.RoleRefusedError{NeededRole: auth.RoleSuperuser}
	for _, c := range []struct {
		name    string
		refusal error
		role    auth.Role
		from    auth.Role
		want    int
		kept    string
	}{
		{"a refused invite", refused, auth.RoleAdmin, "", http.StatusForbidden, ""},
		{"an invite the guard cannot judge", errors.New("the policy could not be read"), auth.RoleAdmin, "", http.StatusInternalServerError, ""},
		{"an allowed invite", nil, auth.RoleViewer, "", http.StatusCreated, "viewer"},
		{"a refused change of an invite's role", refused, auth.RoleAdmin, auth.RoleViewer, http.StatusForbidden, "viewer"},
		{"an allowed change of an invite's role", nil, auth.RoleEditor, auth.RoleViewer, http.StatusOK, "editor"},
	} {
		refusal = c.refusal
		code, body := e.do(admin, http.MethodPost, "/api/v1/invites", `{"email":"vera@example.com","role":"`+string(c.role)+`"}`)
		if code != c.want || code == http.StatusForbidden && (body["code"] != "forbidden_role" || body["needed_role"] != "superuser") {
			t.Errorf("%s = %d %v, want %d", c.name, code, body, c.want)
		}
		if asked.By.ID != admin.ID || asked.UserID != "" || asked.From != c.from || asked.To != c.role {
			t.Errorf("%s asked %+v", c.name, asked)
		}
		if got := e.one(`SELECT coalesce(min(role), '') FROM workspace_members WHERE state = 'invited'`); got != c.kept {
			t.Errorf("%s left an invite as %q, want %q", c.name, got, c.kept)
		}
	}
}
