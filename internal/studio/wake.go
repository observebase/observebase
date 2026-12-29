package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	OutcomeWoke    = "woke"
	OutcomeRefused = "refused"

	ReasonHopLimit      = "hop_limit"
	ReasonCooldown      = "cooldown"
	ReasonDuplicate     = "duplicate"
	ReasonBudgetSpent   = "budget_spent"
	ReasonModelUnpriced = "model_unpriced"
	ReasonStartFailed   = "start_failed"
	ReasonTooManyAlerts = "too_many_alerts"

	ReasonOwnerBelowEditor = "owner_below_editor"

	ReasonBuiltinAgentOff = "builtin_agent_off"

	maxSummaryRunes   = 300
	minRefusalSpacing = 10 * time.Minute
)

var refusalTexts = map[string]string{
	string(StatePaused):            "the agent is paused",
	string(StatePausedBudget):      "the agent has used its monthly budget",
	string(StatePausedAdmin):       "an Admin paused every custom agent",
	string(StateStoppedLostAccess): "the agent's owner lost access to part of its scope",
	string(StateUnreachable):       "the agent did not answer at its endpoint",
	ReasonHopLimit:                 "the chain of agents waking agents reached its limit of 3",
	ReasonCooldown:                 "the trigger is cooling down after its last wake",
	ReasonDuplicate:                "the same cause already woke the agent a moment ago",
	ReasonBudgetSpent:              "the agent has used its monthly budget",
	ReasonModelUnpriced:            "the agent's model has no price, so its budget cannot be enforced",
	ReasonTooManyAlerts:            "the trigger already woke the agent for 10 other alerts within its cooldown",
	ReasonStartFailed:              "the run could not be queued",
	ReasonOwnerBelowEditor:         "the agent runs as its owner, who no longer has the Editor role; it runs again once they do",
	ReasonBuiltinAgentOff:          "the built-in agent is off",
}

func ReasonText(code string) string { return refusalTexts[code] }

func refusalText(reason string, c Cause, now time.Time) string {
	last := c.Trigger.LastWokeAt
	if reason != ReasonCooldown || !last.Valid {
		return ReasonText(reason)
	}
	until := cooldownStart(c.Trigger).Add(time.Duration(c.Trigger.CooldownSeconds) * time.Second)
	return fmt.Sprintf("the trigger woke the agent %s ago and is cooling down until %s", elapsed(now.Sub(last.Time)), until.UTC().Format("15:04 UTC"))
}

func elapsed(d time.Duration) string {
	d = d.Round(time.Minute)
	hours, minutes := int(d.Hours()), int(d.Minutes())%60
	switch {
	case d < time.Minute:
		return "under a minute"
	case hours == 0:
		return fmt.Sprintf("%dm", minutes)
	case minutes == 0:
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh%dm", hours, minutes)
}

type Cause struct {
	Trigger     dbsqlc.AgentTrigger
	Summary     string
	TriggerText string
	Value       string
	Key         string
	Hop         int
	Episode     bool
	Alert       *revisions.ContextRef
}

func wakePrompt(c Cause) string {
	if summary := strings.TrimSpace(shorten(c.Summary, maxSummaryRunes)); summary != "" {
		return "Woken: " + summary
	}
	return "Woken by a trigger"
}

func shorten(text string, runes int) string {
	if utf8.RuneCountInString(text) <= runes {
		return text
	}
	return string([]rune(text)[:runes-1]) + "…"
}

func (s *Service) Wake(ctx context.Context, c Cause) (dbsqlc.AgentTriggerFiring, error) {
	row, err := s.store.get(ctx, c.Trigger.AgentID)
	if err != nil {
		return dbsqlc.AgentTriggerFiring{}, err
	}
	if row, err = s.withLiveObservation(ctx, s.store.db.Queries(), row); err != nil {
		return dbsqlc.AgentTriggerFiring{}, err
	}
	hop := c.Hop + 1
	reason, owner, err := s.admit(ctx, row, c, hop)
	if err != nil {
		return dbsqlc.AgentTriggerFiring{}, err
	}
	now := s.now()
	if reason != "" && s.recentlyRefused(ctx, c.Trigger, reason, now) {
		return dbsqlc.AgentTriggerFiring{}, nil
	}
	var run revisions.Started
	if reason == "" {
		run, err = s.queueRun(ctx, owner, row, runVia{triggerID: c.Trigger.ID.String(), triggerKind: c.Trigger.Kind, triggerText: c.TriggerText, value: c.Value, summary: c.Summary, hop: hop, cause: wakePrompt(c), about: c.Alert, still: stillWakeable})
		if err != nil {
			reason = s.queueRefusal(ctx, row, c.Trigger, err)
		}
	}
	params := dbsqlc.InsertAgentTriggerFiringParams{
		AgentID: row.ID, TriggerID: c.Trigger.ID, TriggerKind: c.Trigger.Kind, Outcome: OutcomeWoke, Reason: reason,
		Summary: shorten(c.Summary, maxSummaryRunes), DedupeKey: c.Key, Hop: httpapi.Int32(hop),
	}
	if reason != "" {
		params.Outcome = OutcomeRefused
	} else {
		params.RunID = run.ID
		s.addEpisode(ctx, owner, row, c, run.ID.String(), now, &params)
	}
	firing, err := s.recordFiring(ctx, owner, row, c, params, run.MessageID, now)
	if err != nil && params.Outcome == OutcomeWoke {
		s.Logger.ErrorContext(ctx, "wake was not recorded after its run was queued", logattrs.Failure(failWakeRecord, err,
			slog.String("trigger_id", c.Trigger.ID.String()), slog.String("run_id", run.ID.String()))...)
		woke := dbsqlc.AgentTriggerFiring{AgentID: row.ID, TriggerID: c.Trigger.ID, Outcome: OutcomeWoke, RunID: run.ID}
		return woke, fmt.Errorf("%w: %w", errFiringUnrecorded, err)
	}
	return firing, err
}

var errFiringUnrecorded = errors.New("the run was queued but its firing was not recorded")

func (s *Service) wakeWithoutReplay(ctx context.Context, c Cause) (dbsqlc.AgentTriggerFiring, error) {
	firing, err := s.Wake(ctx, c)
	if errors.Is(err, errFiringUnrecorded) {
		return firing, nil
	}
	return firing, err
}

func (s *Service) admit(ctx context.Context, row dbsqlc.Agent, c Cause, hop int) (string, auth.Principal, error) {
	switch {
	case s.offFor(ctx, row):
		return ReasonBuiltinAgentOff, auth.Principal{}, nil
	case hop > MaxHops:
		return ReasonHopLimit, auth.Principal{}, nil
	case noWakeReason(State(row.State)) != "":
		return row.State, auth.Principal{}, nil
	}
	if reason, err := s.repeated(ctx, c); err != nil || reason != "" {
		return reason, auth.Principal{}, err
	}
	owner, err := s.prepareRun(ctx, auth.Principal{}, row)
	if err != nil {
		reason, known := preparationRefusal(err)
		if !known {
			return "", auth.Principal{}, err
		}
		return reason, auth.Principal{}, nil
	}
	return "", owner, nil
}

func (s *Service) repeated(ctx context.Context, c Cause) (string, error) {
	now := s.now()
	cooldown := time.Duration(c.Trigger.CooldownSeconds) * time.Second
	if c.Alert == nil && c.Trigger.LastWokeAt.Valid && cooldown > 0 && now.Before(cooldownStart(c.Trigger).Add(cooldown)) {
		return ReasonCooldown, nil
	}
	window := dedupeWindow
	if c.Alert != nil {
		window = alertWindow(cooldown)
	}
	since := pgtype.Timestamptz{Time: now.Add(-window), Valid: true}
	if c.Key != "" {
		dup, err := s.store.db.Queries().AgentTriggerWokeSince(ctx, dbsqlc.AgentTriggerWokeSinceParams{
			TriggerID: c.Trigger.ID, DedupeKey: c.Key, Since: since,
		})
		switch {
		case err != nil:
			return "", fmt.Errorf("check for a duplicate wake: %w", err)
		case dup:
			return ReasonDuplicate, nil
		}
	}
	if c.Alert != nil {
		woke, err := s.store.db.Queries().CountAlertWakesSince(ctx, dbsqlc.CountAlertWakesSinceParams{TriggerID: c.Trigger.ID, Since: since})
		switch {
		case err != nil:
			return "", fmt.Errorf("count the alerts that woke an agent: %w", err)
		case woke >= MaxAlertWakes:
			return ReasonTooManyAlerts, nil
		}
	}
	return "", nil
}

func cooldownStart(t dbsqlc.AgentTrigger) time.Time {
	if t.Kind == KindSchedule {
		return t.LastWokeAt.Time.Truncate(time.Minute)
	}
	return t.LastWokeAt.Time
}

func alertWindow(cooldown time.Duration) time.Duration { return max(cooldown, dedupeWindow) }

func noWakeReason(state State) string {
	if state == StatePausedAdmin {
		return "is paused by an Admin, so only a user's Run now starts it"
	}
	return noRunReasons[state]
}

func stillWakeable(current dbsqlc.Agent) error {
	why := noWakeReason(State(current.State))
	if why == "" {
		return nil
	}
	return &lifecycle.Refusal{Machine: Machine.Name, State: current.State, Action: string(ActionRun), Reason: why, Cause: errors.New(current.Name + " " + why)}
}

func (s *Service) queueRefusal(ctx context.Context, row dbsqlc.Agent, trigger dbsqlc.AgentTrigger, err error) string {
	var refusal *lifecycle.Refusal
	if errors.As(err, &refusal) {
		return refusal.State
	}
	if reason, known := preparationRefusal(err); known {
		return reason
	}
	s.Logger.WarnContext(ctx, "trigger could not queue its run",
		slog.String("custom_agent_id", row.ID.String()), slog.String("trigger_id", trigger.ID.String()), slog.Any("cause", err))
	return ReasonStartFailed
}

func preparationRefusal(err error) (string, bool) {
	var refused *InvalidInputError
	if !errors.As(err, &refused) {
		return "", false
	}
	switch refused.Code {
	case CodeStopped:
		return string(StateStoppedLostAccess), true
	case ReasonOwnerBelowEditor:
		return ReasonOwnerBelowEditor, true
	case CodeBudgetSpent:
		return ReasonBudgetSpent, true
	case CodeModelUnpriced:
		return ReasonModelUnpriced, true
	}
	return "", false
}

func (s *Service) recentlyRefused(ctx context.Context, t dbsqlc.AgentTrigger, reason string, now time.Time) bool {
	if reason != ReasonTooManyAlerts {
		reason = ""
	}
	spacing := max(time.Duration(t.CooldownSeconds)*time.Second, minRefusalSpacing)
	recent, err := s.store.db.Queries().AgentTriggerRefusedSince(ctx, dbsqlc.AgentTriggerRefusedSinceParams{
		TriggerID: t.ID, Reason: reason, Since: pgtype.Timestamptz{Time: now.Add(-spacing), Valid: true},
	})
	return err == nil && recent
}

func (s *Service) addEpisode(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, c Cause, runID string, now time.Time, params *dbsqlc.InsertAgentTriggerFiringParams) {
	if !c.Episode || !row.ObservationID.Valid {
		return
	}
	body, err := json.Marshal(map[string]string{"markdown": episodeText(row.Name, c.Summary, runID, now, nil)})
	if err != nil {
		return
	}
	block, err := s.Observations.AddBlock(ctx, owner, row.ObservationID, observations.BlockInput{Kind: observations.KindText, Body: body, Width: observations.WidthFull})
	if err != nil {
		s.Logger.WarnContext(ctx, "episode section was not added to the observation",
			slog.String("custom_agent_id", row.ID.String()), slog.Any("cause", err))
		return
	}
	var id pgtype.UUID
	if id.Scan(block.ID) != nil {
		return
	}
	params.BlockID = id
	params.BlockVersion = pgtype.Int4{Int32: httpapi.Int32(block.Version), Valid: true}
}

const (
	resumedWhileFiring = "the trigger was resumed while its rule was still firing"
	editedWhileFiring  = "the rule was edited while it was still firing"
)

type episodeEnd struct {
	at    time.Time
	cause string
}

func runIDOf(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return id.String()
}

func episodeText(agent, summary, runID string, firedAt time.Time, end *episodeEnd) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s: %s\n\nFired at %s.", agent, summary, firedAt.UTC().Format("2006-01-02 15:04 UTC"))
	if runID != "" {
		fmt.Fprintf(&b, " [Open the run](/c/%s)", runID)
	}
	if end == nil {
		return b.String()
	}
	at, after := end.at.UTC().Format("2006-01-02 15:04 UTC"), end.at.Sub(firedAt).Round(time.Minute)
	if end.cause == "" {
		fmt.Fprintf(&b, "\n\nBack to ok at %s, after %s.", at, after)
	} else {
		fmt.Fprintf(&b, "\n\nClosed at %s, after %s: %s.", at, after, end.cause)
	}
	return b.String()
}

func (s *Service) recordFiring(ctx context.Context, owner auth.Principal, row dbsqlc.Agent, c Cause, params dbsqlc.InsertAgentTriggerFiringParams, runMessage pgtype.UUID, now time.Time) (dbsqlc.AgentTriggerFiring, error) {
	notify, err := s.toldOfWake(ctx, row, params.Outcome)
	if err != nil {
		return dbsqlc.AgentTriggerFiring{}, err
	}
	observation := s.observationForRecord(ctx, owner, row)
	who := owner
	if who.ID == "" {
		who = auth.Principal{Kind: auth.PrincipalKind(row.OwnerKind), ID: row.OwnerID.String()}
	}
	var firing dbsqlc.AgentTriggerFiring
	err = s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		if firing, err = q.InsertAgentTriggerFiring(ctx, params); err != nil {
			return err
		}
		if params.Outcome == OutcomeWoke && runMessage.Valid {
			if err := q.LinkFiringToItsMessage(ctx, dbsqlc.LinkFiringToItsMessageParams{FiringID: firing.ID, MessageID: runMessage}); err != nil {
				return err
			}
		}
		if params.Outcome == OutcomeWoke {
			if err := q.SetAgentTriggerWoke(ctx, dbsqlc.SetAgentTriggerWokeParams{ID: c.Trigger.ID, WokeAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
				return err
			}
		}
		_, err = activity.Append(ctx, q, activity.Entry{
			Type:     activityTypeOf(params.Outcome),
			TargetID: row.ID,
			Owner:    activity.OnObservation(observation),
			Actor:    activity.By(ctx, who),
			Data:     wakeData(row, c, firing, params, notify, observation, now),
		}, nil)
		return err
	})
	if err != nil {
		return dbsqlc.AgentTriggerFiring{}, fmt.Errorf("record a wake of a custom agent: %w", err)
	}
	return firing, nil
}

func (s *Service) toldOfWake(ctx context.Context, row dbsqlc.Agent, outcome string) ([]string, error) {
	if outcome == OutcomeWoke {
		return []string{}, nil
	}
	recipients, err := s.store.db.Queries().AgentTriggerRecipients(ctx, dbsqlc.AgentTriggerRecipientsParams{UserIds: row.TellUserIds, TeamIds: row.TellTeamIds})
	if err != nil {
		return nil, fmt.Errorf("find who to tell about a wake: %w", err)
	}
	notify := make([]string, len(recipients))
	for i, r := range recipients {
		notify[i] = r.String()
	}
	return notify, nil
}

func (s *Service) observationForRecord(ctx context.Context, owner auth.Principal, row dbsqlc.Agent) pgtype.UUID {
	if row.ObservationID.Valid {
		return row.ObservationID
	}
	if owner.ID == "" {
		return pgtype.UUID{}
	}
	id, err := s.observationOf(ctx, owner, row)
	if err != nil {
		return pgtype.UUID{}
	}
	return id
}

func activityTypeOf(outcome string) string {
	if outcome == OutcomeWoke {
		return activity.TypeCustomAgentWoke
	}
	return activity.TypeCustomAgentWakeRefused
}

type wakeRecord struct {
	Name        string   `json:"name"`
	TriggerID   string   `json:"trigger_id"`
	TriggerKind string   `json:"trigger_kind"`
	FiringID    string   `json:"firing_id"`
	Reason      string   `json:"reason,omitempty"`
	RunID       string   `json:"run_id,omitempty"`
	Hop         int      `json:"hop"`
	Observation string   `json:"observation_id,omitempty"`
	Text        string   `json:"text"`
	Notify      []string `json:"notify"`
}

func wakeData(row dbsqlc.Agent, c Cause, firing dbsqlc.AgentTriggerFiring, params dbsqlc.InsertAgentTriggerFiringParams, notify []string, observation pgtype.UUID, now time.Time) wakeRecord {
	d := wakeRecord{
		Name: row.Name, TriggerID: c.Trigger.ID.String(), TriggerKind: c.Trigger.Kind, FiringID: firing.ID.String(),
		Reason: params.Reason, Hop: int(params.Hop), Notify: notify,
	}
	if observation.Valid {
		d.Observation = observation.String()
	}
	if params.RunID.Valid {
		d.RunID = params.RunID.String()
	}
	if params.Outcome == OutcomeWoke {
		d.Text = "Woke " + row.Name + ": " + params.Summary
	} else {
		d.Text = "Did not wake " + row.Name + " (" + refusalText(params.Reason, c, now) + "): " + params.Summary
	}
	return d
}

func (s *Service) Resolve(ctx context.Context, row dbsqlc.Agent, firingID pgtype.UUID, cause string) {
	firing, err := s.store.db.Queries().GetAgentTriggerFiring(ctx, firingID)
	if err != nil {
		return
	}
	now := s.now()
	version := firing.BlockVersion
	if firing.BlockID.Valid && firing.BlockVersion.Valid {
		version = s.closeEpisode(ctx, row, firing, episodeEnd{at: now, cause: cause})
	}
	err = s.store.db.Queries().ResolveAgentTriggerFiring(ctx, dbsqlc.ResolveAgentTriggerFiringParams{
		ID: firingID, ResolvedAt: pgtype.Timestamptz{Time: now, Valid: true}, BlockVersion: version,
	})
	if err != nil {
		s.Logger.WarnContext(ctx, "firing was not marked resolved", slog.String("firing_id", firingID.String()), slog.Any("cause", err))
	}
}

func (s *Service) closeEpisode(ctx context.Context, row dbsqlc.Agent, firing dbsqlc.AgentTriggerFiring, end episodeEnd) pgtype.Int4 {
	owner, err := s.ownerOf(ctx, auth.Principal{}, row)
	if err != nil {
		return firing.BlockVersion
	}
	body, err := json.Marshal(map[string]string{"markdown": episodeText(row.Name, firing.Summary, runIDOf(firing.RunID), firing.FiredAt.Time, &end)})
	if err != nil {
		return firing.BlockVersion
	}
	block, err := s.Observations.UpdateBlock(ctx, owner, firing.BlockID, observations.BlockChange{Version: int(firing.BlockVersion.Int32), Body: body})
	if err != nil {
		s.Logger.WarnContext(ctx, "episode section was not closed",
			slog.String("custom_agent_id", row.ID.String()), slog.Any("cause", err))
		return firing.BlockVersion
	}
	return pgtype.Int4{Int32: httpapi.Int32(block.Version), Valid: true}
}
