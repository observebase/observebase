package studio

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agentsview"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func (e *env) askedThroughTheResponderRule() {
	quiet := slog.New(slog.DiscardHandler)
	choices := agentsview.NewHandler(e.d.DB, agentsview.Observebase{Enabled: func(context.Context) bool { return true }, Default: func(context.Context) (string, string) { return "anthropic", "claude" }}, workspacesettings.New(e.d.DB, quiet, nil), quiet)
	e.service.MayAsk = func(ctx context.Context, by auth.Principal, agent pgtype.UUID) (bool, error) {
		return choices.MayChoose(ctx, by, nil, agentsview.PurposePrivateResponder, agent)
	}
}

func TestACustomAgentSaysWhoMayAskItByTheResponderRule(t *testing.T) {
	e := newEnv(t)
	e.askedThroughTheResponderRule()
	created := e.create("Ed", basic("Checkout"))
	id := e.id(created)

	if created.MayAsk == nil || !*created.MayAsk {
		t.Errorf("a created agent is not askable by its owner")
	}
	for _, who := range []string{"Ed", "Ada", "Eve", "Vic"} {
		got, err := e.service.Get(t.Context(), e.users[who], id)
		if err != nil {
			t.Fatal(err)
		}
		if got.MayAsk == nil || !*got.MayAsk || *JSONOf(got).MayAsk != true {
			t.Errorf("%s may not ask an active agent", who)
		}
	}

	paused, err := e.service.Pause(t.Context(), e.users["Ed"], id)
	if err != nil {
		t.Fatal(err)
	}
	if paused.MayAsk == nil || *paused.MayAsk {
		t.Errorf("a paused agent may be asked")
	}
	listed, err := e.service.List(t.Context(), e.users["Ed"], ListFilter{}, httpapi.PageRequest{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Agents) != 1 || listed.Agents[0].MayAsk != nil || JSONOf(listed.Agents[0]).MayAsk != nil {
		t.Errorf("a listed agent says whether it may be asked: %+v", listed.Agents)
	}
}

func TestACustomAgentIsNotAskableWhereNoRuleIsWired(t *testing.T) {
	e := newEnv(t)
	got := e.create("Ed", basic("Checkout"))
	if got.MayAsk == nil || *got.MayAsk || *JSONOf(got).MayAsk {
		t.Errorf("an agent with no responder rule may be asked")
	}
}
