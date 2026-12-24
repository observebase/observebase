package db_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAMentionedA2AAgentCannotBeDeletedUntilTheMentionCommits(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	agent := uuid.New()
	raw.Exec(t, `INSERT INTO agents (id, workspace_id, name, owner_kind, cost_cap_usd, protocol, card_url, endpoint_url, kind)
VALUES ($1, '00000000-0000-0000-0000-000000000001', 'Triage', 'user', 1, 'a2a', 'https://x/card', 'https://x/rpc', 'a2a')`, agent)

	author, err := pgx.Connect(t.Context(), raw.URL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = author.Close(t.Context()) })
	mentioning, err := author.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbsqlc.New(mentioning).LockMentionableAgentRow(t.Context(), pgUUID(t, agent.String())); err != nil {
		t.Fatalf("lock the agent: %v", err)
	}

	deleter, err := pgx.Connect(t.Context(), raw.URL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deleter.Close(t.Context()) })
	if _, err := deleter.Exec(t.Context(), `SET lock_timeout = '300ms'`); err != nil {
		t.Fatal(err)
	}
	_, err = deleter.Exec(t.Context(), `DELETE FROM agents WHERE id = $1`, agent)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("deleting a mentioned agent = %v, want a lock timeout", err)
	}

	if err := mentioning.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := deleter.Exec(t.Context(), `DELETE FROM agents WHERE id = $1`, agent); err != nil {
		t.Errorf("deleting the agent after the mention committed: %v", err)
	}
}
