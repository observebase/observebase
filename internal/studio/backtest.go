package studio

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/signals"
)

const (
	DefaultBacktestWindow = 7 * 24 * time.Hour
	MinBacktestWindow     = time.Hour
	MaxBacktestWindow     = 30 * 24 * time.Hour
	backtestStep          = 5 * time.Minute
	backtestEvents        = 1000
	backtestPage          = 200
)

type Backtest struct {
	Kind          string
	From, To      time.Time
	Matching      int
	WouldWake     int
	Truncated     bool
	Series        []signals.Point
	Threshold     *float64
	EstimatedUSD  *float64
	UpperBoundUSD float64
	NoData        bool
}

func (s *Service) Backtest(ctx context.Context, by auth.Principal, agentID pgtype.UUID, in TriggerInput, window time.Duration) (Backtest, error) {
	window, err := backtestWindow(window)
	if err != nil {
		return Backtest{}, err
	}
	row, err := s.open(ctx, by, agentID)
	if err != nil {
		return Backtest{}, err
	}
	if err := permit(by, row, ActionUpdate); err != nil {
		return Backtest{}, err
	}
	owner, err := s.ownerOf(ctx, by, row)
	if err != nil {
		return Backtest{}, &InvalidInputError{Code: CodeScopeNotRead, Message: "the owner of this agent is gone", Cause: err}
	}
	out, err := s.replay(ctx, owner, row, in, window)
	if err != nil {
		return Backtest{}, err
	}
	out.UpperBoundUSD = row.CostCapUsd * float64(out.WouldWake)
	return s.estimated(ctx, agentID, out)
}

type DraftBacktestInput struct {
	Trigger        TriggerInput
	DatasourceUIDs []string
	CostCapUSD     *float64
	Window         time.Duration
	AgentID        pgtype.UUID
}

func (s *Service) BacktestDraft(ctx context.Context, by auth.Principal, in DraftBacktestInput) (Backtest, error) {
	if !by.Role.AtLeast(auth.RoleEditor) {
		return Backtest{}, needEditor()
	}
	window, err := backtestWindow(in.Window)
	if err != nil {
		return Backtest{}, err
	}
	datasources, err := cleanList("datasource_uids", in.DatasourceUIDs, MaxDatasources)
	if err != nil {
		return Backtest{}, err
	}
	costCap, err := cleanCostCap(in.CostCapUSD)
	if err != nil {
		return Backtest{}, err
	}
	out, err := s.replay(ctx, by, dbsqlc.Agent{DatasourceUids: datasources}, in.Trigger, window)
	if err != nil {
		return Backtest{}, err
	}
	out.UpperBoundUSD = costCap * float64(out.WouldWake)
	if in.AgentID.Valid {
		return s.estimated(ctx, in.AgentID, out)
	}
	return out, nil
}

const WindowProblem = "window_seconds must be a whole number from 3600 (1 hour) to 2592000 (30 days)"

func BacktestWindowOf(raw string) (time.Duration, bool) {
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds < int64(MinBacktestWindow/time.Second) || seconds > int64(MaxBacktestWindow/time.Second) {
		return 0, false
	}
	return time.Duration(seconds) * time.Second, true
}

func backtestWindow(window time.Duration) (time.Duration, error) {
	switch {
	case window == 0:
		return DefaultBacktestWindow, nil
	case window < MinBacktestWindow || window > MaxBacktestWindow:
		return 0, &InvalidInputError{Code: CodeInvalidTrigger, Message: WindowProblem}
	}
	return window, nil
}

func (s *Service) replay(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, in TriggerInput, window time.Duration) (Backtest, error) {
	clean, err := s.cleanTriggerOf(ctx, owner, row, in.Kind, in.Event, in.Rule, in.Schedule, in.CooldownSeconds, in.State, nil)
	if err != nil {
		return Backtest{}, err
	}
	now := s.now()
	out := Backtest{Kind: clean.kind, From: now.Add(-window), To: now}
	cooldown := time.Duration(clean.cooldown) * time.Second
	switch clean.kind {
	case KindSchedule:
		out.Matching = int(window / (time.Duration(clean.schedule.IntervalSeconds) * time.Second))
		out.WouldWake = out.Matching
		if cooldown > 0 {
			out.WouldWake = min(out.Matching, int(window/cooldown))
		}
	case KindEvent:
		err = s.backtestEvents(ctx, owner, *clean.event, cooldown, &out)
	case KindRule:
		err = s.backtestRule(ctx, owner, *clean.rule, cooldown, &out)
	}
	return out, err
}

func (s *Service) estimated(ctx context.Context, agentID pgtype.UUID, out Backtest) (Backtest, error) {
	costs, err := s.store.db.Queries().AgentRunCosts(ctx, agentID)
	if err != nil {
		return out, fmt.Errorf("read what past runs of the agent cost: %w", err)
	}
	if len(costs) == 0 {
		return out, nil
	}
	var total float64
	for _, c := range costs {
		total += c
	}
	estimate := total / float64(len(costs)) * float64(out.WouldWake)
	out.EstimatedUSD = &estimate
	return out, nil
}

func (s *Service) backtestEvents(ctx context.Context, owner auth.Principal, f EventFilter, cooldown time.Duration, out *Backtest) error {
	audience, err := s.Activity.Audience(ctx, owner)
	if err != nil {
		return fmt.Errorf("read what the owner can see: %w", err)
	}
	filter := activity.Filter{Types: f.Types, Since: out.From, Until: out.To}
	filter.DashboardID, _ = db.ParseUUID(f.DashboardID)
	filter.FolderID, _ = db.ParseUUID(f.FolderID)
	filter.ObservationID, _ = db.ParseUUID(f.ObservationID)
	var events []activity.Event
	cursor := ""
	for len(events) < backtestEvents {
		page, next, err := s.Activity.List(ctx, audience, filter, cursor, backtestPage)
		if err != nil {
			return fmt.Errorf("read past activity: %w", err)
		}
		events = append(events, page...)
		if next == "" {
			break
		}
		cursor = next
	}
	out.Truncated = len(events) >= backtestEvents
	slices.SortFunc(events, func(a, b activity.Event) int { return a.CreatedAt.Compare(b.CreatedAt) })
	if out.Truncated {
		out.From = events[0].CreatedAt
	}
	out.Matching = len(events)
	out.WouldWake = eventWakes(events, cooldown)
	return nil
}

func (s *Service) backtestRule(ctx context.Context, owner auth.Principal, r RuleFilter, cooldown time.Duration, out *Backtest) error {
	step := backtestStepFor(out.To.Sub(out.From))
	answer, err := s.Rules.Series(s.ruleContext(ctx, owner), signals.SeriesRequest{
		DatasourceUID: r.DatasourceUID, Signal: r.Signal, Service: r.Service, From: out.From, To: out.To, Step: step,
	})
	switch {
	case errors.Is(err, signals.ErrNoData):
		out.NoData = true
		return nil
	case err != nil:
		return &InvalidInputError{Code: CodeScopeNotRead, Message: "the rule could not be read: " + signals.UnavailableMessage(err), Cause: err}
	}
	out.Series = answer.ByService[r.Service]
	if len(out.Series) > 0 && out.Series[0].At.Sub(out.From) > step {
		out.From = out.Series[0].At
	}
	out.Truncated = answer.Truncated
	out.Threshold = &r.Threshold
	fires := replayRule(out.Series, r)
	out.Matching = len(fires)
	out.WouldWake = len(spaced(fires, cooldown))
	return nil
}

func backtestStepFor(window time.Duration) time.Duration {
	perPoint := (window + signals.MaxSeriesPoints - 1) / signals.MaxSeriesPoints
	return max(backtestStep, perPoint.Truncate(time.Minute)+time.Minute)
}

func replayRule(points []signals.Point, r RuleFilter) []time.Time {
	interval := time.Duration(r.IntervalSeconds) * time.Second
	var fires []time.Time
	var last time.Time
	was := ruleNow{state: RuleOK}
	for _, p := range points {
		if !last.IsZero() && p.At.Sub(last) < interval {
			continue
		}
		last = p.At
		step := stepRule(was, r, p.At, reading{kind: readingValue, value: p.Value})
		if step.fire {
			fires = append(fires, p.At)
		}
		was = ruleNow{state: step.state, since: step.since, episode: step.state == RuleFiring}
	}
	return fires
}

func eventWakes(events []activity.Event, cooldown time.Duration) int {
	wakes := 0
	var last time.Time
	var alertWakes []time.Time
	alertWoke := map[string]time.Time{}
	for _, e := range events {
		if aboutAlert(e) {
			since := e.CreatedAt.Add(-alertWindow(cooldown))
			alertWakes = slices.DeleteFunc(alertWakes, func(at time.Time) bool { return at.Before(since) })
			woke, before := alertWoke[eventKey(e)]
			if before && !woke.Before(since) || len(alertWakes) >= MaxAlertWakes {
				continue
			}
			alertWoke[eventKey(e)] = e.CreatedAt
			alertWakes = append(alertWakes, e.CreatedAt)
		} else if wakes > 0 && e.CreatedAt.Sub(last) < cooldown {
			continue
		}
		wakes, last = wakes+1, e.CreatedAt
	}
	return wakes
}

func spaced(times []time.Time, gap time.Duration) []time.Time {
	var kept []time.Time
	for _, t := range times {
		if len(kept) == 0 || t.Sub(kept[len(kept)-1]) >= gap {
			kept = append(kept, t)
		}
	}
	return kept
}
