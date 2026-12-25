package folders

import (
	"cmp"
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/workspace"
)

type placedDashboard struct {
	name      string
	workspace uuid.UUID
	folder    pgtype.UUID
	trashed   bool
	want      DashboardAccess
}

type fullList struct {
	levels Levels
	err    error
}

func (l fullList) answer(ctx context.Context, d placedDashboard, trashed bool) (DashboardAccess, error) {
	here, _ := workspace.From(ctx)
	if !d.folder.Valid || d.trashed != trashed || d.workspace != here.ID {
		return DashboardAccess{}, ErrNotFound
	}
	if l.err != nil {
		return DashboardAccess{}, l.err
	}
	found, ok := l.levels.find(d.folder)
	if !ok {
		return DashboardAccess{}, ErrNoAccess
	}
	want := d.want
	want.Folder, want.Abilities = found.Folder, found.Abilities
	return want, nil
}

func (e *env) grant(folder pgtype.UUID, column string, to any, level string) {
	e.t.Helper()
	e.d.Exec(e.t, `INSERT INTO folder_permissions (workspace_id, folder_id, `+column+`, level) VALUES ('`+workspace.DefaultID+`', $1, $2, $3)`, folder, to, level)
}

func (e *env) team(name string) string {
	e.t.Helper()
	return scalar[string](e.t, e.d, `INSERT INTO teams (workspace_id, name) VALUES ('`+workspace.DefaultID+`', $1) RETURNING id::text`, name)
}

func (e *env) join(team string, member auth.Principal) {
	e.t.Helper()
	e.d.Exec(e.t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ('`+workspace.DefaultID+`', $1, $2)`, team, member.ID)
}

func (e *env) restrictedMadeBy(title string, by auth.Principal) pgtype.UUID {
	e.t.Helper()
	id := foldertest.Restricted(e.t, e.d, title, "strangers")
	e.d.Exec(e.t, `UPDATE folders SET created_by_kind = $2, created_by_id = $3, created_by_name = $4 WHERE id = $1`, id, string(by.Kind), by.ID, by.Name)
	return id
}

type accessMatrix struct {
	principals []auth.Principal
	dashboards []placedDashboard
	contexts   map[string]context.Context
}

func (e *env) accessMatrix() accessMatrix {
	e.t.Helper()
	home := workspace.Default().ID
	var m accessMatrix
	add := func(name string, folder pgtype.UUID) pgtype.UUID {
		id := e.dashboard(folder, name)
		m.dashboards = append(m.dashboards, placedDashboard{name: name, workspace: home, folder: folder, want: DashboardAccess{DashboardID: id}})
		return id
	}
	last := func() *placedDashboard { return &m.dashboards[len(m.dashboards)-1] }

	var named []auth.Principal
	payments := e.team("Payments")
	for _, role := range []auth.Role{auth.RoleViewer, auth.RoleCommenter, auth.RoleEditor, auth.RoleAdmin, auth.RoleSuperuser, "", "guest"} {
		as := cmp.Or(string(role), "nobody")
		plain := e.user("Plain "+as, auth.RoleViewer)
		inIdentityGroup := e.user("Grouped "+as, auth.RoleViewer, "sre", "sre-leads")
		inTeam := e.user("Team "+as, auth.RoleViewer)
		e.join(payments, inTeam)
		withGrant := e.user("Named "+as, auth.RoleViewer)
		key := e.key("Key "+as, role)
		sameIDAsPlain := auth.Principal{Kind: auth.KindServiceAccount, ID: plain.ID, Name: "Key with the id of " + plain.Name, Role: role}
		for _, p := range []*auth.Principal{&plain, &inIdentityGroup, &inTeam, &withGrant} {
			p.Role = role
		}
		withoutGroups := plain
		withoutGroups.Name, withoutGroups.Groups = plain.Name+" with nil groups", nil
		m.principals = append(m.principals, plain, inIdentityGroup, inTeam, withGrant, key, sameIDAsPlain, withoutGroups)
		named = append(named, withGrant)
		add("made by "+plain.Name, e.restrictedMadeBy("Made by "+plain.Name, plain))
		add("made by "+key.Name, e.restrictedMadeBy("Made by "+key.Name, key))
		add("private to "+plain.Name, e.personalOf(plain))
	}
	m.principals = append(m.principals, auth.Principal{Kind: auth.KindUser, ID: "nope", Name: "No id", Role: auth.RoleAdmin})

	add("in General", e.general())
	open := foldertest.Open(e.t, e.d, "Open")
	add("in an open folder", open)
	for _, level := range []string{"view", "comment", "edit", "admin"} {
		group := foldertest.Open(e.t, e.d, "Group "+level)
		e.grant(group, "group_name", "sre", level)
		add("granted to an identity group at "+level, group)
		team := foldertest.Open(e.t, e.d, "Team "+level)
		e.grant(team, "team_id", payments, level)
		add("granted to a team at "+level, team)
		users := foldertest.Open(e.t, e.d, "Users "+level)
		for _, p := range named {
			e.grant(users, "user_id", p.ID, level)
		}
		add("granted to users at "+level, users)
	}
	mixed := foldertest.Restricted(e.t, e.d, "Mixed", "sre")
	e.grant(mixed, "group_name", "sre-leads", "edit")
	e.grant(mixed, "user_id", named[0].ID, "comment")
	add("granted to two groups and a user", mixed)
	add("granted only to strangers", foldertest.Restricted(e.t, e.d, "Strangers", "strangers"))
	vault := foldertest.AdminsOnly(e.t, e.d, "Vault")
	add("for Admins only", vault)
	listedVault := foldertest.AdminsOnlyMadeBy(e.t, e.d, "Listed vault", m.principals[0])
	e.grant(listedVault, "group_name", "sre", "admin")
	add("for Admins only, with a grant and a creator", listedVault)

	starter := add("a starter from a file", e.general())
	e.d.Exec(e.t, `UPDATE dashboards SET created_via = 'starter' WHERE id = $1`, starter)
	e.d.Exec(e.t, `INSERT INTO provisioned_files (workspace_id, path, kind, dashboard_id) VALUES ('`+workspace.DefaultID+`', 'a.json', 'provisioned', $1)`, starter)
	last().want.Provisioned, last().want.FromFile = true, true
	e.d.Exec(e.t, `INSERT INTO provisioned_files (workspace_id, path, kind, dashboard_id) VALUES ('`+workspace.DefaultID+`', 'b.json', 'applied', $1)`, add("applied", open))
	last().want.Applied = true

	for _, folder := range []pgtype.UUID{open, mixed, vault, e.personalOf(m.principals[0])} {
		e.d.Exec(e.t, `UPDATE dashboards SET deleted_at = now(), deleted_by_kind = 'user', deleted_by_id = gen_random_uuid(), deleted_by_name = 'Seed' WHERE id = $1`, add("in the trash", folder))
		last().trashed = true
	}

	gone := e.user("Gone", auth.RoleEditor)
	add("deleted with the folder it was in", e.personalOf(gone))
	e.d.Exec(e.t, `DELETE FROM users WHERE id = $1`, gone.ID)
	last().folder = pgtype.UUID{}
	m.dashboards = append(m.dashboards, placedDashboard{name: "never made", workspace: home, want: DashboardAccess{DashboardID: uuidOf(e.t, "0190a000-0000-7000-8000-00000000abcd")}})

	away := dbtest.SeedWorkspace(e.t, e.d)
	m.dashboards = append(m.dashboards, placedDashboard{
		name: "in another workspace", workspace: away,
		folder: uuidOf(e.t, scalar[string](e.t, e.d, `SELECT folder_id::text FROM dashboards WHERE workspace_id = $1`, away)),
		want:   DashboardAccess{DashboardID: uuidOf(e.t, scalar[string](e.t, e.d, `SELECT id::text FROM dashboards WHERE workspace_id = $1`, away)), FromFile: true},
	})

	here := workspace.With(e.t.Context(), workspace.Default())
	m.contexts = map[string]context.Context{
		"at home":               here,
		"scoped to two folders": WithScope(here, []pgtype.UUID{open, vault}),
		"scoped to no folder":   WithScope(here, nil),
		"in another workspace":  workspace.With(here, workspace.Workspace{ID: away}),
	}
	return m
}

func outcome(a DashboardAccess, err error) string {
	if err != nil {
		return err.Error()
	}
	return a.Abilities.Level().String()
}

func TestTheOneFolderAnswerIsTheFullListsAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.accessMatrix()
	seen := map[string]int{}
	compare := func(where string, ctx context.Context, p auth.Principal) {
		levels, err := e.access.Levels(ctx, p)
		list := fullList{levels, err}
		for _, d := range m.dashboards {
			for trashed, ask := range map[bool]func(context.Context, auth.Principal, pgtype.UUID) (DashboardAccess, error){false: e.access.Dashboard, true: e.access.TrashedDashboard} {
				want, wantErr := list.answer(ctx, d, trashed)
				got, err := ask(ctx, p, d.want.DashboardID)
				if got != want || !errors.Is(err, wantErr) {
					t.Errorf("%s (%s) %s, dashboard %q, trashed %v:\none folder: %+v, %v\nfull list:  %+v, %v", p.Name, p.Role, where, d.name, trashed, got, err, want, wantErr)
				}
				seen[outcome(want, wantErr)]++
			}
		}
	}
	for _, p := range m.principals {
		for where, ctx := range m.contexts {
			compare(where, ctx, p)
		}
		compare("reading for everyone", datasource.WithAccess(m.contexts["at home"], datasource.Access{By: p, Audience: datasource.AudienceEveryone}), p)
	}
	for _, o := range []string{"view", "comment", "edit", "admin", ErrNotFound.Error(), ErrNoAccess.Error(), ErrForbidden.Error()} {
		if seen[o] == 0 {
			t.Errorf("no case ends in %q, so the comparison does not cover it: %v", o, seen)
		}
	}
}
