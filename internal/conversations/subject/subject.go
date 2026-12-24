package subject

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type Kind string

const (
	Dashboard   Kind = "dashboard"
	Annotation  Kind = "annotation"
	Observation Kind = "observation"
	Proposal    Kind = "proposal"
)

type Mode int

const (
	Shared Mode = iota
	Run
	SkipLocked
)

var (
	ErrNotFound    = errors.New("the subject or conversation to lock is gone")
	ErrUnavailable = errors.New("the subject is locked by another transaction or gone")
)

type Place struct {
	Kind         Kind
	ID           pgtype.UUID
	Dashboard    pgtype.UUID
	Conversation pgtype.UUID
	Thread       pgtype.UUID
}

type Locked struct {
	Folder pgtype.UUID
	Thread dbsqlc.ThreadRootsRow
}

func Lock(ctx context.Context, q *dbsqlc.Queries, p Place, m Mode) (Locked, error) {
	var out Locked
	var err error
	if out.Folder, err = lockSubject(ctx, q, p, m); err != nil {
		return Locked{}, err
	}
	if p.Conversation.Valid {
		if _, err := q.LockConversation(ctx, p.Conversation); err != nil {
			return Locked{}, failure("conversation", err)
		}
	}
	if p.Thread.Valid {
		if out.Thread, err = lockThread(ctx, q, p); err != nil {
			return Locked{}, fmt.Errorf("lock the thread: %w", err)
		}
	}
	return out, nil
}

func lockThread(ctx context.Context, q *dbsqlc.Queries, p Place) (dbsqlc.ThreadRootsRow, error) {
	if _, err := q.LockThreadRootMessage(ctx, p.Thread); err != nil {
		return dbsqlc.ThreadRootsRow{}, err
	}
	return Thread(ctx, q, p.Thread)
}

func Thread(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (dbsqlc.ThreadRootsRow, error) {
	rows, err := q.ThreadRoots(ctx, []pgtype.UUID{id})
	if err != nil {
		return dbsqlc.ThreadRootsRow{}, err
	}
	if len(rows) == 0 {
		return dbsqlc.ThreadRootsRow{}, pgx.ErrNoRows
	}
	return rows[0], nil
}

func lockSubject(ctx context.Context, q *dbsqlc.Queries, p Place, m Mode) (pgtype.UUID, error) {
	if m == SkipLocked {
		return lockSkippingLocked(ctx, q, p)
	}
	if p.Dashboard.Valid {
		if _, err := q.LockDashboardKeyShare(ctx, p.Dashboard); err != nil {
			return pgtype.UUID{}, failure("dashboard", err)
		}
	}
	var err error
	switch p.Kind {
	case Dashboard:
		if !p.Dashboard.Valid {
			_, err = q.LockDashboardKeyShare(ctx, p.ID)
		}
	case Annotation:
		_, err = q.LockAnnotationKeyShare(ctx, p.ID)
	case Observation:
		if m == Run {
			_, err = q.LockObservation(ctx, p.ID)
		} else {
			_, err = q.LockObservationKeyShare(ctx, p.ID)
		}
	case Proposal:
		_, err = q.LockProposalKeyShare(ctx, p.ID)
	}
	return pgtype.UUID{}, failure("subject", err)
}

func lockSkippingLocked(ctx context.Context, q *dbsqlc.Queries, p Place) (pgtype.UUID, error) {
	var folder pgtype.UUID
	var err error
	switch p.Kind {
	case Dashboard:
		folder, err = q.LockDashboardKeyShareSkipLocked(ctx, p.ID)
	case Observation:
		folder, err = q.LockObservationKeyShareSkipLocked(ctx, p.ID)
	default:
		return pgtype.UUID{}, ErrUnavailable
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrUnavailable
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("lock the subject: %w", err)
	}
	return folder, nil
}

func failure(what string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("%w: %s", ErrNotFound, what)
	}
	return fmt.Errorf("lock the %s: %w", what, err)
}
