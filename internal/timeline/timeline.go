package timeline

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type Kind string

const (
	KindAlertOpened   Kind = "alert_opened"
	KindAlertResolved Kind = "alert_resolved"
	KindVerdict       Kind = "verdict"
	KindRecovery      Kind = "recovery"
	KindResolved      Kind = "resolved"
	KindReopened      Kind = "reopened"
	KindFinding       Kind = "finding"
	KindMessage       Kind = "message"
	KindDeploy        Kind = "deploy"

	MaxTextRunes = 500
)

type Entry struct {
	ObservationID pgtype.UUID
	Kind          Kind
	At            time.Time
	Text          string
	Outcome       string
	AlertID       pgtype.UUID
	RunID         pgtype.UUID
	Key           string
	Actor         actor.Actor
}

func Add(ctx context.Context, q *dbsqlc.Queries, e Entry) error {
	by, err := e.Actor.Columns()
	if err != nil {
		return fmt.Errorf("timeline actor: %w", err)
	}
	run := e.RunID
	if !run.Valid {
		run = by.RunID
	}
	err = q.AddObservationEntry(ctx, dbsqlc.AddObservationEntryParams{
		ObservationID: e.ObservationID, Kind: string(e.Kind), HappenedAt: pgtype.Timestamptz{Time: e.At, Valid: true},
		Text: shorten(e.Text), Outcome: pgtype.Text{String: e.Outcome, Valid: e.Outcome != ""}, AlertID: e.AlertID, RunID: run, Key: e.Key,
		CreatedByKind: by.Kind, CreatedByID: by.ID, CreatedByName: by.Name, Origin: by.Origin, OriginClient: by.Client,
	})
	if err != nil {
		return fmt.Errorf("add a timeline entry: %w", err)
	}
	return nil
}

func HoldAlert(ctx context.Context, q *dbsqlc.Queries, alertID pgtype.UUID, since time.Time) ([]pgtype.UUID, error) {
	holding, err := q.HoldObservationsOfAlert(ctx, dbsqlc.HoldObservationsOfAlertParams{AlertID: alertID, Since: pgtype.Timestamptz{Time: since, Valid: true}})
	if err != nil {
		return nil, fmt.Errorf("lock the observations of an alert: %w", err)
	}
	return holding, nil
}

func AddToAlert(ctx context.Context, q *dbsqlc.Queries, alertID pgtype.UUID, since time.Time, e Entry) error {
	holding, err := HoldAlert(ctx, q, alertID, since)
	if err != nil {
		return err
	}
	e.AlertID = alertID
	for _, id := range holding {
		e.ObservationID = id
		if err := Add(ctx, q, e); err != nil {
			return err
		}
	}
	return nil
}

func HoldReports(ctx context.Context, q *dbsqlc.Queries, sourceID pgtype.UUID, fingerprints []string) error {
	if err := q.HoldObservationsOfReports(ctx, dbsqlc.HoldObservationsOfReportsParams{SourceID: sourceID, Fingerprints: fingerprints}); err != nil {
		return fmt.Errorf("lock the observations of reported alerts: %w", err)
	}
	return nil
}

func AlertChanged(ctx context.Context, q *dbsqlc.Queries, alertID pgtype.UUID) error {
	if err := q.AddAlertChangeEntries(ctx, alertID); err != nil {
		return fmt.Errorf("add an alert's change to its timelines: %w", err)
	}
	return nil
}

func RunOpened(ctx context.Context, q *dbsqlc.Queries, observationID, runID pgtype.UUID) error {
	if err := q.AddRunAlertEntries(ctx, dbsqlc.AddRunAlertEntriesParams{ObservationID: observationID, RunID: runID}); err != nil {
		return fmt.Errorf("add the alerts of a run to the timeline: %w", err)
	}
	return nil
}

func shorten(text string) string {
	line := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(line) <= MaxTextRunes {
		return line
	}
	return string([]rune(line)[:MaxTextRunes-1]) + "…"
}
