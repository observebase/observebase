package studio

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

func (s *Service) AskRunScope(ctx context.Context, by auth.Principal, id pgtype.UUID) (revisions.AgentScope, error) {
	row, err := s.store.get(ctx, id)
	if errors.Is(err, ErrNotFound) || err == nil && isA2A(row) {
		return revisions.AgentScope{}, revisions.ErrAssigneeUnavailable
	}
	if err != nil {
		return revisions.AgentScope{}, err
	}
	if why := noWakeReason(State(row.State)); why != "" {
		code := CodeStopped
		if State(row.State) == StatePausedBudget {
			code = CodeBudgetSpent
		}
		return revisions.AgentScope{}, &revisions.AgentRefusal{Code: code, Message: row.Name + " " + why}
	}
	if err := s.askSpend(ctx, row); err != nil {
		return revisions.AgentScope{}, err
	}
	scope := agentRunScope(row)
	scope.Asked = true
	return s.forAsker(ctx, by, scope)
}

func (s *Service) askSpend(ctx context.Context, row dbsqlc.Agent) error {
	if !limited(row) {
		return nil
	}
	switch priced, err := s.Priced(ctx, textPtr(row.Model)); {
	case err != nil:
		return err
	case !priced:
		return &revisions.AgentRefusal{Code: CodeModelUnpriced, Message: row.Name + ": " + unpricedMessage}
	}
	switch within, err := s.withinBudget(ctx, row); {
	case err != nil:
		return err
	case !within:
		return &revisions.AgentRefusal{Code: CodeBudgetSpent, Message: budgetSpentMessage(row)}
	}
	return nil
}

func (s *Service) forAsker(ctx context.Context, by auth.Principal, scope revisions.AgentScope) (revisions.AgentScope, error) {
	datasources := readableOf(scope.DatasourceUIDs, func(uid string) bool { return s.DatasourceReadable(ctx, by, uid) })
	if len(scope.DatasourceUIDs) > 0 && len(datasources) == 0 {
		return revisions.AgentScope{}, noneReadable(scope, "datasources")
	}
	if len(scope.FolderIDs) > 0 {
		levels, err := s.Access.Levels(ctx, by)
		if err != nil && !errors.Is(err, folders.ErrForbidden) {
			return revisions.AgentScope{}, err
		}
		scope.FolderIDs = readableOf(scope.FolderIDs, func(raw string) bool {
			var id pgtype.UUID
			return id.Scan(raw) == nil && levels.Of(id).View
		})
		if len(scope.FolderIDs) == 0 {
			return revisions.AgentScope{}, noneReadable(scope, "folders")
		}
	}
	scope.DatasourceUIDs = datasources
	return scope, nil
}

func readableOf(names []string, readable func(string) bool) []string {
	var kept []string
	for _, name := range names {
		if readable(name) {
			kept = append(kept, name)
		}
	}
	return kept
}

func noneReadable(scope revisions.AgentScope, what string) error {
	return &revisions.AgentRefusal{Code: CodeScopeNotRead, Message: scope.Name + " cannot answer you: you can read none of the " + what + " it uses"}
}
