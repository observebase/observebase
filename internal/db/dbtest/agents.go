package dbtest

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
)

const workspaceLiteral = `'00000000-0000-0000-0000-000000000001'`

type AgentCase struct {
	Kind      string
	Name      string
	WantName  string
	WantLabel string
	Origin    string
	Client    string
}

var AgentCases = []AgentCase{
	{Kind: "builtin", Name: "Observer", WantName: "Observer", WantLabel: "Observer"},
	{Kind: "custom", Name: "Checkout watcher", WantName: "Checkout watcher", WantLabel: "Checkout watcher"},
	{Kind: "a2a", Name: "Incident bot", WantName: "Incident bot", WantLabel: "Incident bot"},
	{Kind: "service_account", Name: "pager", WantName: "pager", WantLabel: "pager"},
	{Kind: "mcp", Name: "claude-code", WantName: "Claude Code", WantLabel: "Claude Code", Origin: "mcp", Client: "claude-code"},
}

func (c AgentCase) Private() bool {
	return c.Kind == "custom" || c.Kind == "a2a"
}

func (c AgentCase) Generic() string {
	if c.Kind == "a2a" {
		return "A2A agent"
	}
	return "Custom agent"
}

func (d *Database) AgentOfKind(t testing.TB, ownerID string, c AgentCase) pgtype.UUID {
	t.Helper()
	switch c.Kind {
	case "builtin":
		return pgtype.UUID{}
	case "custom":
		return d.insertedID(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+workspaceLiteral+`, $2, 'user', $1, 'x', 1, 'custom') RETURNING id`, ownerID, c.Name)
	case "a2a":
		return d.insertedID(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
			VALUES (`+workspaceLiteral+`, $2, 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, ownerID, c.Name)
	case "service_account":
		account := d.insertedID(t, `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ($1, true, `+workspaceLiteral+`) RETURNING id`, c.Name)
		return d.insertedID(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', 1, $2, 'service_account') RETURNING id`, c.Name, account)
	}
	d.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ($1, $1, ARRAY['https://client.example.com/cb'])`, c.Name)
	grant := d.insertedID(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES (`+workspaceLiteral+`, $1, $2, 'https://observebase.example.com/mcp', now() + interval '1 day') RETURNING id`, c.Name, ownerID)
	return d.insertedID(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', 1, $2, 'mcp') RETURNING id`, c.Name, grant)
}

func (d *Database) RunOfAgent(t testing.TB, ownerID string, agent pgtype.UUID) pgtype.UUID {
	t.Helper()
	return d.insertedID(t, `INSERT INTO runs (workspace_id, kind, intent, input, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES (`+workspaceLiteral+`, 'ask', 'ask', '{"prompt": "why"}', COALESCE($1::uuid, (SELECT id FROM agents WHERE builtin AND owner_id IS NULL)), 'user', $2, 'ed', 'user') RETURNING id`, agent, ownerID)
}

func (d *Database) insertedID(t testing.TB, query string, args ...any) pgtype.UUID {
	t.Helper()
	var raw string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&raw); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type Byline struct {
	Kind     string
	Name     string
	Label    string
	HasAgent bool
	HasRunID bool
}

func (c AgentCase) Wrong(seesPrivate bool, got Byline) string {
	want := c.WantName
	label := c.WantLabel
	if c.Private() && !seesPrivate {
		want, label = c.Generic(), c.Generic()
	}
	switch {
	case !got.HasAgent:
		return "no agent"
	case got.Kind != c.Kind || got.Name != want:
		return "agent " + got.Kind + " " + got.Name + ", want " + c.Kind + " " + want
	case got.Label != label:
		return "label " + got.Label + ", want " + label
	case !got.HasRunID:
		return "no run id"
	}
	return ""
}
