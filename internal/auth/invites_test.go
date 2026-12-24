package auth

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

func TestAnInviteInMultiModeSignsInToTheInvitingWorkspace(t *testing.T) {
	t.Parallel()
	payments := workspace.Workspace{ID: uuid.New()}
	served := workspace.NewServed()
	served.Serve(payments, "payments")
	inPayments := workspace.With(context.Background(), payments)
	for _, c := range []struct {
		multi bool
		want  string
	}{
		{false, "https://observebase.test/login"},
		{true, "https://observebase.test/api/v1/auth/login?return_to=%2Fw%2Fpayments%2F"},
	} {
		s, err := New(Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.test"}, IssuerURL: "https://idp.test", Multi: c.multi, Served: served}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.SignInURL(inPayments); got != c.want {
			t.Errorf("multi %v: sign-in link = %q, want %q", c.multi, got, c.want)
		}
	}
}

func TestAcceptingAnInviteTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("boss@example.com")
	invite := e.one(`INSERT INTO workspace_members (workspace_id, state, email, role, invited_by_kind, invited_by_id, invited_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', 'invited', 'Vera@example.com', 'viewer', 'user', gen_random_uuid(), 'Boss') RETURNING id::text`)
	e.signIn("vera@example.com")
	const member = `SELECT m.id::text || ':' || m.state || ':' || m.role || ':' || m.role_source || ':' || m.manual_role || ':' || m.created_at::text FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE u.email = 'vera@example.com'`
	first := e.one(member)
	if want := invite + ":active:viewer:manual:viewer:"; len(first) < len(want) || first[:len(want)] != want {
		t.Fatalf("the accepted invite = %s, want the invite's own row now active", first)
	}
	q := e.d.Queries()
	id := e.one(`SELECT id::text FROM users WHERE email = 'vera@example.com'`)
	var veraID pgtype.UUID
	if err := veraID.Scan(id); err != nil {
		t.Fatal(err)
	}
	if _, err := q.AcceptInvite(t.Context(), dbsqlc.AcceptInviteParams{ID: veraID, Email: "Vera@example.com"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("accepting again = %v, want no invite left", err)
	}
	if _, err := q.AcceptInviteOfMember(t.Context(), dbsqlc.AcceptInviteOfMemberParams{ID: veraID, Email: "Vera@example.com"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("accepting again for a member = %v, want no invite left", err)
	}
	if got := e.one(member); got != first {
		t.Errorf("the member after a second accept = %s, want %s", got, first)
	}
	if n := e.one(`SELECT count(*)::text FROM workspace_members WHERE lower(email) = 'vera@example.com'`); n != "1" {
		t.Errorf("%s rows for the email", n)
	}
	if n := e.one(`SELECT count(*)::text FROM folders f WHERE f.owner_id = ` + "'" + id + "'"); n != "1" {
		t.Errorf("%s personal folders after the invite was accepted, want the trigger to make one", n)
	}
}

func TestAnInviteForAnExistingMemberSetsTheirManualRoleAndIsUsedUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("boss@example.com")
	e.signIn("vera@example.com")
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, state, email, role, invited_by_kind, invited_by_id, invited_by_name)
		VALUES ('00000000-0000-0000-0000-000000000001', 'invited', 'vera@example.com', 'admin', 'user', gen_random_uuid(), 'Boss')`)
	var id pgtype.UUID
	if err := id.Scan(e.one(`SELECT id::text FROM users WHERE email = 'vera@example.com'`)); err != nil {
		t.Fatal(err)
	}
	q := e.d.Queries()
	if _, err := q.AcceptInvite(t.Context(), dbsqlc.AcceptInviteParams{ID: id, Email: "vera@example.com"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a plain accept for a member = %v, want it to leave the invite alone", err)
	}
	manual, err := q.AcceptInviteOfMember(t.Context(), dbsqlc.AcceptInviteOfMemberParams{ID: id, Email: "vera@example.com"})
	if err != nil || manual.String != "admin" {
		t.Fatalf("accept for a member = %q, %v", manual.String, err)
	}
	if got := e.one(`SELECT count(*)::text || ':' || max(manual_role) FROM workspace_members WHERE lower(email) = 'vera@example.com' OR user_id = '` + id.String() + `'`); got != "1:admin" {
		t.Errorf("rows and manual role = %s, want the invite used up and one member", got)
	}
}
