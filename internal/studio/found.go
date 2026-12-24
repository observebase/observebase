package studio

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
)

type foundRecord struct {
	Name        string   `json:"name"`
	TriggerID   string   `json:"trigger_id"`
	RunID       string   `json:"run_id"`
	ChatID      string   `json:"chat_id,omitempty"`
	ThreadID    string   `json:"thread_id,omitempty"`
	Hop         int      `json:"hop"`
	Observation string   `json:"observation_id,omitempty"`
	Text        string   `json:"text"`
	Notify      []string `json:"notify"`
}

func (s *Service) RunEnded(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) error {
	agent := revisions.RunScopeOf(run).Agent
	if agent == nil || agent.TriggerID == "" || run.ContinuesID.Valid || revisions.State(run.State) != revisions.StateSucceeded {
		return nil
	}
	title, err := q.RunReportedFinding(ctx, run.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("read the finding of a woken run: %w", err)
	}
	agentID, err := db.ParseUUID(agent.ID)
	if err != nil {
		return nil
	}
	row, err := q.GetCustomAgent(ctx, agentID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("get the custom agent of a woken run: %w", err)
	}
	recipients, err := q.AgentTriggerRecipients(ctx, dbsqlc.AgentTriggerRecipientsParams{UserIds: row.TellUserIds, TeamIds: row.TellTeamIds})
	if err != nil {
		return fmt.Errorf("find who to tell about a finding: %w", err)
	}
	if len(recipients) == 0 {
		return nil
	}
	observation := row.ObservationID
	if !observation.Valid {
		observation = run.ObservationID
	}
	_, err = activity.Append(ctx, q, activity.Entry{
		Type:     activity.TypeCustomAgentFound,
		TargetID: row.ID,
		Owner:    activity.OnObservation(observation),
		Actor:    activity.By(ctx, auth.Principal{Kind: auth.PrincipalKind(row.OwnerKind), ID: row.OwnerID.String()}),
		Data:     foundData(row, agent, run, observation, title, recipients),
	}, nil)
	return err
}

func foundData(row dbsqlc.Agent, agent *revisions.AgentScope, run revisions.Run, observation pgtype.UUID, title string, recipients []pgtype.UUID) foundRecord {
	d := foundRecord{
		Name: row.Name, TriggerID: agent.TriggerID, RunID: run.ID.String(), Hop: agent.Hop,
		Text: shorten(title, maxSummaryRunes), Notify: make([]string, len(recipients)),
	}
	for i, r := range recipients {
		d.Notify[i] = r.String()
	}
	if run.ConversationID.Valid {
		d.ChatID = run.ConversationID.String()
	}
	if run.ThreadID.Valid {
		d.ThreadID = run.ThreadID.String()
	}
	if observation.Valid {
		d.Observation = observation.String()
	}
	return d
}
