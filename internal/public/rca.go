package public

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const maxLinksPerObservation = 20

var (
	ErrRCAPersonalFolder = errors.New("an observation in My Dashboards cannot have a public link")
	ErrRCAAdminsOnly     = errors.New("an observation in a folder only Admins can read cannot have a public link; move it to a folder that is not Admins only first")
	ErrRCAUserScoped     = errors.New("a snapshot in this RCA shows data that depends on who is viewing, so it cannot be shared publicly")
	ErrTooManyRCALinks   = fmt.Errorf("an observation has at most %d public links; revoke one first", maxLinksPerObservation)
)

type RCAs interface {
	Access(ctx context.Context, by auth.Principal, id pgtype.UUID) (observations.Placement, error)
	GetRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID, revision int) (observations.RCA, error)
	RCASnapshotFrames(ctx context.Context, observationID pgtype.UUID, revision int, snapshotID pgtype.UUID) (json.RawMessage, error)
}

func WithRCAs(r RCAs) Option {
	return func(s *Service) { s.rcas = r }
}

type RCALink struct {
	ID           string
	Revision     int
	Prefix       string
	ExpiresAt    *time.Time
	CreatedBy    actor.Actor
	CreatedAt    time.Time
	LastViewedAt *time.Time
	Expired      bool
}

type CreateRCAInput struct {
	ExpiresAt *time.Time
}

type CreatedRCA struct {
	Link  RCALink
	Token string
	URL   string
}

type PublicRCA struct {
	Revision     int
	Title        string
	Summary      string
	State        string
	From, To     *time.Time
	Blocks       json.RawMessage
	PublishedBy  string
	CreatedAt    time.Time
	SupersededBy *int
}

type ResolvedRCA struct {
	LinkID        pgtype.UUID
	ObservationID pgtype.UUID
	Revision      int
	ExpiresAt     *time.Time
	row           dbsqlc.RCAPublicLinkByTokenHashRow
}

func (s *Service) manageRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID) error {
	_, err := s.managedRCA(ctx, by, observationID)
	return err
}

func (s *Service) managedRCA(ctx context.Context, by auth.Principal, observationID pgtype.UUID) (observations.Placement, error) {
	placement, err := s.rcas.Access(ctx, by, observationID)
	switch {
	case err != nil:
		return observations.Placement{}, err
	case placement.Personal:
		return observations.Placement{}, ErrRCAPersonalFolder
	case !placement.Abilities.Manage:
		return observations.Placement{}, forbidden.Need(folders.ErrForbidden, forbidden.NeedsAccess("manage", placement.Title))
	}
	return placement, nil
}

func rcaLinkOf(row dbsqlc.ListRCAPublicLinksRow, revision int, now time.Time) RCALink {
	return RCALink{
		ID:           row.ID.String(),
		Revision:     revision,
		Prefix:       row.DisplayPrefix,
		ExpiresAt:    timeOf(row.ExpiresAt),
		CreatedBy:    actor.Actor{Kind: auth.PrincipalKind(row.CreatedByKind), ID: row.CreatedByID.String(), Name: row.CreatedByName},
		CreatedAt:    row.CreatedAt.Time,
		LastViewedAt: timeOf(row.LastViewedAt),
		Expired:      expired(timeOf(row.ExpiresAt), now),
	}
}

func (s *Service) CreateRCALink(ctx context.Context, by auth.Principal, observationID pgtype.UUID, revision int, in CreateRCAInput) (CreatedRCA, error) {
	place, err := s.managedRCA(ctx, by, observationID)
	if err != nil {
		return CreatedRCA{}, err
	}
	if place.AdminsOnly {
		datasource, err := s.guard.ObservationDatasource(ctx, s.db.Queries(), observationID)
		if err != nil {
			return CreatedRCA{}, err
		}
		return CreatedRCA{}, refuseAdminsOnly(ErrRCAAdminsOnly, "observation", datasource)
	}
	rca, err := s.rcas.GetRCA(ctx, by, observationID, revision)
	if err != nil {
		return CreatedRCA{}, err
	}
	rcaID, err := db.ParseUUID(rca.ID)
	if err != nil {
		return CreatedRCA{}, err
	}
	q := s.db.Queries()
	scoped, err := q.RCAHasUserScopedSnapshot(ctx, rcaID)
	if err != nil {
		return CreatedRCA{}, err
	}
	if scoped {
		return CreatedRCA{}, ErrRCAUserScoped
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(s.now()) {
		return CreatedRCA{}, ErrInvalidExpiry
	}
	creatorID, err := db.ParseUUID(by.ID)
	if err != nil {
		return CreatedRCA{}, folders.ErrForbidden
	}
	token, hash, err := opaquetoken.New(opaquetoken.PublicLinkPrefix)
	if err != nil {
		return CreatedRCA{}, err
	}
	row, err := s.insertRCALink(ctx, by, observationID, dbsqlc.CreateRCAPublicLinkParams{
		RcaID:         rcaID,
		TokenHash:     hash,
		DisplayPrefix: displayPrefix(token),
		ExpiresAt:     timestamp(in.ExpiresAt),
		CreatedByKind: string(by.Kind),
		CreatedByID:   creatorID,
		CreatedByName: creatorName(by),
	})
	if db.IsForeignKeyViolation(err) {
		return CreatedRCA{}, observations.ErrRevisionNotFound
	}
	if err != nil {
		return CreatedRCA{}, err
	}
	link := rcaLinkOf(dbsqlc.ListRCAPublicLinksRow(row), revision, s.now())
	return CreatedRCA{Link: link, Token: token, URL: links.RCA(s.links.For(ctx), token)}, nil
}

func (s *Service) insertRCALink(ctx context.Context, by auth.Principal, observationID pgtype.UUID, params dbsqlc.CreateRCAPublicLinkParams) (dbsqlc.CreateRCAPublicLinkRow, error) {
	var row dbsqlc.CreateRCAPublicLinkRow
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockObservationForLinks(ctx, observationID); err != nil {
			return err
		}
		adminsOnly, err := q.ShareObservationFolderAdminsOnly(ctx, observationID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return observations.ErrNotFound
		case err != nil:
			return fmt.Errorf("lock folder: %w", err)
		case adminsOnly:
			datasource, err := s.guard.ObservationDatasource(ctx, q, observationID)
			if err != nil {
				return err
			}
			return refuseAdminsOnly(ErrRCAAdminsOnly, "observation", datasource)
		}
		count, err := q.CountObservationPublicLinks(ctx, observationID)
		if err != nil {
			return err
		}
		if count >= maxLinksPerObservation {
			return ErrTooManyRCALinks
		}
		if row, err = q.CreateRCAPublicLink(ctx, params); err != nil {
			return err
		}
		return recordLink(ctx, q, activity.TypePublicLinkCreated, by, row.ID)
	})
	return row, err
}

func (s *Service) ListRCALinks(ctx context.Context, by auth.Principal, observationID pgtype.UUID, revision int) ([]RCALink, error) {
	if err := s.manageRCA(ctx, by, observationID); err != nil {
		return nil, err
	}
	rca, err := s.rcas.GetRCA(ctx, by, observationID, revision)
	if err != nil {
		return nil, err
	}
	rcaID, err := db.ParseUUID(rca.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Queries().ListRCAPublicLinks(ctx, rcaID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := make([]RCALink, len(rows))
	for i, row := range rows {
		out[i] = rcaLinkOf(row, revision, now)
	}
	return out, nil
}

func (s *Service) UpdateRCALink(ctx context.Context, by auth.Principal, observationID, linkID pgtype.UUID, in UpdateInput) (RCALink, error) {
	if err := s.manageRCA(ctx, by, observationID); err != nil {
		return RCALink{}, err
	}
	expiresAt, err := s.checkExpiry(in.ExpiresAt)
	if err != nil {
		return RCALink{}, err
	}
	var row dbsqlc.UpdateRCAPublicLinkExpiryRow
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockObservationForLinks(ctx, observationID); err != nil {
			return err
		}
		before, err := q.GetRCAPublicLinkForUpdate(ctx, dbsqlc.GetRCAPublicLinkForUpdateParams{LinkID: linkID, ObservationID: observationID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		from := timeOf(before.ExpiresAt)
		if row, err = q.UpdateRCAPublicLinkExpiry(ctx, dbsqlc.UpdateRCAPublicLinkExpiryParams{LinkID: linkID, ObservationID: observationID, ExpiresAt: timestamp(expiresAt)}); err != nil || sameExpiry(from, expiresAt) {
			return err
		}
		return recordLinkUpdated(ctx, q, by, linkID, from)
	})
	if err != nil {
		return RCALink{}, err
	}
	return rcaLinkOf(dbsqlc.ListRCAPublicLinksRow{
		ID: row.ID, RcaID: row.RcaID, DisplayPrefix: row.DisplayPrefix, ExpiresAt: row.ExpiresAt, CreatedByKind: row.CreatedByKind,
		CreatedByID: row.CreatedByID, CreatedByName: row.CreatedByName, CreatedAt: row.CreatedAt, LastViewedAt: row.LastViewedAt,
	}, int(row.Revision), s.now()), nil
}

func (s *Service) DeleteRCALink(ctx context.Context, by auth.Principal, observationID, linkID pgtype.UUID) error {
	if err := s.manageRCA(ctx, by, observationID); err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := recordLink(ctx, q, activity.TypePublicLinkRevoked, by, linkID); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		n, err := q.DeleteRCAPublicLink(ctx, dbsqlc.DeleteRCAPublicLinkParams{LinkID: linkID, ObservationID: observationID})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Service) ResolveRCA(ctx context.Context, token string) (ResolvedRCA, error) {
	if !validTokenShape(token) {
		return ResolvedRCA{}, ErrNotFound
	}
	row, err := s.db.Queries().RCAPublicLinkByTokenHash(ctx, opaquetoken.Hash(token))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ResolvedRCA{}, ErrNotFound
	case err != nil:
		return ResolvedRCA{}, err
	case row.Personal, row.AdminsOnly, expired(timeOf(row.ExpiresAt), s.now()):
		return ResolvedRCA{}, ErrNotFound
	}
	return ResolvedRCA{LinkID: row.LinkID, ObservationID: row.ObservationID, Revision: int(row.Revision), ExpiresAt: timeOf(row.ExpiresAt), row: row}, nil
}

func (s *Service) ViewRCA(ctx context.Context, token string) (PublicRCA, error) {
	r, err := s.ResolveRCA(ctx, token)
	if err != nil {
		return PublicRCA{}, err
	}
	var content struct {
		Blocks json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(r.row.Content, &content); err != nil {
		return PublicRCA{}, fmt.Errorf("decode RCA content: %w", err)
	}
	if len(content.Blocks) == 0 {
		content.Blocks = json.RawMessage("[]")
	}
	if err := s.db.Queries().TouchPublicLink(ctx, r.LinkID); err != nil {
		s.logger.WarnContext(ctx, "record a public link view", logattrs.Failure("internal", err, slog.String("public_link_id", r.LinkID.String()))...)
	}
	next, err := s.db.Queries().NextRCARevision(ctx, r.ObservationID)
	if err != nil {
		return PublicRCA{}, fmt.Errorf("read the latest RCA revision: %w", err)
	}
	var supersededBy *int
	if latest := int(next.Newest); latest > r.Revision {
		supersededBy = &latest
	}
	return PublicRCA{
		SupersededBy: supersededBy,
		Revision:     r.Revision,
		Title:        r.row.Title,
		Summary:      r.row.Summary.String,
		State:        r.row.ObservationState,
		From:         timeOf(r.row.TimeFrom),
		To:           timeOf(r.row.TimeTo),
		Blocks:       content.Blocks,
		PublishedBy:  r.row.CreatedByName,
		CreatedAt:    r.row.CreatedAt.Time,
	}, nil
}

func (s *Service) ViewRCASnapshot(ctx context.Context, token string, snapshotID pgtype.UUID) (json.RawMessage, error) {
	r, err := s.ResolveRCA(ctx, token)
	if err != nil {
		return nil, err
	}
	frames, err := s.rcas.RCASnapshotFrames(ctx, r.ObservationID, r.Revision, snapshotID)
	if errors.Is(err, observations.ErrNotFound) || errors.Is(err, observations.ErrRevisionNotFound) {
		return nil, ErrNotFound
	}
	return frames, err
}
