package alertrules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	readTimeout   = 15 * time.Second
	checksAtOnce  = 4
	earlyBy       = 10 * time.Second
	failRead      = "alert_rule_read_failed"
	failRuleCheck = "alert_rule_check_failed"
)

func (s *Service) CheckDue(ctx context.Context) error {
	now := s.now().UTC().Truncate(time.Microsecond)
	due, err := s.db.Queries().ListDueAlertRules(ctx, timestamp(now))
	if err != nil {
		return fmt.Errorf("list due alert rules: %w", err)
	}
	errs := make([]error, len(due))
	slots := make(chan struct{}, checksAtOnce)
	var running sync.WaitGroup
	for i, row := range due {
		slots <- struct{}{}
		running.Go(func() {
			defer func() { <-slots }()
			if errs[i] = s.checkOne(ctx, row, now); errs[i] != nil {
				s.logger.ErrorContext(ctx, "alert rule was not checked", logattrs.Failure(failRuleCheck, errs[i], slog.String("alert_rule_id", row.ID.String()))...)
			}
		})
	}
	running.Wait()
	return errors.Join(errs...)
}

func (s *Service) checkOne(ctx context.Context, row dbsqlc.AlertRule, now time.Time) error {
	rule, err := ruleOf(row)
	if err != nil {
		return err
	}
	checked, resolved := rule, []Series(nil)
	checked.Problem = ""
	samples, err := s.read(ctx, rule, now)
	switch {
	case errors.Is(err, errSourceUnreadable):
		checked.Status, checked.Problem = StatusError, ProblemUnreadable
	case errors.Is(err, errTooManySeries):
		checked.Status, checked.Problem = StatusError, ProblemTooManySeries
	case errors.Is(err, errDuplicateSeries):
		checked.Status, checked.Problem = StatusError, ProblemDuplicate
	case err != nil:
		s.logger.WarnContext(ctx, "alert rule was not read", logattrs.Failure(failRead, err, slog.String("alert_rule_id", rule.ID))...)
		checked.Status, checked.Problem = StatusError, ProblemReadFailed
	default:
		checked.Series, resolved = advance(rule.Series, rule.Condition, samples, now)
		checked.Status = statusOf(checked.Series, len(samples))
		if len(checked.Series) > MaxSeries {
			checked.Series, resolved = rule.Series, nil
			checked.Status, checked.Problem = StatusError, ProblemTooManySeries
		}
	}
	return s.saveCheck(ctx, row, checked, resolved, now)
}

func (s *Service) read(ctx context.Context, rule Rule, now time.Time) ([]sample, error) {
	kind := s.sources[rule.Kind]
	if kind == nil {
		return nil, errSourceUnreadable
	}
	ctx, cancel := context.WithTimeout(asEveryone(ctx), readTimeout)
	defer cancel()
	return kind.read(ctx, rule.Source, now)
}

func (c Condition) breached(v float64) bool {
	if c.Comparison == ComparisonBelow {
		return v < c.Threshold
	}
	return v > c.Threshold
}

func advance(before []Series, c Condition, samples []sample, now time.Time) (after, resolved []Series) {
	after = []Series{}
	left := slices.Clone(before)
	for _, got := range samples {
		was := Series{Labels: got.labels, State: StatusPending, Since: now}
		if i := slices.IndexFunc(left, func(s Series) bool { return maps.Equal(s.Labels, got.labels) }); i >= 0 {
			was = left[i]
			left = slices.Delete(left, i, i+1)
		}
		was.Value = got.value
		switch {
		case !c.breached(got.value):
			if was.State == StatusFiring {
				resolved = append(resolved, was)
			}
			continue
		case now.Sub(was.Since) >= c.Hold:
			was.State = StatusFiring
		}
		after = append(after, was)
	}
	for _, missing := range left {
		switch {
		case missing.State != StatusFiring:
		case c.Comparison == ComparisonBelow:
			after = append(after, missing)
		default:
			resolved = append(resolved, missing)
		}
	}
	return after, resolved
}

func statusOf(series []Series, samples int) string {
	switch {
	case slices.ContainsFunc(series, func(s Series) bool { return s.State == StatusFiring }):
		return StatusFiring
	case len(series) > 0:
		return StatusPending
	case samples == 0:
		return StatusNoData
	}
	return StatusOK
}

func (s *Service) saveCheck(ctx context.Context, row dbsqlc.AlertRule, checked Rule, resolved []Series, now time.Time) error {
	series, err := json.Marshal(checked.Series)
	if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		saved, err := q.SetAlertRuleChecked(ctx, dbsqlc.SetAlertRuleCheckedParams{
			ID: row.ID, UpdatedAt: row.UpdatedAt, Status: checked.Status, Problem: checked.Problem, Series: series,
			CheckedAt: timestamp(now), NextDueAt: timestamp(now.Add(checked.Interval - earlyBy)),
		})
		if err != nil || saved == 0 {
			return err
		}
		return s.report(ctx, q, checked, resolved, now)
	})
}

func (s *Service) report(ctx context.Context, q *dbsqlc.Queries, rule Rule, resolved []Series, now time.Time) error {
	var reports []alerts.RuleReport
	for _, one := range rule.Series {
		if one.State == StatusFiring {
			reports = append(reports, s.reportOf(rule, one, nil))
		}
	}
	for _, one := range resolved {
		reports = append(reports, s.reportOf(rule, one, &now))
	}
	from := actor.Columns{Name: rule.Name}
	if err := from.ID.Scan(rule.ID); err != nil {
		return err
	}
	return s.alerts.ReceiveFromRule(ctx, q, from, reports, now)
}

func (s *Service) reportOf(rule Rule, series Series, endedAt *time.Time) alerts.RuleReport {
	labels := maps.Clone(series.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	labels["alertname"] = rule.Name
	if rule.Severity != "" {
		labels["severity"] = rule.Severity
	}
	in := alerts.Incoming{Status: alerts.StateFiring, Labels: labels, StartsAt: series.Since.Format(time.RFC3339Nano)}
	if endedAt != nil {
		in.Status, in.EndsAt = alerts.StateResolved, endedAt.Format(time.RFC3339Nano)
	}
	what, unit, where := s.sources[rule.Kind].describe(rule.Source)
	in.Annotations = map[string]string{"summary": fmt.Sprintf("%s is %s%s. The rule fires when it is %s %s%s.", what, rounded(series.Value, rule.Condition.Threshold), unit, rule.Condition.Comparison, plain(rule.Condition.Threshold), unit)}
	maps.Copy(in.Annotations, where)
	return alerts.RuleReport{Series: series.Labels, Incoming: in}
}

func rounded(value, threshold float64) string {
	for digits := 3; digits < 17; digits++ {
		short, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'g', digits, 64), 64)
		if math.Abs(value-short) <= 0.5 && cmp.Compare(short, threshold) == cmp.Compare(value, threshold) {
			return plain(short)
		}
	}
	return plain(value)
}

func plain(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func timestamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
