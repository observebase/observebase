package revisions

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/llm/catalogue"
)

type askedAgent struct{ scope AgentScope }

func (a *askedAgent) ChooseResponder(ctx context.Context, _ auth.Principal, pick AgentPick) (context.Context, ChosenAgent, error) {
	var id pgtype.UUID
	if err := id.Scan(pick.ID); err != nil {
		return ctx, ChosenAgent{}, err
	}
	return WithAgent(WithPickedAgent(ctx, id), a.scope), ChosenAgent{Kind: pick.Kind, ID: id}, nil
}

func TestTheDatasourcesOfAQuestionNeverReachOutsideTheAgentsList(t *testing.T) {
	t.Parallel()
	asked := &AgentScope{Asked: true, DatasourceUIDs: []string{"loki", "prom"}}
	for _, c := range []struct {
		name   string
		agent  *AgentScope
		chosen []string
		want   []string
	}{
		{"nothing chosen", asked, nil, []string{"loki", "prom"}},
		{"one of them chosen", asked, []string{"prom", "tempo"}, []string{"prom"}},
		{"only another one chosen", asked, []string{"tempo"}, []string{"loki", "prom"}},
		{"an agent with no list", &AgentScope{Asked: true}, []string{"tempo"}, []string{"tempo"}},
		{"no agent", nil, []string{"tempo"}, []string{"tempo"}},
	} {
		if got := c.agent.narrow(c.chosen); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAQuestionTakesTheAgentsModelAndEffortBeforeTheAskers(t *testing.T) {
	t.Parallel()
	model, effort, askedModel, askedEffort := "agent-model", "high", "asker-model", "low"
	for _, c := range []struct {
		name          string
		agent         AgentScope
		model, effort *string
	}{
		{"both set", AgentScope{Asked: true, Model: &model, Effort: &effort}, &model, &effort},
		{"only the model set", AgentScope{Asked: true, Model: &model}, &model, nil},
		{"only the effort set", AgentScope{Asked: true, Effort: &effort}, &askedModel, &effort},
		{"none set", AgentScope{Asked: true}, &askedModel, &askedEffort},
		{"the agent's own run", AgentScope{Model: &model}, &askedModel, &askedEffort},
	} {
		if gotModel, gotEffort := c.agent.choice(&askedModel, &askedEffort); gotModel != c.model || gotEffort != c.effort {
			t.Errorf("%s: wrong model or effort", c.name)
		}
	}
}

func TestAQuestionLimitedToADatasourceTheAgentDoesNotUseIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user("Ed", auth.RoleEditor)
	agent := AgentScope{ID: w.customAgent(ed, "Watcher"), Name: "Watcher", CostCapUSD: 1, Asked: true, DatasourceUIDs: []string{"loki"}}
	prompt := "what is slow?"
	_, err := w.svc.Start(WithAgent(t.Context(), agent), ed, StartRequest{Prompt: &prompt, DatasourceUIDs: &[]string{"tempo"}})
	var refusal *AgentRefusal
	if !errors.As(err, &refusal) || refusal.Code != CodeOutsideAgentScope {
		t.Errorf("start = %v, want a refusal", err)
	}
	if _, err := w.svc.WithAskedAgent(WithContext(t.Context(), []ContextRef{{Kind: ContextDatasource, ID: "tempo"}}), agent); !errors.As(err, &refusal) {
		t.Errorf("a mention with another datasource attached = %v, want a refusal", err)
	}
}

func TestARetriedQuestionTakesTheAgentsScopeOfNowAndTheChatKeepsNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.svc.catalogue = catalogue.New(catalogue.Input{Provider: "anthropic", Models: []string{"claude", "haiku"}, Efforts: []string{"low", "high"}, Effort: "low", QuestionEffort: "high"})
	ed := w.user("Ed", auth.RoleEditor)
	id, model := w.customAgent(ed, "Watcher"), "haiku"
	then := AgentScope{ID: id, Name: "Watcher", Tools: []string{"query_range"}, CostCapUSD: 2, Asked: true, DatasourceUIDs: []string{"loki", "prom"}}
	prompt, picked := "what is slow?", mustUUID(t, id)
	started, err := w.svc.Start(WithAgent(WithPickedAgent(t.Context(), picked), then), ed, StartRequest{Prompt: &prompt})
	if err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT coalesce(scope ? 'agent', false) FROM conversations WHERE id = $1`, started.ChatID).Scan(&kept); err != nil || kept {
		t.Errorf("the chat keeps the agent's scope: %v, %v", kept, err)
	}
	held := w.claim(builtin).Row
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureAgentFailed, Message: "the agent stopped"}); err != nil {
		t.Fatal(err)
	}

	now := then
	now.DatasourceUIDs, now.Tools, now.CostCapUSD, now.Model = []string{"loki"}, []string{"list_dashboards"}, 0.5, &model
	w.svc.RespondersWith(&askedAgent{scope: now})
	next, err := w.svc.Retry(t.Context(), held.ID, ed)
	if err != nil {
		t.Fatal(err)
	}
	row := w.row(next.ID.String())
	got := RequestOf(row)
	if agent := got.CustomAgent; agent == nil || !agent.Asked || agent.CostCapUSD != 0.5 || !slices.Equal(agent.Tools, now.Tools) || !slices.Equal(got.DatasourceUIDs, []string{"loki"}) || row.Model.String != model {
		t.Errorf("the retry runs with %+v, datasources %v, model %s; want the agent's scope of now", got.CustomAgent, got.DatasourceUIDs, row.Model.String)
	}
}

func TestARetryOfAQuestionFromBeforeItCarriedAScopeGetsTheAgentsScope(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ed := w.user("Ed", auth.RoleEditor)
	id := w.customAgent(ed, "Watcher")
	prompt := "what is slow?"
	if _, err := w.svc.Start(WithPickedAgent(t.Context(), mustUUID(t, id)), ed, StartRequest{Prompt: &prompt}); err != nil {
		t.Fatal(err)
	}
	held := w.claim(builtin).Row
	if RequestOf(held).CustomAgent != nil {
		t.Fatal("the first run already carries a scope")
	}
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureAgentFailed, Message: "the agent stopped"}); err != nil {
		t.Fatal(err)
	}
	w.svc.RespondersWith(&askedAgent{scope: AgentScope{ID: id, Name: "Watcher", Tools: []string{"query_range"}, CostCapUSD: 1, Asked: true, DatasourceUIDs: []string{"loki"}}})
	next, err := w.svc.Retry(t.Context(), held.ID, ed)
	if err != nil {
		t.Fatal(err)
	}
	row := w.row(next.ID.String())
	if got := RequestOf(row); got.CustomAgent == nil || !got.CustomAgent.Asked || !slices.Equal(got.DatasourceUIDs, []string{"loki"}) || row.AgentID != mustUUID(t, id) {
		t.Errorf("the retry runs with %+v and datasources %v, want the agent's scope", got.CustomAgent, got.DatasourceUIDs)
	}
}

func TestARetryOfAnAgentsOwnRunStaysItsOwnRun(t *testing.T) {
	t.Parallel()
	fake := &observationsFake{open: func(in RunObservationOpen) (pgtype.UUID, error) { return in.ObservationID, nil }}
	w := newWorld(t, WithObservations(fake))
	ed := w.user("Ed", auth.RoleEditor)
	id := w.customAgent(ed, "Watcher")
	w.svc.RespondersWith(&askedAgent{scope: AgentScope{ID: id, Asked: true}})
	w.startAgentRun(ed, w.observation(pgtype.UUID{}, ed), AgentScope{ID: id, Name: "Watcher", Tools: []string{"query_range"}, CostCapUSD: 2, TriggerID: "0190a5c0-0000-7000-8000-000000000001"})
	held := w.claim(builtin).Row
	if _, err := w.svc.End(t.Context(), held, Ending{Failure: FailureAgentFailed, Message: "the agent stopped"}); err != nil {
		t.Fatal(err)
	}
	next, err := w.svc.Retry(t.Context(), held.ID, ed)
	if err != nil {
		t.Fatal(err)
	}
	if got := RequestOf(w.row(next.ID.String())).CustomAgent; got == nil || got.Asked || got.CostCapUSD != 2 || got.TriggerID == "" {
		t.Errorf("the retry runs with %+v, want the scheduled run's own scope", got)
	}
}
