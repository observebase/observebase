package activity

import (
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/origin"
)

const workspaceLiteral = `'00000000-0000-0000-0000-000000000001'`

type agentCase struct {
	kind, name, shown, outsider string
}

var agentCases = []agentCase{
	{"builtin", "Observer", "Observer", "Observer"},
	{"custom", "Checkout watcher", "Checkout watcher", "Checkout watcher"},
	{"a2a", "Incident bot", "Incident bot", "A2A agent"},
	{"service_account", "pager", "pager", "pager"},
	{"mcp", "claude-code", "Claude Code", "Claude Code"},
}

func (e *env) agentOfKind(t *testing.T, owner auth.Principal, c agentCase) any {
	t.Helper()
	switch c.kind {
	case "builtin":
		return nil
	case "custom":
		return scalar[string](t, e.d, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+workspaceLiteral+`, $2, 'user', $1, 'x', 1, 'custom') RETURNING id::text`, owner.ID, c.name)
	case "a2a":
		return scalar[string](t, e.d, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
			VALUES (`+workspaceLiteral+`, $2, 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id::text`, owner.ID, c.name)
	case "service_account":
		account := scalar[string](t, e.d, `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ($1, true, `+workspaceLiteral+`) RETURNING id::text`, c.name)
		return scalar[string](t, e.d, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', 1, $2, 'service_account') RETURNING id::text`, c.name, account)
	}
	e.d.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ($1, $1, ARRAY['https://client.example.com/cb'])`, c.name)
	grant := scalar[string](t, e.d, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES (`+workspaceLiteral+`, $1, $2, 'https://observebase.example.com/mcp', now() + interval '1 day') RETURNING id::text`, c.name, owner.ID)
	return scalar[string](t, e.d, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', 1, $2, 'mcp') RETURNING id::text`, c.name, grant)
}

func TestActivityNamesTheAgentOfTheRunBehindAnEventToWhoMaySeeIt(t *testing.T) {
	e := newEnv(t)
	ed := e.user(t, "Ed", auth.RoleEditor)
	ada := e.user(t, "Ada", auth.RoleAdmin)
	vi := e.user(t, "Vi", auth.RoleViewer)
	for _, c := range agentCases {
		run := scalar[string](t, e.d, `INSERT INTO runs (workspace_id, kind, intent, input, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin)
			VALUES (`+workspaceLiteral+`, 'ask', 'ask', '{"prompt": "why"}', COALESCE($1::uuid, (SELECT id FROM agents WHERE builtin AND owner_id IS NULL)), 'user', $2, 'Vi', 'user') RETURNING id::text`, e.agentOfKind(t, ed, c), vi.ID)
		e.add(t, Entry{Type: TypeRunQueued, TargetID: uid(t, run), Actor: actor.Actor{Kind: auth.KindUser, ID: vi.ID, Name: "Vi", Origin: origin.Origin{Kind: origin.Web}, RunID: run}})
		for _, reader := range []struct {
			who  auth.Principal
			want string
		}{{ada, c.shown}, {vi, c.outsider}} {
			audience, err := e.store.Audience(t.Context(), reader.who)
			if err != nil {
				t.Fatal(err)
			}
			events, _, err := e.store.List(t.Context(), audience, Filter{}, "", 50)
			if err != nil {
				t.Fatal(err)
			}
			got := events[0].Actor.JSON()
			if got.Agent == nil || got.Agent.Kind != c.kind || got.Agent.Name != reader.want || got.RunID == nil || *got.RunID != run {
				t.Errorf("%s reads the %s run's event as %+v, want %s %q", reader.who.Name, c.kind, got, c.kind, reader.want)
			}
		}
	}
}
