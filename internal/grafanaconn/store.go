package grafanaconn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

var ErrNotFound = errors.New("grafana connection not found")

type Connection struct {
	ID        string
	Name      string
	URL       string
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
	LastTest  *TestResult
	LastSync  *SyncSummary
}

type TestResult struct {
	At          time.Time
	OK          bool
	Message     string
	FailureKind FailureKind
}

type stored struct {
	Connection
	id      pgtype.UUID
	sealed  []byte
	granted bool
}

type store struct {
	db *db.DB
}

type connectionConfig struct {
	URL string `json:"url"`
}

func connectionURL(row dbsqlc.Datasource) string {
	var cfg connectionConfig
	_ = json.Unmarshal(row.Config, &cfg)
	return cfg.URL
}

func storedOf(row dbsqlc.Datasource) (stored, error) {
	var cfg connectionConfig
	if err := json.Unmarshal(row.Config, &cfg); err != nil {
		return stored{}, fmt.Errorf("read the config of grafana connection %s: %w", row.ID.String(), err)
	}
	c := Connection{
		ID:        row.ID.String(),
		Name:      row.Name,
		URL:       cfg.URL,
		CreatedAt: row.CreatedAt.Time.UTC(),
		UpdatedAt: row.UpdatedAt.Time.UTC(),
	}
	if row.CreatedBy.Valid {
		c.CreatedBy = row.CreatedBy.String()
	}
	if row.CheckedAt.Valid {
		c.LastTest = &TestResult{At: row.CheckedAt.Time.UTC(), OK: row.CheckOk.Bool, Message: row.CheckMessage.String, FailureKind: FailureKind(row.CheckFailureKind.String)}
	}
	return stored{Connection: c, id: row.ID, sealed: row.Secrets, granted: row.PrivateGranted}, nil
}

func (s store) insert(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.InsertGrafanaConnectionParams) (dbsqlc.Datasource, error) {
	row, err := q.InsertGrafanaConnection(ctx, params)
	if err != nil {
		return dbsqlc.Datasource{}, fmt.Errorf("insert grafana connection: %w", err)
	}
	return row, nil
}

func (s store) withLastSyncs(ctx context.Context, list []stored) error {
	ids := make([]pgtype.UUID, len(list))
	for i, c := range list {
		ids[i] = c.id
	}
	rows, err := s.db.Queries().LastGrafanaSyncs(ctx, ids)
	if err != nil {
		return fmt.Errorf("list last grafana syncs: %w", err)
	}
	last := make(map[pgtype.UUID]SyncSummary, len(rows))
	for _, row := range rows {
		last[row.DatasourceID] = summaryOf(dbsqlc.GrafanaSync{
			ID: row.ID, State: row.State, Total: row.Total, Done: row.Done, Failed: row.Failed, Skipped: row.Skipped,
			Error: row.Error, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt,
		})
	}
	for i := range list {
		if summary, ok := last[list[i].id]; ok {
			list[i].LastSync = &summary
		}
	}
	return nil
}

func (s store) one(ctx context.Context, row dbsqlc.Datasource) (stored, error) {
	c, err := storedOf(row)
	if err != nil {
		return stored{}, err
	}
	list := []stored{c}
	if err := s.withLastSyncs(ctx, list); err != nil {
		return stored{}, err
	}
	return list[0], nil
}

func (s store) get(ctx context.Context, id pgtype.UUID) (stored, error) {
	row, err := s.db.Queries().GetGrafanaConnection(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return stored{}, ErrNotFound
	}
	if err != nil {
		return stored{}, fmt.Errorf("get grafana connection: %w", err)
	}
	return s.one(ctx, row)
}

func (s store) count(ctx context.Context) (int, error) {
	n, err := s.db.Queries().CountGrafanaConnections(ctx)
	if err != nil {
		return 0, fmt.Errorf("count grafana connections: %w", err)
	}
	return int(n), nil
}

func (s store) list(ctx context.Context, window dbsqlc.ListGrafanaConnectionsParams) ([]Connection, error) {
	rows, err := s.db.Queries().ListGrafanaConnections(ctx, window)
	if err != nil {
		return nil, fmt.Errorf("list grafana connections: %w", err)
	}
	all := make([]stored, 0, len(rows))
	for _, row := range rows {
		c, err := storedOf(row)
		if err != nil {
			return nil, err
		}
		all = append(all, c)
	}
	if err := s.withLastSyncs(ctx, all); err != nil {
		return nil, err
	}
	out := make([]Connection, 0, len(all))
	for _, c := range all {
		out = append(out, c.Connection)
	}
	return out, nil
}

func (s store) update(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.UpdateGrafanaConnectionParams, record updateRecorder) (dbsqlc.Datasource, error) {
	before, err := q.GetGrafanaConnectionForUpdate(ctx, params.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbsqlc.Datasource{}, ErrNotFound
	}
	if err != nil {
		return dbsqlc.Datasource{}, fmt.Errorf("update grafana connection: %w", err)
	}
	row, err := q.UpdateGrafanaConnection(ctx, params)
	if err != nil {
		return dbsqlc.Datasource{}, fmt.Errorf("update grafana connection: %w", err)
	}
	return row, record(ctx, q, before)
}

func (s store) delete(ctx context.Context, id pgtype.UUID, record recorder) error {
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		n, err := q.DeleteGrafanaConnection(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return record(ctx, q)
	})
	if errors.Is(err, ErrNotFound) {
		return err
	}
	if err != nil {
		return fmt.Errorf("delete grafana connection: %w", err)
	}
	return nil
}

func (s store) setTest(ctx context.Context, id pgtype.UUID, outcome testOutcome) (stored, error) {
	ok := outcome.failure == nil
	if err := datasource.ValidCheck(ok, outcome.kind().String); err != nil {
		return stored{}, fmt.Errorf("record grafana connection test: %w", err)
	}
	row, err := s.db.Queries().SetGrafanaConnectionTest(ctx, dbsqlc.SetGrafanaConnectionTestParams{
		ID: id, Ok: outcome.failure == nil, Message: outcome.message(), FailureKind: outcome.kind(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return stored{}, ErrNotFound
	}
	if err != nil {
		return stored{}, fmt.Errorf("record grafana connection test: %w", err)
	}
	return s.one(ctx, row)
}
