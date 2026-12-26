package db_test

import (
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestEveryBlockStartsItsHistoryWithItsCurrentContent(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	body, err := os.ReadFile("migrations/00037_observation_block_versions.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(body), "INSERT INTO observation_block_versions")
	if !found {
		t.Fatal("the migration no longer copies the current blocks")
	}
	copied, _, _ := strings.Cut(after, ";")
	d.Exec(t, `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) SELECT $1, id, 'Outage', 'user', gen_random_uuid(), 'ed' FROM folders WHERE general`, workspace.DefaultID)
	d.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, version, body, created_by_kind, created_by_id, created_by_name, origin, created_at)
		SELECT $1, o.id, 'text', b.state, b.position, 3, '{"markdown":"now"}', 'user', gen_random_uuid(), 'ed', 'web', '2026-01-02T03:04:05Z' FROM observations o, (VALUES ('live', 0), ('requested', 1)) AS b(state, position)`, workspace.DefaultID)
	d.Exec(t, "INSERT INTO observation_block_versions"+copied)
	var got string
	err = d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(concat_ws(' ', v.version, v.state, v.body->>'markdown', v.author_name, v.origin, v.removed, v.created_at = b.created_at), ', ' ORDER BY v.position)
		FROM observation_block_versions v JOIN observation_blocks b ON b.id = v.block_id AND b.workspace_id = v.workspace_id AND b.observation_id = v.observation_id`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "3 live now ed web f t, 3 requested now ed web f t"; got != want {
		t.Errorf("versions = %s, want %s", got, want)
	}
}
