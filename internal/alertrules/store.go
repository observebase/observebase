package alertrules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/workspace"
)

const auditCreate audit.Action = "alert_rule.create"

func (s *Service) insert(ctx context.Context, by auth.Principal, r Rule) (Rule, error) {
	creator, err := actor.In(ctx, by, "").Columns()
	if err != nil {
		return Rule{}, err
	}
	var row dbsqlc.AlertRule
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockAlertSource(ctx, workspace.LockKey(ctx, "alert_rules")); err != nil {
			return err
		}
		have, err := q.CountAlertRules(ctx)
		switch {
		case err != nil:
			return err
		case have >= MaxPerWorkspace:
			return invalid("a workspace has at most %d alert rules", MaxPerWorkspace)
		}
		row, err = q.InsertAlertRule(ctx, dbsqlc.InsertAlertRuleParams{
			Name: r.Name, Kind: r.Kind, Source: r.Source, Comparison: r.Condition.Comparison, Threshold: r.Condition.Threshold,
			HoldSeconds: wholeSeconds(r.Condition.Hold), IntervalSeconds: wholeSeconds(r.Interval), Severity: r.Severity, State: r.State,
			CreatedByKind: creator.Kind, CreatedByID: creator.ID, CreatedByName: creator.Name,
		})
		if err != nil {
			return err
		}
		return record(ctx, q, auditCreate, row)
	})
	if err != nil {
		if refused, ok := errors.AsType[*InvalidInputError](err); ok {
			return Rule{}, refused
		}
		return Rule{}, fmt.Errorf("create an alert rule: %w", err)
	}
	return ruleOf(row)
}

func record(ctx context.Context, q *dbsqlc.Queries, action audit.Action, row dbsqlc.AlertRule) error {
	return audit.Record(ctx, q, audit.Event{
		Action: action, Target: audit.Target{Kind: "alert_rule", ID: row.ID.String(), Name: row.Name},
		Data: map[string]any{"name": row.Name, "state": row.State},
	})
}

func wholeSeconds(d time.Duration) int32 { return httpapi.Int32(int(d / time.Second)) }

func ruleOf(row dbsqlc.AlertRule) (Rule, error) {
	r := Rule{
		ID: row.ID.String(), Name: row.Name, Kind: row.Kind, Source: row.Source,
		Condition: Condition{Comparison: row.Comparison, Threshold: row.Threshold, Hold: time.Duration(row.HoldSeconds) * time.Second},
		Interval:  time.Duration(row.IntervalSeconds) * time.Second,
		Severity:  row.Severity, State: row.State, Status: row.Status, Problem: row.Problem,
		CreatedBy: Creator{Kind: row.CreatedByKind, ID: row.CreatedByID.String(), Name: row.CreatedByName},
		CreatedAt: row.CreatedAt.Time.UTC(), UpdatedAt: row.UpdatedAt.Time.UTC(),
	}
	if row.CheckedAt.Valid {
		at := row.CheckedAt.Time.UTC()
		r.CheckedAt = &at
	}
	if err := json.Unmarshal(row.Series, &r.Series); err != nil {
		return Rule{}, fmt.Errorf("read the series of a stored alert rule: %w", err)
	}
	return r, nil
}
