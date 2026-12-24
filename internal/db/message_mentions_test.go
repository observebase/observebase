package db_test

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestMentionsOfAMessageNameOnlyTheAgentsOfItsOwnWorkspace(t *testing.T) {
	t.Parallel()
	a, w := newAnswerThreads(t)
	message := a.thread(uuid.New(), uuid.New()).root
	agentOf := func(workspace, name string) (account, agent string) {
		account = rawScalar[string](t, a.raw, `INSERT INTO service_accounts (name, workspace_id) VALUES ($1, $2) RETURNING id::text`, name, workspace)
		agent = rawScalar[string](t, a.raw, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES ($1, $2, 'user', 1, $3, 'service_account') RETURNING id::text`, workspace, name, account)
		return account, agent
	}
	ownAccount, ownAgent := agentOf(w.aID, "a-bot")
	otherAccount, _ := agentOf(w.bID, "b-bot")
	mentions, err := json.Marshal([]map[string]string{
		{"service_account_id": ownAccount, "name": "a-bot"},
		{"service_account_id": otherAccount, "name": "b-bot"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := a.raw.Queries().SetMessageMentions(w.a, dbsqlc.SetMessageMentionsParams{ID: pgUUID(t, message.String()), Mentions: mentions}); err != nil {
		t.Fatal(err)
	}

	for index, want := range []string{ownAgent, ""} {
		got := rawScalar[string](t, a.raw, `SELECT coalesce(refs #>> ARRAY['mentions', $2::text, 'id'], '') FROM messages WHERE id = $1`, message, strconv.Itoa(index))
		if got != want {
			t.Errorf("mention %d names agent %q, want %q", index, got, want)
		}
	}
}
