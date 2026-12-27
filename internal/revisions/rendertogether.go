package revisions

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/runresults"
)

type renderReads struct {
	caller       auth.Principal
	states       map[pgtype.UUID]buildState
	events       map[pgtype.UUID][]Event
	starts       *startChecks
	questions    map[pgtype.UUID]Asked
	results      map[pgtype.UUID][]json.RawMessage
	findings     map[pgtype.UUID]json.RawMessage
	agents       map[pgtype.UUID]bool
	observations *observationChecks
}

func (r *RunDesk) readTogether(ctx context.Context, rows []Run, caller auth.Principal) (*renderReads, error) {
	ids := make([]pgtype.UUID, len(rows))
	var succeeded, mayHaveFindings, agents []pgtype.UUID
	for i, row := range rows {
		ids[i] = row.ID
		if State(row.State) == StateSucceeded {
			succeeded = append(succeeded, row.ID)
		}
		if mayHaveFinding(row) {
			mayHaveFindings = append(mayHaveFindings, row.ID)
		}
		if row.AgentID.Valid {
			agents = append(agents, row.AgentID)
		}
	}
	out := &renderReads{caller: caller, starts: r.service.newStartChecks(caller), observations: r.newObservationChecks(caller)}
	var err error
	if out.states, err = r.service.buildStates(ctx, ids); err != nil {
		return nil, err
	}
	if out.events, err = eventsOfRuns(ctx, r.service.db.Queries(), ids); err != nil {
		return nil, err
	}
	if out.questions, err = r.service.latestQuestions(ctx, ids); err != nil {
		return nil, err
	}
	if out.results, err = r.service.resultsOf(ctx, succeeded); err != nil {
		return nil, err
	}
	if out.agents, err = r.service.livingAgents(ctx, agents); err != nil {
		return nil, err
	}
	if r.opts.Findings != nil && len(mayHaveFindings) > 0 {
		out.findings, err = r.opts.Findings(ctx, caller, mayHaveFindings)
	}
	return out, err
}

func (s *Service) latestQuestions(ctx context.Context, runs []pgtype.UUID) (map[pgtype.UUID]Asked, error) {
	asked, err := listAsked(ctx, s.db.Queries(), runs, nil)
	if err != nil {
		return nil, err
	}
	latest := make(map[pgtype.UUID]Asked, len(asked))
	for _, a := range asked {
		latest[a.RunID] = a
	}
	return latest, nil
}

func (s *Service) resultsOf(ctx context.Context, runs []pgtype.UUID) (map[pgtype.UUID][]json.RawMessage, error) {
	if len(runs) == 0 {
		return nil, nil
	}
	rows, err := s.db.Queries().ListResultsOfRuns(ctx, runs)
	if err != nil {
		return nil, fmt.Errorf("list the result cards of runs: %w", err)
	}
	results := map[pgtype.UUID][]json.RawMessage{}
	for _, row := range rows {
		results[row.RunID] = append(results[row.RunID], row.Body)
	}
	return results, nil
}

func (s *Service) livingAgents(ctx context.Context, agents []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	if len(agents) == 0 {
		return nil, nil
	}
	ids, err := s.db.Queries().ListLivingAgents(ctx, agents)
	if err != nil {
		return nil, fmt.Errorf("read the agents runs were assigned to: %w", err)
	}
	living := make(map[pgtype.UUID]bool, len(ids))
	for _, id := range ids {
		living[id] = true
	}
	return living, nil
}

func (t *renderReads) deletedAgent(row Run) *deletedAgentJSON {
	if !row.AgentID.Valid || t.agents[row.AgentID] {
		return nil
	}
	return &deletedAgentJSON{Name: row.AgentName}
}

func (t *renderReads) resultCards(row Run, view runView) []json.RawMessage {
	if view == viewRedacted || State(row.State) != StateSucceeded {
		return nil
	}
	cards := t.results[row.ID]
	if row.RunKind != KindSearch {
		return cards[:min(len(cards), runresults.MaxCitedPerRun)]
	}
	return cards
}

func (t *renderReads) question(row Run, view runView) *QuestionView {
	asked, found := t.questions[row.ID]
	if view == viewRedacted || !found {
		return nil
	}
	return asked.View(t.caller)
}

type observationChecks struct {
	visible func(ctx context.Context, by auth.Principal, id pgtype.UUID) (bool, error)
	caller  auth.Principal
	seen    map[pgtype.UUID]bool
}

func (r *RunDesk) newObservationChecks(caller auth.Principal) *observationChecks {
	return &observationChecks{visible: r.opts.ObservationVisible, caller: caller, seen: map[pgtype.UUID]bool{}}
}

func (c *observationChecks) shown(ctx context.Context, named *string, id pgtype.UUID) (*string, error) {
	if named == nil || c.visible == nil {
		return named, nil
	}
	visible, checked := c.seen[id]
	if !checked {
		var err error
		if visible, err = c.visible(ctx, c.caller, id); err != nil {
			return nil, fmt.Errorf("check the observation a run names: %w", err)
		}
		c.seen[id] = visible
	}
	if !visible {
		return nil, nil
	}
	return named, nil
}
