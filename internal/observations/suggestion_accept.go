package observations

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/placement"
)

const auditSuggestionAccepted audit.Action = "observation.change_accept"

type AcceptedSuggestion struct {
	Suggestion Suggestion
	Block      *Block
}

func (s *Service) AcceptSuggestion(ctx context.Context, by auth.Principal, id pgtype.UUID) (AcceptedSuggestion, error) {
	var accepted AcceptedSuggestion
	sight := s.access.Sight(by)
	decided, err := s.decide(ctx, by, id, SuggestionAccept, func(q *dbsqlc.Queries, parent dbsqlc.Observation, suggested dbsqlc.ObservationSuggestion, abilities folders.Abilities, who actor.Actor) (dbsqlc.ObservationSuggestion, error) {
		current, err := currentBlock(ctx, q, suggested.BlockID)
		if errors.Is(err, ErrNotFound) {
			err = ErrSuggestionOutOfDate
		}
		if err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
		w := &pageWriter{service: s, q: q, sight: sight, parent: parent, abilities: abilities, who: who}
		block, version, err := w.applySuggestion(ctx, current, suggested)
		if err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
		if SuggestedAction(suggested.Action) == SuggestReplace {
			accepted.Block = new(blockOf(block, abilities, who))
		}
		row, err := recordDecision(ctx, q, suggested, SuggestionAccepted, pgtype.Int4{Int32: version, Valid: true}, who)
		if err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
		return row, w.recordAccepted(ctx, block, row)
	})
	if err != nil {
		return AcceptedSuggestion{}, err
	}
	accepted.Suggestion = decided
	if accepted.Block != nil {
		*accepted.Block, err = s.resolved(ctx, sight, *accepted.Block)
	}
	return accepted, err
}

func (w *pageWriter) applySuggestion(ctx context.Context, current dbsqlc.ObservationBlock, suggested dbsqlc.ObservationSuggestion) (dbsqlc.ObservationBlock, int32, error) {
	base := int(suggested.BaseVersion)
	if SuggestedAction(suggested.Action) == SuggestRemove {
		return current, current.Version + 1, dropRow(ctx, w.q, w.sight, current, current.Position, BlockRemove, &base, w.abilities, w.who)
	}
	if err := placement.RunWrite(ctx, w.q, w.who, w.parent.FolderID); err != nil {
		return dbsqlc.ObservationBlock{}, 0, err
	}
	if err := placement.Answer(ctx, w.q, suggested.RunID, w.parent.FolderID); err != nil {
		return dbsqlc.ObservationBlock{}, 0, err
	}
	block, err := w.service.changeRow(ctx, w.q, w.sight, w.parent, current, BlockChange{Version: base, Body: suggested.Body}, w.abilities, w.who, suggested.AgentText, addVersion)
	return block, block.Version, err
}

func (w *pageWriter) recordAccepted(ctx context.Context, block dbsqlc.ObservationBlock, accepted dbsqlc.ObservationSuggestion) error {
	if err := w.service.contentChanged(ctx, w.q, w.parent, block); err != nil {
		return err
	}
	data, err := blockEvent(ctx, w.q, w.parent, block)
	if err != nil {
		return err
	}
	event := activity.TypeObservationBlockUpdated
	if SuggestedAction(accepted.Action) == SuggestRemove {
		event = activity.TypeObservationBlockRemoved
	}
	_, err = activity.Append(ctx, w.q, activity.Entry{
		Type:        event,
		TargetID:    w.parent.ID,
		Owner:       activity.OnObservation(w.parent.ID),
		Actor:       w.who,
		Data:        data,
		AuditAction: auditSuggestionAccepted,
		AuditOnly:   map[string]any{"suggestion_id": accepted.ID.String(), "action": accepted.Action},
	}, nil)
	return err
}
