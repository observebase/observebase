package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func customAgentFixture(t *testing.T) (raw *dbtest.Database, owner, grant string) {
	t.Helper()
	raw = dbtest.New(t)
	owner = rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'ada', 'ada@example.com', 'Ada') RETURNING id::text`)
	client := rawScalar[string](t, raw, `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Cursor', ARRAY['https://a.example/cb']) RETURNING id::text`)
	grant = rawScalar[string](t, raw, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($3, $1, $2, 'http://x/mcp', now() + interval '1 day') RETURNING id::text`, client, owner, workspace.DefaultID)
	raw.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ($1, 'Checkout watcher', 'user', $2, 'x', 1, 'custom')`, workspace.DefaultID, owner)
	raw.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES ($1, 'Cursor', 'user', 1, $2, 'mcp')`, workspace.DefaultID, grant)
	return raw, owner, grant
}

func TestTheAgentChecksRefuseAnAgentLinkedTwice(t *testing.T) {
	t.Parallel()
	raw, owner, grant := customAgentFixture(t)
	account := rawScalar[string](t, raw, `INSERT INTO service_accounts (workspace_id, name) VALUES ($1, 'both') RETURNING id::text`, workspace.DefaultID)

	_, err := raw.SQLDB(t).ExecContext(t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, service_account_id, kind) VALUES ($1, 'both', 'user', 1, $2, $3, 'mcp')`, workspace.DefaultID, grant, account)
	if sqlState(err) != checkViolation {
		t.Errorf("an agent linked to a grant and a service account = %v, want a check refusal", err)
	}
	for name, sql := range map[string]string{
		"no link at all":    `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ($1, 'unlinked', 'user', $2, 'x', 1, 'custom')`,
		"a version of zero": `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, version, kind) VALUES ($1, 'versionless', 'user', $2, 'x', 1, 0, 'custom')`,
	} {
		if _, err := raw.SQLDB(t).ExecContext(t.Context(), sql, workspace.DefaultID, owner); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheCustomAgentListsSkipTheObserverAndConnectedAgents(t *testing.T) {
	t.Parallel()
	raw, owner, _ := customAgentFixture(t)
	ctx := workspace.With(context.Background(), workspace.Default())

	listed, err := raw.Queries().ListCustomAgents(ctx, dbsqlc.ListCustomAgentsParams{SeesAll: true, RowLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	total, err := raw.Queries().CountCustomAgents(ctx, dbsqlc.CountCustomAgentsParams{SeesAll: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || total != 1 || listed[0].Agent.Name != "Checkout watcher" || listed[0].Agent.OwnerID != pgUUID(t, owner) {
		t.Errorf("the custom agent list holds %d rows (count %d), want only the one custom agent", len(listed), total)
	}
	inStates, err := raw.Queries().ListCustomAgentsInStates(ctx, []string{"active"})
	if err != nil || len(inStates) != 1 {
		t.Errorf("custom agents in the active state = %d, %v; want 1", len(inStates), err)
	}
	moved, err := raw.Queries().MoveCustomAgentsState(ctx, dbsqlc.MoveCustomAgentsStateParams{ToState: "paused_admin", FromStates: []string{"active"}})
	if err != nil || len(moved) != 1 {
		t.Errorf("moving every active custom agent moved %d rows, %v; want 1", len(moved), err)
	}
	if state := rawScalar[string](t, raw, `SELECT state FROM agents WHERE builtin AND owner_id IS NULL AND workspace_id = $1`, workspace.DefaultID); state != "active" {
		t.Errorf("the Observer row moved to %s with the custom agents", state)
	}
}

func TestTheCustomAgentQueriesByIDNeverReachTheObserverOrAConnectedAgent(t *testing.T) {
	t.Parallel()
	raw, owner, _ := customAgentFixture(t)
	ctx := workspace.With(context.Background(), workspace.Default())
	q := raw.Queries()
	oneDollar := pgtype.Float8{Float64: 1, Valid: true}
	for name, id := range map[string]pgtype.UUID{
		"the Observer":      pgUUID(t, rawScalar[string](t, raw, `SELECT id::text FROM agents WHERE builtin AND owner_id IS NULL AND workspace_id = $1`, workspace.DefaultID)),
		"a connected agent": pgUUID(t, rawScalar[string](t, raw, `SELECT id::text FROM agents WHERE grant_id IS NOT NULL LIMIT 1`)),
	} {
		if _, err := q.GetCustomAgent(ctx, id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("GetCustomAgent of %s = %v, want no rows", name, err)
		}
		if err := raw.InTx(ctx, func(tq *dbsqlc.Queries) error {
			_, err := tq.LockCustomAgent(ctx, id)
			return err
		}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("LockCustomAgent of %s = %v, want no rows", name, err)
		}
		if _, err := q.UpdateCustomAgent(ctx, dbsqlc.UpdateCustomAgentParams{ID: id, Name: "renamed", Instructions: pgtype.Text{String: "x", Valid: true}, CostCapUsd: oneDollar, MonthlyCapUsd: oneDollar}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("UpdateCustomAgent of %s = %v, want no rows", name, err)
		}
		if _, err := q.SetCustomAgentState(ctx, dbsqlc.SetCustomAgentStateParams{ID: id, State: "paused_admin"}); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("SetCustomAgentState of %s = %v, want no rows", name, err)
		}
		if n, err := q.DeleteCustomAgent(ctx, id); err != nil || n != 0 {
			t.Errorf("DeleteCustomAgent of %s removed %d rows, %v; want none", name, n, err)
		}
	}
	if got := rawScalar[int](t, raw, `SELECT count(*)::int FROM agents WHERE name = 'renamed' OR state <> 'active'`); got != 0 {
		t.Errorf("%d ownerless agents changed", got)
	}
	saved, err := q.InsertCustomAgent(ctx, dbsqlc.InsertCustomAgentParams{Name: "New saved", OwnerKind: "user", OwnerID: pgUUID(t, owner), Instructions: pgtype.Text{String: "x", Valid: true}, DatasourceUids: []string{}, FolderIds: []pgtype.UUID{}, Tools: []string{}, TellUserIds: []pgtype.UUID{}, TellTeamIds: []pgtype.UUID{}, CostCapUsd: oneDollar, MonthlyCapUsd: oneDollar})
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Builtin {
		t.Error("an inserted custom agent is not marked built in")
	}
}
