package studio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

var (
	errStateMoved = errors.New("custom agent changed state before the move")
	errOverBudget = errors.New("custom agent has no budget left to start a run")
)

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func monthStart(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
}

const longestRun = 7 * 24 * time.Hour

type spend struct{ spent, held float64 }

func (s *Service) spendOf(ctx context.Context, rows []dbsqlc.Agent) (map[pgtype.UUID]spend, error) {
	ids := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	since := monthStart(s.now())
	found, err := s.store.db.Queries().CustomAgentSpendSince(ctx, dbsqlc.CustomAgentSpendSinceParams{
		AgentIds:     ids,
		Since:        pgtype.Timestamptz{Time: since, Valid: true},
		CreatedSince: pgtype.Timestamptz{Time: since.Add(-longestRun), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("sum the month's spend of custom agents: %w", err)
	}
	out := make(map[pgtype.UUID]spend, len(found))
	for _, f := range found {
		out[f.AgentID] = spend{spent: f.CostUsd, held: f.HeldUsd}
	}
	return out, nil
}

type budgetMove struct {
	action Action
	to     State
	event  audit.Action
}

func budgetMoveOf(state State, spent, monthlyCap float64) (budgetMove, bool) {
	switch {
	case state == StateActive && spent >= monthlyCap:
		return budgetMove{ActionBudgetPause, StatePausedBudget, auditPauseBudget}, true
	case state == StatePausedBudget && spent < monthlyCap:
		return budgetMove{ActionBudgetResume, StateActive, auditResumeBudget}, true
	}
	return budgetMove{}, false
}

func (s *Service) settle(ctx context.Context, row dbsqlc.Agent, spent float64) (dbsqlc.Agent, error) {
	mv, due := budgetMoveOf(State(row.State), spent, row.MonthlyCapUsd)
	if !due {
		return row, nil
	}
	verify := func(current dbsqlc.Agent) error {
		if still, due := budgetMoveOf(State(current.State), spent, current.MonthlyCapUsd); !due || still.action != mv.action {
			return errStateMoved
		}
		return nil
	}
	data := map[string]any{"spent_usd": spent, "monthly_cap_usd": row.MonthlyCapUsd}
	moved, err := s.store.setState(ctx, row.ID, mv.to, recorded(ctx, mv.event, data), verify)
	switch {
	case errors.Is(err, errStateMoved), errors.Is(err, ErrNotFound):
		return row, nil
	case err != nil:
		return row, err
	}
	s.Logger.InfoContext(ctx, "custom agent budget state changed",
		slog.String("custom_agent_id", row.ID.String()), slog.String("state", moved.State), slog.Float64("spent_usd", spent))
	return moved, nil
}

func (s *Service) resettle(ctx context.Context, row dbsqlc.Agent, changed []string) (dbsqlc.Agent, error) {
	if !slices.Contains(changed, "monthly_cap_usd") {
		return row, nil
	}
	found, err := s.spendOf(ctx, []dbsqlc.Agent{row})
	if err != nil {
		return row, err
	}
	return s.settle(ctx, row, found[row.ID].spent)
}

func (s *Service) EnforceBudgets(ctx context.Context) error {
	rows, err := s.store.db.Queries().ListCustomAgentsInStates(ctx, []string{string(StateActive), string(StatePausedBudget)})
	if err != nil {
		return fmt.Errorf("list custom agents to check their budgets: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	found, err := s.spendOf(ctx, rows)
	if err != nil {
		return err
	}
	var errs []error
	for _, row := range rows {
		if _, err := s.settle(ctx, row, found[row.ID].spent); err != nil {
			errs = append(errs, fmt.Errorf("custom agent %s: %w", row.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) remainingOf(ctx context.Context, row dbsqlc.Agent) (remaining float64, err error) {
	found, err := s.spendOf(ctx, []dbsqlc.Agent{row})
	if err != nil {
		return 0, err
	}
	return row.MonthlyCapUsd - found[row.ID].spent - found[row.ID].held, nil
}

func (s *Service) withinBudget(ctx context.Context, row dbsqlc.Agent) (bool, error) {
	found, err := s.spendOf(ctx, []dbsqlc.Agent{row})
	if err != nil {
		return false, err
	}
	spent := found[row.ID].spent
	if spent < row.MonthlyCapUsd {
		return true, nil
	}
	if _, err := s.settle(ctx, row, spent); err != nil {
		return false, err
	}
	return false, nil
}

func budgetSpentMessage(row dbsqlc.Agent) string {
	return fmt.Sprintf("%s has used its monthly budget of $%.2f; it runs again when the month turns (UTC) or its budget is raised", row.Name, row.MonthlyCapUsd)
}

func budgetHeldMessage(row dbsqlc.Agent) string {
	return fmt.Sprintf("what is left of the monthly budget of $%.2f is held by runs of %s that are still going; try again when they finish", row.MonthlyCapUsd, row.Name)
}
