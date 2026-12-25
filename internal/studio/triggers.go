package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/signals"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	KindEvent    = "event"
	KindRule     = "rule"
	KindSchedule = "schedule"

	TriggerActive = "active"
	TriggerPaused = "paused"

	RuleOK     = "ok"
	RulePend   = "pending"
	RuleFiring = "firing"
	RuleNoData = "no_data"
	RuleError  = "error"

	ComparisonAbove = "above"
	ComparisonBelow = "below"

	MaxRulesPerWorkspace = 200
	MaxTriggersPerAgent  = 20
	MaxEventTypes        = 20
	MinInterval          = time.Minute
	MaxInterval          = 7 * 24 * time.Hour
	MaxHold              = 6 * time.Hour
	DefaultCooldown      = 30 * time.Minute
	MaxCooldown          = 7 * 24 * time.Hour
	MaxHops              = 3
	dedupeWindow         = 10 * time.Minute
	MaxAlertWakes        = 10

	CodeInvalidTrigger = "invalid_trigger"
	CodeTriggerLimit   = "trigger_limit"
)

var (
	ErrTriggerNotFound = errors.New("trigger not found")

	kinds      = []string{KindEvent, KindRule, KindSchedule}
	comparison = []string{ComparisonAbove, ComparisonBelow}

	auditTriggerCreate audit.Action = "custom_agent.trigger_create"
	auditTriggerUpdate audit.Action = "custom_agent.trigger_update"
	auditTriggerPause  audit.Action = "custom_agent.trigger_pause"
	auditTriggerResume audit.Action = "custom_agent.trigger_resume"
	auditTriggerDelete audit.Action = "custom_agent.trigger_delete"
)

type EventFilter struct {
	Types         []string `json:"types"`
	DashboardID   string   `json:"dashboard_id,omitempty"`
	FolderID      string   `json:"folder_id,omitempty"`
	ObservationID string   `json:"observation_id,omitempty"`
}

type RuleFilter struct {
	DatasourceUID   string  `json:"datasource_uid"`
	Signal          string  `json:"signal"`
	Service         string  `json:"service"`
	Comparison      string  `json:"comparison"`
	Threshold       float64 `json:"threshold"`
	HoldSeconds     int     `json:"hold_seconds"`
	IntervalSeconds int     `json:"interval_seconds"`
}

type ScheduleFilter struct {
	IntervalSeconds int `json:"interval_seconds"`
}

type RuleStatus struct {
	State     string
	Since     *time.Time
	Value     *float64
	CheckedAt *time.Time
}

type Firing struct {
	ID          string
	AgentID     string
	TriggerID   string
	TriggerKind string
	FiredAt     time.Time
	ResolvedAt  *time.Time
	Outcome     string
	Reason      string
	Summary     string
	RunID       string
	ThreadID    string
	Hop         int
}

type Trigger struct {
	ID              string
	AgentID         string
	Kind            string
	Event           *EventFilter
	Rule            *RuleFilter
	Schedule        *ScheduleFilter
	CooldownSeconds int
	State           string
	RuleStatus      *RuleStatus
	NextDueAt       *time.Time
	LastWokeAt      *time.Time
	Last            *Firing
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type TriggerInput struct {
	Kind            string
	Event           *EventFilter
	Rule            *RuleFilter
	Schedule        *ScheduleFilter
	CooldownSeconds *int
	State           *string
}

type TriggerPatch struct {
	Event           *EventFilter
	Rule            *RuleFilter
	Schedule        *ScheduleFilter
	CooldownSeconds *int
	State           *string
}

func (p TriggerPatch) empty() bool {
	return p.Event == nil && p.Rule == nil && p.Schedule == nil && p.CooldownSeconds == nil && p.State == nil
}

type ActivitySource interface {
	Audience(ctx context.Context, p auth.Principal) (folders.Audience, error)
	Next(ctx context.Context, a folders.Audience, f activity.Filter, from activity.Position, limit int) ([]activity.Event, activity.Position, bool, error)
	Start(ctx context.Context, lastEventID string) (activity.Position, bool, error)
	List(ctx context.Context, a folders.Audience, f activity.Filter, cursor string, limit int) ([]activity.Event, string, error)
}

type RuleReader interface {
	CheckSeries(ctx context.Context, uid, signal string) error
	Series(ctx context.Context, req signals.SeriesRequest) (signals.SeriesAnswer, error)
}

func invalidTrigger(format string, args ...any) *InvalidInputError {
	return &InvalidInputError{Code: CodeInvalidTrigger, Message: fmt.Sprintf(format, args...)}
}

func seconds(d time.Duration) int { return int(d / time.Second) }

type cleanTrigger struct {
	kind     string
	filter   []byte
	event    *EventFilter
	rule     *RuleFilter
	schedule *ScheduleFilter
	cooldown int
	state    string
}

func cleanCooldown(v *int, fallback int) (int, error) {
	if v == nil {
		return fallback, nil
	}
	if *v < 0 || *v > seconds(MaxCooldown) {
		return 0, invalidTrigger("cooldown_seconds must be between 0 and %d", seconds(MaxCooldown))
	}
	return *v, nil
}

func cleanInterval(v int, what string) (int, error) {
	if v == 0 {
		return seconds(MinInterval), nil
	}
	if v < seconds(MinInterval) || v > seconds(MaxInterval) {
		return 0, invalidTrigger("%s must be between %d and %d seconds", what, seconds(MinInterval), seconds(MaxInterval))
	}
	return v, nil
}

func cleanEvent(in EventFilter) (EventFilter, error) {
	if len(in.Types) == 0 || len(in.Types) > MaxEventTypes {
		return in, invalidTrigger("an event trigger needs between 1 and %d event types", MaxEventTypes)
	}
	seen := map[string]bool{}
	types := make([]string, 0, len(in.Types))
	for _, t := range in.Types {
		switch {
		case !activity.WakesAgents(t):
			return in, invalidTrigger("%q is not an event type a trigger can read", t)
		case seen[t]:
			continue
		}
		seen[t] = true
		types = append(types, t)
	}
	in.Types = types
	for field, raw := range map[string]string{"dashboard_id": in.DashboardID, "folder_id": in.FolderID, "observation_id": in.ObservationID} {
		if raw == "" {
			continue
		}
		if _, err := db.ParseUUID(raw); err != nil {
			return in, invalidTrigger("%s must be a UUID", field)
		}
	}
	return in, nil
}

func cleanRule(in RuleFilter) (RuleFilter, error) {
	switch {
	case in.DatasourceUID == "" || len(in.DatasourceUID) > maxIdentifierRunes:
		return in, invalidTrigger("a rule needs the uid of one datasource")
	case !slices.Contains(signals.Signals, in.Signal):
		return in, invalidTrigger("signal must be one of %s", strings.Join(signals.Signals, ", "))
	case !signals.ValidService(in.Service):
		return in, invalidTrigger("service must be a service name of at most 200 letters, digits, spaces and _ . : / -")
	case !slices.Contains(comparison, in.Comparison):
		return in, invalidTrigger("comparison must be above or below")
	case in.Threshold != in.Threshold || in.Threshold > 1e12 || in.Threshold < -1e12:
		return in, invalidTrigger("threshold must be a number")
	case in.HoldSeconds < 0 || in.HoldSeconds > seconds(MaxHold):
		return in, invalidTrigger("hold_seconds must be between 0 and %d", seconds(MaxHold))
	}
	interval, err := cleanInterval(in.IntervalSeconds, "interval_seconds")
	in.IntervalSeconds = interval
	return in, err
}

func (s *Service) triggerBase(kind string, cooldown *int, state *string, current *dbsqlc.AgentTrigger) (cleanTrigger, error) {
	out := cleanTrigger{kind: kind, state: TriggerActive}
	if s.TriggersStartPaused && current == nil {
		out.state = TriggerPaused
	}
	fallback := seconds(DefaultCooldown)
	if kind == KindSchedule {
		fallback = 0
	}
	if current != nil {
		out.state, fallback = current.State, int(current.CooldownSeconds)
	}
	if state != nil {
		if *state != TriggerActive && *state != TriggerPaused {
			return out, invalidTrigger("state must be active or paused")
		}
		out.state = *state
	}
	var err error
	out.cooldown, err = cleanCooldown(cooldown, fallback)
	return out, err
}

func (s *Service) cleanTriggerOf(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, kind string, event *EventFilter, rule *RuleFilter, schedule *ScheduleFilter, cooldown *int, state *string, current *dbsqlc.AgentTrigger) (cleanTrigger, error) {
	out, err := s.triggerBase(kind, cooldown, state, current)
	if err != nil {
		return out, err
	}
	var kindErr error
	switch kind {
	case KindEvent:
		kindErr = s.cleanEventTrigger(ctx, owner, event, &out)
	case KindRule:
		kindErr = s.cleanRuleTrigger(ctx, owner, row, rule, &out)
	case KindSchedule:
		kindErr = cleanScheduleTrigger(schedule, &out)
	default:
		kindErr = invalidTrigger("kind must be one of %s", strings.Join(kinds, ", "))
	}
	return out, kindErr
}

func (s *Service) cleanEventTrigger(ctx context.Context, owner auth.Principal, event *EventFilter, out *cleanTrigger) error {
	if event == nil {
		return invalidTrigger("an event trigger needs an event filter")
	}
	clean, err := cleanEvent(*event)
	if err != nil {
		return err
	}
	if err := s.checkEventScope(ctx, owner, clean); err != nil {
		return err
	}
	out.event = &clean
	out.filter, err = json.Marshal(clean)
	return err
}

func (s *Service) cleanRuleTrigger(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, rule *RuleFilter, out *cleanTrigger) error {
	if rule == nil {
		return invalidTrigger("a rule trigger needs a rule")
	}
	clean, err := cleanRule(*rule)
	if err != nil {
		return err
	}
	if len(row.DatasourceUids) > 0 && !slices.Contains(row.DatasourceUids, clean.DatasourceUID) {
		return invalidTrigger("datasource %s is not one of this agent's datasources", clean.DatasourceUID)
	}
	if err := s.checkRuleRead(ctx, owner, clean); err != nil {
		return err
	}
	out.rule = &clean
	out.filter, err = json.Marshal(clean)
	return err
}

func cleanScheduleTrigger(schedule *ScheduleFilter, out *cleanTrigger) error {
	if schedule == nil {
		return invalidTrigger("a schedule trigger needs an interval")
	}
	interval, err := cleanInterval(schedule.IntervalSeconds, "interval_seconds")
	if err != nil {
		return err
	}
	out.schedule = &ScheduleFilter{IntervalSeconds: interval}
	out.filter, err = json.Marshal(out.schedule)
	return err
}

func (s *Service) checkEventScope(ctx context.Context, owner auth.Principal, f EventFilter) error {
	if f.FolderID != "" {
		id, _ := db.ParseUUID(f.FolderID)
		levels, err := s.Access.Levels(ctx, owner)
		if err != nil && !errors.Is(err, folders.ErrForbidden) {
			return err
		}
		if !levels.Of(id).View {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "folder " + f.FolderID + " does not exist or its owner cannot read it"}
		}
	}
	if f.ObservationID != "" {
		id, _ := db.ParseUUID(f.ObservationID)
		if _, err := s.Observations.Access(ctx, owner, id); err != nil {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "observation " + f.ObservationID + " does not exist or its owner cannot read it"}
		}
	}
	return nil
}

func (s *Service) ruleContext(ctx context.Context, owner auth.Principal) context.Context {
	access := datasource.Access{By: owner}
	if !access.Reads(datasource.AudienceAdmins) {
		access.Audience = datasource.AudienceEveryone
	}
	return datasource.WithAccess(ctx, access)
}

func (s *Service) checkRuleRead(ctx context.Context, owner auth.Principal, r RuleFilter) error {
	err := s.Rules.CheckSeries(s.ruleContext(ctx, owner), r.DatasourceUID, r.Signal)
	switch {
	case err == nil:
		return nil
	case signals.NotReadable(err):
		return &InvalidInputError{Code: CodeScopeNotRead, Message: "datasource " + r.DatasourceUID + " does not exist or its owner cannot read it", Cause: err}
	case signals.UnsupportedDatasource(err):
		return invalidTrigger("a rule reads span metrics from a Prometheus datasource, and %s is not one", r.DatasourceUID)
	}
	return err
}

func (s *Service) openTrigger(ctx context.Context, by auth.Principal, agentID, id pgtype.UUID) (dbsqlc.Agent, dbsqlc.AgentTrigger, error) {
	row, err := s.open(ctx, by, agentID)
	if err != nil {
		return dbsqlc.Agent{}, dbsqlc.AgentTrigger{}, err
	}
	t, err := s.store.db.Queries().GetAgentTrigger(ctx, dbsqlc.GetAgentTriggerParams{ID: id, AgentID: agentID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return row, dbsqlc.AgentTrigger{}, ErrTriggerNotFound
	case err != nil:
		return row, dbsqlc.AgentTrigger{}, fmt.Errorf("get custom agent trigger: %w", err)
	}
	return row, t, nil
}

func (s *Service) ListTriggers(ctx context.Context, by auth.Principal, agentID pgtype.UUID) ([]Trigger, error) {
	if _, err := s.openKept(ctx, by, agentID); err != nil {
		return nil, err
	}
	rows, err := s.store.db.Queries().ListAgentTriggers(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("list custom agent triggers: %w", err)
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	lasts, err := s.store.db.Queries().LastAgentTriggerFirings(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the last firing of each trigger: %w", err)
	}
	last := map[pgtype.UUID]dbsqlc.AgentTriggerFiring{}
	for _, f := range lasts {
		last[f.TriggerID] = f
	}
	out := make([]Trigger, len(rows))
	for i, r := range rows {
		out[i] = triggerOf(r)
		if f, ok := last[r.ID]; ok {
			fired := firingOf(f)
			out[i].Last = &fired
		}
	}
	return out, nil
}

func (s *Service) CreateTrigger(ctx context.Context, by auth.Principal, agentID pgtype.UUID, in TriggerInput) (Trigger, error) {
	row, err := s.open(ctx, by, agentID)
	if err != nil {
		return Trigger{}, err
	}
	if err := permit(by, row, ActionUpdate); err != nil {
		return Trigger{}, err
	}
	owner, err := s.ownerOf(ctx, by, row)
	if err != nil {
		return Trigger{}, err
	}
	params, err := s.prepareTrigger(ctx, owner, row, in)
	if err != nil {
		return Trigger{}, err
	}
	var created dbsqlc.AgentTrigger
	err = s.store.locked(ctx, agentID, func(dbsqlc.Agent) error { return nil }, func(q *dbsqlc.Queries, current dbsqlc.Agent) error {
		if err := q.LockAgentTriggers(ctx, workspace.LockKey(ctx, "agent_triggers")); err != nil {
			return err
		}
		if err := s.checkLimits(ctx, q, agentID, []string{params.Kind}); err != nil {
			return err
		}
		return s.store.bumpingTriggers(ctx, q, by, current, func() error {
			created, err = s.insertTrigger(ctx, q, current, params)
			return err
		})
	})
	if err != nil {
		return Trigger{}, err
	}
	return triggerOf(created), nil
}

func (s *Service) prepareTrigger(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, in TriggerInput) (dbsqlc.InsertAgentTriggerParams, error) {
	if s.TriggersStartPaused && in.State != nil && *in.State == TriggerActive {
		return dbsqlc.InsertAgentTriggerParams{}, invalidTrigger("a new trigger starts paused on a server with a real model provider; create it paused, then a user turns it on with an update (state active)")
	}
	clean, err := s.cleanTriggerOf(ctx, owner, row, in.Kind, in.Event, in.Rule, in.Schedule, in.CooldownSeconds, in.State, nil)
	if err != nil {
		return dbsqlc.InsertAgentTriggerParams{}, err
	}
	params := dbsqlc.InsertAgentTriggerParams{AgentID: row.ID, Kind: clean.kind, Filter: clean.filter, CooldownSeconds: httpapi.Int32(clean.cooldown), State: clean.state}
	return params, s.arm(ctx, &params, clean)
}

func (s *Service) insertTrigger(ctx context.Context, q *dbsqlc.Queries, agent dbsqlc.Agent, params dbsqlc.InsertAgentTriggerParams) (dbsqlc.AgentTrigger, error) {
	params.AgentID = agent.ID
	created, err := q.InsertAgentTrigger(ctx, params)
	if err != nil {
		return dbsqlc.AgentTrigger{}, err
	}
	return created, record(ctx, q, auditTriggerCreate, agent, map[string]any{"trigger_id": created.ID.String(), "trigger_kind": created.Kind})
}

func (s *Service) checkLimits(ctx context.Context, q *dbsqlc.Queries, agentID pgtype.UUID, adding []string) error {
	have, err := q.ListAgentTriggers(ctx, agentID)
	if err != nil {
		return err
	}
	if len(have)+len(adding) > MaxTriggersPerAgent {
		return &InvalidInputError{Code: CodeTriggerLimit, Message: fmt.Sprintf("an agent has at most %d triggers", MaxTriggersPerAgent)}
	}
	newRules := 0
	for _, kind := range adding {
		if kind == KindRule {
			newRules++
		}
	}
	if newRules == 0 {
		return nil
	}
	rules, err := q.CountRuleTriggers(ctx)
	if err != nil {
		return err
	}
	if int(rules)+newRules > MaxRulesPerWorkspace {
		return &InvalidInputError{Code: CodeTriggerLimit, Message: fmt.Sprintf("a workspace has at most %d rule triggers", MaxRulesPerWorkspace)}
	}
	return nil
}

func (s *Service) arm(ctx context.Context, params *dbsqlc.InsertAgentTriggerParams, clean cleanTrigger) error {
	now := s.now()
	switch clean.kind {
	case KindEvent:
		head, _, err := s.Activity.Start(ctx, "")
		if err != nil {
			return fmt.Errorf("read the activity position for a new trigger: %w", err)
		}
		params.CursorXid = pgtype.Uint64{Uint64: head.Xid(), Valid: true}
		params.CursorSeq = pgtype.Int8{Int64: head.Seq(), Valid: true}
	case KindRule:
		interval := time.Duration(clean.rule.IntervalSeconds) * time.Second
		params.NextDueAt = staggered(now, interval)
		params.RuleState = pgtype.Text{String: RuleOK, Valid: true}
	case KindSchedule:
		params.NextDueAt = pgtype.Timestamptz{Time: now.Add(time.Duration(clean.schedule.IntervalSeconds) * time.Second), Valid: true}
	}
	return nil
}

func (p TriggerPatch) fitsKind(kind string) bool {
	return (p.Event == nil || kind == KindEvent) && (p.Rule == nil || kind == KindRule) && (p.Schedule == nil || kind == KindSchedule)
}

func (p TriggerPatch) refilters() bool { return p.Event != nil || p.Rule != nil || p.Schedule != nil }

func (s *Service) UpdateTrigger(ctx context.Context, by auth.Principal, agentID, id pgtype.UUID, in TriggerPatch) (Trigger, error) {
	if in.empty() {
		return Trigger{}, ErrNothingChanged
	}
	row, current, err := s.openTrigger(ctx, by, agentID, id)
	if err != nil {
		return Trigger{}, err
	}
	if err := permit(by, row, ActionUpdate); err != nil {
		return Trigger{}, err
	}
	if !in.fitsKind(current.Kind) {
		return Trigger{}, invalidTrigger("a %s trigger cannot take a filter of another kind", current.Kind)
	}
	owner, err := s.ownerOf(ctx, by, row)
	if err != nil {
		return Trigger{}, err
	}
	clean, err := s.cleanTriggerOf(ctx, owner, row, current.Kind, orEvent(in.Event, current), orRule(in.Rule, current), orSchedule(in.Schedule, current), in.CooldownSeconds, in.State, &current)
	if err != nil {
		return Trigger{}, err
	}
	params := dbsqlc.UpdateAgentTriggerParams{
		ID: id, AgentID: agentID, Filter: clean.filter, CooldownSeconds: httpapi.Int32(clean.cooldown), State: clean.state,
		NextDueAt: current.NextDueAt, RuleState: current.RuleState, RuleSince: current.RuleSince, RuleFiringID: current.RuleFiringID, RuleValue: current.RuleValue,
	}
	resumed := current.State == TriggerPaused && clean.state == TriggerActive
	if in.refilters() || resumed {
		s.rearm(&params, clean)
	}
	updated, err := s.saveTriggerUpdate(ctx, by, params, updateAction(in, current, clean, resumed), resumed && clean.kind == KindEvent, current, clean.redefines(current))
	if errors.Is(err, pgx.ErrNoRows) {
		return Trigger{}, ErrTriggerNotFound
	}
	if err != nil {
		return Trigger{}, err
	}
	if current.RuleFiringID.Valid && !updated.RuleFiringID.Valid {
		s.Resolve(ctx, row, current.RuleFiringID, closingCause(resumed))
	}
	return triggerOf(updated), nil
}

func (c cleanTrigger) redefines(current dbsqlc.AgentTrigger) bool {
	return !sameJSON(c.filter, current.Filter) || c.cooldown != int(current.CooldownSeconds)
}

func sameJSON(a, b []byte) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}

func closingCause(resumed bool) string {
	if resumed {
		return resumedWhileFiring
	}
	return editedWhileFiring
}

func (s *Service) saveTriggerUpdate(ctx context.Context, by auth.Principal, params dbsqlc.UpdateAgentTriggerParams, action audit.Action, parkCursor bool, current dbsqlc.AgentTrigger, redefined bool) (dbsqlc.AgentTrigger, error) {
	var updated dbsqlc.AgentTrigger
	err := s.store.locked(ctx, params.AgentID, func(dbsqlc.Agent) error { return nil }, func(q *dbsqlc.Queries, parent dbsqlc.Agent) error {
		save := func() error {
			var err error
			if updated, err = q.UpdateAgentTrigger(ctx, params); err != nil {
				return err
			}
			if parkCursor {
				if err := s.parkTriggerCursor(ctx, q, params.ID); err != nil {
					return err
				}
			}
			if !redefined && params.State != current.State {
				change := shownChange{Changed: []string{"triggers"}, TriggerID: params.ID.String(), TriggerKind: current.Kind, TriggerState: params.State}
				return showAs(ctx, q, by, activity.TypeCustomAgentUpdated, action, parent, change, nil)
			}
			return record(ctx, q, action, parent, map[string]any{"trigger_id": params.ID.String(), "trigger_kind": current.Kind})
		}
		if redefined {
			return s.store.bumpingTriggers(ctx, q, by, parent, save)
		}
		return save()
	})
	return updated, err
}

func (s *Service) parkTriggerCursor(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) error {
	head, _, err := s.Activity.Start(ctx, "")
	if err != nil {
		return err
	}
	return q.SetAgentTriggerCursor(ctx, dbsqlc.SetAgentTriggerCursorParams{
		ID: id, CursorXid: pgtype.Uint64{Uint64: head.Xid(), Valid: true}, CursorSeq: head.Seq(),
	})
}

func updateAction(in TriggerPatch, current dbsqlc.AgentTrigger, clean cleanTrigger, resumed bool) audit.Action {
	onlyState := !in.refilters() && in.CooldownSeconds == nil
	switch {
	case onlyState && resumed:
		return auditTriggerResume
	case onlyState && current.State == TriggerActive && clean.state == TriggerPaused:
		return auditTriggerPause
	}
	return auditTriggerUpdate
}

func staggered(now time.Time, interval time.Duration) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: now.Add(rand.N(interval)), Valid: true} //nolint:gosec // staggering when triggers are due needs no secure randomness
}

func (s *Service) rearm(p *dbsqlc.UpdateAgentTriggerParams, clean cleanTrigger) {
	now := s.now()
	switch clean.kind {
	case KindRule:
		interval := time.Duration(clean.rule.IntervalSeconds) * time.Second
		p.NextDueAt = staggered(now, interval)
		p.RuleState = pgtype.Text{String: RuleOK, Valid: true}
		p.RuleSince, p.RuleValue, p.RuleFiringID = pgtype.Timestamptz{}, pgtype.Float8{}, pgtype.UUID{}
	case KindSchedule:
		p.NextDueAt = pgtype.Timestamptz{Time: now.Add(time.Duration(clean.schedule.IntervalSeconds) * time.Second), Valid: true}
	}
}

func orEvent(in *EventFilter, current dbsqlc.AgentTrigger) *EventFilter {
	if in != nil || current.Kind != KindEvent {
		return in
	}
	return decodeFilter[EventFilter](current.Filter)
}

func orRule(in *RuleFilter, current dbsqlc.AgentTrigger) *RuleFilter {
	if in != nil || current.Kind != KindRule {
		return in
	}
	return decodeFilter[RuleFilter](current.Filter)
}

func orSchedule(in *ScheduleFilter, current dbsqlc.AgentTrigger) *ScheduleFilter {
	if in != nil || current.Kind != KindSchedule {
		return in
	}
	return decodeFilter[ScheduleFilter](current.Filter)
}

func decodeFilter[T any](raw []byte) *T {
	var out T
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

func (s *Service) DeleteTrigger(ctx context.Context, by auth.Principal, agentID, id pgtype.UUID) error {
	row, current, err := s.openTrigger(ctx, by, agentID, id)
	if err != nil {
		return err
	}
	if err := permit(by, row, ActionUpdate); err != nil {
		return err
	}
	return s.store.locked(ctx, agentID, func(dbsqlc.Agent) error { return nil }, func(q *dbsqlc.Queries, parent dbsqlc.Agent) error {
		return s.store.bumpingTriggers(ctx, q, by, parent, func() error {
			gone, err := q.DeleteAgentTrigger(ctx, dbsqlc.DeleteAgentTriggerParams{ID: id, AgentID: agentID})
			switch {
			case err != nil:
				return err
			case gone == 0:
				return ErrTriggerNotFound
			}
			return record(ctx, q, auditTriggerDelete, parent, map[string]any{"trigger_id": id.String(), "trigger_kind": current.Kind})
		})
	})
}

func (s *Service) Wakes(ctx context.Context, by auth.Principal, agentID pgtype.UUID, trigger *pgtype.UUID, cursor string, limit int) ([]Firing, string, error) {
	if _, err := s.openKept(ctx, by, agentID); err != nil {
		return nil, "", err
	}
	after, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return nil, "", ErrInvalidCursor
	}
	params := dbsqlc.ListAgentTriggerFiringsParams{AgentID: agentID, RowLimit: httpapi.Int32(limit + 1)}
	if trigger != nil {
		params.TriggerID = *trigger
	}
	if after != nil {
		params.CursorFiredAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := s.store.db.Queries().ListAgentTriggerFirings(ctx, params)
	if err != nil {
		return nil, "", fmt.Errorf("list the wakes of a custom agent: %w", err)
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = httpapi.EncodeTimeCursor(rows[limit-1].FiredAt.Time, rows[limit-1].ID.String())
	}
	out := make([]Firing, len(rows))
	for i, r := range rows {
		out[i] = firingOf(r)
	}
	return out, next, nil
}

func triggerOf(r dbsqlc.AgentTrigger) Trigger {
	out := Trigger{
		ID: r.ID.String(), AgentID: r.AgentID.String(), Kind: r.Kind, CooldownSeconds: int(r.CooldownSeconds), State: r.State,
		NextDueAt: optionalTimestamp(r.NextDueAt), LastWokeAt: optionalTimestamp(r.LastWokeAt), CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time,
	}
	switch r.Kind {
	case KindEvent:
		out.Event = decodeFilter[EventFilter](r.Filter)
	case KindRule:
		out.Rule = decodeFilter[RuleFilter](r.Filter)
		out.RuleStatus = &RuleStatus{State: r.RuleState.String, Since: optionalTimestamp(r.RuleSince), CheckedAt: optionalTimestamp(r.RuleCheckedAt)}
		if r.RuleValue.Valid {
			out.RuleStatus.Value = &r.RuleValue.Float64
		}
	case KindSchedule:
		out.Schedule = decodeFilter[ScheduleFilter](r.Filter)
	}
	return out
}

func firingOf(f dbsqlc.AgentTriggerFiring) Firing {
	out := Firing{
		ID: f.ID.String(), AgentID: f.AgentID.String(), TriggerID: f.TriggerID.String(), TriggerKind: f.TriggerKind, FiredAt: f.FiredAt.Time,
		ResolvedAt: optionalTimestamp(f.ResolvedAt), Outcome: f.Outcome, Reason: f.Reason, Summary: f.Summary, Hop: int(f.Hop),
	}
	if f.RunID.Valid {
		out.RunID = f.RunID.String()
	}
	if f.MessageID.Valid {
		out.ThreadID = f.MessageID.String()
	}
	return out
}

func optionalTimestamp(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	at := t.Time
	return &at
}
