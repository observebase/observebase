package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/workspace"
)

type EnqueueParams struct {
	DashboardID pgtype.UUID
	CommentID   pgtype.UUID
	Prompt      string
	PanelID     string
	BaseVersion int
	By          auth.Principal

	ContinuesID  pgtype.UUID
	ContinueNote string
	RetriesID    pgtype.UUID

	Assignee        Assignee
	Trigger         string
	ThreadMessageID pgtype.UUID
	Point           Point

	AppliesFindingID pgtype.UUID

	chat     chatChoice
	thread   priorThread
	clientID pgtype.UUID
}

type Point struct {
	Anchor  []byte
	BlockID pgtype.UUID
}

func (s *Service) submit(ctx context.Context, p EnqueueParams) (Run, error) {
	var row Run
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		row, err = s.Enqueue(ctx, q, p)
		return err
	})
	if db.IsForeignKeyViolation(err) {
		return Run{}, ErrDashboardNotFound
	}
	return row, err
}

func (s *Service) Enqueue(ctx context.Context, q *dbsqlc.Queries, p EnqueueParams) (Run, error) {
	if p.Assignee.builtin() && !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	return s.enqueue(ctx, q, p)
}

func (s *Service) enqueue(ctx context.Context, q *dbsqlc.Queries, p EnqueueParams) (Run, error) {
	if !p.DashboardID.Valid {
		return Run{}, fmt.Errorf("enqueue agent request: dashboard id is required")
	}
	slot, err := takeChat(ctx, s.conversations, q, p.By, p.chat, chatSubject{dashboard: p.DashboardID})
	if err != nil {
		return Run{}, err
	}
	if err := q.LockRunsForDashboard(ctx, p.DashboardID); err != nil {
		return Run{}, fmt.Errorf("lock agent requests: %w", err)
	}
	if err := placement.AppliedAnswer(ctx, q, p.AppliesFindingID, p.DashboardID); err != nil {
		return Run{}, err
	}
	active, err := q.CountActiveDashboardApplies(ctx, p.DashboardID)
	if err != nil {
		return Run{}, fmt.Errorf("count active agent requests: %w", err)
	}
	if active >= MaxActive {
		return Run{}, ErrTooManyRevisions
	}
	modelColumn, effortColumn, err := s.runColumns(ctx, p.Assignee)
	if err != nil {
		return Run{}, err
	}
	appliesRun, err := runOfFinding(ctx, q, p.AppliesFindingID)
	if err != nil {
		return Run{}, err
	}
	input := requestInput(ctx, p.Prompt)
	input.PanelID = pgtype.Text{String: p.PanelID, Valid: p.PanelID != ""}
	input.BaseVersion = pgtype.Int4{Int32: httpapi.Int32(p.BaseVersion), Valid: true}
	input.CommentID = p.CommentID
	input.ContinueNote = pgtype.Text{String: p.ContinueNote, Valid: p.ContinueNote != ""}
	input.ThreadMessageID = p.ThreadMessageID
	input.Anchor, input.BlockID = p.Point.Anchor, p.Point.BlockID
	row, err := insertRun(ctx, q, newRun{
		id:         slot.turn,
		chat:       slot.chat,
		thread:     p.thread,
		kind:       runKindRevise,
		intent:     IntentApply,
		by:         p.By,
		assignee:   p.Assignee,
		trigger:    p.Trigger,
		dashboard:  p.DashboardID,
		appliesRun: appliesRun,
		continues:  p.ContinuesID,
		retries:    p.RetriesID,
		model:      modelColumn,
		effort:     effortColumn,
		input:      input,
		clientID:   p.clientID,
	})
	if db.ViolatedUnique(err) == appliesFindingIndex {
		return Run{}, ErrFindingApplied
	}
	if err != nil {
		return Run{}, clientIDTaken(err, p.clientID, "enqueue agent request")
	}
	if row, err = recordEnqueued(ctx, q, row); err != nil {
		return Run{}, err
	}
	if err := recordChatTurn(ctx, q, slot, row); err != nil {
		return Run{}, err
	}
	if err := notifyWorkers(ctx, q, row.ID.String()); err != nil {
		return Run{}, err
	}
	return row, nil
}

func clientIDTaken(err error, clientID pgtype.UUID, what string) error {
	if clientID.Valid && errors.Is(err, pgx.ErrNoRows) {
		return errClientIDTaken
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (s *Service) baseVersionFor(ctx context.Context, dashboardID pgtype.UUID, baseVersion *int) (latest, base int, err error) {
	v, err := s.db.Queries().GetDashboardLatestVersion(ctx, dashboardID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, 0, ErrDashboardNotFound
	case err != nil:
		return 0, 0, fmt.Errorf("read latest dashboard version: %w", err)
	case baseVersion != nil && *baseVersion > int(v):
		return 0, 0, ErrDashboardVersionNotFound
	}
	latest = int(v)
	base = latest
	if baseVersion != nil {
		base = *baseVersion
	}
	return latest, base, nil
}

func (s *Service) submitFollowUp(ctx context.Context, p EnqueueParams, baseVersion *int) (Run, error) {
	if err := s.checkRun(ctx, RunTarget{Intent: IntentApply, DashboardID: p.DashboardID}, p.By); err != nil {
		return Run{}, err
	}
	latest, base, err := s.baseVersionFor(ctx, p.DashboardID, baseVersion)
	if err != nil {
		return Run{}, err
	}
	if p.PanelID != "" {
		if err := s.checkPanel(ctx, p.DashboardID, latest, p.PanelID); err != nil {
			return Run{}, err
		}
	}
	p.BaseVersion = base
	return s.submit(ctx, p)
}

type observebaseTurn struct {
	chat      chatChoice
	thread    priorThread
	retries   pgtype.UUID
	continues pgtype.UUID
	note      string
	clientID  pgtype.UUID
	from, to  *time.Time
	started   *startedThread
}

func (s *Service) submitObservebase(ctx context.Context, by auth.Principal, prompt string, turn observebaseTurn) (Run, error) {
	if !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	if err := s.checkRun(ctx, RunTarget{Intent: IntentAsk}, by); err != nil {
		return Run{}, err
	}
	var row Run
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		row, err = s.enqueueObservebase(ctx, q, by, prompt, turn)
		return err
	})
	return row, err
}

func (s *Service) enqueueObservebase(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, prompt string, turn observebaseTurn) (Run, error) {
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Run{}, fmt.Errorf("requester id: %w", err)
	}
	modelColumn, effortColumn, err := s.runColumns(ctx, Assignee{})
	if err != nil {
		return Run{}, err
	}
	slot, err := takeChat(ctx, s.conversations, q, by, turn.chat, chatSubject{})
	if err != nil {
		return Run{}, err
	}
	if err := checkObservebaseRoom(ctx, q, requesterID, turn); err != nil {
		return Run{}, err
	}
	input := requestInput(ctx, prompt)
	input.ContinueNote = pgtype.Text{String: turn.note, Valid: turn.note != ""}
	input.ContextFrom, input.ContextTo = timestamp(turn.from), timestamp(turn.to)
	input.BuildNew = buildNewColumn(ctx)
	row, err := insertRun(ctx, q, newRun{
		id:        slot.turn,
		chat:      slot.chat,
		thread:    turn.thread,
		kind:      runKindBuild,
		intent:    IntentAsk,
		by:        by,
		continues: turn.continues,
		retries:   turn.retries,
		model:     modelColumn,
		effort:    effortColumn,
		input:     input,
		clientID:  turn.clientID,
		started:   turn.started,
	})
	if err != nil {
		return Run{}, clientIDTaken(err, turn.clientID, "enqueue observebase request")
	}
	if row, err = recordEnqueued(ctx, q, row); err != nil {
		return Run{}, err
	}
	if err := recordChatTurn(ctx, q, slot, row); err != nil {
		return Run{}, err
	}
	if err := notifyWorkers(ctx, q, row.ID.String()); err != nil {
		return Run{}, err
	}
	return row, nil
}

func checkObservebaseRoom(ctx context.Context, q *dbsqlc.Queries, requesterID pgtype.UUID, turn observebaseTurn) error {
	if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:observebase")); err != nil {
		return fmt.Errorf("lock observebase requests: %w", err)
	}
	inThread := turn.thread.id.Valid || namedThread(ctx).id.Valid || buildNewColumn(ctx)
	mine, err := q.CountActiveObservebaseRequestsBy(ctx, dbsqlc.CountActiveObservebaseRequestsByParams{RequestedByID: requesterID, InThread: inThread})
	if err != nil {
		return fmt.Errorf("count active observebase requests of requester: %w", err)
	}
	if turn.started == nil && mine >= MaxActiveObservebasePerPrincipal {
		return ErrTooManyRequests
	}
	all, err := q.CountActiveObservebaseRequests(ctx)
	if err != nil {
		return fmt.Errorf("count active observebase requests: %w", err)
	}
	if all >= MaxActiveObservebase {
		return ErrAgentBusy
	}
	return nil
}

func (s *Service) checkPanel(ctx context.Context, dashboardID pgtype.UUID, latest int, panelID string) error {
	if s.panels == nil {
		return fmt.Errorf("check panel: no panel checker configured")
	}
	known, err := s.panels.HasPanel(ctx, dashboardID, latest, panelID)
	if err != nil {
		return fmt.Errorf("check panel: %w", err)
	}
	if !known {
		return ErrUnknownPanel
	}
	return nil
}

func timestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}
