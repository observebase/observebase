package alertrules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	auditUpdate audit.Action = "alert_rule.update"
	auditDelete audit.Action = "alert_rule.delete"
)

var (
	ErrNotFound  = errors.New("alert rule not found")
	ErrUnchanged = errors.New("give at least one field to change")

	errChangedMeanwhile = errors.New("the alert rule changed while it was being updated")
)

func (in Input) empty() bool {
	return in.Name == nil && in.Source == nil && in.Comparison == nil && in.Threshold == nil &&
		in.HoldSeconds == nil && in.IntervalSeconds == nil && in.Severity == nil && in.State == nil
}

func (s *Service) Get(ctx context.Context, id pgtype.UUID) (Rule, error) {
	row, err := s.db.Queries().GetAlertRule(ctx, id)
	if err != nil {
		return Rule{}, readFailure(err)
	}
	return ruleOf(row)
}

func (s *Service) Update(ctx context.Context, id pgtype.UUID, in Input) (Rule, error) {
	if in.empty() {
		return Rule{}, ErrUnchanged
	}
	for {
		current, err := s.Get(ctx, id)
		if err != nil {
			return Rule{}, err
		}
		next, err := s.changed(ctx, current, in)
		if err != nil {
			return Rule{}, err
		}
		if saved, err := s.update(ctx, id, current, next); !errors.Is(err, errChangedMeanwhile) {
			return saved, err
		}
	}
}

func (r Rule) watchesTheSameAs(before Rule) bool {
	return r.Condition == before.Condition && r.State == before.State && sameJSON(r.Source, before.Source)
}

func sameJSON(a, b json.RawMessage) bool {
	var left, right any
	return json.Unmarshal(a, &left) == nil && json.Unmarshal(b, &right) == nil && reflect.DeepEqual(left, right)
}

func (s *Service) update(ctx context.Context, id pgtype.UUID, read, after Rule) (Rule, error) {
	var row dbsqlc.AlertRule
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		before, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if !before.UpdatedAt.Equal(read.UpdatedAt) {
			return errChangedMeanwhile
		}
		if after.watchesTheSameAs(before) {
			after.Status, after.Problem, after.Series = before.Status, before.Problem, before.Series
		} else {
			after.Status, after.Problem, after.Series = StatusOK, "", []Series{}
			if err := s.closeAlerts(ctx, q, before); err != nil {
				return err
			}
		}
		series, err := json.Marshal(after.Series)
		if err != nil {
			return err
		}
		row, err = q.UpdateAlertRule(ctx, dbsqlc.UpdateAlertRuleParams{
			ID: id, Name: after.Name, Source: after.Source, Comparison: after.Condition.Comparison, Threshold: after.Condition.Threshold,
			HoldSeconds: wholeSeconds(after.Condition.Hold), IntervalSeconds: wholeSeconds(after.Interval), Severity: after.Severity,
			State: after.State, Status: after.Status, Problem: after.Problem, Series: series,
		})
		if err != nil {
			return err
		}
		return record(ctx, q, auditUpdate, row)
	})
	if err != nil {
		return Rule{}, writeFailure("update", err)
	}
	return ruleOf(row)
}

func (s *Service) Delete(ctx context.Context, id pgtype.UUID) error {
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		rule, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if err := s.closeAlerts(ctx, q, rule); err != nil {
			return err
		}
		if err := q.DeleteAlertRule(ctx, id); err != nil {
			return err
		}
		return record(ctx, q, auditDelete, dbsqlc.AlertRule{ID: id, Name: rule.Name, State: rule.State})
	})
	if err != nil {
		return writeFailure("delete", err)
	}
	return nil
}

func lock(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (Rule, error) {
	row, err := q.LockAlertRule(ctx, id)
	if err != nil {
		return Rule{}, readFailure(err)
	}
	return ruleOf(row)
}

func (s *Service) closeAlerts(ctx context.Context, q *dbsqlc.Queries, rule Rule) error {
	firing := slices.DeleteFunc(slices.Clone(rule.Series), func(one Series) bool { return one.State != StatusFiring })
	rule.Series = nil
	return s.report(ctx, q, rule, firing, s.now())
}

func readFailure(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("read an alert rule: %w", err)
}

func writeFailure(action string, err error) error {
	var refused *InvalidInputError
	if errors.Is(err, ErrNotFound) || errors.Is(err, errChangedMeanwhile) || errors.As(err, &refused) {
		return err
	}
	return fmt.Errorf("%s an alert rule: %w", action, err)
}
