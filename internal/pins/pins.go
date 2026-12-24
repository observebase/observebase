package pins

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

const (
	KindDashboard   = "dashboard"
	KindObservation = "observation"

	maxEvidenceIDRunes = 200
	maxListed          = 200
)

var (
	ErrNotFound       = errors.New("chat, run or evidence not found")
	ErrTargetNotFound = errors.New("no version or block you added there was found")
	ErrInvalid        = errors.New("invalid pin")
)

type Target struct {
	Kind    string
	ID      pgtype.UUID
	Version int32
	BlockID pgtype.UUID
	Title   string
}

type User struct {
	ID   string
	Name string
}

type Pin struct {
	ID         string
	RequestID  string
	EvidenceID string
	Target     Target
	PinnedBy   User
	PinnedAt   time.Time
}

type Input struct {
	ThreadID      pgtype.UUID
	RequestID     pgtype.UUID
	EvidenceID    string
	DashboardID   pgtype.UUID
	Version       int32
	ObservationID pgtype.UUID
	BlockID       pgtype.UUID
}

func (in Input) Target() (Target, error) {
	n := utf8.RuneCountInString(in.EvidenceID)
	switch {
	case !in.RequestID.Valid:
		return Target{}, fmt.Errorf("%w: request_id is required", ErrInvalid)
	case n < 1 || n > maxEvidenceIDRunes:
		return Target{}, fmt.Errorf("%w: evidence_id takes 1 to 200 characters", ErrInvalid)
	case in.DashboardID.Valid && in.ObservationID.Valid:
		return Target{}, fmt.Errorf("%w: name a dashboard or an observation, not both", ErrInvalid)
	case in.DashboardID.Valid:
		if in.Version < 1 || in.BlockID.Valid {
			return Target{}, fmt.Errorf("%w: a dashboard pin takes the version it was added as and no block_id", ErrInvalid)
		}
		return Target{Kind: KindDashboard, ID: in.DashboardID, Version: in.Version}, nil
	case in.ObservationID.Valid:
		if !in.BlockID.Valid || in.Version != 0 {
			return Target{}, fmt.Errorf("%w: an observation pin takes the block it was added as and no version", ErrInvalid)
		}
		return Target{Kind: KindObservation, ID: in.ObservationID, BlockID: in.BlockID}, nil
	}
	return Target{}, fmt.Errorf("%w: name a dashboard or an observation", ErrInvalid)
}

type Service struct {
	db     *db.DB
	access *folders.Access
}

func New(database *db.DB, access *folders.Access) *Service {
	return &Service{db: database, access: access}
}

func (s *Service) Pin(ctx context.Context, by auth.Principal, chatID pgtype.UUID, in Input) (Pin, error) {
	target, err := in.Target()
	if err != nil {
		return Pin{}, err
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil || by.Kind != auth.KindUser {
		return Pin{}, ErrNotFound
	}
	levels, err := s.access.Levels(ctx, by)
	switch {
	case errors.Is(err, folders.ErrForbidden):
		return Pin{}, ErrTargetNotFound
	case err != nil:
		return Pin{}, fmt.Errorf("pin folders: %w", err)
	}
	var pin Pin
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		ok, err := q.PinnableEvidence(ctx, dbsqlc.PinnableEvidenceParams{AgentRequestID: in.RequestID, ChatID: chatID, ThreadID: in.ThreadID, UserID: userID, EvidenceID: in.EvidenceID})
		if err != nil {
			return fmt.Errorf("pinnable evidence: %w", err)
		}
		if !ok {
			return ErrNotFound
		}
		if target.Title, err = targetTitle(ctx, q, target, userID, levels.Visible()); err != nil {
			return err
		}
		params := dbsqlc.InsertPlacementPinParams{RunID: in.RequestID, EvidenceID: in.EvidenceID, PlacedByID: userID, RefKind: target.Kind, RefID: target.ID}
		if target.Kind == KindDashboard {
			params.RefVersion = pgtype.Int4{Int32: target.Version, Valid: true}
		} else {
			params.BlockID = target.BlockID
		}
		row, err := q.InsertPlacementPin(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("insert pin: %w", err)
		}
		pin = Pin{
			ID: row.ID.String(), RequestID: in.RequestID.String(), EvidenceID: in.EvidenceID, Target: target,
			PinnedBy: User{ID: by.ID, Name: by.Name}, PinnedAt: row.PinnedAt.Time.UTC(),
		}
		return nil
	})
	return pin, err
}

func targetTitle(ctx context.Context, q *dbsqlc.Queries, target Target, userID pgtype.UUID, visible []pgtype.UUID) (string, error) {
	var title string
	var err error
	if target.Kind == KindDashboard {
		title, err = q.PinnableDashboardVersion(ctx, dbsqlc.PinnableDashboardVersionParams{DashboardID: target.ID, Version: target.Version, UserID: userID, Folders: visible})
	} else {
		title, err = q.PinnableObservationBlock(ctx, dbsqlc.PinnableObservationBlockParams{BlockID: target.BlockID, ObservationID: target.ID, UserID: userID, Folders: visible})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrTargetNotFound
	}
	if err != nil {
		return "", fmt.Errorf("pin target: %w", err)
	}
	return title, nil
}

func (s *Service) List(ctx context.Context, by auth.Principal, chatID, threadID pgtype.UUID) ([]Pin, error) {
	userID, err := db.ParseUUID(by.ID)
	if err != nil || by.Kind != auth.KindUser {
		return nil, ErrNotFound
	}
	q := s.db.Queries()
	readable, err := q.ChatReadableBy(ctx, dbsqlc.ChatReadableByParams{ChatID: chatID, ReadsAll: by.Superuser(), UserID: userID})
	if err != nil {
		return nil, fmt.Errorf("read chat: %w", err)
	}
	if !readable {
		return nil, ErrNotFound
	}
	levels, err := s.access.Levels(ctx, by)
	switch {
	case errors.Is(err, folders.ErrForbidden):
		return []Pin{}, nil
	case err != nil:
		return nil, fmt.Errorf("pin folders: %w", err)
	}
	rows, err := q.ListChatPins(ctx, dbsqlc.ListChatPinsParams{
		Folders: levels.Visible(), ChatID: chatID, ThreadID: threadID, UserID: userID, Editable: editable(levels), RowLimit: maxListed,
	})
	if err != nil {
		return nil, fmt.Errorf("list pins: %w", err)
	}
	out := make([]Pin, 0, len(rows))
	for _, r := range rows {
		out = append(out, pinOf(r))
	}
	return out, nil
}

func editable(levels folders.Levels) []pgtype.UUID {
	out := []pgtype.UUID{}
	for _, f := range levels.Folders() {
		if levels.Of(f.ID).Edit {
			out = append(out, f.ID)
		}
	}
	return out
}

func pinOf(r dbsqlc.ListChatPinsRow) Pin {
	target := Target{Kind: KindObservation, ID: r.ObservationID, BlockID: r.BlockID, Title: r.TargetTitle}
	if r.DashboardID.Valid {
		target = Target{Kind: KindDashboard, ID: r.DashboardID, Version: r.DashboardVersion.Int32, Title: r.TargetTitle}
	}
	return Pin{
		ID: r.ID.String(), RequestID: r.RunID.String(), EvidenceID: r.EvidenceID, Target: target,
		PinnedBy: User{ID: r.PinnedByID.String(), Name: r.PinnedByName}, PinnedAt: r.PinnedAt.Time.UTC(),
	}
}
