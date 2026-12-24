package revisions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type pickRules struct {
	refuse error
	asked  []AgentPick
}

func (p *pickRules) ChooseResponder(ctx context.Context, _ auth.Principal, pick AgentPick) (context.Context, ChosenAgent, error) {
	p.asked = append(p.asked, pick)
	if p.refuse != nil {
		return ctx, ChosenAgent{}, p.refuse
	}
	var id pgtype.UUID
	if err := id.Scan(pick.ID); err != nil {
		return ctx, ChosenAgent{}, err
	}
	return WithPickedAgent(ctx, id), ChosenAgent{Kind: pick.Kind, ID: id}, nil
}

func TestARetryOfAPickedRunAsksAgainWhetherTheAgentMayStillBeChosen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	var saved pgtype.UUID
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind)
		VALUES ('00000000-0000-0000-0000-000000000001', 'Watcher', 'user', $1, 'x', 1, 'custom') RETURNING id`, mustUUID(t, ada.ID)).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	prompt := "what is slow?"
	if _, err := w.svc.Start(WithPickedAgent(t.Context(), saved), ada, StartRequest{Prompt: &prompt}); err != nil {
		t.Fatal(err)
	}
	held := w.claim(builtin).Row
	if held.Input.AgentID != saved {
		t.Fatalf("the picked run's input names %v, want %v", held.Input.AgentID, saved)
	}
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureAgentFailed, Message: "the agent stopped"}); err != nil {
		t.Fatal(err)
	}

	if _, err := w.svc.Retry(t.Context(), held.ID, ada); !errors.Is(err, ErrAssigneeUnavailable) {
		t.Errorf("retry with no one to ask who may choose the agent = %v, want ErrAssigneeUnavailable", err)
	}
	refusing := &pickRules{refuse: &AgentRefusal{Code: "invalid_responder", Message: "not yours"}}
	w.svc.RespondersWith(refusing)
	_, err := w.svc.Retry(t.Context(), held.ID, ada)
	if reply, ok := ReplyFor(err); !ok || reply.Status != http.StatusUnprocessableEntity || reply.Code != "invalid_responder" {
		t.Errorf("retry of a run whose agent may no longer be chosen = %v, reply %+v", err, reply)
	}
	if want := (AgentPick{Kind: "custom", ID: saved.String()}); len(refusing.asked) != 1 || refusing.asked[0] != want {
		t.Errorf("asked %v, want %v", refusing.asked, want)
	}

	accepting := &pickRules{}
	w.svc.RespondersWith(accepting)
	next, err := w.svc.Retry(t.Context(), held.ID, ada)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.row(next.ID.String()).Input.AgentID; got != saved {
		t.Errorf("the retry names %v, want the picked agent %v", got, saved)
	}
}
