package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/timeline"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	ActNow   = "act_now"
	ActLater = "act_later"
	FixAlert = "fix_alert"

	maxReasonRunes = 300
	maxVerdicts    = 20
)

type Verdict struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

type VerdictOn struct {
	AlertID pgtype.UUID
	Verdict Verdict
}

type Given struct {
	Verdict
	RunID         string
	ObservationID string
	AgentName     string
	At            time.Time
}

type verdictEvent struct {
	eventData
	Verdict string `json:"verdict"`
	RunID   string `json:"run_id"`
}

func (v Verdict) Check() (Verdict, error) {
	if !slices.Contains([]string{ActNow, ActLater, FixAlert}, v.Action) {
		return Verdict{}, errors.New("verdict.action must be act_now, act_later or fix_alert")
	}
	reason, err := usertext.Clean("verdict.reason", strings.TrimSpace(v.Reason), usertext.Line(maxReasonRunes))
	if err != nil {
		return Verdict{}, err
	}
	return Verdict{Action: v.Action, Reason: reason}, nil
}

func GiveVerdict(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, on VerdictOn, runID, observationID pgtype.UUID) error {
	if !observationID.Valid {
		return nil
	}
	alert, err := q.GetAlert(ctx, on.AlertID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("read the alert of a verdict: %w", err)
	}
	err = timeline.Add(ctx, q, timeline.Entry{
		ObservationID: observationID, Kind: timeline.KindVerdict, At: time.Now(), Text: on.Verdict.Reason, Outcome: on.Verdict.Action,
		AlertID: alert.ID, RunID: runID, Key: "verdict:" + runID.String(), Actor: by,
	})
	if err != nil {
		return err
	}
	if err := q.InsertAlertVerdict(ctx, dbsqlc.InsertAlertVerdictParams{RunID: runID, AlertID: alert.ID, Verdict: on.Verdict.Action, Reason: on.Verdict.Reason}); err != nil {
		return fmt.Errorf("store a verdict: %w", err)
	}
	if kept, err := folders.RunAnswerKeptWithAdmins(ctx, q, runID); err != nil || kept {
		return err
	}
	_, err = activity.Append(ctx, q, activity.Entry{
		Type: activity.TypeAlertVerdictGiven, TargetID: alert.ID, Owner: activity.OnObservation(observationID), Actor: by,
		Data: verdictEvent{eventData: eventDataOf(alert), Verdict: on.Verdict.Action, RunID: runID.String()},
	}, nil)
	return err
}

func (s *Service) Verdicts(ctx context.Context, by auth.Principal, id pgtype.UUID) ([]Given, error) {
	return s.verdicts(ctx, by, id, by.Role.AtLeast(auth.RoleAdmin))
}

func (s *Service) verdicts(ctx context.Context, by auth.Principal, id pgtype.UUID, adminOnlyToo bool) ([]Given, error) {
	levels, err := s.access.Levels(ctx, by)
	if err != nil && !errors.Is(err, folders.ErrForbidden) {
		return nil, err
	}
	rows, err := s.store.db.Queries().ListAlertVerdicts(ctx, dbsqlc.ListAlertVerdictsParams{AlertID: id, Folders: levels.Visible(), AdminOnlyToo: adminOnlyToo, RowLimit: maxVerdicts})
	if err != nil {
		return nil, fmt.Errorf("list the verdicts on an alert: %w", err)
	}
	out := make([]Given, len(rows))
	for i, row := range rows {
		out[i] = Given{
			Verdict: Verdict{Action: row.Verdict, Reason: row.Reason}, RunID: row.RunID.String(), ObservationID: row.ObservationID.String(),
			AgentName: row.AgentName, At: row.CreatedAt.Time.UTC(),
		}
	}
	return out, nil
}
