package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

func (s *Service) GetByID(ctx context.Context, id pgtype.UUID) (Run, error) {
	row, err := LoadRun(ctx, s.db.Queries(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrRequestNotFound
	}
	if err != nil {
		return Run{}, fmt.Errorf("get agent request: %w", err)
	}
	return row, nil
}

func (s *Service) GetObservebase(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	return s.pageOf(ctx, by, id).get(id)
}

func (s *Service) ReadObservebase(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, bool, error) {
	row, readOnly, err := s.pageOf(ctx, by, id).resolve(id)
	if err == nil {
		s.recordRunView(ctx, row)
	}
	return row, readOnly, err
}

func (s *Service) Get(ctx context.Context, by auth.Principal, dashboardID, id pgtype.UUID) (Revision, error) {
	q := s.db.Queries()
	found, err := q.GetDashboardRun(ctx, dbsqlc.GetDashboardRunParams{ID: id, DashboardID: dashboardID})
	row, err := LoadRunOf(ctx, q, found, err)
	if errors.Is(err, pgx.ErrNoRows) {
		return Revision{}, ErrNotFound
	}
	if err != nil {
		return Revision{}, fmt.Errorf("get agent request: %w", err)
	}
	if hidden, err := s.pageOf(ctx, by, row.ID).hides(row); err != nil || hidden {
		if err == nil {
			err = ErrNotFound
		}
		return Revision{}, err
	}
	s.recordRunView(ctx, row)
	return revisionFromRow(row), nil
}

func (s *Service) List(ctx context.Context, by auth.Principal, dashboardID pgtype.UUID, limit int, cursor string) ([]Revision, string, error) {
	after, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return nil, "", ErrInvalidCursor
	}
	reader, err := readerOf(by)
	if err != nil {
		return nil, "", err
	}
	params := dbsqlc.ListDashboardRunsParams{DashboardID: dashboardID, RowLimit: httpapi.Int32(limit + 1), ReaderAdmin: reader.admin, ReaderKind: reader.kind, ReaderID: reader.id}
	if after != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	q := s.db.Queries()
	ids, err := q.ListDashboardRuns(ctx, params)
	rows, err := LoadRunsOf(ctx, q, ids, err)
	if err != nil {
		return nil, "", fmt.Errorf("list agent requests: %w", err)
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = httpapi.EncodeTimeCursor(rows[limit-1].CreatedAt.Time, rows[limit-1].ID.String())
	}
	items := make([]Revision, len(rows))
	for i, r := range rows {
		items[i] = revisionFromRow(r)
	}
	s.recordDashboardRunList(ctx, dashboardID)
	return items, next, nil
}

func revisionFromRow(row Run) Revision {
	rev := Revision{
		ID:            row.ID.String(),
		DashboardID:   row.DashboardID.String(),
		Intent:        Intent(row.Intent),
		Investigation: row.Investigation,
		Source:        SourceOf(row),
		Prompt:        row.Input.Prompt,
		Status:        State(row.State).Status(),
		State:         State(row.State),
		ResultKind:    ReportedResultKind(row.ResultKind, row.ObservationID),
		Attempts:      int(row.Attempts),
		Error:         row.Error.String,
		RequestedBy:   requesterOf(row),
		CreatedAt:     row.CreatedAt.Time.UTC(),
		Origin:        row.Input.Origin.String,
		OriginClient:  row.Input.OriginClient.String,
		AssignedKind:  AssigneeKind(row.AssignedKind),
		AssignedID:    row.AssignedID.String(),
		audience:      audienceOf(row),
	}
	if row.CommentID.Valid {
		rev.CommentID = row.CommentID.String()
	}
	if row.Input.PanelID.Valid {
		rev.PanelID = row.Input.PanelID.String
	}
	if row.Input.BaseVersion.Valid {
		n := int(row.Input.BaseVersion.Int32)
		rev.BaseVersion = &n
	}
	if row.ResultVersion.Valid {
		n := int(row.ResultVersion.Int32)
		rev.ResultVersion = &n
	}
	if pending, ok := PendingResultOf(MarkerOf(row)); ok {
		dashboard := httpapi.OptionalString(rev.DashboardID)
		pending.applyTo(pendingView{intent: &rev.Intent, resultKind: &rev.ResultKind, resultVersion: &rev.ResultVersion, dashboardID: &dashboard}, row.ObservationID)
		rev.DashboardID = *dashboard
	}
	rev.StartedAt = optionalTime(row.StartedAt)
	rev.FinishedAt = optionalTime(row.FinishedAt)
	rev.FailureCode = row.FailureCode.String
	rev.BuildSavedAt = optionalTime(row.BuildSavedAt)
	rev.ContinueNote = row.Input.ContinueNote.String
	if row.ContinuesID.Valid {
		rev.ContinuesID = row.ContinuesID.String()
	}
	return rev
}

func requesterOf(row Run) auth.Principal {
	return auth.Principal{
		Kind:  auth.PrincipalKind(row.RequestedByKind),
		ID:    row.RequestedByID.String(),
		Name:  row.RequestedByName,
		Email: row.RequestedByEmail.String,
	}
}

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}
