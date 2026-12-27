package studio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

const lastRuns = 10

type Runs interface {
	Start(ctx context.Context, by auth.Principal, req revisions.StartRequest) (revisions.Started, error)
	CustomAgentRuns(ctx context.Context, agentID string, limit int) ([]revisions.CustomAgentRun, error)
}

func (s *Service) RunNow(ctx context.Context, by auth.Principal, id pgtype.UUID) (Started, error) {
	row, err := s.open(ctx, by, id)
	if err != nil {
		return Started{}, err
	}
	if s.offFor(ctx, row) {
		return Started{}, &InvalidInputError{Code: ReasonBuiltinAgentOff, Message: row.Name + " cannot run: " + ReasonText(ReasonBuiltinAgentOff)}
	}
	if err := permit(by, row, ActionRun); err != nil {
		return Started{}, err
	}
	owner, err := s.prepareRun(ctx, by, row)
	if err != nil {
		return Started{}, err
	}
	run, err := s.queueRun(ctx, owner, row, runVia{by: by, cause: "Run now", still: func(current dbsqlc.Agent) error { return permit(by, current, ActionRun) }})
	if err != nil {
		return Started{}, err
	}
	if err := s.noteRun(ctx, row, run.ID.String()); err != nil {
		s.Logger.WarnContext(ctx, "run of a custom agent was not audited",
			slog.String("custom_agent_id", row.ID.String()), slog.Any("cause", err))
	}
	s.Logger.InfoContext(ctx, "custom agent run started",
		slog.String("actor_id", by.ID), slog.String("custom_agent_id", row.ID.String()), slog.String("run_id", run.ID.String()))
	return Started{RunID: run.ID.String(), State: revisions.State(run.State), ChatID: run.ConversationID.String(), ThreadID: run.ThreadID.String()}, nil
}

type runVia struct {
	triggerID   string
	triggerKind string
	triggerText string
	value       string
	summary     string
	hop         int
	by          auth.Principal
	cause       string
	about       *revisions.ContextRef
	still       func(current dbsqlc.Agent) error
}

func (s *Service) prepareRun(ctx context.Context, by auth.Principal, row dbsqlc.Agent) (auth.Principal, error) {
	owner, err := s.ownerOf(ctx, by, row)
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return auth.Principal{}, s.stop(ctx, row, "its owner no longer exists", err)
	case err != nil:
		return auth.Principal{}, err
	}
	if !ownerMayChange(owner) {
		return auth.Principal{}, &InvalidInputError{Code: ReasonOwnerBelowEditor, Message: row.Name + " cannot run: " + ReasonText(ReasonOwnerBelowEditor)}
	}
	if err := s.checkScope(ctx, owner, row.DatasourceUids, row.FolderIds); err != nil {
		var lost *InvalidInputError
		if errors.As(err, &lost) {
			return auth.Principal{}, s.stop(ctx, row, lost.Message, err)
		}
		return auth.Principal{}, err
	}
	if isA2A(row) {
		return owner, nil
	}
	if limited(row) {
		if err := s.checkPriced(ctx, textPtr(row.Model)); err != nil {
			return auth.Principal{}, err
		}
	}
	switch within, err := s.withinBudget(ctx, row); {
	case err != nil:
		return auth.Principal{}, err
	case !within:
		return auth.Principal{}, &InvalidInputError{Code: CodeBudgetSpent, Message: budgetSpentMessage(row)}
	}
	return owner, nil
}

func (s *Service) queueRun(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, via runVia) (revisions.Started, error) {
	observation, err := s.observationOf(ctx, owner, row)
	if err != nil {
		return revisions.Started{}, err
	}
	conversation, err := s.conversationOf(ctx, row.ID)
	if err != nil {
		return revisions.Started{}, err
	}
	var run revisions.Started
	err = s.store.exclusive(ctx, row.ID, func(current dbsqlc.Agent) error {
		if err := via.still(current); err != nil {
			return err
		}
		if !isA2A(current) {
			spent, err := s.spentBy(ctx, current)
			if err != nil {
				return err
			}
			if budgetSpent(spent, current.MonthlyCapUsd) {
				return errOverBudget
			}
		}
		scope := agentRunScope(current)
		scope.TriggerID, scope.Hop = via.triggerID, via.hop
		if via.about != nil && via.triggerText != activity.TypeAlertVerdictGiven {
			scope.AlertID = via.about.ID
		}
		post, err := postFor(conversation, current, via)
		if err != nil {
			return err
		}
		run, err = s.Runs.Start(revisions.WithPost(revisions.WithAgent(ctx, scope), post), owner, requestFor(current, scope, observation, via.cause))
		return err
	})
	if err == nil {
		if err := s.store.db.Queries().TouchConversation(ctx, conversation); err != nil {
			s.Logger.WarnContext(ctx, "custom agent chat was not marked as changed", slog.String("custom_agent_id", row.ID.String()), slog.Any("cause", err))
		}
	}
	if !errors.Is(err, errOverBudget) {
		return run, err
	}
	if _, err := s.withinBudget(ctx, row); err != nil {
		return run, err
	}
	return run, &InvalidInputError{Code: CodeBudgetSpent, Message: budgetSpentMessage(row)}
}

func agentRunScope(row dbsqlc.Agent) revisions.AgentScope {
	return revisions.AgentScope{
		ID: row.ID.String(), Name: row.Name, Tools: row.Tools, DatasourceUIDs: row.DatasourceUids, FolderIDs: uuidStrings(row.FolderIds),
		CostCapUSD: row.CostCapUsd.Float64, A2A: isA2A(row), Model: textPtr(row.Model), Effort: textPtr(row.Effort),
	}
}

func requestFor(row dbsqlc.Agent, scope revisions.AgentScope, observation pgtype.UUID, cause string) revisions.StartRequest {
	kind, observationID, instructions := revisions.KindInvestigate, observation.String(), row.Instructions.String
	if isA2A(row) {
		instructions = cause
	}
	req := revisions.StartRequest{Prompt: &instructions, Kind: &kind, ObservationID: &observationID}
	if len(scope.DatasourceUIDs) > 0 {
		req.DatasourceUIDs = &scope.DatasourceUIDs
	}
	req.Model, req.Effort = scope.Model, scope.Effort
	return req
}

var errAlreadyAttached = errors.New("custom agent already has an observation")

func (s *Service) withLiveObservations(ctx context.Context, q *dbsqlc.Queries, rows []dbsqlc.Agent) error {
	var ids []pgtype.UUID
	for _, row := range rows {
		if row.ObservationID.Valid {
			ids = append(ids, row.ObservationID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	live, err := q.LiveCustomAgentObservations(ctx, ids)
	if err != nil {
		return fmt.Errorf("read the observations of custom agents: %w", err)
	}
	for i := range rows {
		if rows[i].ObservationID.Valid && !slices.Contains(live, rows[i].ObservationID) {
			rows[i].ObservationID = pgtype.UUID{}
		}
	}
	return nil
}

func (s *Service) withLiveObservation(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.Agent) (dbsqlc.Agent, error) {
	rows := []dbsqlc.Agent{row}
	err := s.withLiveObservations(ctx, q, rows)
	return rows[0], err
}

func (s *Service) observationOf(ctx context.Context, owner auth.Principal, row dbsqlc.Agent) (pgtype.UUID, error) {
	last := row.ObservationID
	row, err := s.withLiveObservation(ctx, s.store.db.Queries(), row)
	switch {
	case err != nil:
		return pgtype.UUID{}, err
	case row.ObservationID.Valid:
		return row.ObservationID, nil
	}
	folder, err := s.folderOfDeleted(ctx, owner, last)
	if err != nil {
		return pgtype.UUID{}, err
	}
	var existing pgtype.UUID
	created, err := s.Observations.CreateWith(ctx, owner, observations.CreateInput{Title: row.Name, FolderID: folder}, func(q *dbsqlc.Queries, id pgtype.UUID) error {
		current, err := q.LockCustomAgent(ctx, row.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		}
		if current, err = s.withLiveObservation(ctx, q, current); err != nil {
			return err
		}
		if current.ObservationID.Valid {
			existing = current.ObservationID
			return errAlreadyAttached
		}
		_, err = q.SetCustomAgentObservation(ctx, dbsqlc.SetCustomAgentObservationParams{ID: row.ID, ObservationID: id})
		return err
	})
	switch {
	case errors.Is(err, errAlreadyAttached):
		return existing, nil
	case err != nil:
		return pgtype.UUID{}, err
	}
	var id pgtype.UUID
	if err := id.Scan(created.ID); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

func (s *Service) folderOfDeleted(ctx context.Context, owner auth.Principal, observation pgtype.UUID) (pgtype.UUID, error) {
	deleted, err := s.store.db.Queries().TrashedObservation(ctx, observation)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return pgtype.UUID{}, nil
	case err != nil:
		return pgtype.UUID{}, fmt.Errorf("read the deleted observation of a custom agent: %w", err)
	}
	folder, err := s.Access.CreationFolder(ctx, owner, deleted.FolderID)
	if errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrForbidden) {
		return pgtype.UUID{}, nil
	}
	return folder.ID, err
}

func (s *Service) noteRun(ctx context.Context, row dbsqlc.Agent, runID string) error {
	return s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		return record(ctx, q, auditRun, row, map[string]any{"run_id": runID})
	})
}

var errNotStoppable = errors.New("custom agent is not in a state that can be stopped")

func (s *Service) stop(ctx context.Context, row dbsqlc.Agent, why string, cause error) error {
	verify := func(current dbsqlc.Agent) error {
		if _, ok := Machine.Find(State(current.State), ActionStop); !ok {
			return errNotStoppable
		}
		return nil
	}
	_, err := s.store.setState(ctx, row.ID, StateStoppedLostAccess, recorded(ctx, auditStop, map[string]any{}), verify)
	switch {
	case errors.Is(err, errNotStoppable), errors.Is(err, ErrNotFound):
		return &InvalidInputError{Code: CodeStopped, Message: why, Cause: cause}
	case err != nil:
		return fmt.Errorf("stop custom agent that lost access: %w", err)
	}
	s.Logger.WarnContext(ctx, "custom agent stopped", slog.String("custom_agent_id", row.ID.String()), slog.String("why", why), slog.Any("cause", cause))
	return &InvalidInputError{Code: CodeStopped, Message: fmt.Sprintf("%s is stopped: %s", row.Name, why), Cause: cause}
}

func (s *Service) Admit(ctx context.Context, agent revisions.AgentScope, by auth.Principal) error {
	var id pgtype.UUID
	if err := id.Scan(agent.ID); err != nil {
		return &revisions.CustomAgentRefusal{Message: "the custom agent this run was started for does not exist"}
	}
	row, err := s.store.get(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		return &revisions.CustomAgentRefusal{Message: "the custom agent this run was started for was deleted"}
	case err != nil:
		return err
	}
	if s.offFor(ctx, row) {
		return &revisions.CustomAgentRefusal{Message: row.Name + " cannot run: " + ReasonText(ReasonBuiltinAgentOff)}
	}
	why := noRunReasons[State(row.State)]
	if agent.Asked {
		why = noWakeReason(State(row.State))
	}
	finishing := agent.Started && State(row.State) == StatePausedBudget
	if agent.Started {
		why = strings.Replace(why, didNotStart, "so this run ended", 1)
	}
	if why != "" && !finishing {
		return &revisions.CustomAgentRefusal{Message: row.Name + " " + why}
	}
	if isA2A(row) {
		return s.admitOwner(ctx, row)
	}
	if err := s.admitSpend(ctx, row, agent.Started); err != nil {
		return err
	}
	if agent.Asked {
		return s.admitAsker(ctx, agent, by)
	}
	return s.admitOwner(ctx, row)
}

func (s *Service) admitSpend(ctx context.Context, row dbsqlc.Agent, started bool) error {
	if !limited(row) {
		return nil
	}
	if !started {
		switch within, err := s.withinBudget(ctx, row); {
		case err != nil:
			return err
		case !within:
			return &revisions.CustomAgentRefusal{Message: budgetSpentMessage(row) + ", " + didNotStart}
		}
	}
	switch priced, err := s.Priced(ctx, textPtr(row.Model)); {
	case err != nil:
		return err
	case !priced:
		return &revisions.CustomAgentRefusal{Message: row.Name + ": " + unpricedMessage}
	}
	return nil
}

func (s *Service) admitAsker(ctx context.Context, agent revisions.AgentScope, by auth.Principal) error {
	_, err := s.forAsker(ctx, by, agent)
	var refusal *revisions.AgentRefusal
	if errors.As(err, &refusal) {
		return &revisions.CustomAgentRefusal{Message: refusal.Message}
	}
	return err
}

func (s *Service) admitOwner(ctx context.Context, row dbsqlc.Agent) error {
	owner, err := s.Principals.Principal(ctx, auth.PrincipalKind(row.OwnerKind), row.OwnerID.String())
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return s.refuseAndStop(ctx, row, "its owner no longer exists", err)
	case err != nil:
		return err
	}
	err = s.checkScope(ctx, owner, row.DatasourceUids, row.FolderIds)
	var lost *InvalidInputError
	switch {
	case errors.As(err, &lost):
		return s.refuseAndStop(ctx, row, lost.Message, err)
	case err != nil:
		return err
	}
	return nil
}

func (s *Service) refuseAndStop(ctx context.Context, row dbsqlc.Agent, why string, cause error) error {
	err := s.stop(ctx, row, why, cause)
	var stopped *InvalidInputError
	if errors.As(err, &stopped) && stopped.Code == CodeStopped {
		return &revisions.CustomAgentRefusal{Message: stopped.Message}
	}
	return err
}

func (s *Service) runsOf(ctx context.Context, row dbsqlc.Agent) ([]Run, error) {
	found, err := s.Runs.CustomAgentRuns(ctx, row.ID.String(), lastRuns)
	if err != nil {
		return nil, err
	}
	out := make([]Run, len(found))
	for i, r := range found {
		out[i] = Run{ID: r.ID, State: r.State, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt, FailureCode: r.FailureCode}
	}
	return out, nil
}
