package conversations_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/revisions"
)

type watchedAgents struct {
	conversations.CustomAgents
	before func()
}

func (a watchedAgents) AskRunScope(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.AgentScope, error) {
	a.before()
	return a.CustomAgents.AskRunScope(ctx, by, id)
}

type watchedChoices struct {
	conversations.AgentChoices
	before func()
}

func (c watchedChoices) MayChoose(ctx context.Context, caller auth.Principal, subject *agentsview.Subject, purpose agentsview.Purpose, agent pgtype.UUID) (bool, error) {
	c.before()
	return c.AgentChoices.MayChoose(ctx, caller, subject, purpose, agent)
}

func TestTheAccessForACustomAgentsRunIsReadBeforeTheMessageLocksItsPage(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	saved := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	reads := 0
	wantUnlocked := func() {
		reads++
		if _, err := w.db.SQLDB(t).ExecContext(t.Context(), `SELECT 1 FROM dashboards WHERE id = $1 FOR UPDATE NOWAIT`, board); err != nil {
			t.Errorf("the agent's access is read while the message holds its page: %v", err)
		}
	}
	w.svc.CustomAgentsWith(watchedAgents{w.custom, wantUnlocked})
	w.svc.AgentChoicesWith(watchedChoices{w.choices, wantUnlocked})

	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"`+savedToken("Watcher", saved)+` why is it slow?"}`)
	next := w.reply(t, "ed", first.Thread.ID, `{"body":"and since when?"}`)

	if first.Message.Run == nil || next.Message.Run == nil || reads == 0 {
		t.Errorf("runs = %+v and %+v after %d reads, want one for each question", first.Message.Run, next.Message.Run, reads)
	}
}

func TestAQuestionWhoseThreadGetsAnotherAgentMeanwhileIsSavedWithoutARun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	watcher := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Watcher"})
	keeper := w.agentOfKind(t, ed, bylineCase{kind: "custom", agent: "Keeper"})
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"`+savedToken("Watcher", watcher)+` why is it slow?"}`)
	moved := false
	w.svc.CustomAgentsWith(watchedAgents{w.custom, func() {
		if !moved {
			moved = true
			w.reply(t, "ed", first.Thread.ID, `{"body":"`+savedToken("Keeper", keeper)+` take over"}`)
		}
	}})

	got := w.reply(t, "ed", first.Thread.ID, `{"body":"and since when?"}`)

	if got.Message.Run != nil || got.Message.RunRefusal == nil || got.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("message = %+v, want it saved with a refusal", got.Message)
	}
}
