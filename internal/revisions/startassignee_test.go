package revisions

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

func TestAChatAskForAnOutsideAgentIsARunOnlyThatAgentClaims(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	other := w.user("Bo", auth.RoleEditor)
	sql := w.d.SQLDB(t)
	var client string
	var grant, account pgtype.UUID
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Cursor', ARRAY['https://a.example/cb']) RETURNING id`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, 'r', now() + interval '1 day') RETURNING id`, workspace.DefaultID, client, ada.ID).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	if err := sql.QueryRowContext(t.Context(), `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ('runner', true, $1) RETURNING id`, workspace.DefaultID).Scan(&account); err != nil {
		t.Fatal(err)
	}
	prompt, newChat := "Review the release checklist", true

	started, err := w.svc.Start(t.Context(), ada, StartRequest{Prompt: &prompt, NewChat: &newChat, Assignee: Assignee{Kind: AssignMCP, ID: grant}})
	if err != nil {
		t.Fatal(err)
	}
	if started.AssignedKind != string(AssignMCP) || started.Status != "queued" || !started.ChatID.Valid {
		t.Fatalf("started = %s %s", started.AssignedKind, started.Status)
	}
	w.noClaim(builtin)
	claimed := w.claim(Claimant{Kind: AssignMCP, ID: grant.String(), User: ada.ID})
	if claimed.Row.ID != started.ID {
		t.Errorf("the grant claimed %s, want %s", claimed.Row.ID, started.ID)
	}

	viaAccount, err := w.svc.Start(t.Context(), ada, StartRequest{Prompt: &prompt, NewChat: &newChat, Assignee: Assignee{Kind: AssignServiceAccount, ID: account}})
	if err != nil || viaAccount.AssignedKind != string(AssignServiceAccount) {
		t.Errorf("an ask for a service account = %v, %v", viaAccount.AssignedKind, err)
	}

	if _, err := w.svc.Start(t.Context(), other, StartRequest{Prompt: &prompt, NewChat: &newChat, Assignee: Assignee{Kind: AssignMCP, ID: grant}}); !errors.Is(err, ErrAssigneeUnavailable) {
		t.Errorf("an ask for another user's grant = %v, want %v", err, ErrAssigneeUnavailable)
	}
	revise := KindRevise
	var refusal *StartError
	if _, err := w.svc.Start(t.Context(), ada, StartRequest{Prompt: &prompt, NewChat: &newChat, Kind: &revise, Assignee: Assignee{Kind: AssignMCP, ID: grant}}); !errors.As(err, &refusal) {
		t.Errorf("a revise for an outside agent = %v, want a start refusal", err)
	}
}
