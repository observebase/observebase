package auth

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func (w twoWorkspaces) id(email string) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := id.Scan(w.one(`SELECT id::text FROM users WHERE email = $1`, email)); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w twoWorkspaces) in(ws workspace.Workspace, fn func(context.Context, *dbsqlc.Queries) error) error {
	ctx := workspace.With(w.t.Context(), ws)
	return w.d.InTx(ctx, func(q *dbsqlc.Queries) error { return fn(ctx, q) })
}

func TestSetMemberAddsAndChangesARoleButLeavesALockedOneAlone(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleAdmin, Workspace: "payments"}}})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	w.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	root := Principal{Kind: KindUser, ID: w.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`), Name: "root", InstallSuperuser: true}

	set := func(ws workspace.Workspace, slug string, id pgtype.UUID, role Role) (MemberChange, error) {
		var change MemberChange
		err := w.in(ws, func(ctx context.Context, q *dbsqlc.Queries) (err error) {
			change, err = w.svc.SetMember(ctx, q, root, slug, id, role)
			return err
		})
		return change, err
	}
	pat := w.id("pat@example.com")
	if got, err := set(w.payments, "payments", pat, RoleEditor); err != nil || !got.Added || got.From != "" || got.To != RoleEditor {
		t.Fatalf("adding pat = %+v, %v", got, err)
	}
	if got, err := set(w.payments, "payments", pat, RoleViewer); err != nil || got.Added || got.From != RoleEditor || got.To != RoleViewer {
		t.Errorf("changing pat = %+v, %v", got, err)
	}
	var locked *RoleLockedError
	if _, err := set(w.payments, "payments", w.id("grp@example.com"), RoleViewer); !errors.As(err, &locked) || locked.Source != SourceGroup {
		t.Errorf("changing a group membership = %v", err)
	}
	if _, err := set(workspace.Default(), "default", w.id("root@example.com"), RoleViewer); !errors.As(err, &locked) || locked.Source != SourceFirstUser {
		t.Errorf("changing the first user = %v", err)
	}
	if _, err := set(w.payments, "payments", pgtype.UUID{Bytes: uuid.New(), Valid: true}, RoleViewer); !errors.Is(err, ErrNoUser) {
		t.Errorf("an unknown user = %v", err)
	}
	if got := w.memberships(); got != "grp@example.com@payments:admin:group pat@example.com@payments:viewer:manual root@example.com@default:admin:first_user" {
		t.Errorf("memberships = %s", got)
	}
}

func TestSetMemberLetsAGroupMappingDecideInAWorkspaceTheServerDoesNotServe(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "ops", Role: RoleAdmin, Workspace: "billing"}}})
	billing := workspace.Workspace{ID: uuid.New()}
	w.d.Exec(t, `INSERT INTO workspaces (id, slug, name, state) VALUES ($1, 'billing', 'Billing', 'suspended')`, billing.ID)
	w.signIn("root@example.com")
	w.signIn("ops@example.com", func(c map[string]any) { c["groups"] = []any{"ops"} })
	root := Principal{Kind: KindUser, ID: w.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`), InstallSuperuser: true}
	var change MemberChange
	err := w.in(billing, func(ctx context.Context, q *dbsqlc.Queries) (err error) {
		change, err = w.svc.SetMember(ctx, q, root, "billing", w.id("ops@example.com"), RoleViewer)
		return err
	})
	if err != nil || change.To != RoleAdmin {
		t.Errorf("SetMember = %+v, %v, want the group's admin role", change, err)
	}
	if got := w.one(`SELECT role || ':' || role_source FROM workspace_members WHERE workspace_id = $1`, billing.ID); got != "admin:group" {
		t.Errorf("membership = %s", got)
	}
}

func TestRemoveMemberTakesOnlyWhatTheUserHadInThatWorkspace(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{GroupRoles: []GroupRole{{Group: "pay", Role: RoleAdmin, Workspace: "payments"}}})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	w.signIn("grp@example.com", func(c map[string]any) { c["groups"] = []any{"pay"} })
	rootID := w.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`)
	root := Principal{Kind: KindUser, ID: rootID, InstallSuperuser: true}
	pat := w.id("pat@example.com")
	for _, ws := range []workspace.Workspace{workspace.Default(), w.payments} {
		w.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role, role_source) VALUES ($1, $2, 'editor', 'manual') ON CONFLICT DO NOTHING`, ws.ID, pat)
		team := w.one(`INSERT INTO teams (workspace_id, name, created_by_name) VALUES ($1, 'oncall', 'root') RETURNING id::text`, ws.ID)
		w.d.Exec(t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ($1, $2, $3)`, ws.ID, team, pat)
		client := w.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ('agent', '{http://127.0.0.1/cb}') RETURNING id::text`)
		w.d.Exec(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'https://observebase.example/mcp', now() + interval '1 day')`, ws.ID, client, pat)
	}

	remove := func(email string) (MemberRemoval, error) {
		var removed MemberRemoval
		err := w.in(w.payments, func(ctx context.Context, q *dbsqlc.Queries) (err error) {
			removed, err = w.svc.RemoveMember(ctx, q, root, w.id(email))
			return err
		})
		return removed, err
	}
	if got, err := remove("pat@example.com"); err != nil || got.Role != RoleEditor || got.Teams != 1 || got.Grants != 1 {
		t.Fatalf("removing pat = %+v, %v", got, err)
	}
	held := func(ws workspace.Workspace) string {
		return w.one(`SELECT (SELECT count(*) FROM workspace_members WHERE workspace_id = $1 AND user_id = $2) || ':' ||
			(SELECT count(*) FROM team_members WHERE workspace_id = $1 AND user_id = $2) || ':' ||
			(SELECT count(*) FROM oauth_grants WHERE workspace_id = $1 AND user_id = $2 AND revoked_at IS NULL)`, ws.ID, pat)
	}
	if got := held(w.payments); got != "0:0:0" {
		t.Errorf("pat keeps membership:teams:grants %s in payments", got)
	}
	if got := held(workspace.Default()); got != "1:1:1" {
		t.Errorf("pat keeps %s in the first workspace, want everything", got)
	}
	if got := w.one(`SELECT revoked_by::text FROM oauth_grants WHERE workspace_id = $1 AND user_id = $2`, w.payments.ID, pat); got != rootID {
		t.Errorf("revoked by %s, want root", got)
	}
	if _, err := remove("pat@example.com"); !errors.Is(err, ErrNoUser) {
		t.Errorf("removing a non-member = %v", err)
	}
	var locked *RoleLockedError
	if _, err := remove("grp@example.com"); !errors.As(err, &locked) || locked.Source != SourceGroup {
		t.Errorf("removing a group membership = %v", err)
	}
}

func TestMemberChangesKeepAWorkspaceAdminAndAreRecordedInIt(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	w.signIn("sam@example.com")
	root := Principal{Kind: KindUser, ID: w.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`), Name: "root", InstallSuperuser: true}
	pat, sam := w.id("pat@example.com"), w.id("sam@example.com")
	set := func(id pgtype.UUID, role Role) error {
		return w.in(w.payments, func(ctx context.Context, q *dbsqlc.Queries) error {
			_, err := w.svc.SetMember(ctx, q, root, "payments", id, role)
			return err
		})
	}
	remove := func(id pgtype.UUID) error {
		return w.in(w.payments, func(ctx context.Context, q *dbsqlc.Queries) error {
			_, err := w.svc.RemoveMember(ctx, q, root, id)
			return err
		})
	}
	before := len(w.log.roles)
	for i, step := range []struct {
		do   func() error
		want error
	}{
		{func() error { return set(pat, RoleAdmin) }, nil},
		{func() error { return set(pat, RoleEditor) }, ErrLastAdmin},
		{func() error { return remove(pat) }, ErrLastAdmin},
		{func() error { return set(sam, RoleAdmin) }, nil},
		{func() error { return set(pat, RoleEditor) }, nil},
		{func() error { return remove(sam) }, ErrLastAdmin},
		{func() error { return remove(pat) }, nil},
		{func() error { return set(sam, RoleAdmin) }, nil},
	} {
		if err := step.do(); !errors.Is(err, step.want) {
			t.Fatalf("step %d = %v, want %v", i, err, step.want)
		}
	}
	if got := w.memberships(); got != "root@example.com@default:admin:first_user sam@example.com@payments:admin:manual" {
		t.Errorf("memberships = %s", got)
	}
	patName, samName := w.one(`SELECT name FROM users WHERE id = $1`, pat), w.one(`SELECT name FROM users WHERE id = $1`, sam)
	want := []RoleChange{
		{UserID: pat, Name: patName, To: RoleAdmin, Manual: true},
		{UserID: sam, Name: samName, To: RoleAdmin, Manual: true},
		{UserID: pat, Name: patName, From: RoleAdmin, To: RoleEditor, Manual: true},
		{UserID: pat, Name: patName, From: RoleEditor, Manual: true},
	}
	if got := w.log.roles[before:]; !slices.Equal(got, want) {
		t.Errorf("recorded role changes = %+v, want %+v", got, want)
	}
}

func TestOnlyAManualInstallSuperuserGrantIsRevokedAndOneInstallSuperuserStays(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t, RolePolicy{})
	w.signIn("root@example.com")
	w.signIn("pat@example.com")
	change := func(fn func(context.Context, *dbsqlc.Queries, pgtype.UUID) (string, bool, error), id pgtype.UUID) (bool, error) {
		var changed bool
		err := w.d.InOwnerTx(w.t.Context(), func(q *dbsqlc.Queries) (err error) {
			_, changed, err = fn(w.t.Context(), q, id)
			return err
		})
		return changed, err
	}
	pat, root := w.id("pat@example.com"), w.id("root@example.com")
	for _, step := range []struct {
		name    string
		fn      func(context.Context, *dbsqlc.Queries, pgtype.UUID) (string, bool, error)
		changed bool
	}{
		{"grant", w.svc.GrantInstallSuperuser, true},
		{"grant again", w.svc.GrantInstallSuperuser, false},
		{"revoke", w.svc.RevokeInstallSuperuser, true},
		{"revoke again", w.svc.RevokeInstallSuperuser, false},
	} {
		if changed, err := change(step.fn, pat); err != nil || changed != step.changed {
			t.Errorf("%s = %v, %v, want changed %v", step.name, changed, err, step.changed)
		}
	}
	var locked *RoleLockedError
	if _, err := change(w.svc.RevokeInstallSuperuser, root); !errors.As(err, &locked) || locked.Source != SourceFirstUser {
		t.Errorf("revoking the first user = %v", err)
	}
	w.d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE email = 'root@example.com'`)
	if _, err := change(w.svc.RevokeInstallSuperuser, root); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("revoking the last Superuser = %v", err)
	}
	if _, err := change(w.svc.GrantInstallSuperuser, pgtype.UUID{Bytes: uuid.New(), Valid: true}); !errors.Is(err, ErrNoUser) {
		t.Errorf("granting an unknown user = %v", err)
	}
}
