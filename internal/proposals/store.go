package proposals

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/events"
)

const (
	foreignKeyViolation = "23503"
	maxTitleRunes       = 200
	maxReasonRunes      = 500
)

type Author struct {
	Kind string
	ID   string
	Name string
}

type Item struct {
	ID             string
	DashboardID    string
	State          State
	Title          string
	Revision       int
	BaseVersion    int
	Summary        string
	Author         Author
	Origin         string
	OriginClient   string
	RunID          string
	Agent          actor.Agent
	Awaits         dashboards.Awaits
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ClosedAt       *time.Time
	ClosedBy       *Author
	CloseReason    *string
	MergedVersion  *int
	Behind         bool
	LatestVersion  int
	AllowedActions []Action
}

type head struct {
	row         dbsqlc.Proposal
	baseVersion int
	summary     string
	spec        []byte
	merged      pgtype.Int4
	check       *dashboards.QueryCheck
}

type openProposal struct {
	id       pgtype.UUID
	revision int32
}

func isForeignKey(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation && pgErr.ConstraintName == constraint
}

func (s *Service) head(ctx context.Context, id pgtype.UUID) (head, error) {
	return readHead(ctx, s.db.Queries(), id)
}

func readHead(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (head, error) {
	row, err := q.GetProposal(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return head{}, ErrNotFound
	}
	if err != nil {
		return head{}, fmt.Errorf("get proposal: %w", err)
	}
	h := head{row: row.Proposal, baseVersion: int(row.BaseVersion), summary: row.Summary, spec: row.Spec, merged: row.MergedVersion}
	if row.CheckedPanels.Valid && row.PanelsWithData.Valid {
		h.check = &dashboards.QueryCheck{Checked: int(row.CheckedPanels.Int32), WithData: int(row.PanelsWithData.Int32)}
	}
	return h, nil
}

func slotOf(cols actor.Columns) string {
	if cols.RunID.Valid {
		return "run:" + cols.RunID.String()
	}
	return "author:" + cols.Kind + ":" + cols.ID.String()
}

func lockSlot(ctx context.Context, q *dbsqlc.Queries, dashboardID pgtype.UUID, cols actor.Columns) error {
	if err := q.LockProposalSlot(ctx, dbsqlc.LockProposalSlotParams{DashboardID: dashboardID, Slot: slotOf(cols)}); err != nil {
		return fmt.Errorf("lock proposal slot: %w", err)
	}
	return nil
}

func lockOpen(ctx context.Context, q *dbsqlc.Queries, dashboardID pgtype.UUID, cols actor.Columns) (openProposal, bool, error) {
	if cols.RunID.Valid {
		row, err := q.LockOpenProposalForRun(ctx, dbsqlc.LockOpenProposalForRunParams{DashboardID: dashboardID, RunID: cols.RunID})
		return openFrom(row.ID, row.Revision, err)
	}
	row, err := q.LockOpenProposalForAuthor(ctx, dbsqlc.LockOpenProposalForAuthorParams{DashboardID: dashboardID, AuthorKind: cols.Kind, AuthorID: cols.ID})
	return openFrom(row.ID, row.Revision, err)
}

func openFrom(id pgtype.UUID, revision int32, err error) (openProposal, bool, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return openProposal{}, false, nil
	}
	if err != nil {
		return openProposal{}, false, fmt.Errorf("find open proposal: %w", err)
	}
	return openProposal{id: id, revision: revision}, true, nil
}

type eventData struct {
	Title       string `json:"title"`
	Revision    int    `json:"revision"`
	BaseVersion *int   `json:"base_version,omitempty"`
}

type mergedEventData struct {
	Title    string `json:"title"`
	Revision int    `json:"revision"`
	Version  *int   `json:"version"`
}

func appendEvent(ctx context.Context, q *dbsqlc.Queries, typ string, who actor.Actor, id, dashboardID pgtype.UUID, data any) error {
	_, err := activity.Append(ctx, q, activity.Entry{
		Type:     typ,
		TargetID: id,
		Owner:    activity.OnDashboard(dashboardID),
		Actor:    who,
		Data:     data,
	}, &events.Event{
		Type:        events.TypeProposalUpdated,
		DashboardID: dashboardID.String(),
		ProposalID:  id.String(),
		Status:      string(stateAfter(typ)),
		Author:      events.NewAuthor(string(who.Kind), who.ID, who.Name),
	})
	return err
}

func stateAfter(activityType string) State {
	switch activityType {
	case activity.TypeProposalMerged:
		return StateMerged
	case activity.TypeProposalDiscarded:
		return StateDiscarded
	}
	return StateOpen
}

func closeProposal(ctx context.Context, q *dbsqlc.Queries, h head, state State, by actor.Columns, reason string) error {
	rows, err := q.CloseProposal(ctx, dbsqlc.CloseProposalParams{
		State:        string(state),
		ClosedByKind: pgtype.Text{String: by.Kind, Valid: true},
		ClosedByID:   by.ID,
		ClosedByName: pgtype.Text{String: by.Name, Valid: true},
		CloseReason:  pgtype.Text{String: reason, Valid: reason != ""},
		ID:           h.row.ID,
		Revision:     h.row.Revision,
	})
	if err != nil {
		return fmt.Errorf("close proposal: %w", err)
	}
	if rows == 0 {
		return errLostClose
	}
	return nil
}

func authorOf(kind string, id pgtype.UUID, name string) Author {
	return Author{Kind: kind, ID: id.String(), Name: name}
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}

func itemOf(p dbsqlc.Proposal, baseVersion int, summary string, merged pgtype.Int4) Item {
	item := Item{
		ID:           p.ID.String(),
		DashboardID:  p.DashboardID.String(),
		State:        State(p.State),
		Title:        p.Title,
		Revision:     int(p.Revision),
		BaseVersion:  baseVersion,
		Summary:      summary,
		Author:       authorOf(p.AuthorKind, p.AuthorID, p.AuthorName),
		Origin:       p.Origin.String,
		OriginClient: p.OriginClient.String,
		RunID:        p.RunID.String(),
		Awaits:       dashboards.Awaits(p.Awaits),
		CreatedAt:    p.CreatedAt.Time.UTC(),
		UpdatedAt:    p.UpdatedAt.Time.UTC(),
		ClosedAt:     timePtr(p.ClosedAt),
	}
	if p.CloseReason.Valid {
		item.CloseReason = &p.CloseReason.String
	}
	if p.ClosedByKind.Valid {
		closer := authorOf(p.ClosedByKind.String, p.ClosedByID, p.ClosedByName.String)
		item.ClosedBy = &closer
	}
	if merged.Valid {
		version := int(merged.Int32)
		item.MergedVersion = &version
	}
	return item
}

func truncate(s string, runes int) string {
	if r := []rune(s); len(r) > runes {
		return string(r[:runes])
	}
	return s
}
