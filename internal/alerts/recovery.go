package alerts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/timeline"
)

const (
	RecoveryPending  = "pending"
	Recovered        = "recovered"
	NotRecovered     = "not_recovered"
	RecoveryUnknown  = "unknown"
	recoveryDelay    = 10 * time.Minute
	recoveriesAtOnce = 100
)

type Recovery struct {
	Result string
	At     time.Time
}

type recoveryJSON struct {
	Result string `json:"result"`
	At     string `json:"at"`
}

type recoveryEvent struct {
	eventData
	Result string `json:"result"`
}

type Recheck func(ctx context.Context, ruleID pgtype.UUID, fingerprint string) (string, error)

func CheckAfterAction(ctx context.Context, q *dbsqlc.Queries, runID pgtype.UUID) error {
	about, err := q.ListAlertsToCheckOfRun(ctx, runID)
	if err != nil {
		return fmt.Errorf("list the alerts of a run: %w", err)
	}
	due := time.Now().Add(recoveryDelay)
	var failed error
	for _, id := range about {
		_, err := q.SetAlertRecovery(ctx, dbsqlc.SetAlertRecoveryParams{ID: id, Recovery: pgtype.Text{String: RecoveryPending, Valid: true}, RecoveryAt: timestamp(&due)})
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("plan a check of alert %s: %w", id.String(), err))
		}
	}
	return failed
}

func (s *Service) CheckRecoveries(ctx context.Context, recheck Recheck) error {
	now := s.now().UTC()
	due, err := s.store.db.Queries().ListDueAlertRecoveries(ctx, dbsqlc.ListDueAlertRecoveriesParams{Now: timestamp(&now), RowLimit: httpapi.Int32(recoveriesAtOnce)})
	if err != nil {
		return fmt.Errorf("list due recovery checks: %w", err)
	}
	var failed error
	for _, row := range due {
		if err := s.checkRecovery(ctx, row, recheck, now); err != nil {
			failed = errors.Join(failed, fmt.Errorf("check the recovery from alert %s: %w", row.ID.String(), err))
		}
	}
	return failed
}

func (s *Service) checkRecovery(ctx context.Context, row dbsqlc.Alert, recheck Recheck, now time.Time) error {
	result := Recovered
	if row.State == StateFiring {
		result = NotRecovered
	}
	if row.SourceKind == SourceRule {
		var err error
		if result, err = recheck(ctx, row.SourceID, row.Fingerprint); err != nil {
			return err
		}
	}
	return s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := timeline.HoldAlert(ctx, q, row.ID, row.StartedAt.Time); err != nil {
			return err
		}
		checked, err := q.FinishAlertRecovery(ctx, dbsqlc.FinishAlertRecoveryParams{ID: row.ID, DueAt: row.RecoveryAt, Recovery: result, CheckedAt: timestamp(&now)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return tellRecovery(ctx, q, actor.FromColumns(actor.Columns{Kind: row.SourceKind, ID: row.SourceID, Name: row.SourceName}), checked, row.StartedAt.Time)
	})
}

func followRecovery(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, row dbsqlc.Alert, changed change, since, now time.Time) error {
	params := dbsqlc.SetAlertRecoveryParams{ID: row.ID}
	switch {
	case changed == resolves:
		due := now.Add(recoveryDelay)
		params.Recovery, params.RecoveryAt = pgtype.Text{String: RecoveryPending, Valid: true}, timestamp(&due)
	case row.Recovery.String == RecoveryPending && now.Before(row.RecoveryAt.Time):
		params.Recovery, params.RecoveryAt = pgtype.Text{String: NotRecovered, Valid: true}, timestamp(&now)
	case !row.Recovery.Valid:
		return nil
	}
	set, err := q.SetAlertRecovery(ctx, params)
	if err != nil || set.Recovery.String != NotRecovered {
		return err
	}
	return tellRecovery(ctx, q, by, set, since)
}

func tellRecovery(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, row dbsqlc.Alert, since time.Time) error {
	err := timeline.AddToAlert(ctx, q, row.ID, since, timeline.Entry{
		Kind: timeline.KindRecovery, At: row.RecoveryAt.Time, Text: row.Title, Outcome: row.Recovery.String,
		Key: "recovery:" + row.ID.String() + ":" + row.RecoveryAt.Time.UTC().Format(time.RFC3339Nano), Actor: by,
	})
	if err != nil {
		return err
	}
	_, err = activity.Append(ctx, q, activity.Entry{
		Type: activity.TypeAlertRecoveryChecked, TargetID: row.ID, Owner: activity.General(), Actor: by,
		Data: recoveryEvent{eventData: eventDataOf(row), Result: row.Recovery.String},
	}, nil)
	return err
}

func recoveryOf(row dbsqlc.Alert) *Recovery {
	if !row.Recovery.Valid {
		return nil
	}
	return &Recovery{Result: row.Recovery.String, At: row.RecoveryAt.Time.UTC()}
}

func (r *Recovery) json() *recoveryJSON {
	if r == nil {
		return nil
	}
	return &recoveryJSON{Result: r.Result, At: httpapi.FormatTime(r.At)}
}
