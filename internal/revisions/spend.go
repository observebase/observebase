package revisions

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/logattrs"
)

type Settings interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

func WithSettings(settings Settings) Option {
	return func(s *Service) { s.settings = settings }
}

func (s *Service) turnedOff(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	workspace, err := s.settings.For(ctx)
	return err == nil && !workspace.BuiltinAgent
}

func (s *Service) DailySpendLimit(ctx context.Context) (float64, bool, error) {
	if s.settings == nil {
		return 0, false, nil
	}
	workspace, err := s.settings.For(ctx)
	if err != nil {
		return 0, false, err
	}
	return workspace.AgentDailyMaxCostUSD, workspace.AgentDailyMaxCostUSD > 0, nil
}

func (s *Service) spendLimitShownTo(ctx context.Context, row Run, caller auth.Principal) *float64 {
	if FailureCode(row.FailureCode.String) != FailureDailySpendLimit || !caller.Role.AtLeast(auth.RoleAdmin) {
		return nil
	}
	limit, set, err := s.DailySpendLimit(ctx)
	if err != nil || !set {
		return nil
	}
	return &limit
}

func utcDayStart(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (s *Service) SpentToday(ctx context.Context) (float64, error) {
	spent, err := s.db.Queries().BuiltinSpendSince(ctx, pgtype.Timestamptz{Time: utcDayStart(time.Now()), Valid: true})
	if err != nil {
		return 0, fmt.Errorf("sum today's agent spend: %w", err)
	}
	return spent, nil
}

func checksDailySpend(c Claimant, row Run) bool {
	return c.Kind == AssignBuiltin && assigneeOf(row).builtin() && row.Attempts == 1
}

func (s *Service) dailyGate(ctx context.Context, c Claimant, row Run) (admission, bool) {
	refused, known := s.dailyRefusal(ctx, c, row)
	switch {
	case !known:
		_ = s.releaseLogged(ctx, row, false)
		return released, true
	case refused != nil:
		s.finishLogged(ctx, row, *refused)
		return settled, true
	}
	return admitted, false
}

func (s *Service) dailyRefusal(ctx context.Context, c Claimant, row Run) (refused *outcome, known bool) {
	if !checksDailySpend(c, row) {
		return nil, true
	}
	if refused, known = s.dailySpendRefusal(ctx, row); refused != nil || !known {
		return refused, known
	}
	return s.dailyRunRefusal(ctx, row), true
}

func (s *Service) dailyRunRefusal(ctx context.Context, row Run) *outcome {
	if s.settings == nil {
		return nil
	}
	unread := &outcome{message: FailureMessage(FailureDailySpendUnread, SourceOf(row)), code: "agent_daily_spend_unread", failure: FailureDailySpendUnread}
	workspace, err := s.settings.For(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "read the daily agent run limit; the run does not start", logattrs.Failure("agent_daily_run_limit_unread", err, logAttrs(row)...)...)
		return unread
	}
	limit := workspace.Limits.AgentRunsPerDay
	if limit == 0 {
		return nil
	}
	started, err := s.db.Queries().CountBuiltinRunsStartedSince(ctx, pgtype.Timestamptz{Time: utcDayStart(time.Now()), Valid: true})
	if err != nil {
		s.logger.ErrorContext(ctx, "count today's agent runs; the run does not start", logattrs.Failure("agent_daily_run_count_failed", err, logAttrs(row)...)...)
		return unread
	}
	if started <= int64(limit) {
		return nil
	}
	return &outcome{message: FailureMessage(FailureDailyRunLimit, SourceOf(row)), code: "agent_daily_run_limit", failure: FailureDailyRunLimit}
}

func (s *Service) dailySpendRefusal(ctx context.Context, row Run) (refused *outcome, known bool) {
	limit, ok, err := s.DailySpendLimit(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "read the daily agent spend limit; the run is released", logattrs.Failure("agent_daily_spend_limit_unread", err, logAttrs(row)...)...)
		return nil, false
	}
	if !ok {
		return nil, true
	}
	spent, err := s.SpentToday(ctx)
	if err != nil {
		s.logger.ErrorContext(ctx, "check the daily agent spend; the run does not start", logattrs.Failure("agent_daily_spend_failed", err, logAttrs(row)...)...)
		return &outcome{message: FailureMessage(FailureDailySpendUnread, SourceOf(row)), code: "agent_daily_spend_unread", failure: FailureDailySpendUnread}, true
	}
	if spent < limit {
		return nil, true
	}
	return &outcome{message: FailureMessage(FailureDailySpendLimit, SourceOf(row)), code: "agent_daily_spend_limit", failure: FailureDailySpendLimit}, true
}
