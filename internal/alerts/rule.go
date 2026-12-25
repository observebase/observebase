package alerts

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/notifications"
	"github.com/observebase/observebase/internal/workspace"
)

const SourceRule = string(actor.KindAlertRule)

type RuleReport struct {
	Series map[string]string
	Incoming
}

func (s *Service) ReceiveFromRule(ctx context.Context, q *dbsqlc.Queries, rule actor.Columns, in []RuleReport, now time.Time) error {
	rule.Kind = SourceRule
	if err := q.LockAlertSource(ctx, workspace.LockKey(ctx, "alerts:"+rule.ID.String())); err != nil {
		return fmt.Errorf("lock the alerts of a rule: %w", err)
	}
	reports := make([]report, len(in))
	for i, reported := range in {
		reports[i], _ = readReport(reported.Incoming, now)
		reports[i].fingerprint = FingerprintOf(reported.Series)
	}
	if err := holdObservations(ctx, q, rule.ID, reports); err != nil {
		return fmt.Errorf("store the alerts of a rule: %w", err)
	}
	var opened []pgtype.UUID
	for _, r := range reports {
		id, changed, err := applyOne(ctx, q, actor.FromColumns(rule), rule, r, now)
		if err != nil {
			return fmt.Errorf("store an alert of a rule: %w", err)
		}
		if changed == opens {
			opened = append(opened, id)
		}
	}
	return notifications.EnqueueAlerts(ctx, q, opened)
}
