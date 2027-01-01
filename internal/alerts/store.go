package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/notifications"
	"github.com/observebase/observebase/internal/timeline"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	retention  = 90 * 24 * time.Hour
	pruneBatch = 10000
)

type store struct {
	db *db.DB
}

type eventData struct {
	Title    string `json:"title"`
	Severity string `json:"severity,omitempty"`
	Service  string `json:"service,omitempty"`
}

func eventDataOf(row dbsqlc.Alert) eventData {
	return eventData{Title: row.Title, Severity: row.Severity, Service: row.Service}
}

func (s *store) apply(ctx context.Context, by actor.Actor, reports []report, now time.Time) (Received, error) {
	source, err := by.Columns()
	if err != nil {
		return Received{}, fmt.Errorf("alert source: %w", err)
	}
	var out Received
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		out = Received{}
		if err := q.LockAlertSource(ctx, workspace.LockKey(ctx, "alerts:"+by.ID)); err != nil {
			return err
		}
		if err := holdObservations(ctx, q, source.ID, reports); err != nil {
			return err
		}
		var opened []pgtype.UUID
		for _, r := range reports {
			id, changed, err := applyOne(ctx, q, by, source, r, now)
			if err != nil {
				return err
			}
			if changed == opens {
				opened = append(opened, id)
			}
			out.add(changed)
		}
		return notifications.EnqueueAlerts(ctx, q, opened)
	})
	if err != nil {
		return Received{}, fmt.Errorf("store alerts: %w", err)
	}
	return out, nil
}

func holdObservations(ctx context.Context, q *dbsqlc.Queries, source pgtype.UUID, reports []report) error {
	fingerprints := make([]string, len(reports))
	for i, r := range reports {
		fingerprints[i] = r.fingerprint
	}
	return timeline.HoldReports(ctx, q, source, fingerprints)
}

func applyOne(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, source actor.Columns, r report, now time.Time) (pgtype.UUID, change, error) {
	row, err := q.GetAlertByFingerprint(ctx, dbsqlc.GetAlertByFingerprintParams{SourceID: source.ID, Fingerprint: r.fingerprint})
	known := !errors.Is(err, pgx.ErrNoRows)
	if err != nil && known {
		return pgtype.UUID{}, unchanged, err
	}
	var current *episode
	since := row.StartedAt.Time
	if known {
		current = &episode{state: row.State, startedAt: row.StartedAt.Time.UTC(), endedAt: optionalTime(row.EndedAt), count: int(row.Count)}
	}
	after, changed := next(current, r)
	switch changed {
	case ignored:
		return row.ID, changed, nil
	case late:
		return row.ID, changed, q.TouchAlert(ctx, row.ID)
	}
	labels, err := json.Marshal(r.labels)
	if err != nil {
		return pgtype.UUID{}, unchanged, err
	}
	annotations, err := json.Marshal(r.annotations)
	if err != nil {
		return pgtype.UUID{}, unchanged, err
	}
	if known {
		row, err = q.UpdateAlert(ctx, dbsqlc.UpdateAlertParams{
			ID: row.ID, SourceName: source.Name, Title: r.title, Summary: r.summary, Severity: r.severity, Service: r.service, Labels: labels, Annotations: annotations, Url: r.url,
			State: after.state, StartedAt: timestamp(&after.startedAt), EndedAt: timestamp(after.endedAt), Count: httpapi.Int32(after.count),
		})
	} else {
		row, err = q.InsertAlert(ctx, dbsqlc.InsertAlertParams{
			SourceKind: source.Kind, SourceID: source.ID, SourceName: source.Name, Fingerprint: r.fingerprint,
			Title: r.title, Summary: r.summary, Severity: r.severity, Service: r.service, Labels: labels, Annotations: annotations, Url: r.url, StartedAt: timestamp(&after.startedAt),
		})
	}
	if err != nil || changed == unchanged {
		return row.ID, changed, err
	}
	if err := timeline.AlertChanged(ctx, q, row.ID); err != nil {
		return row.ID, changed, err
	}
	typ := activity.TypeAlertOpened
	if changed == resolves {
		typ = activity.TypeAlertResolved
	}
	_, err = activity.Append(ctx, q, activity.Entry{
		Type: typ, TargetID: row.ID, Owner: activity.General(), Actor: by,
		Data: eventDataOf(row),
	}, nil)
	if err != nil {
		return row.ID, changed, err
	}
	return row.ID, changed, followRecovery(ctx, q, by, row, changed, since, now)
}

func (s *store) get(ctx context.Context, id pgtype.UUID) (Alert, error) {
	row, err := s.db.Queries().GetAlert(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Alert{}, ErrNotFound
	}
	if err != nil {
		return Alert{}, fmt.Errorf("get alert: %w", err)
	}
	return alertOf(row)
}

func (s *store) list(ctx context.Context, q Query, limit int) ([]Alert, error) {
	params := dbsqlc.ListAlertsParams{State: q.State, Severity: q.Severity, Service: q.Service, RowLimit: httpapi.Int32(limit), RowOffset: httpapi.Int32(q.Offset)}
	if q.After != nil {
		params.CursorTime, params.CursorID = timestamp(&q.After.Time), q.After.ID
	}
	rows, err := s.db.Queries().ListAlerts(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	out := make([]Alert, len(rows))
	for i, row := range rows {
		if out[i], err = alertOf(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *store) count(ctx context.Context, q Query) (int, error) {
	total, err := s.db.Queries().CountAlerts(ctx, dbsqlc.CountAlertsParams{State: q.State, Severity: q.Severity, Service: q.Service})
	if err != nil {
		return 0, fmt.Errorf("count alerts: %w", err)
	}
	return int(total), nil
}

func PruneJob(database *db.DB) func(context.Context) error {
	return func(ctx context.Context) error {
		return prune(ctx, database.Queries(), time.Now().Add(-retention), pruneBatch)
	}
}

func prune(ctx context.Context, q *dbsqlc.Queries, cutoff time.Time, batch int32) error {
	for ctx.Err() == nil {
		deleted, err := q.PruneAlerts(ctx, dbsqlc.PruneAlertsParams{Cutoff: timestamp(&cutoff), Batch: batch})
		if err != nil {
			return fmt.Errorf("prune alerts: %w", err)
		}
		if deleted < int64(batch) {
			return nil
		}
	}
	return ctx.Err()
}

func alertOf(row dbsqlc.Alert) (Alert, error) {
	a := Alert{
		ID:     row.ID.String(),
		Source: Source{Kind: row.SourceKind, ID: row.SourceID.String(), Name: row.SourceName},
		Title:  row.Title, Summary: row.Summary, Severity: row.Severity, Service: row.Service, URL: row.Url,
		Fingerprint: row.Fingerprint, State: row.State, Count: int(row.Count),
		StartedAt: row.StartedAt.Time.UTC(), EndedAt: optionalTime(row.EndedAt), ReceivedAt: row.ReceivedAt.Time.UTC(), Recovery: recoveryOf(row),
	}
	if err := errors.Join(json.Unmarshal(row.Labels, &a.Labels), json.Unmarshal(row.Annotations, &a.Annotations)); err != nil {
		return Alert{}, fmt.Errorf("read a stored alert: %w", err)
	}
	return a, nil
}

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	at := t.Time.UTC()
	return &at
}

func timestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}
