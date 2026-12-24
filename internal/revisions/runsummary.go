package revisions

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const maxSummaryTools = 50

type RunSummary struct {
	Calls        int
	AssignedKind AssigneeKind
	Tools        []RunTool
}

type RunTool struct {
	Name   string
	Source string
}

func (s *Service) ShownAnswers(ctx context.Context, ids []pgtype.UUID, by auth.Principal) (map[pgtype.UUID]RunSummary, error) {
	page := s.pageOf(ctx, by, ids...)
	shown := map[pgtype.UUID]RunSummary{}
	var read, withSources []pgtype.UUID
	for _, id := range ids {
		row, _, err := page.resolve(id)
		if errors.Is(err, ErrRequestNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		view := page.view(row)
		if !findingShown(view, row) {
			continue
		}
		read = append(read, id)
		if view == viewFull {
			withSources = append(withSources, id)
		}
		shown[id] = s.summaryOf(ctx, row)
	}
	if len(read) == 0 {
		return nil, nil
	}
	tools, err := s.db.Queries().ListRunSummaryTools(ctx, dbsqlc.ListRunSummaryToolsParams{RunIds: read, WithSources: withSources, MaxTools: maxSummaryTools})
	if err != nil {
		return nil, fmt.Errorf("read the tools of runs: %w", err)
	}
	for _, tool := range tools {
		summary := shown[tool.RunID]
		summary.Tools = append(summary.Tools, RunTool{Name: tool.Tool, Source: tool.Source})
		shown[tool.RunID] = summary
	}
	return shown, nil
}

func (s *Service) summaryOf(ctx context.Context, row Run) RunSummary {
	summary := RunSummary{Tools: []RunTool{}, AssignedKind: AssigneeKind(row.AssignedKind)}
	if usage := s.decodeUsage(ctx, row.ID.String(), row.RunUsage); usage != nil {
		summary.Calls = usage.ToolCalls
	}
	return summary
}
