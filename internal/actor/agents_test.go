package actor_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.MainOnDemand(m))
}

const workspace = `'00000000-0000-0000-0000-000000000001'`

type agentWorld struct {
	d     *dbtest.Database
	owner pgtype.UUID
}

func newAgentWorld(t *testing.T) *agentWorld {
	t.Helper()
	d := dbtest.New(t)
	user, err := d.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: "ed", Email: "ed@example.com", Name: "ed"})
	if err != nil {
		t.Fatal(err)
	}
	return &agentWorld{d: d, owner: user.ID}
}

func (w *agentWorld) uuid(t *testing.T, query string, args ...any) pgtype.UUID {
	t.Helper()
	var raw string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), query, args...).Scan(&raw); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (w *agentWorld) runOf(t *testing.T, agent any) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `INSERT INTO runs (workspace_id, kind, intent, input, agent_id, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES (`+workspace+`, 'ask', 'ask', '{"prompt": "why"}', COALESCE($1::uuid, (SELECT id FROM agents WHERE builtin AND owner_id IS NULL)), 'user', $2, 'ed', 'user') RETURNING id`, agent, w.owner)
}

func (w *agentWorld) startedRun(t *testing.T, agent pgtype.UUID) pgtype.UUID {
	t.Helper()
	id, err := w.d.Queries().InsertRun(t.Context(), dbsqlc.InsertRunParams{
		Kind: "ask", Intent: "ask", AgentID: agent, RequestedByKind: "user", RequestedByID: w.owner, RequestedByName: "ed", Origin: "user", Input: []byte(`{"prompt":"why"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

type kindedAgents struct {
	byKind map[string]pgtype.UUID
	names  map[string]string
}

func (w *agentWorld) agentsOfEachKind(t *testing.T) kindedAgents {
	t.Helper()
	saved := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+workspace+`, 'Checkout watcher', 'user', $1, 'x', 1, 'custom') RETURNING id`, w.owner)
	a2a := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
		VALUES (`+workspace+`, 'Incident bot', 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, w.owner)
	account := w.uuid(t, `INSERT INTO service_accounts (name, takes_runs, workspace_id) VALUES ('pager', true, `+workspace+`) RETURNING id`)
	service := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES (`+workspace+`, 'pager', 'user', 1, $1, 'service_account') RETURNING id`, account)
	w.d.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ('claude-code', 'claude-code', ARRAY['https://client.example.com/cb'])`)
	grant := w.uuid(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES (`+workspace+`, 'claude-code', $1, 'https://observebase.example.com/mcp', now() + interval '1 day') RETURNING id`, w.owner)
	connected := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES (`+workspace+`, 'claude-code', 'user', 1, $1, 'mcp') RETURNING id`, grant)
	return kindedAgents{
		byKind: map[string]pgtype.UUID{"custom": saved, "a2a": a2a, "service_account": service, "mcp": connected},
		names:  map[string]string{"builtin": "Observer", "custom": "Checkout watcher", "a2a": "Incident bot", "service_account": "pager", "mcp": "claude-code"},
	}
}

func admin() *actor.Sight {
	return actor.NewSight(func(context.Context) (actor.Reader, error) { return actor.Reader{Admin: true}, nil })
}

func TestTheAgentOfARunIsReadByKind(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	agents := w.agentsOfEachKind(t)
	runs := map[string]pgtype.UUID{"builtin": w.runOf(t, nil)}
	for kind, id := range agents.byKind {
		runs[kind] = w.runOf(t, id)
	}
	ids := make([]pgtype.UUID, 0, len(runs)+1)
	for _, id := range runs {
		ids = append(ids, id)
	}
	found, err := actor.LoadAgents(t.Context(), w.d.Queries(), append(ids, pgtype.UUID{})...)
	if err != nil {
		t.Fatal(err)
	}
	for kind, run := range runs {
		if got := found[run]; got.Kind != kind || got.Name != agents.names[kind] {
			t.Errorf("%s run: agent = %+v, want %s %q", kind, got, kind, agents.names[kind])
		}
	}

	actors := make([]*actor.Actor, 0, len(runs)+2)
	for _, run := range runs {
		actors = append(actors, &actor.Actor{RunID: run.String()})
	}
	user, badRun := &actor.Actor{Name: "Ada"}, &actor.Actor{RunID: "not-a-run"}
	if err := actor.Resolve(t.Context(), w.d.Queries(), admin(), append(actors, user, badRun)...); err != nil {
		t.Fatal(err)
	}
	for _, a := range actors {
		if got, want := a.Agent, found[mustParse(t, a.RunID)]; got != want {
			t.Errorf("resolved %+v, want %+v", got, want)
		}
	}
	if user.Agent != (actor.Agent{}) || badRun.Agent != (actor.Agent{}) {
		t.Errorf("an actor with no run got an agent: %+v %+v", user.Agent, badRun.Agent)
	}
}

func TestARunKeepsItsAgentsKindAndNameWhenTheAgentIsDeleted(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	agents := w.agentsOfEachKind(t)
	runs := map[string]pgtype.UUID{}
	for kind, id := range agents.byKind {
		runs[kind] = w.startedRun(t, id)
	}
	for _, id := range agents.byKind {
		w.d.Exec(t, `DELETE FROM agents WHERE id = $1`, id)
	}
	for kind, run := range runs {
		a := actor.Actor{RunID: run.String()}
		if err := actor.Resolve(t.Context(), w.d.Queries(), admin(), &a); err != nil {
			t.Fatal(err)
		}
		if a.Agent.Kind != kind || a.Agent.Name != agents.names[kind] {
			t.Errorf("%s run after the agent was deleted: %+v, want %s %q", kind, a.Agent, kind, agents.names[kind])
		}
	}
}

func TestARunRenamedAgentReadsLiveAndARunWithNoAgentIsTheObserver(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	agents := w.agentsOfEachKind(t)
	saved := w.startedRun(t, agents.byKind["custom"])
	w.d.Exec(t, `UPDATE agents SET name = 'Renamed' WHERE id = $1`, agents.byKind["custom"])
	older := w.runOf(t, nil)
	w.d.Exec(t, `UPDATE runs SET agent_id = NULL WHERE id = $1`, older)
	found, err := actor.LoadAgents(t.Context(), w.d.Queries(), saved, older)
	if err != nil {
		t.Fatal(err)
	}
	if got := found[saved]; got.Kind != "custom" || got.Name != "Renamed" {
		t.Errorf("a renamed agent = %+v", got)
	}
	if got := found[older]; got.Kind != "builtin" || got.Name != "Observer" {
		t.Errorf("a run recording no agent = %+v", got)
	}
}

func TestACustomAgentIsNamedToEveryoneAndAnA2AAgentToItsOwnerAdminsAndReadersOfItsFolder(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	agents := w.agentsOfEachKind(t)
	outsider, err := w.d.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: "bo", Email: "bo@example.com", Name: "bo"})
	if err != nil {
		t.Fatal(err)
	}
	folder := w.uuid(t, `SELECT general_folder_id()`)
	observation := w.uuid(t, `INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES (`+workspace+`, $1, 'Watched', 'user', $2, 'ed') RETURNING id`, folder, w.owner)
	watching := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, observation_id, kind) VALUES (`+workspace+`, 'Folder watcher', 'user', $1, 'x', 1, $2, 'custom') RETURNING id`, w.owner, observation)

	cases := []struct {
		name   string
		reader actor.Reader
		agent  pgtype.UUID
		want   string
	}{
		{"the owner", actor.Reader{Kind: "user", ID: w.owner}, agents.byKind["custom"], "Checkout watcher"},
		{"an outsider", actor.Reader{Kind: "user", ID: outsider.ID}, agents.byKind["custom"], "Checkout watcher"},
		{"an outsider of an A2A agent", actor.Reader{Kind: "user", ID: outsider.ID}, agents.byKind["a2a"], "A2A agent"},
		{"an admin", actor.Reader{Kind: "user", ID: outsider.ID, Admin: true}, agents.byKind["a2a"], "Incident bot"},
		{"a reader of the observation's folder", actor.Reader{Kind: "user", ID: outsider.ID, Folders: []pgtype.UUID{folder}}, watching, "Folder watcher"},
		{"an outsider of the observation's folder", actor.Reader{Kind: "user", ID: outsider.ID}, watching, "Folder watcher"},
		{"an outsider of a service account agent", actor.Reader{Kind: "user", ID: outsider.ID}, agents.byKind["service_account"], "pager"},
	}
	for _, c := range cases {
		a := actor.Actor{RunID: w.startedRun(t, c.agent).String()}
		reader := c.reader
		if err := actor.Resolve(t.Context(), w.d.Queries(), actor.NewSight(func(context.Context) (actor.Reader, error) { return reader, nil }), &a); err != nil {
			t.Fatal(err)
		}
		if a.Agent.Name != c.want || a.Label() != c.want {
			t.Errorf("%s reads %q (label %q), want %q", c.name, a.Agent.Name, a.Label(), c.want)
		}
	}
}

func mustParse(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestReadingNoRunsAsksNothingAndAFailedReadIsReported(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if found, err := actor.LoadAgents(gone, w.d.Queries()); err != nil || len(found) != 0 {
		t.Errorf("no runs = %v, %v", found, err)
	}
	run := w.runOf(t, nil)
	if _, err := actor.LoadAgents(gone, w.d.Queries(), run); err == nil {
		t.Error("a read on a cancelled context succeeded")
	}
	if err := actor.Resolve(gone, w.d.Queries(), admin(), &actor.Actor{RunID: run.String()}); err == nil {
		t.Error("Resolve on a cancelled context succeeded")
	}
}

func TestResolveReportsAReaderThatCannotBeRead(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	saved := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES (`+workspace+`, 'Incident bot', 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, w.owner)
	a := actor.Actor{RunID: w.runOf(t, saved).String()}
	broken := actor.NewSight(func(context.Context) (actor.Reader, error) { return actor.Reader{}, context.Canceled })
	if err := actor.Resolve(t.Context(), w.d.Queries(), broken, &a); !errors.Is(err, context.Canceled) {
		t.Errorf("Resolve = %v", err)
	}
}

func TestAContextWithoutPrivateNamesReadsEveryReaderAsAnOutsider(t *testing.T) {
	t.Parallel()
	w := newAgentWorld(t)
	saved := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES (`+workspace+`, 'Incident bot', 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, w.owner)
	a := actor.Actor{RunID: w.runOf(t, saved).String()}
	if err := actor.Resolve(actor.WithoutPrivateNames(t.Context()), w.d.Queries(), admin(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Agent.Name != "A2A agent" {
		t.Errorf("an admin reading in a context without private names sees %q", a.Agent.Name)
	}
	broken := actor.NewSight(func(context.Context) (actor.Reader, error) { return actor.Reader{}, context.Canceled })
	b := actor.Actor{RunID: a.RunID}
	if err := actor.Resolve(actor.WithoutPrivateNames(t.Context()), w.d.Queries(), broken, &b); err != nil || b.Agent.Name != "A2A agent" {
		t.Errorf("the reader was loaded anyway: %q, %v", b.Agent.Name, err)
	}
}
