package conversations_test

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func (w *world) wantPickedRun(t *testing.T, run string, agent pgtype.UUID, writer auth.Principal) {
	t.Helper()
	got := w.text(t, `SELECT concat_ws('|', r.agent_id::text, r.input ->> 'agent_id', r.input #>> '{scope,agent,id}', r.input #>> '{scope,agent,asked}', r.requested_by_id::text, assignee_kind(ag.kind), ra.kind, ra.id::text)
		FROM runs r LEFT JOIN agents ag ON ag.id = r.agent_id LEFT JOIN agents ra ON ra.id = coalesce((r.input ->> 'agent_id')::uuid, r.agent_id) WHERE r.id = $1`, id(t, run))
	if want := agent.String() + "|" + agent.String() + "|" + agent.String() + "|true|" + writer.ID + "|builtin|custom|" + agent.String(); got != want {
		t.Errorf("the picked run = %q, want %q", got, want)
	}
}

func (w *world) runsBilledTo(t *testing.T, agent pgtype.UUID) string {
	t.Helper()
	return w.text(t, `SELECT count(*)::text FROM runs WHERE agent_id = $1`, agent)
}

func (w *world) spendOfCustomAgent(t *testing.T, agent pgtype.UUID) dbsqlc.CustomAgentSpendSinceRow {
	t.Helper()
	since := pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true}
	rows, err := w.db.Queries().CustomAgentSpendSince(t.Context(), dbsqlc.CustomAgentSpendSinceParams{AgentIds: []pgtype.UUID{agent}, Since: since})
	if err != nil || len(rows) != 1 {
		t.Fatalf("spend of the custom agent = %v, %v", rows, err)
	}
	return rows[0]
}

func TestACustomAgentPickedForAMessageOrSetAsResponderAnswersAsTheWriterAndIsBilledToItself(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	first, err := w.queue.Start(ctxAs(t, ed), ed, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()
	named := func(posted deliveredBody) bool {
		return posted.delivery() == "run" && posted.Run != nil && posted.Agent != nil && posted.Agent.Kind == "custom" && posted.Agent.ID == saved.String() && posted.Agent.Name == "Watcher"
	}

	picked := w.postTo(t, "ed", chat, `{"body":"And payments?","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusCreated)
	if !named(picked) {
		t.Fatalf("a pick = %+v", picked)
	}
	w.wantPickedRun(t, picked.Run.ID, saved, ed)

	wantStatus(t, w.setResponder(t, "ed", chat, agentRefBody("custom", saved)), http.StatusOK)
	byResponder := w.postTo(t, "ed", chat, `{"body":"And carts?"}`, http.StatusCreated)
	if !named(byResponder) {
		t.Fatalf("by the chat's responder = %+v", byResponder)
	}
	w.wantPickedRun(t, byResponder.Run.ID, saved, ed)

	if billed := w.runsBilledTo(t, saved); billed != "2" {
		t.Errorf("%s runs are billed to the custom agent after two questions, want 2", billed)
	}
	w.exec(t, `UPDATE runs SET agent_id = $1::uuid, input = jsonb_build_object('scope', jsonb_build_object('agent', jsonb_build_object('id', $1::uuid::text, 'name', 'Watcher', 'tools', '[]'::jsonb, 'cost_cap_usd', 0.5))) WHERE id = $2`, saved, first.ID)
	if billed := w.runsBilledTo(t, saved); billed != "3" {
		t.Errorf("%s runs are billed to the custom agent after two questions and a scheduled run, want 3", billed)
	}
}

func TestAPickedCustomAgentNamesItselfOnItsAnswerInTheChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	first, err := w.queue.Start(ctxAs(t, ed), ed, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()
	picked := w.postTo(t, "ed", chat, `{"body":"And payments?","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusCreated)
	w.exec(t, `INSERT INTO messages (workspace_id, conversation_id, run_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, $2, 'message', 'user', $3, 'ed', 'It is the cache.')`,
		first.ChatID, id(t, picked.Run.ID), id(t, ed.ID))

	read := decode[chatMessagesBody](t, w.api.do(t, "ed", http.MethodGet, "/api/v1/chats/"+chat+"/messages", ""))
	var found bool
	for _, m := range read.Messages {
		if m.Body == "It is the cache." {
			found = true
			wantByline(t, "a chat message", bylineCase{kind: "custom", wantKind: "custom", wantName: "Watcher", wantLabel: "Watcher"}, m.Actor)
		}
	}
	if !found {
		t.Fatalf("no answer in %+v", read.Messages)
	}
}

func TestACustomAgentTheWriterMayNotRunOrThatIsNotActiveIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	bo := w.user(t, "bo", auth.RoleEditor)
	mine := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	first, err := w.queue.Start(ctxAs(t, ed), ed, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()
	pick := func(agent pgtype.UUID) string {
		return `{"body":"And payments?","agent":{"kind":"custom","id":"` + agent.String() + `"}}`
	}
	boChat := w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, w.chatAsk(t, bo, nil, nil)).String()

	wantCode(t, w, "bo", "/api/v1/chats/"+boChat+"/messages", pick(mine), http.StatusUnprocessableEntity, "invalid_responder")
	wantError(t, w.setResponder(t, "bo", boChat, agentRefBody("custom", mine)), http.StatusUnprocessableEntity, "invalid_responder", "")

	for _, state := range []string{"paused", "paused_budget", "paused_admin", "stopped_lost_access", "unreachable"} {
		w.exec(t, `UPDATE agents SET state = $2 WHERE id = $1`, mine, state)
		wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", pick(mine), http.StatusUnprocessableEntity, "invalid_responder")
		wantError(t, w.setResponder(t, "ed", chat, agentRefBody("custom", mine)), http.StatusUnprocessableEntity, "invalid_responder", "")
	}

	w.exec(t, `UPDATE agents SET state = 'active' WHERE id = $1`, mine)
	wantStatus(t, w.setResponder(t, "ed", chat, agentRefBody("custom", mine)), http.StatusOK)
	w.exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, mine)
	wantCode(t, w, "ed", "/api/v1/chats/"+chat+"/messages", `{"body":"hi"}`, http.StatusUnprocessableEntity, "responder_not_allowed")
	if n := w.count(t, `SELECT count(*) FROM runs WHERE input ->> 'agent_id' IS NOT NULL`); n != 0 {
		t.Errorf("%d runs were queued for a custom agent that may not answer", n)
	}
}

func TestAQuestionIsNotInTheCustomAgentsLastRunRunListOrWakeCostsButCountsInItsSpend(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	first, err := w.queue.Start(ctxAs(t, ed), ed, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	picked := w.postTo(t, "ed", first.ChatID.String(), `{"body":"And payments?","agent":{"kind":"custom","id":"`+saved.String()+`"}}`, http.StatusCreated)
	w.exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now(), usage = '{"cost_usd": 2, "model_calls": 1}'::jsonb WHERE id = $1`, id(t, picked.Run.ID))
	quiet := slog.New(slog.DiscardHandler)
	agents := agentsview.NewHandler(w.db.DB, agentsview.Observebase{Enabled: w.queue.BuiltIn, Default: func(context.Context) (string, string) { return "anthropic", "claude" }}, workspacesettings.New(w.db.DB, quiet, nil), quiet)
	listed := func() (lastRun bool) {
		t.Helper()
		got, err := agents.List(ctxAs(t, ed), ed, agentsview.Filter{Kind: "custom"}, httpapi.OffsetPage{Limit: 50})
		if err != nil || len(got.Agents) != 1 {
			t.Fatalf("list = %+v, %v", got, err)
		}
		return got.Agents[0].LastRun != nil
	}
	own := func() (runs, costs int) {
		t.Helper()
		listedRuns, err := w.db.Queries().ListCustomAgentRuns(t.Context(), dbsqlc.ListCustomAgentRunsParams{AgentID: saved, RowLimit: 10})
		if err != nil {
			t.Fatal(err)
		}
		paid, err := w.db.Queries().AgentRunCosts(t.Context(), saved)
		if err != nil {
			t.Fatal(err)
		}
		return len(listedRuns), len(paid)
	}

	if runs, costs := own(); listed() || runs != 0 || costs != 0 {
		t.Errorf("after a pick the custom agent has a last run %v, %d runs and %d costs, want none", listed(), runs, costs)
	}
	if spent := w.spendOfCustomAgent(t, saved).CostUsd; spent != 2 {
		t.Errorf("the custom agent's month holds %v, want the question's 2", spent)
	}
	w.exec(t, `UPDATE runs SET agent_id = $1::uuid, usage = '{"cost_usd": 1, "model_calls": 1}'::jsonb, input = jsonb_build_object('scope', jsonb_build_object('agent', jsonb_build_object('id', $1::uuid::text, 'name', 'Watcher', 'tools', '[]'::jsonb, 'cost_cap_usd', 0.5))) WHERE id = $2`, saved, first.ID)
	if runs, costs := own(); !listed() || runs != 1 || costs != 1 {
		t.Errorf("with a scheduled run the custom agent has a last run %v, %d runs and %d costs, want its own one", listed(), runs, costs)
	}
}
