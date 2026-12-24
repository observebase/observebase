package modelproviders

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/workspacesettings"
)

const defaultModelTarget = "default_model"

func loadDefaultModel(ctx context.Context, q *dbsqlc.Queries) (string, error) {
	stored, err := q.GetEnvironmentModelList(ctx, workspacesettings.DefaultModelKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the default model: %w", err)
	}
	return stored, nil
}

func entryWhere(models catalogue.Catalogue, match func(catalogue.Entry) bool) (catalogue.Entry, bool) {
	entries := models.View().Models
	i := slices.IndexFunc(entries, match)
	if i < 0 {
		return catalogue.Entry{}, false
	}
	return entries[i], true
}

func (s *Service) DefaultModel(ctx context.Context) (*string, error) {
	stored, err := loadDefaultModel(ctx, s.db.Queries())
	if err != nil || stored == "" {
		return nil, err
	}
	offered, err := s.offered(ctx)
	if err != nil {
		return nil, err
	}
	chosen, ok := entryWhere(offered, func(e catalogue.Entry) bool { return e.Stored() == stored })
	if !ok {
		return nil, nil
	}
	return &chosen.ID, nil
}

func (s *Service) SetDefaultModel(ctx context.Context, id *string) error {
	stored := ""
	if id != nil {
		offered, err := s.offered(ctx)
		if err != nil {
			return err
		}
		chosen, ok := entryWhere(offered, func(e catalogue.Entry) bool { return e.ID == *id })
		if !ok {
			return &InvalidError{Fields: []config.FieldError{{Field: "model", Message: "is not a model this workspace offers"}}}
		}
		stored = chosen.Stored()
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		before, err := loadDefaultModel(ctx, q)
		if err != nil {
			return err
		}
		if before == stored {
			return nil
		}
		if err := q.SaveEnvironmentModelList(ctx, dbsqlc.SaveEnvironmentModelListParams{Key: workspacesettings.DefaultModelKey, Value: stored}); err != nil {
			return fmt.Errorf("save the default model: %w", err)
		}
		return audit.Record(ctx, q, audit.Event{Action: actionUpdate, Target: audit.Target{Kind: targetKind, ID: defaultModelTarget, Name: "Default model"}, Data: map[string]any{
			"changes": map[string]any{"default_model": map[string]any{"from": before, "to": stored}},
		}})
	})
}
