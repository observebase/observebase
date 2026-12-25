package alertrules

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/logattrs"
)

func (s *Service) Recheck(ctx context.Context, ruleID pgtype.UUID, fingerprint string) (string, error) {
	row, err := s.db.Queries().GetAlertRule(ctx, ruleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return alerts.RecoveryUnknown, nil
	}
	if err != nil {
		return "", fmt.Errorf("read the rule of an alert: %w", err)
	}
	rule, err := ruleOf(row)
	if err != nil {
		return "", err
	}
	samples, err := s.read(ctx, rule, s.now().UTC())
	if err != nil {
		s.logger.WarnContext(ctx, "alert rule was not read", logattrs.Failure(failRead, err, slog.String("alert_rule_id", rule.ID))...)
		return alerts.RecoveryUnknown, nil
	}
	for _, got := range samples {
		if alerts.FingerprintOf(got.labels) != fingerprint {
			continue
		}
		if rule.Condition.breached(got.value) {
			return alerts.NotRecovered, nil
		}
		return alerts.Recovered, nil
	}
	return alerts.RecoveryUnknown, nil
}
