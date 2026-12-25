package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/signals"
)

const (
	eventPage       = 50
	ruleLookback    = 10 * time.Minute
	ruleStep1       = time.Minute
	ruleReadTimeout = 10 * time.Second
	failRuleReads   = "trigger_rule_read_failed"
	failEventsRead  = "trigger_events_read_failed"
	failTrigger     = "trigger_evaluation_failed"
	failWakeRecord  = "trigger_wake_record_failed"
)

type tick struct {
	now    time.Time
	agents map[pgtype.UUID]*dbsqlc.Agent
	owners map[pgtype.UUID]*auth.Principal
	reads  map[ruleRead]*seriesResult
}

type ruleRead struct {
	owner   string
	source  string
	signal  string
	service string
}

type seriesResult struct {
	answer signals.SeriesAnswer
	err    error
}

func newTick(now time.Time) *tick {
	return &tick{now: now, agents: map[pgtype.UUID]*dbsqlc.Agent{}, owners: map[pgtype.UUID]*auth.Principal{}, reads: map[ruleRead]*seriesResult{}}
}

func (s *Service) EvaluateTriggers(ctx context.Context) error {
	now := s.now()
	due, err := s.store.db.Queries().ListDueAgentTriggers(ctx, dbsqlc.ListDueAgentTriggersParams{
		Kinds: []string{KindEvent, KindSchedule, KindRule}, Now: pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("list due triggers: %w", err)
	}
	t := newTick(now)
	var errs []error
	for _, trigger := range due {
		if err := s.evaluate(ctx, t, trigger); err != nil {
			s.Logger.ErrorContext(ctx, "trigger was not evaluated", logattrs.Failure(failTrigger, err, slog.String("trigger_id", trigger.ID.String()))...)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) evaluate(ctx context.Context, t *tick, listed dbsqlc.AgentTrigger) error {
	trigger, err := s.store.db.Queries().GetAgentTrigger(ctx, dbsqlc.GetAgentTriggerParams{ID: listed.ID, AgentID: listed.AgentID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("read a due trigger again: %w", err)
	case trigger.State != TriggerActive:
		return nil
	}
	skip, err := s.skippedWhileOff(ctx, t, trigger.AgentID)
	if err != nil {
		return err
	}
	if skip {
		return s.skipWhileOff(ctx, t, trigger)
	}
	row, owner, err := s.agentAndOwner(ctx, t, trigger.AgentID)
	if err != nil || owner == nil {
		return err
	}
	switch trigger.Kind {
	case KindEvent:
		return s.pollEvents(ctx, t, trigger, *row, *owner)
	case KindSchedule:
		return s.fireSchedule(ctx, t, trigger)
	case KindRule:
		return s.checkRule(ctx, t, trigger, *row, *owner)
	}
	return nil
}

func (s *Service) skippedWhileOff(ctx context.Context, t *tick, agentID pgtype.UUID) (bool, error) {
	if !s.builtInOff(ctx) {
		return false, nil
	}
	if row, ok := t.agents[agentID]; ok {
		return row == nil || !isA2A(*row), nil
	}
	row, err := s.store.get(ctx, agentID)
	switch {
	case errors.Is(err, ErrNotFound):
		return true, nil
	case err != nil:
		return false, err
	}
	return !isA2A(row), nil
}

func (s *Service) skipWhileOff(ctx context.Context, t *tick, trigger dbsqlc.AgentTrigger) error {
	switch trigger.Kind {
	case KindEvent:
		head, _, err := s.Activity.Start(ctx, "")
		if err != nil {
			return err
		}
		return s.advanceCursor(ctx, trigger, head)
	case KindSchedule:
		f := decodeFilter[ScheduleFilter](trigger.Filter)
		if f == nil {
			return nil
		}
		return s.store.db.Queries().SetAgentTriggerDue(ctx, dbsqlc.SetAgentTriggerDueParams{
			ID: trigger.ID, NextDueAt: pgtype.Timestamptz{Time: t.now.Add(time.Duration(f.IntervalSeconds) * time.Second), Valid: true},
		})
	}
	return nil
}

func (s *Service) agentAndOwner(ctx context.Context, t *tick, id pgtype.UUID) (*dbsqlc.Agent, *auth.Principal, error) {
	if row, ok := t.agents[id]; ok {
		return row, t.owners[id], nil
	}
	row, err := s.store.get(ctx, id)
	switch {
	case errors.Is(err, ErrNotFound):
		t.agents[id] = nil
		return nil, nil, nil
	case err != nil:
		return nil, nil, err
	}
	t.agents[id] = &row
	owner, err := s.ownerOf(ctx, auth.Principal{}, row)
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		_ = s.stop(ctx, row, "its owner no longer exists", err)
		return &row, nil, nil
	case err != nil:
		return nil, nil, err
	}
	t.owners[id] = &owner
	return &row, &owner, nil
}

func (s *Service) fireSchedule(ctx context.Context, t *tick, trigger dbsqlc.AgentTrigger) error {
	f := decodeFilter[ScheduleFilter](trigger.Filter)
	if f == nil {
		return nil
	}
	interval := time.Duration(f.IntervalSeconds) * time.Second
	cause := Cause{
		Trigger:     trigger,
		Summary:     "scheduled " + everyText(f.IntervalSeconds),
		TriggerText: everyText(f.IntervalSeconds),
		Value:       t.now.UTC().Format("15:04 UTC"),
		Key:         "schedule:" + t.now.Truncate(time.Minute).UTC().Format(time.RFC3339),
	}
	if _, err := s.wakeWithoutReplay(ctx, cause); err != nil {
		return err
	}
	return s.store.db.Queries().SetAgentTriggerDue(ctx, dbsqlc.SetAgentTriggerDueParams{
		ID: trigger.ID, NextDueAt: pgtype.Timestamptz{Time: t.now.Add(interval), Valid: true},
	})
}

func everyText(seconds int) string {
	unit, size := "second", 1
	switch {
	case seconds >= 86400 && seconds%86400 == 0:
		unit, size = "day", 86400
	case seconds >= 3600 && seconds%3600 == 0:
		unit, size = "hour", 3600
	case seconds >= 60 && seconds%60 == 0:
		unit, size = "minute", 60
	}
	count := seconds / size
	if count == 1 {
		return "every " + unit
	}
	return fmt.Sprintf("every %d %ss", count, unit)
}

func (s *Service) pollEvents(ctx context.Context, t *tick, trigger dbsqlc.AgentTrigger, row dbsqlc.Agent, owner auth.Principal) error {
	f := decodeFilter[EventFilter](trigger.Filter)
	if f == nil {
		return nil
	}
	if !trigger.CursorXid.Valid || !trigger.CursorSeq.Valid {
		head, _, err := s.Activity.Start(ctx, "")
		if err != nil {
			return err
		}
		return s.advanceCursor(ctx, trigger, head)
	}
	audience, err := s.Activity.Audience(ctx, owner)
	if err != nil {
		return fmt.Errorf("read what the owner of a trigger can see: %w", err)
	}
	filter := activity.Filter{Types: f.Types}
	filter.DashboardID, _ = db.ParseUUID(f.DashboardID)
	filter.FolderID, _ = db.ParseUUID(f.FolderID)
	filter.ObservationID, _ = db.ParseUUID(f.ObservationID)
	from := activity.At(trigger.CursorXid.Uint64, trigger.CursorSeq.Int64)
	page, to, _, err := s.Activity.Next(ctx, audience, filter, from, eventPage)
	if err != nil {
		s.Logger.WarnContext(ctx, "trigger events were not read", logattrs.Failure(failEventsRead, err, slog.String("trigger_id", trigger.ID.String()))...)
		return fmt.Errorf("read activity for a trigger: %w", err)
	}
	reached := from
	var wakeErr error
	for _, e := range page {
		cause, ok := s.eventCause(ctx, trigger, row, e)
		if ok {
			var firing dbsqlc.AgentTriggerFiring
			if firing, wakeErr = s.wakeWithoutReplay(ctx, cause); wakeErr != nil {
				break
			}
			if firing.Outcome == OutcomeWoke {
				trigger.LastWokeAt = pgtype.Timestamptz{Time: s.now(), Valid: true}
			}
		}
		reached = e.Position
	}
	if wakeErr == nil {
		reached = to
	}
	if reached != from {
		if err := s.advanceCursor(ctx, trigger, reached); err != nil {
			return errors.Join(wakeErr, err)
		}
	}
	return wakeErr
}

func (s *Service) advanceCursor(ctx context.Context, trigger dbsqlc.AgentTrigger, to activity.Position) error {
	_, err := s.store.db.Queries().AdvanceAgentTriggerCursor(ctx, dbsqlc.AdvanceAgentTriggerCursorParams{
		ID: trigger.ID, CursorXid: pgtype.Uint64{Uint64: to.Xid(), Valid: true}, CursorSeq: to.Seq(), UpdatedAt: trigger.UpdatedAt,
	})
	return err
}

func (s *Service) eventCause(ctx context.Context, trigger dbsqlc.AgentTrigger, row dbsqlc.Agent, e activity.Event) (Cause, bool) {
	if e.TargetID == row.ID.String() || (row.ObservationID.Valid && e.TargetID == row.ObservationID.String()) {
		return Cause{}, false
	}
	by, hop := s.agentBehind(ctx, e)
	if by == row.ID.String() {
		return Cause{}, false
	}
	target := eventTarget(e)
	cause := Cause{
		Trigger:     trigger,
		Summary:     e.Type + " on " + target,
		TriggerText: e.Type,
		Value:       eventValue(e),
		Key:         eventKey(e),
		Hop:         hop,
	}
	if aboutAlert(e) {
		cause.Alert = &revisions.ContextRef{Kind: e.TargetKind, ID: e.TargetID, Name: plainEventTitle(e)}
	}
	return cause, true
}

func eventKey(e activity.Event) string { return e.Type + ":" + e.TargetID }

func aboutAlert(e activity.Event) bool { return strings.HasPrefix(e.Type, "alert.") }

const maxEventTitleRunes = 80

func eventTarget(e activity.Event) string {
	target := e.TargetKind + " " + e.TargetID
	if title := eventTitle(e); title != "" {
		target = e.TargetKind + " " + title + " " + e.TargetID
	}
	if e.DashboardID == "" || e.DashboardID == e.TargetID {
		return target
	}
	return target + " of dashboard " + e.DashboardID
}

func eventTitle(e activity.Event) string {
	title := plainEventTitle(e)
	if title == "" {
		return ""
	}
	return strconv.Quote(title)
}

func plainEventTitle(e activity.Event) string {
	var data struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(e.Data, &data) != nil {
		return ""
	}
	return shorten(strings.TrimSpace(data.Title), maxEventTitleRunes)
}

func eventValue(e activity.Event) string {
	if title := eventTitle(e); title != "" {
		return title
	}
	return e.TargetKind + " " + e.TargetID
}

func (s *Service) agentBehind(ctx context.Context, e activity.Event) (string, int) {
	q := s.store.db.Queries()
	if run, err := db.ParseUUID(e.Actor.RunID); err == nil {
		of, err := q.AgentOfRun(ctx, run)
		switch {
		case err == nil:
			return of.AgentID, int(of.Hop)
		case !errors.Is(err, pgx.ErrNoRows):
			s.Logger.WarnContext(ctx, "run behind an event was not read", logattrs.Failure("trigger_run_read_failed", err)...)
		}
	}
	var data struct {
		BlockID string `json:"block_id"`
	}
	if json.Unmarshal(e.Data, &data) != nil {
		return "", 0
	}
	block, err := db.ParseUUID(data.BlockID)
	if err != nil {
		return "", 0
	}
	of, err := q.AgentOfEpisodeBlock(ctx, block)
	switch {
	case err == nil:
		return of.AgentID, int(of.Hop)
	case !errors.Is(err, pgx.ErrNoRows):
		s.Logger.WarnContext(ctx, "episode behind an event was not read", logattrs.Failure("trigger_episode_read_failed", err)...)
	}
	return "", 0
}

func (s *Service) checkRule(ctx context.Context, t *tick, trigger dbsqlc.AgentTrigger, row dbsqlc.Agent, owner auth.Principal) error {
	rule := decodeFilter[RuleFilter](trigger.Filter)
	if rule == nil {
		return nil
	}
	rd := s.readRule(ctx, t, owner, *rule)
	was := ruleNow{state: trigger.RuleState.String, episode: trigger.RuleState.String == RuleFiring || trigger.RuleFiringID.Valid}
	if trigger.RuleSince.Valid {
		since := trigger.RuleSince.Time
		was.since = &since
	}
	step := stepRule(was, *rule, t.now, rd)
	firingID := trigger.RuleFiringID
	if step.fire {
		summary := ruleSentence(*rule) + " (now " + formatNumber(*step.value) + ")"
		firing, err := s.Wake(ctx, Cause{
			Trigger: trigger, Summary: summary, TriggerText: ruleSentence(*rule), Value: formatNumber(*step.value), Episode: true,
			Key: "rule:" + trigger.ID.String() + ":" + strconv.FormatInt(step.since.Unix(), 10),
		})
		if err != nil {
			return err
		}
		if firing.Outcome == OutcomeWoke {
			firingID = firing.ID
		} else {
			step.state = RulePend
		}
	}
	if step.resolve && firingID.Valid {
		s.Resolve(ctx, row, firingID, "")
	}
	if step.resolve {
		firingID = pgtype.UUID{}
	}
	params := dbsqlc.SetAgentTriggerRuleParams{
		ID: trigger.ID, RuleState: step.state, CheckedAt: pgtype.Timestamptz{Time: t.now, Valid: true}, RuleFiringID: firingID,
		NextDueAt: pgtype.Timestamptz{Time: t.now.Add(time.Duration(rule.IntervalSeconds) * time.Second), Valid: true},
		UpdatedAt: trigger.UpdatedAt,
	}
	if step.since != nil {
		params.RuleSince = pgtype.Timestamptz{Time: *step.since, Valid: true}
	}
	if step.value != nil {
		params.RuleValue = pgtype.Float8{Float64: *step.value, Valid: true}
	} else {
		params.RuleValue = trigger.RuleValue
	}
	return s.store.db.Queries().SetAgentTriggerRule(ctx, params)
}

func (s *Service) readRule(ctx context.Context, t *tick, owner auth.Principal, rule RuleFilter) reading {
	key := ruleRead{owner: owner.ID, source: rule.DatasourceUID, signal: rule.Signal}
	shared := s.seriesOf(ctx, t, key, owner)
	if shared.err != nil {
		return failedReading(shared.err)
	}
	points, found := shared.answer.ByService[rule.Service]
	if !found && shared.answer.Truncated {
		one := s.seriesOf(ctx, t, ruleRead{owner: owner.ID, source: rule.DatasourceUID, signal: rule.Signal, service: rule.Service}, owner)
		if one.err != nil {
			return failedReading(one.err)
		}
		points = one.answer.ByService[rule.Service]
	}
	return readingOf(points, t.now)
}

func (s *Service) seriesOf(ctx context.Context, t *tick, key ruleRead, owner auth.Principal) *seriesResult {
	if done, ok := t.reads[key]; ok {
		return done
	}
	readCtx, cancel := context.WithTimeout(s.ruleContext(ctx, owner), ruleReadTimeout)
	defer cancel()
	answer, err := s.Rules.Series(readCtx, signals.SeriesRequest{
		DatasourceUID: key.source, Signal: key.signal, Service: key.service,
		From: t.now.Add(-ruleLookback), To: t.now, Step: ruleStep1,
	})
	if err != nil && !errors.Is(err, signals.ErrNoData) {
		s.Logger.WarnContext(ctx, "trigger rule was not read", logattrs.Failure(failRuleReads, err, slog.String("datasource_uid", key.source))...)
	}
	done := &seriesResult{answer: answer, err: err}
	t.reads[key] = done
	return done
}

func failedReading(err error) reading {
	if errors.Is(err, signals.ErrNoData) {
		return reading{kind: readingNoData}
	}
	return reading{kind: readingError}
}
