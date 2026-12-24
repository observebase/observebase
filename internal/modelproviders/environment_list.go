package modelproviders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/workspacesettings"
)

type storedEnvironmentList struct {
	Models   []listing.Model `json:"models"`
	ListedAt *time.Time      `json:"listed_at"`
	Failure  string          `json:"failure"`
	Hidden   []string        `json:"hidden"`
}

func lockEnvironmentList(ctx context.Context, q *dbsqlc.Queries) error {
	return q.LockEnvironmentModelList(ctx)
}

func loadEnvironmentList(ctx context.Context, q *dbsqlc.Queries) (storedEnvironmentList, error) {
	raw, err := q.GetEnvironmentModelList(ctx, workspacesettings.EnvironmentModelListKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedEnvironmentList{}, nil
	}
	if err != nil {
		return storedEnvironmentList{}, fmt.Errorf("read the environment model list: %w", err)
	}
	var list storedEnvironmentList
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return storedEnvironmentList{}, fmt.Errorf("decode the environment model list: %w", err)
	}
	return list, nil
}

func saveEnvironmentList(ctx context.Context, q *dbsqlc.Queries, list storedEnvironmentList) error {
	raw, err := json.Marshal(list)
	if err != nil {
		return fmt.Errorf("encode the environment model list: %w", err)
	}
	return q.SaveEnvironmentModelList(ctx, dbsqlc.SaveEnvironmentModelListParams{Key: workspacesettings.EnvironmentModelListKey, Value: string(raw)})
}
