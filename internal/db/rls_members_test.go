package db_test

import (
	"testing"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestMembershipsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	pool := db.ScopedPool(raw.DB)

	if _, err := pool.Exec(w.b, `INSERT INTO workspace_members (user_id, role) VALUES ($1, 'viewer')`, w.user); err != nil {
		t.Fatalf("the same user joins workspace B: %v", err)
	}
	for _, in := range []struct {
		name string
		ctx  string
		want string
	}{{"A", w.aID, "editor"}, {"B", w.bID, "viewer"}} {
		if got := rawScalar[string](t, raw, `SELECT role FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, in.ctx, w.user); got != in.want {
			t.Errorf("the role in workspace %s is %q, want %q", in.name, got, in.want)
		}
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM workspace_members`); n != 1 {
		t.Errorf("workspace A sees %d memberships, want its own 1", n)
	}
	if _, err := pool.Exec(w.a, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'admin')`, w.bID, w.user); sqlState(err) != "42501" {
		t.Errorf("workspace A writing a membership of B = %v, want the policy to refuse it", err)
	}
	if tag, err := pool.Exec(w.a, `UPDATE workspace_members SET role = 'admin' WHERE workspace_id = $1`, w.bID); err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A changed a membership of B: %v, %v", tag, err)
	}
	if tag, err := pool.Exec(w.a, `DELETE FROM workspace_members WHERE workspace_id = $1`, w.bID); err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A removed a membership of B: %v, %v", tag, err)
	}
}

func TestInvitesOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()

	invite := func(ctx string, role string) error {
		in := w.a
		if ctx == w.bID {
			in = w.b
		}
		_, err := q.UpsertInvite(in, dbsqlc.UpsertInviteParams{Email: "new@example.com", Role: role, InvitedByKind: "user", InvitedByID: w.user, InvitedByName: "Ada"})
		return err
	}
	if err := invite(w.aID, "viewer"); err != nil {
		t.Fatal(err)
	}
	if err := invite(w.bID, "admin"); err != nil {
		t.Fatalf("the same email is invited to workspace B: %v", err)
	}
	for ws, want := range map[string]string{w.aID: "viewer", w.bID: "admin"} {
		if got := rawScalar[string](t, raw, `SELECT role FROM workspace_members WHERE state = 'invited' AND workspace_id = $1`, ws); got != want {
			t.Errorf("the invite of workspace %s grants %q, want %q", ws, got, want)
		}
	}
	if rows, err := q.ListInvites(w.a, dbsqlc.ListInvitesParams{RowLimit: 10}); err != nil || len(rows) != 1 {
		t.Errorf("workspace A lists %d invites, %v, want its own 1", len(rows), err)
	}
	if err := invite(w.aID, "editor"); err != nil {
		t.Fatal(err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM workspace_members WHERE state = 'invited' AND workspace_id = $1`, w.aID); n != 1 {
		t.Errorf("inviting an email twice left %d invites in workspace A, want 1", n)
	}
}
