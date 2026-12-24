package folders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/workspacesettings"
)

const ProvisioningPrincipalID = "6f1e0c52-7072-4f76-8973-696f6e696e67"

type StarterKey struct {
	Key         string `json:"key"`
	DashboardID string `json:"dashboard_id"`
}

type starterImport struct {
	FolderID   string       `json:"folder_id"`
	ImportedAt time.Time    `json:"imported_at"`
	Keys       []StarterKey `json:"keys"`
}

type StarterImport struct {
	Folder pgtype.UUID
	Keys   []StarterKey
}

func (s StarterImport) Has(key string) bool {
	return slices.ContainsFunc(s.Keys, func(k StarterKey) bool { return k.Key == key })
}

func (s StarterImport) Dashboard(key string) (pgtype.UUID, bool) {
	i := slices.IndexFunc(s.Keys, func(k StarterKey) bool { return k.Key == key })
	if i < 0 {
		return pgtype.UUID{}, false
	}
	id, err := db.ParseUUID(s.Keys[i].DashboardID)
	return id, err == nil
}

func StarterImported(ctx context.Context, q *dbsqlc.Queries) (StarterImport, bool, error) {
	raw, err := q.GetStarterImport(ctx, workspacesettings.StarterImportKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return StarterImport{}, false, nil
	}
	if err != nil {
		return StarterImport{}, false, fmt.Errorf("read the starter import: %w", err)
	}
	var stored starterImport
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return StarterImport{}, false, fmt.Errorf("decode the starter import: %w", err)
	}
	folder, err := db.ParseUUID(stored.FolderID)
	if err != nil {
		return StarterImport{}, false, fmt.Errorf("decode the starter import: %w", err)
	}
	return StarterImport{Folder: folder, Keys: stored.Keys}, true, nil
}

func RecordStarterImport(ctx context.Context, q *dbsqlc.Queries, folder pgtype.UUID, added StarterKey, at time.Time) error {
	raw, err := json.Marshal(starterImport{FolderID: folder.String(), ImportedAt: at.UTC(), Keys: []StarterKey{added}})
	if err != nil {
		return err
	}
	return q.AddStarterImportKey(ctx, dbsqlc.AddStarterImportKeyParams{Key: workspacesettings.StarterImportKey, Value: string(raw)})
}
