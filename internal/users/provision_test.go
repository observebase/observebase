package users

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
)

const idp = "https://idp.example.com"

var scim = auth.Principal{Kind: auth.KindServiceAccount, ID: "3f0b8f0e-0d5a-4b43-9d6e-7363696d0001", Name: "SCIM", Role: auth.RoleAdmin}

func person(name string) auth.ProvisionedUser {
	return auth.ProvisionedUser{Issuer: idp, Subject: name + "-1", Email: name + "@example.com", Name: name}
}

func (e env) standing(id uuid.UUID) string {
	e.t.Helper()
	return e.one(`SELECT concat_ws(' ', oidc_issuer, oidc_subject, email, name, first_user, coalesce(install_admin_source, '-'),
		(SELECT role || '/' || role_source FROM workspace_members WHERE user_id = u.id), (SELECT count(*) FROM sessions WHERE user_id = u.id)) FROM users u WHERE id = $1`, id)
}

func TestTheIdentityProviderAddsAUserWithoutASession(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	provisioning := NewAccounts(e.d.DB, e.auth).Provisioning()
	if _, err := provisioning.Create(t.Context(), scim, person("kim")); !errors.Is(err, auth.ErrNoFirstUser) {
		t.Fatalf("a user added before anybody signed in = %v", err)
	}
	e.user("ada", auth.RoleAdmin)
	id, err := provisioning.Create(t.Context(), scim, person("kim"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := e.standing(id), "sso:https://idp.example.com kim-1 kim@example.com kim f - editor/default 0"; got != want {
		t.Errorf("the user is %q, want %q", got, want)
	}
	if got := e.activity(); !slices.Equal(got, []string{"user.provisioned"}) {
		t.Errorf("activity = %v", got)
	}
	if _, err := provisioning.Create(t.Context(), scim, person("kim")); !errors.Is(err, auth.ErrUserExists) {
		t.Errorf("the same user again = %v", err)
	}
	if found, err := provisioning.Find(t.Context(), idp, "kim-1"); err != nil || found != id {
		t.Errorf("find = %v %v", found, err)
	}
	if _, err := provisioning.Find(t.Context(), "https://other", "kim-1"); !errors.Is(err, auth.ErrNoUser) {
		t.Errorf("find at another provider = %v", err)
	}
}

func TestTheIdentityProviderChangesOnlyItsOwnUsers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	provisioning := NewAccounts(e.d.DB, e.auth).Provisioning()
	ada := uuid.MustParse(e.user("ada", auth.RoleAdmin).ID)
	var ids []uuid.UUID
	for _, name := range []string{"kim", "lee"} {
		id, err := provisioning.Create(t.Context(), scim, person(name))
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	renamed := auth.ProvisionedUser{Issuer: idp, Subject: "kim-2", Email: "kimberly@example.com", Name: "Kimberly"}
	for range 2 {
		if err := provisioning.Update(t.Context(), scim, ids[0], renamed); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.one(`SELECT string_agg(data::text || actor_name, ' ') FROM activity WHERE type = 'user.identity_changed'`); got != `{"name": "Kimberly", "changed": ["user_id", "email", "name"]}SCIM` {
		t.Errorf("recorded change = %s", got)
	}
	if err := provisioning.Deactivate(t.Context(), scim, ids[1]); err != nil {
		t.Fatal(err)
	}
	if err := provisioning.Update(t.Context(), scim, ids[1], person("leo")); err != nil {
		t.Errorf("a change of a deactivated user = %v", err)
	}
	got, err := provisioning.Accounts(t.Context(), idp, append(ids, ada, uuid.New()))
	if err != nil {
		t.Fatal(err)
	}
	want := []auth.ProvisionedAccount{{ProvisionedUser: renamed, ID: ids[0], Active: true}, {ProvisionedUser: person("leo"), ID: ids[1]}}
	slices.SortFunc(got, func(a, b auth.ProvisionedAccount) int { return strings.Compare(a.Name, b.Name) })
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("accounts = %v, want %v", got, want)
	}

	taken := renamed
	taken.Subject = "leo-1"
	elsewhere := renamed
	elsewhere.Issuer = "https://other"
	outside := renamed
	outside.Email = "kim@elsewhere.com"
	nameless := renamed
	nameless.Subject = ""
	for name, c := range map[string]struct {
		id   uuid.UUID
		user auth.ProvisionedUser
		want error
	}{
		"another user's ID":           {ids[0], taken, auth.ErrUserExists},
		"a user of another sign-in":   {ada, renamed, auth.ErrNoUser},
		"another identity provider":   {ids[0], elsewhere, auth.ErrNoUser},
		"an email address outside":    {ids[0], outside, auth.ErrIdentityRefused},
		"no user ID":                  {ids[0], nameless, auth.ErrIdentityRefused},
		"a user nobody has added yet": {uuid.New(), person("mo"), auth.ErrNoUser},
	} {
		if err := provisioning.Update(t.Context(), scim, c.id, c.user); !errors.Is(err, c.want) {
			t.Errorf("%s = %v, want %v", name, err, c.want)
		}
	}
	if _, err := provisioning.Create(t.Context(), scim, outside); !errors.Is(err, auth.ErrIdentityRefused) {
		t.Errorf("adding an email address outside = %v", err)
	}
	if got := e.one(`SELECT oidc_issuer FROM users WHERE id = $1`, ada); got != "https://idp" {
		t.Errorf("the user of another sign-in moved to %s", got)
	}
}

func TestAUserOfAOneTimeLinkMovesToTheIdentityProvider(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change string
		want   error
	}{
		"an editor":          {`UPDATE workspace_members SET role = 'editor'`, nil},
		"an Admin":           {`UPDATE workspace_members SET role = 'admin'`, auth.ErrAdminIdentity},
		"an Admin by choice": {`UPDATE workspace_members SET role = 'editor', manual_role = 'admin'`, auth.ErrAdminIdentity},
		"a Superuser":        {`UPDATE users SET install_admin_source = 'manual'`, auth.ErrAdminIdentity},
		"the first user":     {`UPDATE users SET first_user = true`, auth.ErrAdminIdentity},
	} {
		for _, multi := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, several workspaces %v", name, multi), func(t *testing.T) {
				t.Parallel()
				e := newEnv(t, multi)
				provisioning := NewAccounts(e.d.DB, e.auth).Provisioning()
				ada := uuid.MustParse(e.user("ada", auth.RoleEditor).ID)
				e.d.Exec(t, `UPDATE users SET oidc_issuer = 'observebase:sign-in-link'`)
				e.d.Exec(t, c.change)
				before := e.standing(ada)
				id, err := provisioning.Create(t.Context(), scim, person("ada"))
				if !errors.Is(err, c.want) || (err == nil) != (id == ada) {
					t.Fatalf("adding the user of the link = %v %v, want %v", id, err, c.want)
				}
				if got := e.standing(ada); (got == before) != (c.want != nil) {
					t.Errorf("the user went from %q to %q", before, got)
				}
				if c.want != nil {
					return
				}
				e.d.Exec(t, `UPDATE workspace_members SET role = 'admin'`)
				moved := person("ada")
				moved.Name = "Ada"
				if err := provisioning.Update(t.Context(), scim, ada, moved); err != nil {
					t.Errorf("a new name of an Admin = %v", err)
				}
				moved.Subject = "ada-2"
				if err := provisioning.Update(t.Context(), scim, ada, moved); !errors.Is(err, auth.ErrAdminIdentity) {
					t.Errorf("a new user ID of an Admin = %v", err)
				}
			})
		}
	}
}

func TestAProvisionedUserOfAServerWithSeveralWorkspacesIsInNone(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	provisioning := NewAccounts(e.d.DB, e.auth).Provisioning()
	e.user("ada", auth.RoleAdmin)
	id, err := provisioning.Create(t.Context(), scim, person("kim"))
	if err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT count(*)::text FROM workspace_members WHERE user_id = $1`, id); got != "0" {
		t.Errorf("the user is in %s workspaces", got)
	}
	if got := e.one(`SELECT string_agg(action, ' ') FROM audit_events WHERE target_id = $1`, id.String()); got != "user.provision" {
		t.Errorf("audit = %q", got)
	}
}
