package db_test

import (
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func TestARecentSearchKeepsItsFieldsAndOneRowPerQueryAndSource(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email) VALUES ('test', 'ada', 'ada@example.com') RETURNING id::text`)
	other := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email) VALUES ('test', 'bob', 'bob@example.com') RETURNING id::text`)
	cases := []struct {
		name                            string
		user, signal, source, lang, txt string
		state                           string
	}{
		{"a first search", user, "logs", "loki", "logql", `{app="a"}`, ""},
		{"the same query on the same source", user, "logs", "loki", "logql", `{app="a"}`, uniqueViolationState},
		{"the same query on another source", user, "logs", "loki-2", "logql", `{app="a"}`, ""},
		{"another query on the same source", user, "logs", "loki", "logql", `{app="b"}`, ""},
		{"the same query for another user", other, "logs", "loki", "logql", `{app="a"}`, ""},
		{"a signal that is not one", user, "events", "loki", "logql", `{app="c"}`, checkViolationState},
		{"an empty query", user, "logs", "loki", "logql", "", checkViolationState},
		{"an empty source", user, "logs", "", "logql", `{app="d"}`, checkViolationState},
		{"an empty language", user, "logs", "loki", "", `{app="e"}`, checkViolationState},
	}
	for _, c := range cases {
		err := rawExec(raw, t, `INSERT INTO user_recent_searches (workspace_id, user_id, signal, datasource_uid, language, query) VALUES ($1, $2, $3, $4, $5, $6)`,
			workspace.DefaultID, c.user, c.signal, c.source, c.lang, c.txt)
		if got := sqlState(err); got != c.state {
			t.Errorf("%s: SQLSTATE %q, want %q", c.name, got, c.state)
		}
	}
}

func TestDeletingAConversationKeepsTheSearchesRunFromIt(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	user := rawScalar[string](t, raw, `INSERT INTO users (oidc_issuer, oidc_subject, email) VALUES ('test', 'ada', 'ada@example.com') RETURNING id::text`)
	chat := rawScalar[string](t, raw, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id::text`, workspace.DefaultID, user)
	raw.Exec(t, `INSERT INTO user_recent_searches (workspace_id, user_id, signal, datasource_uid, language, query, conversation_id) VALUES ($1, $2, 'logs', 'loki', 'logql', '{app="a"}', $3)`, workspace.DefaultID, user, chat)

	raw.Exec(t, `DELETE FROM conversations WHERE id = $1`, chat)

	if got := rawScalar[string](t, raw, `SELECT count(*)::text || ' ' || count(conversation_id)::text FROM user_recent_searches`); got != "1 0" {
		t.Errorf("searches and the ones naming a chat = %s, want the search kept without its chat", got)
	}
}
