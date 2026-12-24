package revisions

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type WatchedRun struct {
	State      State
	ClaimEpoch int
	ShowsText  bool
}

func (s *Service) OpenRun(ctx context.Context, by auth.Principal, id pgtype.UUID) (WatchedRun, error) {
	row, _, err := s.ReadObservebase(ctx, id, by)
	return s.watched(ctx, by, row, err)
}

func (s *Service) RecheckRun(ctx context.Context, by auth.Principal, id pgtype.UUID) (WatchedRun, error) {
	row, _, err := s.pageOf(ctx, by, id).resolve(id)
	return s.watched(ctx, by, row, err)
}

func (s *Service) watched(ctx context.Context, by auth.Principal, row Run, err error) (WatchedRun, error) {
	if err != nil {
		return WatchedRun{}, err
	}
	view := s.viewOf(ctx, row, by)
	if view == viewNone {
		return WatchedRun{}, ErrRequestNotFound
	}
	return WatchedRun{State: State(row.State), ClaimEpoch: int(row.ClaimEpoch), ShowsText: view == viewFull}, nil
}
