package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func TestARoleGuardRefusesRoleChangesButNeverSignInOrDeactivation(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "ops", Role: RoleAdmin, Workspace: "payments"}}})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	root := Principal{Kind: KindUser, ID: w.id("root@example.com").String(), InstallSuperuser: true}
	pat := w.id("pat@example.com")
	w.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role, role_source) VALUES ($1, $2, 'editor', 'manual')`, w.payments.ID, pat)
	before := w.memberships()

	var asked []RoleGrant
	refusal := error(&RoleRefusedError{NeededRole: RoleSuperuser})
	w.svc.GuardRolesWith(func(ctx context.Context, grant RoleGrant) error {
		if at, _ := workspace.From(ctx); at != w.payments {
			t.Errorf("asked about workspace %s", at.ID)
		}
		asked = append(asked, grant)
		return refusal
	})
	viewer := RoleViewer
	changes := map[string]func(ctx context.Context, q *dbsqlc.Queries) error{
		"set by hand": func(ctx context.Context, q *dbsqlc.Queries) error {
			return w.svc.SetManualRole(ctx, q, root, pat, &viewer)
		},
		"set as a member": func(ctx context.Context, q *dbsqlc.Queries) error {
			_, err := w.svc.SetMember(ctx, q, root, "payments", pat, viewer)
			return err
		},
		"removed": func(ctx context.Context, q *dbsqlc.Queries) error {
			_, err := w.svc.RemoveMember(ctx, q, root, pat)
			return err
		},
	}
	for _, refusal = range []error{refusal, errors.New("the policy could not be read")} {
		for name, change := range changes {
			asked = nil
			want := RoleGrant{By: root, UserID: pat.String(), From: RoleEditor, To: viewer}
			if name == "removed" {
				want.To = ""
			}
			if err := w.in(w.payments, change); !errors.Is(err, refusal) {
				t.Errorf("%s = %v, want %v", name, err, refusal)
			}
			if len(asked) != 1 || asked[0].UserID != want.UserID || asked[0].By.ID != want.By.ID || asked[0].From != want.From || asked[0].To != want.To {
				t.Errorf("%s asked %+v, want %+v", name, asked, want)
			}
		}
	}
	if got := w.memberships(); got != before {
		t.Errorf("memberships after refused changes = %s, want %s", got, before)
	}

	asked = nil
	w.signIn("ops@example.com", func(c map[string]any) { c["groups"] = []any{"ops"} })
	if got := w.one(`SELECT role FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, w.payments.ID, w.id("ops@example.com")); got != "admin" {
		t.Errorf("a group's role at sign-in = %s", got)
	}
	if err := w.in(w.payments, func(ctx context.Context, q *dbsqlc.Queries) error {
		_, err := w.svc.Deactivate(ctx, q, root, pat)
		return err
	}); err != nil || len(asked) != 0 {
		t.Errorf("deactivating = %v, and sign-in and deactivation asked the guard %d times", err, len(asked))
	}
}
