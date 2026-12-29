package observations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

func (s *Service) RunMayEditBlock(ctx context.Context, by auth.Principal, runID, blockID pgtype.UUID) (bool, error) {
	asked, err := s.store.db.Queries().RunWasAskedOnThePageOf(ctx, dbsqlc.RunWasAskedOnThePageOfParams{RunID: runID, BlockID: blockID})
	if err != nil {
		return false, fmt.Errorf("read what a run was asked: %w", err)
	}
	if !asked {
		return false, nil
	}
	block, err := s.store.block(ctx, blockID)
	if err != nil {
		return false, err
	}
	_, _, abilities, err := s.open(ctx, by, block.ObservationID)
	if errors.Is(err, ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return false, nil
	}
	return err == nil && abilities.Edit, err
}
