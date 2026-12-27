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
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/workspace"
)

type InvestigateParams struct {
	DashboardID pgtype.UUID
	PanelID     string
	Prompt      string
	From, To    *time.Time
	By          auth.Principal

	ObservationID    pgtype.UUID
	ReuseObservation bool
	RetriesID        pgtype.UUID
	ContinuesID      pgtype.UUID
	ContinueNote     string
	ExtraCalls       int
	Conclude         bool

	Assignee        Assignee
	Trigger         string
	ThreadMessageID pgtype.UUID
	Point           Point
	Ask             bool
	Private         bool
	Investigate     bool
	Search          bool

	Place ThreadPlace

	chat     chatChoice
	thread   priorThread
	clientID pgtype.UUID
	started  *startedThread
}

func (s *Service) SubmitInvestigate(ctx context.Context, p InvestigateParams) (Run, error) {
	if p.Assignee.builtin() && !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	if err := s.checkInvestigate(ctx, p); err != nil {
		return Run{}, err
	}
	var row Run
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		row, err = s.enqueueInvestigate(ctx, q, p)
		return err
	})
	if db.ViolatedForeignKey(err) == "" {
		return row, err
	}
	return Run{}, ErrDashboardNotFound
}

func (s *Service) EnqueueAssignedInvestigate(ctx context.Context, q *dbsqlc.Queries, p InvestigateParams) (Run, error) {
	return s.enqueueInvestigate(ctx, q, p)
}

func takeInvestigateChat(ctx context.Context, conversations Conversations, q *dbsqlc.Queries, p InvestigateParams, requesterID pgtype.UUID) (chatSlot, error) {
	subject := chatSubject{dashboard: p.DashboardID}
	if p.ObservationID.Valid {
		subject = chatSubject{observation: p.ObservationID}
	}
	slot, err := takeChat(ctx, conversations, q, p.By, p.chat, subject)
	if err != nil {
		return chatSlot{}, err
	}
	if !p.Ask && p.investigation() {
		if err := checkInvestigateCaps(ctx, q, requesterID, p.started != nil); err != nil {
			return chatSlot{}, err
		}
	}
	return slot, nil
}

func (s *Service) enqueueInvestigate(ctx context.Context, q *dbsqlc.Queries, p InvestigateParams) (Run, error) {
	requesterID, err := db.ParseUUID(p.By.ID)
	if err != nil {
		return Run{}, fmt.Errorf("requester id: %w", err)
	}
	slot, err := takeInvestigateChat(ctx, s.conversations, q, p, requesterID)
	if err != nil {
		return Run{}, err
	}
	modelColumn, effortColumn, err := s.runColumns(ctx, p.Assignee)
	if err != nil {
		return Run{}, err
	}
	input := requestInput(ctx, p.Prompt)
	input.PanelID = pgtype.Text{String: p.PanelID, Valid: p.PanelID != ""}
	input.ContextFrom, input.ContextTo = timestamp(p.From), timestamp(p.To)
	input.ThreadMessageID = p.ThreadMessageID
	input.Anchor, input.BlockID = p.Point.Anchor, p.Point.BlockID
	input.SubjectObservationID = p.subject()
	input.ContinueNote = pgtype.Text{String: p.ContinueNote, Valid: p.ContinueNote != ""}
	input.ExtraCalls = httpapi.Int32(p.ExtraCalls)
	row, err := insertRun(ctx, q, newRun{
		id:        slot.turn,
		chat:      slot.chat,
		thread:    p.threadOf(),
		kind:      p.kind(),
		intent:    IntentAsk,
		by:        p.By,
		assignee:  p.Assignee,
		trigger:   p.Trigger,
		dashboard: p.DashboardID,
		continues: p.ContinuesID,
		retries:   p.RetriesID,
		model:     modelColumn,
		effort:    effortColumn,
		input:     input,
		clientID:  p.clientID,
		conclude:  p.Conclude,
		started:   p.started,
	})
	if err != nil {
		return Run{}, clientIDTaken(err, p.clientID, "enqueue investigate request")
	}
	if row, err = recordEnqueued(ctx, q, row); err != nil {
		return Run{}, err
	}
	if err := recordChatTurn(ctx, q, slot, row); err != nil {
		return Run{}, err
	}
	if p.opensObservation() {
		if row, err = s.openObservation(ctx, q, row, p); err != nil {
			return Run{}, err
		}
		if err := seedNoObservationStep(ctx, q, row); err != nil {
			return Run{}, err
		}
	}
	if err := lockAnchoredBlock(ctx, q, p); err != nil {
		return Run{}, err
	}
	if err := notifyWorkers(ctx, q, row.ID.String()); err != nil {
		return Run{}, err
	}
	return row, nil
}

func checkInvestigateCaps(ctx context.Context, q *dbsqlc.Queries, requesterID pgtype.UUID, started bool) error {
	if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:observebase")); err != nil {
		return fmt.Errorf("lock observebase requests: %w", err)
	}
	mine, err := q.CountActiveInvestigationsBy(ctx, requesterID)
	if err != nil {
		return fmt.Errorf("count active investigations of requester: %w", err)
	}
	if !started && mine >= MaxActiveInvestigatePerPrincipal {
		return ErrTooManyInvestigations
	}
	all, err := q.CountActiveInvestigations(ctx)
	if err != nil {
		return fmt.Errorf("count active investigations: %w", err)
	}
	if all >= MaxActiveInvestigate {
		return ErrAgentBusy
	}
	return nil
}

func (s *Service) openObservation(ctx context.Context, q *dbsqlc.Queries, row Run, p InvestigateParams) (Run, error) {
	if s.observations == nil {
		return row, nil
	}
	id, err := s.observations.OpenForRun(ctx, q, RunObservationOpen{Run: row, By: p.By, ObservationID: p.ObservationID, Strict: !p.ReuseObservation})
	switch {
	case errors.Is(err, folders.ErrForbidden):
		return row, ErrForbidden
	case err != nil:
		return row, err
	case !id.Valid:
		return row, nil
	}
	if err := q.SetRunObservation(ctx, dbsqlc.SetRunObservationParams{ID: row.ID, ObservationID: id}); err != nil {
		return row, fmt.Errorf("link run to observation: %w", err)
	}
	return LoadRun(ctx, q, row.ID)
}

func lockAnchoredBlock(ctx context.Context, q *dbsqlc.Queries, p InvestigateParams) error {
	if !p.Point.BlockID.Valid {
		return nil
	}
	_, err := q.LockObservationBlock(ctx, dbsqlc.LockObservationBlockParams{ID: p.Point.BlockID, ObservationID: p.ObservationID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrObservationNotFound
	case err != nil:
		return fmt.Errorf("lock the anchored block: %w", err)
	}
	return nil
}

func (p InvestigateParams) opensObservation() bool {
	return !p.Private && !p.ThreadMessageID.Valid
}

func (p InvestigateParams) kind() string {
	if p.Search {
		return runKindSearch
	}
	return askKind(p.investigation())
}

func (p InvestigateParams) investigation() bool {
	return p.opensObservation() || p.Private && p.Investigate
}

func (p InvestigateParams) subject() pgtype.UUID {
	if p.opensObservation() {
		return pgtype.UUID{}
	}
	return p.ObservationID
}

func (p InvestigateParams) target() RunTarget {
	return RunTarget{Intent: IntentAsk, DashboardID: p.DashboardID, ObservationID: p.ObservationID, Files: !p.Ask && !p.Private, Private: p.Private && p.Investigate}
}

func (s *Service) checkInvestigate(ctx context.Context, p InvestigateParams) error {
	if err := s.checkRun(ctx, p.target(), p.By); err != nil {
		return err
	}
	if p.PanelID == "" {
		return nil
	}
	latest, _, err := s.baseVersionFor(ctx, p.DashboardID, nil)
	if err != nil {
		return err
	}
	return s.checkPanel(ctx, p.DashboardID, latest, p.PanelID)
}
