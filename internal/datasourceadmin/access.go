package datasourceadmin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	MaxAccessReasonRunes = 200
	maxAccessRequests    = 100
	accessTargetKind     = "datasource"
)

type AccessState string

const (
	AccessOpen     AccessState = "open"
	AccessGranted  AccessState = "granted"
	AccessDeclined AccessState = "declined"
	AccessExpired  AccessState = "expired"
	AccessCanceled AccessState = "canceled"
)

var (
	ErrInvalidReason   = fmt.Errorf("reason must be one line of at most %d characters", MaxAccessReasonRunes)
	ErrAlreadyReadable = errors.New("you can already read this datasource; there is nothing to request")
	ErrNotAUser        = errors.New("only a signed-in user can ask for or decide access to a datasource")
	ErrAdminsList      = errors.New("only Admins list the open requests for a datasource; scope=mine lists your own")
)

type AccessOpenError struct {
	RequestedAt time.Time
}

func (e *AccessOpenError) Error() string {
	return "you already asked Admins for read access to this datasource at " + e.RequestedAt.UTC().Format(time.RFC3339) + " and the request is still open"
}

type AccessDecidedError struct {
	State AccessState
}

func (e *AccessDecidedError) Error() string {
	return "this request was already " + string(e.State)
}

type AccessRequest struct {
	ID            string
	DatasourceUID string
	RequesterID   string
	RequesterName string
	Reason        string
	CreatedAt     time.Time
	State         AccessState
}

func cleanReason(raw string) (string, error) {
	reason := strings.TrimSpace(raw)
	if strings.ContainsAny(reason, "\r\n") || utf8.RuneCountInString(reason) > MaxAccessReasonRunes || !utf8.ValidString(reason) {
		return "", ErrInvalidReason
	}
	return reason, nil
}

func accessStateOf(open bool, decision pgtype.Text) AccessState {
	switch {
	case decision.Valid:
		return AccessState(decision.String)
	case open:
		return AccessOpen
	}
	return AccessExpired
}

func mayAskForAccess(by auth.Principal, audience datasource.Audience) error {
	if by.Role.AtLeast(auth.RoleAdmin) || audience != datasource.AudienceAdmins {
		return ErrAlreadyReadable
	}
	return nil
}

func (s *Service) reads(ctx context.Context, by auth.Principal, uid string) bool {
	_, err := s.registry.Describe(datasource.WithAccess(ctx, datasource.Access{By: by}), uid)
	return err == nil
}

func nameOf(by auth.Principal) string {
	if by.Name != "" {
		return by.Name
	}
	return by.Email
}

func userOf(by auth.Principal) (pgtype.UUID, string, error) {
	if by.Kind != auth.KindUser {
		return pgtype.UUID{}, "", ErrNotAUser
	}
	id, err := db.ParseUUID(by.ID)
	if err != nil {
		return pgtype.UUID{}, "", ErrNotAUser
	}
	return id, nameOf(by), nil
}

type requestedData struct {
	UID string `json:"uid"`
}

type accessRequesterData struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type decidedData struct {
	UID         string              `json:"uid"`
	Name        string              `json:"name"`
	RequestedBy accessRequesterData `json:"requested_by"`
}

func (s *Service) RequestAccess(ctx context.Context, by auth.Principal, uid, rawReason string) (AccessRequest, error) {
	reason, err := cleanReason(rawReason)
	if err != nil {
		return AccessRequest{}, err
	}
	requester, name, err := userOf(by)
	if err != nil {
		return AccessRequest{}, err
	}
	if _, err := s.row(ctx, uid); err != nil {
		return AccessRequest{}, err
	}
	if s.reads(ctx, by, uid) {
		return AccessRequest{}, ErrAlreadyReadable
	}
	out := AccessRequest{DatasourceUID: uid, RequesterID: by.ID, RequesterName: name, Reason: reason, State: AccessOpen}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		ds, err := q.LockDatasourceForAccessRequest(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock datasource: %w", err)
		}
		if err := mayAskForAccess(by, datasource.Audience(ds.Audience)); err != nil {
			return err
		}
		slot := dbsqlc.LockAccessRequestSlotParams{TargetKind: accessTargetKind, TargetID: ds.ID, RequesterKind: string(auth.KindUser), RequesterID: requester}
		if err := q.LockAccessRequestSlot(ctx, slot); err != nil {
			return fmt.Errorf("lock datasource access request: %w", err)
		}
		if err := q.ExpireAccessRequests(ctx, dbsqlc.ExpireAccessRequestsParams(slot)); err != nil {
			return fmt.Errorf("expire datasource access requests: %w", err)
		}
		open, err := q.OpenAccessRequestFor(ctx, dbsqlc.OpenAccessRequestForParams(slot))
		if err == nil {
			return &AccessOpenError{RequestedAt: open.CreatedAt.Time}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("find open datasource access request: %w", err)
		}
		id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
		seq, err := activity.Append(ctx, q, activity.Entry{
			Type:      activity.TypeDatasourceAccessRequested,
			TargetID:  id,
			Actor:     activity.By(ctx, by),
			Data:      requestedData{UID: uid},
			AuditOnly: map[string]any{"name": ds.Name},
		}, nil)
		if err != nil {
			return err
		}
		created, err := q.InsertAccessRequest(ctx, dbsqlc.InsertAccessRequestParams{
			ID: id, DatasourceID: ds.ID, RequesterKind: string(auth.KindUser), RequesterID: requester,
			RequesterName: name, Note: reason, Granters: []pgtype.UUID{}, ActivitySeq: seq,
		})
		if err != nil {
			return fmt.Errorf("insert datasource access request: %w", err)
		}
		out.ID, out.CreatedAt = id.String(), created.Time
		return nil
	})
	if err != nil {
		return AccessRequest{}, err
	}
	return out, nil
}

func (s *Service) OwnAccessRequests(ctx context.Context, by auth.Principal, uid string) ([]AccessRequest, error) {
	requester, _, err := userOf(by)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Queries().ListOwnDatasourceAccessRequests(ctx, dbsqlc.ListOwnDatasourceAccessRequestsParams{Uid: uid, RequesterID: requester, RowLimit: maxAccessRequests})
	if err != nil {
		return nil, fmt.Errorf("list own datasource access requests: %w", err)
	}
	out := make([]AccessRequest, 0, len(rows))
	for _, r := range rows {
		out = append(out, AccessRequest{
			ID: r.ID.String(), DatasourceUID: r.Uid, RequesterID: r.RequesterID.String(), RequesterName: r.RequesterName,
			Reason: r.Note, CreatedAt: r.CreatedAt.Time, State: accessStateOf(r.Open, r.Decision),
		})
	}
	return out, nil
}

func (s *Service) AccessRequests(ctx context.Context, by auth.Principal, uid string) ([]AccessRequest, error) {
	if _, _, err := userOf(by); err != nil {
		return nil, err
	}
	if !by.Role.AtLeast(auth.RoleAdmin) {
		return nil, ErrAdminsList
	}
	if _, err := s.row(ctx, uid); err != nil {
		return nil, err
	}
	rows, err := s.db.Queries().ListOpenDatasourceAccessRequests(ctx, dbsqlc.ListOpenDatasourceAccessRequestsParams{Uid: uid, RowLimit: maxAccessRequests})
	if err != nil {
		return nil, fmt.Errorf("list datasource access requests: %w", err)
	}
	out := make([]AccessRequest, 0, len(rows))
	for _, r := range rows {
		out = append(out, AccessRequest{
			ID: r.ID.String(), DatasourceUID: r.Uid, RequesterID: r.RequesterID.String(), RequesterName: r.RequesterName,
			Reason: r.Note, CreatedAt: r.CreatedAt.Time, State: AccessOpen,
		})
	}
	return out, nil
}

func (s *Service) accessRequest(ctx context.Context, id pgtype.UUID) (dbsqlc.GetDatasourceAccessRequestRow, error) {
	row, err := s.db.Queries().GetDatasourceAccessRequest(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("get datasource access request: %w", err)
	}
	return row, nil
}

func requestOf(row dbsqlc.GetDatasourceAccessRequestRow) AccessRequest {
	return AccessRequest{
		ID: row.ID.String(), DatasourceUID: row.Uid, RequesterID: row.RequesterID.String(), RequesterName: row.RequesterName,
		Reason: row.Note, CreatedAt: row.CreatedAt.Time, State: accessStateOf(row.Open, row.Decision),
	}
}

func undecided(row dbsqlc.GetDatasourceAccessRequestRow) error {
	if state := accessStateOf(row.Open, row.Decision); state != AccessOpen {
		return &AccessDecidedError{State: state}
	}
	return nil
}

func (s *Service) GrantAccess(ctx context.Context, by auth.Principal, id pgtype.UUID) (AccessRequest, error) {
	if _, _, err := userOf(by); err != nil {
		return AccessRequest{}, err
	}
	row, err := s.accessRequest(ctx, id)
	if err != nil {
		return AccessRequest{}, err
	}
	if err := undecided(row); err != nil {
		return AccessRequest{}, err
	}
	if datasource.Audience(row.Audience) == datasource.AudienceAdmins {
		current, err := s.Get(ctx, row.Uid)
		if err != nil {
			return AccessRequest{}, err
		}
		def := current.Definition
		def.Audience = datasource.AudienceEveryone
		if _, err := s.Update(ctx, by, row.Uid, def, SecretsChange{}); err != nil {
			return AccessRequest{}, err
		}
	} else if err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		return settleAccessRequests(ctx, q, by, row.Uid)
	}); err != nil {
		return AccessRequest{}, err
	}
	if row, err = s.accessRequest(ctx, id); err != nil {
		return AccessRequest{}, err
	}
	return requestOf(row), nil
}

func (s *Service) DeclineAccess(ctx context.Context, by auth.Principal, id pgtype.UUID) (AccessRequest, error) {
	decider, name, err := userOf(by)
	if err != nil {
		return AccessRequest{}, err
	}
	row, err := s.accessRequest(ctx, id)
	if err != nil {
		return AccessRequest{}, err
	}
	if err := undecided(row); err != nil {
		return AccessRequest{}, err
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		decided, err := q.DecideAccessRequest(ctx, dbsqlc.DecideAccessRequestParams{
			ID: id, Decision: string(AccessDeclined), DecidedByKind: string(by.Kind), DecidedByID: decider, DecidedByName: name,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errDecidedMeanwhile
		}
		if err != nil {
			return fmt.Errorf("decline datasource access request: %w", err)
		}
		return appendDecided(ctx, q, by, activity.TypeDatasourceAccessDeclined, decided.ID, row.Uid, row.DatasourceName, decided.RequesterID, decided.RequesterName)
	})
	if errors.Is(err, errDecidedMeanwhile) {
		row, err = s.accessRequest(ctx, id)
		if err == nil {
			err = undecided(row)
		}
		return AccessRequest{}, err
	}
	if err != nil {
		return AccessRequest{}, err
	}
	if row, err = s.accessRequest(ctx, id); err != nil {
		return AccessRequest{}, err
	}
	return requestOf(row), nil
}

func (s *Service) CancelAccess(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	requester, name, err := userOf(by)
	if err != nil {
		return err
	}
	row, err := s.accessRequest(ctx, id)
	if err != nil {
		return err
	}
	if row.RequesterID != requester {
		return ErrNotFound
	}
	if err := undecided(row); err != nil {
		return err
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		decided, err := q.DecideAccessRequest(ctx, dbsqlc.DecideAccessRequestParams{
			ID: id, Decision: string(AccessCanceled), DecidedByKind: string(by.Kind), DecidedByID: requester, DecidedByName: name,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errDecidedMeanwhile
		}
		if err != nil {
			return fmt.Errorf("cancel datasource access request: %w", err)
		}
		return appendDecided(ctx, q, by, activity.TypeDatasourceAccessCanceled, decided.ID, row.Uid, row.DatasourceName, decided.RequesterID, decided.RequesterName)
	})
	if errors.Is(err, errDecidedMeanwhile) {
		row, err = s.accessRequest(ctx, id)
		if err == nil {
			err = undecided(row)
		}
	}
	return err
}

var errDecidedMeanwhile = errors.New("the request was decided meanwhile")

func appendDecided(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, typ string, id pgtype.UUID, uid, name string, requester pgtype.UUID, requesterName string) error {
	_, err := activity.Append(ctx, q, activity.Entry{
		Type:     typ,
		TargetID: id,
		Actor:    activity.By(ctx, by),
		Data:     decidedData{UID: uid, Name: name, RequestedBy: accessRequesterData{ID: requester.String(), Name: requesterName}},
	}, nil)
	return err
}

func settleAccessRequests(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, uid string) error {
	ds, err := q.LockDatasourceForAccessRequest(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock datasource: %w", err)
	}
	decider, _ := db.ParseUUID(by.ID)
	rows, err := q.GrantDatasourceAccessRequests(ctx, dbsqlc.GrantDatasourceAccessRequestsParams{
		DatasourceID: ds.ID, DecidedByKind: string(by.Kind), DecidedByID: decider, DecidedByName: nameOf(by),
	})
	if err != nil {
		return fmt.Errorf("grant datasource access requests: %w", err)
	}
	for _, r := range rows {
		if err := appendDecided(ctx, q, by, activity.TypeDatasourceAccessGranted, r.ID, uid, ds.Name, r.RequesterID, r.RequesterName); err != nil {
			return err
		}
	}
	return nil
}
