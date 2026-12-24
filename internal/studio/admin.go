package studio

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
)

func (s *Service) PauseAll(ctx context.Context, by auth.Principal) (int, error) {
	return s.moveAll(ctx, by, ActionPauseAll, StatePausedAdmin, auditPauseAll)
}

func (s *Service) ResumeAll(ctx context.Context, by auth.Principal) (int, error) {
	return s.moveAll(ctx, by, ActionResumeAll, StateActive, auditResumeAll)
}

func (s *Service) moveAll(ctx context.Context, by auth.Principal, a Action, to State, event audit.Action) (int, error) {
	if !by.Role.AtLeast(auth.RoleAdmin) {
		return 0, forbidden.Need(folders.ErrForbidden, forbidden.NeedsRole(string(auth.RoleAdmin)))
	}
	var moved []dbsqlc.Agent
	err := s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		moved, err = q.MoveCustomAgentsState(ctx, dbsqlc.MoveCustomAgentsStateParams{ToState: string(to), FromStates: Machine.From(a)})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: event, Target: audit.Target{Kind: "custom_agent"}, Data: map[string]any{"count": len(moved)}})
	})
	if err != nil {
		return 0, fmt.Errorf("%s: %w", a, err)
	}
	s.Logger.InfoContext(ctx, "custom agents moved together", slog.String("actor_id", by.ID), slog.String("action", string(a)), slog.Int("count", len(moved)))
	return len(moved), nil
}
