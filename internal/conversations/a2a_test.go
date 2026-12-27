package conversations_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

type switchableA2A struct {
	may    atomic.Bool
	active atomic.Bool
	only   atomic.Value
}

func (a *switchableA2A) MayRunA2A(_ context.Context, by auth.Principal, _ pgtype.UUID) (bool, error) {
	if only, ok := a.only.Load().(string); ok && only != by.ID {
		return false, nil
	}
	return a.may.Load(), nil
}

func (a *switchableA2A) A2ARunScope(_ context.Context, _ auth.Principal, id pgtype.UUID) (revisions.AgentScope, bool, error) {
	return revisions.AgentScope{ID: id.String(), Name: "Triage", CostCapUSD: 1, A2A: true}, a.active.Load(), nil
}

func (w *world) a2aAgent(t *testing.T, owner auth.Principal, name string) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', $2, 'user', $1, '', 1, 'a2a', 'https://bot.example/card', 'https://bot.example/a2a', 'a2a') RETURNING id`, id(t, owner.ID), name)
}

func TestAnA2AAgentIsMentionedByItsRowAndTakesTheRunWhileItMayRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	triage := w.a2aAgent(t, ed, "Triage")
	token := `@[Whatever](agent:` + triage.String() + `)`

	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+board.String()+`","body":"`+token+` look"}`),
		http.StatusUnprocessableEntity, "invalid_mention", "")

	gate := &switchableA2A{}
	w.svc.A2AAgentsWith(gate)
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+board.String()+`","body":"`+token+` look"}`),
		http.StatusUnprocessableEntity, "invalid_mention", "")

	gate.may.Store(true)
	gate.active.Store(true)
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"`+token+` look"}`)
	if first.Message.Run == nil || first.Message.Run.AssignedKind != "a2a" || first.Message.RunRefusal != nil {
		t.Fatalf("first = %+v", first.Message)
	}
	if m := first.Message.Mentions; len(m) != 1 || m[0].Kind != "a2a" || m[0].ID != triage.String() || m[0].Name != "Triage" {
		t.Errorf("mentions = %+v", m)
	}
	if a := first.Thread.Agent; a == nil || a.Kind != "a2a" || a.ID == nil || *a.ID != triage.String() || a.State != "following" {
		t.Errorf("agent = %+v", a)
	}
	if got := w.text(t, `SELECT concat_ws('|', assignee_kind(a.kind), a.id::text, run_prompt(r.input, r.message_id)) FROM runs r JOIN agents a ON a.id = r.agent_id WHERE r.id = $1`, first.Message.Run.ID); got != "a2a|"+triage.String()+"|look" {
		t.Errorf("run = %q", got)
	}

	plain := w.reply(t, "ed", first.Thread.ID, `{"body":"and since when?"}`)
	if plain.Message.Run == nil || plain.Message.Run.AssignedKind != "a2a" {
		t.Errorf("a plain reply did not ask the thread's A2A agent: %+v", plain.Message)
	}

	gate.active.Store(false)
	paused := w.reply(t, "ed", first.Thread.ID, `{"body":"still there?"}`)
	if paused.Message.Run != nil || paused.Message.RunRefusal == nil || paused.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("a paused agent was asked: %+v", paused.Message)
	}

	gate.may.Store(false)
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+first.Thread.ID+"/messages", `{"body":"`+token+` again"}`),
		http.StatusUnprocessableEntity, "invalid_mention", "")
}

func TestAnAgentTokenReadsAnyAgentRowAsItsOwnKindOrRefusesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	pager := w.runner(t, "pager")
	w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Pager](service_account:`+pager.String()+`) look"}`)
	row := w.uuid(t, `SELECT id FROM agents WHERE service_account_id = $1`, pager)
	saved := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', 'Saved', 'user', $1, '', 1, 'custom') RETURNING id`, id(t, ed.ID))

	viaRow := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Whatever](agent:`+row.String()+`) look"}`)
	if viaRow.Message.Run == nil || viaRow.Message.Run.AssignedKind != "service_account" || viaRow.Message.Mentions[0].Kind != "service_account" || viaRow.Message.Mentions[0].Name != "pager" {
		t.Errorf("a service account's row = %+v", viaRow.Message)
	}
	twice := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Pager](service_account:`+pager.String()+`) @[Pager](agent:`+row.String()+`) look"}`)
	if twice.Message.Run == nil || twice.Message.Run.AssignedKind != "service_account" || len(twice.Message.Mentions) != 1 {
		t.Fatalf("the same agent by its token and by its row = %+v", twice.Message)
	}
	if got := w.text(t, `SELECT run_prompt(input, message_id) FROM runs WHERE id = $1`, twice.Message.Run.ID); got != "look" {
		t.Errorf("prompt = %q", got)
	}
	viaCustom := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Whatever](agent:`+saved.String()+`) look"}`)
	if m := viaCustom.Message.Mentions; len(m) != 1 || m[0].Kind != "custom" || m[0].ID != saved.String() || m[0].Name != "Saved" {
		t.Errorf("a custom agent's row = %+v", m)
	}
	if viaCustom.Message.Run != nil || viaCustom.Message.RunRefusal == nil || viaCustom.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("a custom agent's mention with the built-in agent off = %+v", viaCustom.Message)
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+board.String()+`","body":"@[Nope](agent:`+unknownID+`) look"}`),
		http.StatusUnprocessableEntity, "invalid_mention", "")
}

func TestAPlainReplyFromSomeoneWhoMayNotRunTheA2AAgentLeavesItTheThreadsAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	admin := w.user(t, "ada", auth.RoleAdmin)
	w.user(t, "bob", auth.RoleEditor)
	board := w.dashboard(t, admin, w.general, "Checkout")
	triage := w.a2aAgent(t, admin, "Triage")
	gate := &switchableA2A{}
	gate.may.Store(true)
	gate.active.Store(true)
	gate.only.Store(admin.ID)
	w.svc.A2AAgentsWith(gate)

	first := w.open(t, "ada", `{"target":"dashboard:`+board.String()+`","body":"@[Triage](agent:`+triage.String()+`) look"}`)
	if first.Message.Run == nil {
		t.Fatalf("first = %+v", first.Message)
	}

	bobs := w.reply(t, "bob", first.Thread.ID, `{"body":"and the latency?"}`)
	if bobs.Message.Run != nil || bobs.Message.RunRefusal == nil || bobs.Message.RunRefusal.Code != "agent_not_yours" {
		t.Errorf("bob's reply = %+v", bobs.Message)
	}
	if a := bobs.Thread.Agent; a == nil || a.Kind != "a2a" || a.ID == nil || *a.ID != triage.String() {
		t.Errorf("bob's reply changed the thread's agent: %+v", a)
	}
	if got := w.text(t, `SELECT coalesce(agent_id::text, '') FROM messages WHERE id = $1`, first.Thread.ID); got != triage.String() {
		t.Errorf("the thread root's agent = %q", got)
	}

	again := w.reply(t, "ada", first.Thread.ID, `{"body":"and now?"}`)
	if again.Message.Run == nil || again.Message.Run.AssignedKind != "a2a" {
		t.Errorf("ada's next reply = %+v", again.Message)
	}

	w.exec(t, `DELETE FROM agents WHERE id = $1`, triage)
	gone := w.reply(t, "ada", first.Thread.ID, `{"body":"still there?"}`)
	if gone.Message.Run != nil || gone.Message.RunRefusal == nil || gone.Message.RunRefusal.Code != "agent_unavailable" || gone.Thread.Agent != nil {
		t.Errorf("after the delete = %+v %+v", gone.Thread, gone.Message)
	}
}

func TestAPostInASharedChatRecordsAndAsksAnA2AAgentByItsRow(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	admin := w.user(t, "ada", auth.RoleAdmin)
	board := w.dashboard(t, admin, w.general, "Checkout")
	triage := w.a2aAgent(t, admin, "Triage")
	gate := &switchableA2A{}
	gate.may.Store(true)
	gate.active.Store(true)
	w.svc.A2AAgentsWith(gate)
	first := w.open(t, "ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	chat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root).String()

	rec := w.api.do(t, "ada", http.MethodPost, "/api/v1/chats/"+chat+"/messages", `{"body":"@[Triage](agent:`+triage.String()+`) look","thread_id":"`+root.String()+`"}`)
	wantStatus(t, rec, http.StatusCreated)
	posted := decode[postedBody](t, rec)
	if posted.Run == nil || posted.RunRefusal != nil {
		t.Fatalf("posted = %+v", posted)
	}
	if got := w.text(t, `SELECT assignee_kind(a.kind) FROM runs r JOIN agents a ON a.id = r.agent_id WHERE r.id = $1`, posted.Run.ID); got != "a2a" {
		t.Errorf("assigned kind = %q", got)
	}
	if got := w.text(t, `SELECT string_agg(m ->> 'id', ',') FROM messages x, jsonb_array_elements(x.refs -> 'mentions') m WHERE x.id = $1`, posted.MessageID); got != triage.String() {
		t.Errorf("recorded mentions = %q", got)
	}
}

func TestAnA2AAgentAnswersAnObservationsPageDiscussionAsItsResponderAndRefusesWhoMayNotRunIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	admin := w.user(t, "ada", auth.RoleAdmin)
	w.user(t, "bob", auth.RoleEditor)
	o, err := w.obs.Create(ctxAs(t, admin), admin, observations.CreateInput{FolderID: w.general, Title: "Outage", Blocks: []observations.BlockInput{
		{Kind: observations.KindText, Body: json.RawMessage(`{"markdown":"checkout failed"}`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	triage := w.a2aAgent(t, admin, "Triage")
	gate := &switchableA2A{}
	gate.may.Store(true)
	gate.active.Store(true)
	gate.only.Store(admin.ID)
	w.svc.A2AAgentsWith(gate)
	responder := func() string {
		return w.text(t, `SELECT coalesce(m.agent_id::text, '-') FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.observation_id = $1 AND c.visibility = 'shared' AND m.kind = 'page'`, o.ID)
	}

	page := w.reply(t, "ada", w.pageRoot(t, admin, id(t, o.ID)), `{"body":"@[Triage](agent:`+triage.String()+`) what broke?"}`)
	if page.Message.Run == nil || page.Message.Run.AssignedKind != "a2a" || page.Message.RunRefusal != nil {
		t.Fatalf("page = %+v", page.Message)
	}
	if a := page.Thread.Agent; a == nil || a.Kind != "a2a" || a.ID == nil || *a.ID != triage.String() {
		t.Errorf("page thread agent = %+v", a)
	}
	if got := responder(); got != triage.String() {
		t.Errorf("responder = %s, want the A2A agent %s", got, triage)
	}

	bobs := w.reply(t, "bob", page.Thread.ID, `{"body":"and the latency?"}`)
	if bobs.Message.Run != nil || bobs.Message.RunRefusal == nil || bobs.Message.RunRefusal.Code != "agent_not_yours" {
		t.Errorf("bob's reply = %+v", bobs.Message)
	}
	if got := responder(); got != triage.String() {
		t.Errorf("responder after bob's reply = %s", got)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("runs = %d, want only the one ada asked for", n)
	}

	again := w.reply(t, "ada", page.Thread.ID, `{"body":"and now?"}`)
	if again.Message.Run == nil || again.Message.Run.AssignedKind != "a2a" {
		t.Errorf("ada's next reply = %+v", again.Message)
	}

	w.exec(t, `DELETE FROM agents WHERE id = $1`, triage)
	if got := w.text(t, `SELECT refs -> 'agent' ->> 'id' FROM messages WHERE id = $1 AND kind = 'page'`, page.Thread.ID); got != triage.String() {
		t.Errorf("the page root's agent after the delete = %q", got)
	}
	gone := w.reply(t, "ada", page.Thread.ID, `{"body":"still there?"}`)
	if gone.Message.Run != nil || gone.Message.RunRefusal == nil || gone.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("after the delete = %+v %+v", gone.Thread, gone.Message)
	}
}
