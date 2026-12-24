package workspaces

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

type keys struct{ destroyed []uuid.UUID }

func (k *keys) Destroy(ctx context.Context) error {
	w, _ := workspace.From(ctx)
	k.destroyed = append(k.destroyed, w.ID)
	return nil
}

type env struct {
	t    *testing.T
	d    *dbtest.Database
	raw  *sql.DB
	keys *keys
	sets Sets
	svc  *Service
	logs *logtest.Capture
	root auth.Principal
}

func newEnv(t *testing.T) env {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	authService, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "http", Host: "observebase.test"}, IssuerURL: "http://idp.test", Multi: true}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	authService.RecordChanges(d.DB, activity.AuthChanges{})
	k, sets := &keys{}, bootSets()
	e := env{t: t, d: d, raw: d.SQLDB(t), keys: k, sets: sets, svc: New(d.DB, authService, k, sets, logger), logs: logs}
	e.root = auth.Principal{Kind: auth.KindUser, ID: e.user("root").String(), Name: "root", InstallSuperuser: true, ManagesInstall: true}
	d.Exec(t, `UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, e.root.ID)
	return e
}

func (e env) one(sql string, args ...any) string {
	e.t.Helper()
	var out string
	if err := e.raw.QueryRowContext(e.t.Context(), sql, args...).Scan(&out); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (e env) user(name string) uuid.UUID {
	e.t.Helper()
	return uuid.MustParse(e.one(`WITH u AS (INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://idp', $1, $1 || '@example.com', $1) RETURNING id), m AS (INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $2, id, 'viewer' FROM u) SELECT id::text FROM u`, name, workspace.Default().ID))
}

func (e env) member(w, user uuid.UUID, role auth.Role) {
	e.t.Helper()
	if err := e.svc.SetMember(e.t.Context(), e.root, w, user, role); err != nil {
		e.t.Fatal(err)
	}
}

func TestTheWorkspaceMachineIsWellFormed(t *testing.T) {
	t.Parallel()
	if err := Machine.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestAllowedActionsKeepTheFirstWorkspaceActive(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		state State
		first bool
		want  []Action
	}{
		{StateActive, false, []Action{ActionRename, ActionSuspend, ActionDelete}},
		{StateSuspended, false, []Action{ActionRename, ActionResume, ActionDelete}},
		{StateDeleting, false, []Action{}},
		{StateActive, true, []Action{ActionRename}},
	} {
		got := AllowedActions(c.state, c.first)
		if !slices.Equal(got, c.want) || got == nil {
			t.Errorf("AllowedActions(%s, first=%v) = %#v, want %v", c.state, c.first, got, c.want)
		}
		for _, a := range []Action{ActionRename, ActionSuspend, ActionResume, ActionDelete} {
			if allowed := Allow(c.state, a) == nil; !c.first && allowed != slices.Contains(c.want, a) {
				t.Errorf("Allow(%s, %s) = %v", c.state, a, allowed)
			}
		}
	}
	if got := EventFor(ActionSuspend, StateSuspended); got != EventSuspended {
		t.Errorf("the event of a suspend = %s", got)
	}
}

func TestSettingUpAndDestroyingKeysRunInTheNamedWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := uuid.New()
	if err := e.svc.SetUp(t.Context(), id); err != nil {
		t.Errorf("no starter content = %v", err)
	}
	var setUp uuid.UUID
	e.svc.SetUpWith(func(ctx context.Context) error {
		w, _ := workspace.From(ctx)
		setUp = w.ID
		return nil
	})
	if err := e.svc.SetUp(t.Context(), id); err != nil || setUp != id {
		t.Errorf("set up %s, %v, want %s", setUp, err, id)
	}
	if err := e.svc.DestroyKeys(t.Context(), id); err != nil || !slices.Equal(e.keys.destroyed, []uuid.UUID{id}) {
		t.Errorf("destroyed the keys of %v, %v", e.keys.destroyed, err)
	}
}

func TestMemberChangesKeepAWorkspaceAdminAndShowInThatWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pay := dbtest.AddWorkspace(t, e.d, "payments")
	pat, sam := e.user("pat"), e.user("sam")
	set := func(user uuid.UUID, role auth.Role) error {
		return e.svc.SetMember(t.Context(), e.root, pay, user, role)
	}
	remove := func(user uuid.UUID) error { return e.svc.RemoveMember(t.Context(), e.root, pay, user) }

	for i, step := range []struct{ got, want error }{
		{set(pat, auth.RoleAdmin), nil},
		{set(pat, auth.RoleViewer), errLastWorkspaceAdmin},
		{remove(pat), errLastWorkspaceAdmin},
		{set(sam, auth.RoleAdmin), nil},
		{set(pat, auth.RoleViewer), nil},
		{remove(sam), errLastWorkspaceAdmin},
		{remove(pat), nil},
		{e.svc.SetMember(t.Context(), e.root, uuid.New(), pat, auth.RoleViewer), ErrNotFound},
	} {
		if !errors.Is(step.got, step.want) {
			t.Errorf("step %d = %v, want %v", i, step.got, step.want)
		}
	}

	inside := func(sql string) string {
		return e.one(`SELECT coalesce(string_agg(x, ' ' ORDER BY seq), '') FROM (`+sql+`) r`, pay)
	}
	if got := inside(`SELECT seq, concat(data->>'from_role', '>', data->>'to_role') AS x FROM activity WHERE workspace_id = $1 AND type = 'user.role_changed'`); got != ">admin >admin admin>viewer viewer>" {
		t.Errorf("activity in the workspace = %q", got)
	}
	if got := inside(`SELECT seq, concat(data->>'from_role', '>', data->>'to_role') AS x FROM audit_events WHERE workspace_id = $1 AND action = 'user.role_change'`); got != ">admin >admin admin>viewer viewer>" {
		t.Errorf("audit in the workspace = %q", got)
	}
	if got := inside(`SELECT seq, action AS x FROM audit_events WHERE workspace_id = $1 AND action LIKE 'member.%'`); got != "member.add member.add member.set_role member.remove" {
		t.Errorf("member events = %q", got)
	}

	e.d.Exec(t, `UPDATE workspaces SET state = 'deleting' WHERE id = $1`, pay)
	if set, removed := set(pat, auth.RoleViewer), remove(sam); !errors.Is(set, errDeleting) || !errors.Is(removed, errDeleting) {
		t.Errorf("in a deleting workspace: set = %v, remove = %v", set, removed)
	}
	if got := e.one(`SELECT role FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, pay, sam); got != "admin" {
		t.Errorf("sam's role in the deleting workspace = %s", got)
	}
}

func TestRemovingAMemberLeavesAFolderThatListedOnlyThemToAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pay := dbtest.AddWorkspace(t, e.d, "payments")
	pat, sam := e.user("pat"), e.user("sam")
	e.member(pay, pat, auth.RoleEditor)
	e.member(pay, sam, auth.RoleEditor)
	for title, listed := range map[string][]uuid.UUID{"Only pat": {pat}, "Pat and sam": {pat, sam}} {
		folder := e.one(`INSERT INTO folders (workspace_id, title) VALUES ($1, $2) RETURNING id::text`, pay, title)
		for _, user := range listed {
			e.d.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, user_id, level) VALUES ($1, $2, $3, 'edit')`, pay, folder, user)
		}
	}
	if err := e.svc.RemoveMember(t.Context(), e.root, pay, pat); err != nil {
		t.Fatal(err)
	}
	if got := e.one(`SELECT string_agg(title || ':' || admins_only, ', ' ORDER BY title) FROM folders WHERE workspace_id = $1 AND NOT general AND NOT personal`, pay); got != "Only pat:true, Pat and sam:false" {
		t.Errorf("folders = %q", got)
	}
	if got := e.one(`SELECT string_agg(u.name, ',') FROM folder_permissions p JOIN users u ON u.id = p.user_id`); got != "sam" {
		t.Errorf("the folders still list %s, want only sam", got)
	}
	if got := e.one(`SELECT string_agg(data->>'folder_grants', ',') FROM audit_events WHERE workspace_id = $1 AND action = 'member.remove'`, pay); got != "2" {
		t.Errorf("the removal records %s folder grants, want 2", got)
	}
	if got := e.one(`SELECT string_agg(concat(target_name, ' ', data->>'admins_only'), ',') FROM audit_events WHERE workspace_id = $1 AND action = 'folder.permissions_change'`, pay); got != "Only pat true" {
		t.Errorf("recorded sharing changes = %q", got)
	}
}
