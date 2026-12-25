package alerts

import (
	"context"
	"fmt"
	"time"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

const SourceRule = "alert_rule"

type RuleReport struct {
	Series map[string]string
	Incoming
}

func (s *Service) ReceiveFromRule(ctx context.Context, q *dbsqlc.Queries, rule actor.Columns, by actor.Actor, in []RuleReport, now time.Time) error {
	rule.Kind = SourceRule
	if err := q.LockAlertSource(ctx, workspace.LockKey(ctx, "alerts:"+rule.ID.String())); err != nil {
		return fmt.Errorf("lock the alerts of a rule: %w", err)
	}
	for _, reported := range in {
		r, _ := readReport(reported.Incoming, now)
		r.fingerprint = fingerprintOf(reported.Series)
		if _, err := applyOne(ctx, q, by, rule, r); err != nil {
			return fmt.Errorf("store an alert of a rule: %w", err)
		}
	}
	return nil
}
