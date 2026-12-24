package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/placement"
)

func (s *store) rca(ctx context.Context, observationID pgtype.UUID, revision int) (dbsqlc.ObservationRca, error) {
	if revision < 1 || revision > math.MaxInt32 {
		return dbsqlc.ObservationRca{}, ErrRevisionNotFound
	}
	row, err := s.db.Queries().RCAByRevision(ctx, dbsqlc.RCAByRevisionParams{ObservationID: observationID, Revision: httpapi.Int32(revision)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.ObservationRca{}, ErrRevisionNotFound
	case err != nil:
		return dbsqlc.ObservationRca{}, fmt.Errorf("get RCA: %w", err)
	}
	return row, nil
}

func (s *Service) insertRCA(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, live []dbsqlc.ObservationBlock, frozen frozenPage, who actor.Actor) (dbsqlc.ObservationRca, error) {
	current, err := q.BlocksOfObservation(ctx, parent.ID)
	if err != nil {
		return dbsqlc.ObservationRca{}, fmt.Errorf("list observation blocks: %w", err)
	}
	if !sameBlocks(publishable(current), live) {
		return dbsqlc.ObservationRca{}, ErrObservationChanged
	}
	next, err := q.NextRCARevision(ctx, parent.ID)
	if err != nil {
		return dbsqlc.ObservationRca{}, fmt.Errorf("next RCA revision: %w", err)
	}
	if next.Total >= MaxRCARevisions {
		return dbsqlc.ObservationRca{}, ErrRCALimit
	}
	cols, err := who.Columns()
	if err != nil {
		return dbsqlc.ObservationRca{}, err
	}
	refs, held, err := s.insertRCASnapshots(ctx, q, parent, live, frozen, cols)
	if err != nil {
		return dbsqlc.ObservationRca{}, err
	}
	blocks, err := rcaBlocks(live, refs, held)
	if err != nil {
		return dbsqlc.ObservationRca{}, err
	}
	content, err := json.Marshal(rcaContent{Blocks: blocks})
	if err != nil {
		return dbsqlc.ObservationRca{}, fmt.Errorf("encode RCA content: %w", err)
	}
	if err := s.refuseUnchanged(ctx, q, parent, live, next.Newest, content); err != nil {
		return dbsqlc.ObservationRca{}, err
	}
	row, err := q.InsertRCA(ctx, dbsqlc.InsertRCAParams{
		ObservationID:    parent.ID,
		Revision:         next.Revision,
		Title:            parent.Title,
		Summary:          publishedSummary(parent),
		ObservationState: parent.State,
		TimeFrom:         parent.TimeFrom,
		TimeTo:           parent.TimeTo,
		Content:          content,
		CreatedByKind:    cols.Kind,
		CreatedByID:      cols.ID,
		CreatedByName:    cols.Name,
		Origin:           cols.Origin,
		OriginClient:     cols.Client,
		RunID:            cols.RunID,
	})
	if err != nil {
		return dbsqlc.ObservationRca{}, fmt.Errorf("insert RCA: %w", err)
	}
	err = appendEvent(ctx, q, activity.TypeObservationPublished, who, parent.ID, publishedEventData{Title: parent.Title, Revision: int(row.Revision)})
	return row, err
}

func rcaOf(row dbsqlc.ObservationRca) (RCA, error) {
	var content rcaContent
	if err := json.Unmarshal(row.Content, &content); err != nil {
		return RCA{}, fmt.Errorf("decode RCA content: %w", err)
	}
	if content.Blocks == nil {
		content.Blocks = []RCABlock{}
	}
	return RCA{
		ID:            row.ID.String(),
		ObservationID: row.ObservationID.String(),
		Revision:      int(row.Revision),
		Title:         row.Title,
		Summary:       row.Summary.String,
		State:         State(row.ObservationState),
		From:          timePtr(row.TimeFrom),
		To:            timePtr(row.TimeTo),
		Blocks:        content.Blocks,
		Actor:         actorOf(row.CreatedByKind, row.CreatedByID, row.CreatedByName, row.Origin, row.OriginClient, row.RunID),
		CreatedAt:     row.CreatedAt.Time.UTC(),
	}, nil
}

func (s *Service) refuseUnchanged(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, live []dbsqlc.ObservationBlock, newest int32, content []byte) error {
	if newest < 1 || slices.ContainsFunc(live, func(b dbsqlc.ObservationBlock) bool { return Kind(b.Kind) == KindPanel }) {
		return nil
	}
	latest, err := q.RCAByRevision(ctx, dbsqlc.RCAByRevisionParams{ObservationID: parent.ID, Revision: newest})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("read the latest RCA revision: %w", err)
	}
	if latest.Title == parent.Title && latest.Summary == publishedSummary(parent) && latest.ObservationState == parent.State &&
		sameTime(latest.TimeFrom, parent.TimeFrom) && sameTime(latest.TimeTo, parent.TimeTo) && sameJSON(latest.Content, content) {
		return &RCAUnchangedError{Revision: int(latest.Revision)}
	}
	return nil
}

func sameTime(a, b pgtype.Timestamptz) bool {
	return a.Valid == b.Valid && a.Time.Equal(b.Time)
}

func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func publishedSummary(o dbsqlc.Observation) pgtype.Text {
	if State(o.State) != StateResolved {
		return pgtype.Text{}
	}
	return o.Summary
}

func (s *Service) insertRCASnapshots(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, live []dbsqlc.ObservationBlock, frozen frozenPage, cols actor.Columns) (map[pgtype.UUID]snapshotRef, map[pgtype.UUID]heldRefs, error) {
	refs := make(map[pgtype.UUID]snapshotRef, len(live))
	held := make(map[pgtype.UUID]heldRefs)
	for _, b := range live {
		switch Kind(b.Kind) {
		case KindPanel:
			ref, err := s.insertRCASnapshot(ctx, q, parent, frozen.panels[b.ID], cols)
			if err != nil {
				return nil, nil, err
			}
			refs[b.ID] = ref
		case KindSnapshot:
			existing, err := q.SnapshotByID(ctx, b.SnapshotID)
			if err != nil {
				return nil, nil, fmt.Errorf("read snapshot of block %s: %w", b.ID, err)
			}
			refs[b.ID] = snapshotRef{id: existing.ID, panel: existing.Panel}
		case KindRun:
			answer, ok := frozen.answers[b.ID]
			if !ok {
				continue
			}
			runID, _ := uncitedRun(b)
			if err := placement.Answer(ctx, q, runID, parent.FolderID); err != nil {
				return nil, nil, err
			}
			h := heldRefs{markdown: answer.markdown}
			for _, snap := range answer.panels {
				ref, err := s.insertRCASnapshot(ctx, q, parent, snap, cols)
				if err != nil {
					return nil, nil, err
				}
				h.snapshots = append(h.snapshots, ref)
			}
			held[b.ID] = h
		}
	}
	return refs, held, nil
}

func (s *Service) insertRCASnapshot(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, snap frozenSnapshot, cols actor.Columns) (snapshotRef, error) {
	if err := s.placeBlock(ctx, q, parent, KindSnapshot, nil, &snap); err != nil {
		return snapshotRef{}, err
	}
	inserted, err := q.InsertSnapshot(ctx, dbsqlc.InsertSnapshotParams{
		ObservationID:  parent.ID,
		Panel:          snap.panel,
		Query:          snap.query,
		Frames:         snap.frames,
		UserScoped:     snap.userScoped,
		DatasourceUids: snap.datasources,
		TimeFrom:       pgtype.Timestamptz{Time: snap.from, Valid: true},
		TimeTo:         pgtype.Timestamptz{Time: snap.to, Valid: true},
		CreatedByKind:  cols.Kind,
		CreatedByID:    cols.ID,
		CreatedByName:  cols.Name,
		Origin:         cols.Origin,
		OriginClient:   cols.Client,
		RunID:          cols.RunID,
	})
	if err != nil {
		return snapshotRef{}, fmt.Errorf("insert snapshot: %w", err)
	}
	return snapshotRef{id: inserted.ID, panel: inserted.Panel}, nil
}
