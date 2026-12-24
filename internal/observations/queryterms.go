package observations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/queryterms"
	"github.com/observebase/observebase/internal/termsindex"
	"github.com/observebase/observebase/pkg/spec"
)

const observationTermsVersion = 0

func (s *Service) createObservation(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.CreateObservationParams) (dbsqlc.Observation, error) {
	row, err := q.CreateObservation(ctx, params)
	if err != nil {
		return dbsqlc.Observation{}, err
	}
	if err := termsindex.Write(ctx, q, termsindex.Subject{Observation: row.ID}, observationTermsVersion, queryterms.Terms{}); err != nil {
		return dbsqlc.Observation{}, err
	}
	return row, nil
}

func (s *Service) reindex(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, changed dbsqlc.ObservationBlock) error {
	if k := Kind(changed.Kind); k != KindPanel && k != KindRun && (k != KindText || !changed.RunID.Valid) {
		return nil
	}
	return s.reindexTerms(ctx, q, parent)
}

func (s *Service) reindexTerms(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation) error {
	rows, err := q.BlocksOfObservation(ctx, parent.ID)
	if err != nil {
		return fmt.Errorf("list observation blocks: %w", err)
	}
	var panels []spec.Panel
	var variables []spec.Variable
	unparsed := 0
	for _, row := range rows {
		if Kind(row.Kind) != KindPanel || BlockState(row.State) != BlockLive {
			continue
		}
		wrapped, _, _, err := wrapBlock(parent, row)
		if err != nil {
			unparsed++
			continue
		}
		panels = append(panels, wrapped.Panels...)
		variables = append(variables, wrapped.Variables...)
	}
	held, err := q.HeldAnswerEvidence(ctx, parent.ID)
	if err != nil {
		return fmt.Errorf("list answers held in run blocks: %w", err)
	}
	for _, raw := range held {
		var evidence []spec.Panel
		if err := json.Unmarshal(raw, &evidence); err != nil {
			unparsed++
			continue
		}
		panels = append(panels, evidence...)
	}
	terms := queryterms.OfPanels(panels, variables, s.guard.DatasourceTypes(ctx))
	terms.Unparsed += unparsed
	return termsindex.Write(ctx, q, termsindex.Subject{Observation: parent.ID}, observationTermsVersion, terms)
}
