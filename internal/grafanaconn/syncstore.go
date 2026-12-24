package grafanaconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	uniqueViolationCode = "23505"
	runningSyncIndex    = "grafana_syncs_datasource_running_idx"
)

type requestJSON struct {
	All     bool              `json:"all"`
	Folders []string          `json:"folders"`
	Mapping map[string]string `json:"mapping"`
}

func encodeRequest(req SyncRequest) ([]byte, error) {
	out := requestJSON(req)
	if out.Folders == nil {
		out.Folders = []string{}
	}
	if out.Mapping == nil {
		out.Mapping = map[string]string{}
	}
	return json.Marshal(out)
}

func decodeRequest(raw []byte) (SyncRequest, error) {
	var in requestJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		return SyncRequest{}, fmt.Errorf("decode grafana sync request: %w", err)
	}
	return SyncRequest(in), nil
}

func summaryOf(row dbsqlc.GrafanaSync) SyncSummary {
	out := SyncSummary{
		ID:        row.ID.String(),
		State:     SyncState(row.State),
		Total:     int(row.Total),
		Done:      int(row.Done),
		Failed:    int(row.Failed),
		Skipped:   int(row.Skipped),
		StartedAt: row.StartedAt.Time.UTC(),
	}
	if row.Error.Valid {
		out.Error = row.Error.String
	}
	if row.FinishedAt.Valid {
		finished := row.FinishedAt.Time.UTC()
		out.FinishedAt = &finished
	}
	return out
}

func syncOf(row dbsqlc.GrafanaSync) Sync {
	return Sync{SyncSummary: summaryOf(row), ConnectionID: row.DatasourceID.String(), Results: []SyncResult{}}
}

type itemJSON struct {
	UID               string `json:"uid"`
	Title             string `json:"title"`
	Outcome           string `json:"outcome"`
	DashboardID       string `json:"dashboard_id,omitempty"`
	UnverifiedPanels  int    `json:"unverified_panels"`
	PlaceholderPanels int    `json:"placeholder_panels"`
	Error             string `json:"error,omitempty"`
}

func textOf(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

var errBadSyncItem = errors.New("a grafana sync item needs a uid, a known outcome and an error exactly when it failed")

func encodeItems(results []SyncResult) ([]byte, error) {
	items := make([]json.RawMessage, 0, len(results))
	for _, res := range results {
		item, err := encodeItem(res)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return json.Marshal(items)
}

func decodeItems(raw []byte) ([]SyncResult, error) {
	var items []itemJSON
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode grafana sync items: %w", err)
	}
	out := make([]SyncResult, 0, len(items))
	for _, item := range items {
		out = append(out, SyncResult(item))
	}
	return out, nil
}

func encodeItem(res SyncResult) ([]byte, error) {
	switch res.Outcome {
	case OutcomeImported, OutcomeUpdated, OutcomeSkipped, OutcomeFailed:
	default:
		return nil, errBadSyncItem
	}
	if res.UID == "" || (res.Outcome == OutcomeFailed) != (res.Error != "") {
		return nil, errBadSyncItem
	}
	item := itemJSON(res)
	if item.DashboardID != "" {
		id, err := db.ParseUUID(item.DashboardID)
		if err != nil {
			return nil, fmt.Errorf("sync result dashboard id: %w", err)
		}
		item.DashboardID = id.String()
	}
	return json.Marshal(item)
}

func (s *Service) logMove(ctx context.Context, a SyncAction, to SyncState, connectionID, syncID pgtype.UUID, extra ...slog.Attr) {
	attrs := append([]slog.Attr{slog.String("connection_id", connectionID.String()), slog.String("sync_id", syncID.String())}, extra...)
	s.logger.LogAttrs(ctx, slog.LevelInfo, SyncMachine.EventFor(a, to), attrs...)
}

func idAttrs(row dbsqlc.GrafanaSync) []any {
	return []any{slog.String("connection_id", row.DatasourceID.String()), slog.String("sync_id", row.ID.String())}
}

func importEvent(action audit.Action, row dbsqlc.GrafanaSync) audit.Event {
	return audit.Event{
		Action: action,
		Target: audit.Target{Kind: "grafana_import", ID: row.ID.String()},
		Data:   map[string]any{"connection_id": row.DatasourceID.String()},
	}
}

func (s *Service) StartSync(ctx context.Context, by auth.Principal, id pgtype.UUID, req SyncRequest) (Sync, error) {
	if err := s.checkMapping(ctx, req.Mapping); err != nil {
		return Sync{}, err
	}
	_, client, err := s.client(ctx, id)
	if err != nil {
		return Sync{}, err
	}
	request, err := encodeRequest(req)
	if err != nil {
		return Sync{}, fmt.Errorf("encode grafana sync request: %w", err)
	}
	starter, err := db.ParseUUID(by.ID)
	if err != nil {
		return Sync{}, fmt.Errorf("grafana sync starter id: %w", err)
	}
	var row dbsqlc.GrafanaSync
	err = s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		inserted, err := q.InsertGrafanaSync(ctx, dbsqlc.InsertGrafanaSyncParams{
			DatasourceID: id, ToState: string(SyncRunning), Request: request,
			StartedByKind: string(by.Kind), StartedByID: starter,
			InstanceID: s.instanceID, LeaseSeconds: s.leaseTTL.Seconds(),
		})
		if err != nil {
			return err
		}
		row = inserted
		if _, err = q.PruneGrafanaSyncs(ctx, dbsqlc.PruneGrafanaSyncsParams{DatasourceID: id, Kept: keptSyncs}); err != nil {
			return err
		}
		return audit.Record(ctx, q, importEvent("grafana_import.start", inserted))
	})
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode && pgErr.ConstraintName == runningSyncIndex:
		return Sync{}, ErrSyncRunning
	case db.IsForeignKeyViolation(err):
		return Sync{}, ErrNotFound
	case err != nil:
		return Sync{}, fmt.Errorf("start grafana sync: %w", err)
	}
	s.logMove(ctx, ActionStart, SyncRunning, row.DatasourceID, row.ID, slog.String("actor_id", by.ID))
	ws, _ := workspace.From(ctx)
	s.drive(held{ws: ws, row: row, by: by, req: req}, client)
	return syncOf(row), nil
}

func (s *Service) SyncStatus(ctx context.Context, connectionID pgtype.UUID, syncID string) (Sync, error) {
	id, err := db.ParseUUID(syncID)
	if err != nil {
		return Sync{}, ErrSyncNotFound
	}
	q := s.store.db.Queries()
	row, err := q.GetGrafanaSync(ctx, dbsqlc.GetGrafanaSyncParams{ID: id, DatasourceID: connectionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Sync{}, ErrSyncNotFound
	}
	if err != nil {
		return Sync{}, fmt.Errorf("get grafana sync: %w", err)
	}
	results, err := decodeItems(row.Items)
	if err != nil {
		return Sync{}, err
	}
	out := syncOf(row)
	out.Results = append(out.Results, results...)
	return out, nil
}

func (s *Service) CancelSync(ctx context.Context, by auth.Principal, connectionID pgtype.UUID, syncID string) (Sync, error) {
	id, err := db.ParseUUID(syncID)
	if err != nil {
		return Sync{}, ErrSyncNotFound
	}
	q := s.store.db.Queries()
	var canceled dbsqlc.GrafanaSync
	err = s.store.db.InTx(ctx, func(tq *dbsqlc.Queries) error {
		var err error
		canceled, err = tq.CancelGrafanaSync(ctx, dbsqlc.CancelGrafanaSyncParams{
			ToState: string(SyncCanceled), ID: id, DatasourceID: connectionID, FromStates: SyncMachine.From(ActionCancel),
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, tq, importEvent("grafana_import.cancel", canceled))
	})
	if err == nil {
		s.logMove(ctx, ActionCancel, SyncCanceled, canceled.DatasourceID, canceled.ID, slog.String("actor_id", by.ID))
		return s.SyncStatus(ctx, connectionID, syncID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Sync{}, fmt.Errorf("cancel grafana sync: %w", err)
	}
	row, err := q.GetGrafanaSync(ctx, dbsqlc.GetGrafanaSyncParams{ID: id, DatasourceID: connectionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Sync{}, ErrSyncNotFound
	}
	if err != nil {
		return Sync{}, fmt.Errorf("get grafana sync: %w", err)
	}
	return Sync{}, SyncMachine.Refuse(SyncState(row.State), ActionCancel, canOf(by))
}
