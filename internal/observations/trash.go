package observations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

const trashPurgeBatch = 200

func mayDelete(row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) bool {
	author := string(who.Kind) == row.CreatedByKind && who.ID == row.CreatedByID.String()
	return slices.Contains(allowedActions(State(row.State), abilities, author), ActionDelete)
}

func (s *Service) trashed(ctx context.Context, by auth.Principal, id pgtype.UUID, fn writeFunc) error {
	seen, err := s.store.db.Queries().TrashedObservation(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return fmt.Errorf("read trashed observation: %w", err)
	}
	_, abilities, err := s.locate(ctx, by, seen.FolderID)
	if err != nil {
		return err
	}
	return s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		locked, err := q.LockTrashedObservation(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("lock trashed observation: %w", err)
		case locked.FolderID != seen.FolderID:
			return ErrNotFound
		}
		return fn(q, locked, abilities, actor.In(ctx, by, ""))
	})
}

func (s *Service) Undelete(ctx context.Context, by auth.Principal, id pgtype.UUID) (Observation, error) {
	err := s.trashed(ctx, by, id, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if !mayDelete(row, abilities, who) {
			return folders.ErrForbidden
		}
		if _, err := q.RestoreObservation(ctx, id); err != nil {
			return fmt.Errorf("restore observation: %w", err)
		}
		return appendEvent(ctx, q, activity.TypeObservationUndeleted, who, id, eventData{Title: row.Title})
	})
	if err != nil {
		return Observation{}, err
	}
	s.logger.InfoContext(ctx, "observation restored from the trash", slog.String("actor_id", by.ID), slog.String("observation_id", id.String()))
	return s.Get(ctx, by, id)
}

func (s *Service) Purge(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	err := s.trashed(ctx, by, id, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if !mayDelete(row, abilities, who) {
			return folders.ErrForbidden
		}
		return purgeObservation(ctx, q, id)
	})
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "observation deleted for good", slog.String("actor_id", by.ID), slog.String("observation_id", id.String()))
	return nil
}

func purgeObservation(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) error {
	if err := subject.Deleting(ctx, q, subject.Observation, id); err != nil {
		return err
	}
	if _, err := q.DeleteObservation(ctx, id); err != nil {
		return fmt.Errorf("delete observation: %w", err)
	}
	return nil
}

func (s *Service) trashedRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID, rcaID pgtype.UUID, fn func(q *dbsqlc.Queries, row dbsqlc.Observation, revision int32) error) error {
	return s.write(ctx, by, observationID, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, _ actor.Actor) error {
		if !mayWithdraw(abilities) {
			return folders.ErrForbidden
		}
		locked, err := q.LockTrashedRCA(ctx, rcaID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrRevisionNotFound
		case err != nil:
			return fmt.Errorf("lock trashed RCA revision: %w", err)
		case locked.ObservationID != observationID:
			return ErrRevisionNotFound
		}
		return fn(q, row, locked.Revision)
	})
}

func (s *Service) trashedRCAID(ctx context.Context, observationID pgtype.UUID, revision int) (pgtype.UUID, error) {
	if revision < 1 || revision > math.MaxInt32 {
		return pgtype.UUID{}, ErrRevisionNotFound
	}
	id, err := s.store.db.Queries().TrashedRCAByRevision(ctx, dbsqlc.TrashedRCAByRevisionParams{ObservationID: observationID, Revision: httpapi.Int32(revision)})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return pgtype.UUID{}, ErrRevisionNotFound
	case err != nil:
		return pgtype.UUID{}, fmt.Errorf("read trashed RCA revision: %w", err)
	}
	return id, nil
}

func (s *Service) UndeleteRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID, revision int) (RCA, error) {
	rcaID, err := s.trashedRCAID(ctx, observationID, revision)
	if err != nil {
		return RCA{}, err
	}
	err = s.trashedRCA(ctx, by, observationID, rcaID, func(q *dbsqlc.Queries, row dbsqlc.Observation, n int32) error {
		next, err := q.NextRCARevision(ctx, observationID)
		switch {
		case err != nil:
			return fmt.Errorf("count RCA revisions: %w", err)
		case next.Total >= MaxRCARevisions:
			return ErrRCALimit
		}
		if _, err := q.RestoreRCA(ctx, rcaID); err != nil {
			return fmt.Errorf("restore RCA revision: %w", err)
		}
		return appendEvent(ctx, q, activity.TypeObservationRCAUndeleted, actor.In(ctx, by, ""), observationID, publishedEventData{Title: row.Title, Revision: int(n)})
	})
	if err != nil {
		return RCA{}, err
	}
	s.logger.InfoContext(ctx, "observation revision restored from the trash",
		slog.String("actor_id", by.ID), slog.String("observation_id", observationID.String()), slog.Int("revision", revision))
	return s.GetRCA(ctx, by, observationID, revision)
}

func (s *Service) PurgeRCA(ctx context.Context, by auth.Principal, rcaID pgtype.UUID) error {
	found, err := s.store.db.Queries().TrashedRCA(ctx, rcaID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrRevisionNotFound
	case err != nil:
		return fmt.Errorf("read trashed RCA revision: %w", err)
	}
	err = s.trashedRCA(ctx, by, found.ObservationID, rcaID, func(q *dbsqlc.Queries, _ dbsqlc.Observation, _ int32) error {
		if _, err := q.DeleteRCA(ctx, rcaID); err != nil {
			return fmt.Errorf("delete RCA revision: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.logger.InfoContext(ctx, "observation revision deleted for good", slog.String("actor_id", by.ID), slog.String("rca_id", rcaID.String()))
	return nil
}

func (s *Service) PurgeTrash(ctx context.Context, cutoff time.Time) error {
	q := s.store.db.Queries()
	before := pgtype.Timestamptz{Time: cutoff, Valid: true}
	var failed error
	rcas, err := q.ExpiredTrashedRCAs(ctx, dbsqlc.ExpiredTrashedRCAsParams{Cutoff: before, RowLimit: trashPurgeBatch})
	if err != nil {
		return fmt.Errorf("list expired trashed RCA revisions: %w", err)
	}
	for _, id := range rcas {
		err := s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
			if _, err := q.LockTrashedRCA(ctx, id); err != nil {
				return err
			}
			_, err := q.DeleteRCA(ctx, id)
			return err
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			failed = errors.Join(failed, fmt.Errorf("purge RCA revision %s: %w", id, err))
		}
	}
	observations, err := q.ExpiredTrashedObservations(ctx, dbsqlc.ExpiredTrashedObservationsParams{Cutoff: before, RowLimit: trashPurgeBatch})
	if err != nil {
		return errors.Join(failed, fmt.Errorf("list expired trashed observations: %w", err))
	}
	for _, id := range observations {
		err := s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
			if _, err := q.LockTrashedObservation(ctx, id); err != nil {
				return err
			}
			return purgeObservation(ctx, q, id)
		})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			failed = errors.Join(failed, fmt.Errorf("purge observation %s: %w", id, err))
		}
	}
	return failed
}
