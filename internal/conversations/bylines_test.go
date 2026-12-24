package conversations_test

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type bylineCase struct {
	kind      string
	agent     string
	wantKind  string
	wantName  string
	wantLabel string
	origin    string
	client    string
}

var bylineCases = []bylineCase{
	{kind: "builtin", agent: "Observer", wantKind: "builtin", wantName: "Observer", wantLabel: "Observer"},
	{kind: "custom", agent: "Checkout watcher", wantKind: "custom", wantName: "Checkout watcher", wantLabel: "Checkout watcher"},
	{kind: "a2a", agent: "Incident bot", wantKind: "a2a", wantName: "Incident bot", wantLabel: "Incident bot"},
	{kind: "service_account", agent: "pager", wantKind: "service_account", wantName: "pager", wantLabel: "pager"},
	{kind: "mcp", agent: "claude-code", wantKind: "mcp", wantName: "Claude Code", wantLabel: "Claude Code", origin: "mcp", client: "claude-code"},
}

func (w *world) agentOfKind(t *testing.T, owner auth.Principal, c bylineCase) pgtype.UUID {
	t.Helper()
	switch c.kind {
	case "builtin":
		return pgtype.UUID{}
	case "custom":
		return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+workspaceLiteral+`, $2, 'user', $1, 'x', 1, 'custom') RETURNING id`, id(t, owner.ID), c.agent)
	case "a2a":
		return w.a2aAgent(t, owner, c.agent)
	case "service_account":
		return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', 1, $2, 'service_account') RETURNING id`, c.agent, w.runner(t, c.agent))
	}
	grant := w.grant(t, owner, c.agent)
	return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES (`+workspaceLiteral+`, $1, 'user', 1, $2, 'mcp') RETURNING id`, c.agent, grant)
}

func (c bylineCase) private() bool {
	return c.kind == "custom" || c.kind == "a2a"
}

func (c bylineCase) generic() string {
	if c.kind == "a2a" {
		return "A2A agent"
	}
	return "Custom agent"
}

func wantByline(t *testing.T, site string, c bylineCase, got actorOut) {
	t.Helper()
	switch {
	case got.Agent == nil:
		t.Errorf("%s, %s run: no agent in %+v", site, c.kind, got)
		return
	case got.Agent.Kind != c.wantKind || got.Agent.Name != c.wantName:
		t.Errorf("%s, %s run: agent %+v, want %s %q", site, c.kind, *got.Agent, c.wantKind, c.wantName)
	case got.Label != c.wantLabel:
		t.Errorf("%s, %s run: label %q, want %q", site, c.kind, got.Label, c.wantLabel)
	case got.RunID == nil:
		t.Errorf("%s, %s run: no run_id", site, c.kind)
	}
}

func TestAThreadMessageAndItsQuoteNameTheAgentOfTheRunThatWroteIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer look")
	w.exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
	w.ended(t, run)
	replyID := w.text(t, `SELECT id::text FROM messages WHERE run_id = $1`, run)
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+thread+"/messages", `{"body":"thanks","reply_to_id":"`+replyID+`"}`), http.StatusCreated)

	for _, c := range bylineCases {
		w.exec(t, `UPDATE runs SET agent_id = $2 WHERE id = $1`, run, w.agentOfKind(t, ed, c))
		w.exec(t, `UPDATE messages SET origin = NULLIF($2, ''), origin_client = NULLIF($3, '') WHERE run_id = $1`, run, c.origin, c.client)
		p := w.list(t, "ed", "target=dashboard:"+board.String())
		var written, quoting *message
		for i := range p.Messages {
			switch m := &p.Messages[i]; {
			case m.ID == replyID:
				written = m
			case m.ReplyTo != nil:
				quoting = m
			}
		}
		if written == nil || quoting == nil {
			t.Fatalf("%s: messages = %+v", c.kind, p.Messages)
		}
		wantByline(t, "a thread message", c, written.Actor)
		wantByline(t, "a quoted message", c, quoting.ReplyTo.Actor)
	}
}

func TestAChatMessageNamesTheAgentOfTheRunThatWroteIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "ed", auth.RoleEditor)
	started, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := started.ChatID.String()
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, run_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'message', 'user', $3, 'ed', 'It is the cache.')`,
		started.ChatID, started.ID, id(t, ada.ID))

	for _, c := range bylineCases {
		w.exec(t, `UPDATE runs SET agent_id = $2 WHERE id = $1`, started.ID, w.agentOfKind(t, ada, c))
		w.exec(t, `UPDATE messages SET origin = NULLIF($2, ''), origin_client = NULLIF($3, '') WHERE run_id = $1`, started.ID, c.origin, c.client)
		read := decode[chatMessagesBody](t, w.api.do(t, "ed", http.MethodGet, "/api/v1/chats/"+chat+"/messages", ""))
		var found bool
		for _, m := range read.Messages {
			if m.Body == "It is the cache." {
				found = true
				wantByline(t, "a chat message", c, m.Actor)
			}
		}
		if !found {
			t.Fatalf("%s: no run message in %+v", c.kind, read.Messages)
		}
	}
}

func (w *world) askedAndAnswered(t *testing.T, board pgtype.UUID) (runID pgtype.UUID, replyID string) {
	t.Helper()
	_, run := w.asked(t, "ed", board, "@observer look")
	w.exec(t, `UPDATE runs SET state = 'succeeded' WHERE id = $1`, run)
	w.ended(t, run)
	return run, w.text(t, `SELECT id::text FROM messages WHERE run_id = $1`, run)
}

func (w *world) replyBy(t *testing.T, as string, board pgtype.UUID, replyID string) actorOut {
	t.Helper()
	for _, m := range w.list(t, as, "target=dashboard:"+board.String()).Messages {
		if m.ID == replyID {
			return m.Actor
		}
	}
	t.Fatalf("%s does not see the reply", as)
	return actorOut{}
}

func TestAPrivateAgentIsNamedInASharedThreadOnlyToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	board := w.dashboard(t, ed, w.general, "Checkout")
	run, replyID := w.askedAndAnswered(t, board)

	for _, c := range []struct {
		bylineCase
		generic string
	}{
		{bylineCases[1], "Custom agent"},
		{bylineCases[2], "A2A agent"},
	} {
		w.exec(t, `UPDATE runs SET agent_id = $2 WHERE id = $1`, run, w.agentOfKind(t, ed, c.bylineCase))
		for as, want := range map[string]string{"ed": c.wantName, "ad": c.wantName, "bo": c.generic} {
			got := w.replyBy(t, as, board, replyID)
			if got.Agent == nil || got.Agent.Kind != c.wantKind || got.Agent.Name != want || got.Label != want {
				t.Errorf("%s reads the %s run as %+v (label %q), want %s %q", as, c.kind, got.Agent, got.Label, c.wantKind, want)
			}
		}
	}
}

func TestAReplyKeepsTheKindAndNameOfADeletedAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	board := w.dashboard(t, ed, w.general, "Checkout")
	run, replyID := w.askedAndAnswered(t, board)

	for _, c := range bylineCases[1:] {
		agent := w.agentOfKind(t, ed, c)
		w.exec(t, `UPDATE runs r SET agent_id = a.id, agent_kind = a.kind, agent_name = a.name FROM agents a WHERE r.id = $1 AND a.id = $2`, run, agent)
		w.exec(t, `UPDATE messages SET origin = NULLIF($2, ''), origin_client = NULLIF($3, '') WHERE run_id = $1`, run, c.origin, c.client)
		w.exec(t, `DELETE FROM agents WHERE id = $1`, agent)
		wantByline(t, "a deleted agent's reply", c, w.replyBy(t, "ad", board, replyID))
		if got := w.replyBy(t, "bo", board, replyID); got.Agent == nil || got.Agent.Kind != c.wantKind {
			t.Errorf("bo reads the deleted %s agent as %+v", c.kind, got.Agent)
		}
	}
}

func (w *world) resolverOf(t *testing.T, as, path string) actorOut {
	t.Helper()
	rec := w.api.do(t, as, http.MethodGet, path, "")
	wantStatus(t, rec, http.StatusOK)
	got := decode[struct {
		Threads []struct {
			ResolvedActor *actorOut `json:"resolved_actor"`
		} `json:"threads"`
	}](t, rec)
	if len(got.Threads) != 1 || got.Threads[0].ResolvedActor == nil {
		t.Fatalf("%s reads %s as %+v", as, path, got)
	}
	return *got.Threads[0].ResolvedActor
}

func TestAThreadNamesTheAgentThatResolvedItToWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "bo", auth.RoleEditor)
	w.user(t, "ad", auth.RoleAdmin)
	board := w.dashboard(t, ed, w.general, "Checkout")
	thread, run := w.asked(t, "ed", board, "@observer look")

	for _, c := range bylineCases {
		w.exec(t, `UPDATE runs SET agent_id = $2 WHERE id = $1`, run, w.agentOfKind(t, ed, c))
		w.exec(t, `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = $2, resolved_by_name = 'ed', resolved_run_id = $3,
			refs = CASE WHEN $4::text = '' THEN refs - 'resolution' ELSE refs || jsonb_build_object('resolution', jsonb_build_object('origin', $4::text, 'client', $5::text)) END WHERE id = $1`,
			id(t, thread), id(t, ed.ID), run, c.origin, c.client)
		for as, sees := range map[string]bool{"ed": true, "ad": true, "bo": false} {
			want := c
			if c.private() && !sees {
				want.wantName, want.wantLabel = c.generic(), c.generic()
			}
			wantByline(t, as+" reading the threads of the target", want, w.resolverOf(t, as, "/api/v1/threads?status=all&target=dashboard:"+board.String()))
			wantByline(t, as+" reading the thread", want, w.resolverOf(t, as, "/api/v1/threads/"+thread+"/messages"))
		}
	}
}
