package observations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type byline struct {
	Label string  `json:"label"`
	RunID *string `json:"run_id"`
	Agent *struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"agent"`
}

type bylineCase struct {
	kind, agent, wantKind, wantName, wantLabel string
	origin, client                             string
}

var bylineCases = []bylineCase{
	{"builtin", "Observer", "builtin", "Observer", "Observer", "", ""},
	{"custom", "Checkout watcher", "custom", "Checkout watcher", "Checkout watcher", "", ""},
	{"a2a", "Incident bot", "a2a", "Incident bot", "Incident bot", "", ""},
	{"service_account", "pager", "service_account", "pager", "pager", "", ""},
	{"mcp", "claude-code", "mcp", "Claude Code", "Claude Code", "mcp", "claude-code"},
}

func (w *world) agentOfKind(t *testing.T, owner auth.Principal, c bylineCase) pgtype.UUID {
	t.Helper()
	const ws = `'00000000-0000-0000-0000-000000000001'`
	switch c.kind {
	case "builtin":
		return pgtype.UUID{}
	case "custom":
		return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+ws+`, $2, 'user', $1, 'x', 1, 'custom') RETURNING id`, owner.ID, c.agent)
	case "a2a":
		return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
			VALUES (`+ws+`, $2, 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, owner.ID, c.agent)
	case "service_account":
		account := w.uuid(t, `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ($1, true, `+ws+`) RETURNING id`, c.agent)
		return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES (`+ws+`, $1, 'user', 1, $2, 'service_account') RETURNING id`, c.agent, account)
	}
	w.db.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ($1, $1, ARRAY['https://client.example.com/cb'])`, c.agent)
	grant := w.uuid(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES (`+ws+`, $1, $2, 'https://observebase.example.com/mcp', now() + interval '1 day') RETURNING id`, c.agent, owner.ID)
	return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES (`+ws+`, $1, 'user', 1, $2, 'mcp') RETURNING id`, c.agent, grant)
}

func wantByline(t *testing.T, site string, c bylineCase, got byline) {
	t.Helper()
	switch {
	case got.Agent == nil:
		t.Errorf("%s, %s run: no agent in %+v", site, c.kind, got)
	case got.Agent.Kind != c.wantKind || got.Agent.Name != c.wantName:
		t.Errorf("%s, %s run: agent %+v, want %s %q", site, c.kind, *got.Agent, c.wantKind, c.wantName)
	case got.Label != c.wantLabel:
		t.Errorf("%s, %s run: label %q, want %q", site, c.kind, got.Label, c.wantLabel)
	case got.RunID == nil:
		t.Errorf("%s, %s run: no run_id", site, c.kind)
	}
}

func TestARunBlockNamesTheAgentOfItsRunWhereverTheBlockIsRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	o := w.create(t, ed, w.general, "Findings")
	run := w.run(t, ed, nil, "why")
	block := w.uuid(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 'live', 0, 'full', '{"markdown":"answer"}', 'user', $2, 'ed', $3) RETURNING id`, o.ID, ed.ID, run)

	for _, c := range bylineCases {
		w.db.Exec(t, `UPDATE runs SET agent_id = $2 WHERE id = $1`, run, w.agentOfKind(t, ed, c))
		w.db.Exec(t, `UPDATE observation_blocks SET origin = NULLIF($2, ''), origin_client = NULLIF($3, '') WHERE id = $1`, block, c.origin, c.client)

		read := decode[struct {
			Observation struct {
				Blocks []struct {
					CreatedBy byline `json:"created_by"`
				} `json:"blocks"`
			} `json:"observation"`
		}](t, w.api.do(t, "ed", http.MethodGet, "/api/v1/observations/"+o.ID, ""))
		if len(read.Observation.Blocks) != 1 {
			t.Fatalf("%s: blocks = %+v", c.kind, read.Observation.Blocks)
		}
		wantByline(t, "the observation", c, read.Observation.Blocks[0].CreatedBy)

		w.db.Exec(t, `UPDATE observation_blocks SET version = version + 1 WHERE id = $1`, block)
		version := w.text(t, `SELECT version::text FROM observation_blocks WHERE id = $1`, block)
		edited := decode[struct {
			Block struct {
				CreatedBy byline `json:"created_by"`
			} `json:"block"`
		}](t, w.api.do(t, "ed", http.MethodPatch, "/api/v1/blocks/"+block.String(), `{"version":`+version+`,"body":{"markdown":"edited by `+c.kind+`"}}`))
		wantByline(t, "an edited block", c, edited.Block.CreatedBy)
	}
}

func TestARunBlockNamesACustomAgentToEveryoneAndAnA2AAgentToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	o := w.create(t, ed, w.general, "Findings")
	run := w.run(t, ed, nil, "why")
	w.db.Exec(t, `INSERT INTO observation_blocks (workspace_id, observation_id, kind, state, position, width, body, created_by_kind, created_by_id, created_by_name, run_id)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'text', 'live', 0, 'full', '{"markdown":"answer"}', 'user', $2, 'ed', $3)`, o.ID, ed.ID, run)

	for _, c := range []struct {
		bylineCase
		outsider string
	}{
		{bylineCases[1], "Checkout watcher"},
		{bylineCases[2], "A2A agent"},
	} {
		w.db.Exec(t, `UPDATE runs SET agent_id = $2 WHERE id = $1`, run, w.agentOfKind(t, ed, c.bylineCase))
		for as, want := range map[string]string{"ed": c.wantName, "ad": c.wantName, "bo": c.outsider} {
			read := decode[struct {
				Observation struct {
					Blocks []struct {
						CreatedBy byline `json:"created_by"`
					} `json:"blocks"`
				} `json:"observation"`
			}](t, w.api.do(t, as, http.MethodGet, "/api/v1/observations/"+o.ID, ""))
			if len(read.Observation.Blocks) != 1 {
				t.Fatalf("%s: blocks = %+v", as, read.Observation.Blocks)
			}
			got := read.Observation.Blocks[0].CreatedBy
			if got.Agent == nil || got.Agent.Kind != c.wantKind || got.Agent.Name != want || got.Label != want {
				t.Errorf("%s reads the %s block as %+v (label %q), want %q", as, c.kind, got.Agent, got.Label, want)
			}
		}
	}
}
