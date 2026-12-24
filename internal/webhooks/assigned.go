package webhooks

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	assignedMCP            = "mcp"
	assignedServiceAccount = "service_account"
	assignedAgent          = "agent"

	runEventPrefix = "run."
)

func cleanAssignedTo(raw string) (string, error) {
	kind, id, found := strings.Cut(strings.TrimSpace(raw), ":")
	uuid, err := db.ParseUUID(id)
	switch {
	case !found, err != nil, kind != assignedMCP && kind != assignedServiceAccount && kind != assignedAgent:
		return "", &InvalidError{Message: fmt.Sprintf("assigned_to must be %s:<id>, %s:<id> or %s:<id> with the id of an agent, a connected agent's grant or a service account", assignedMCP, assignedServiceAccount, assignedAgent)}
	}
	return kind + ":" + uuid.String(), nil
}

func optionalAssignedTo(raw string) (pgtype.Text, error) {
	if strings.TrimSpace(raw) == "" {
		return pgtype.Text{}, nil
	}
	assignedTo, err := cleanAssignedTo(raw)
	return pgtype.Text{String: assignedTo, Valid: err == nil}, err
}

func checkAssignedExists(ctx context.Context, q *dbsqlc.Queries, assignedTo pgtype.Text) error {
	if !assignedTo.Valid {
		return nil
	}
	kind, id, _ := strings.Cut(assignedTo.String, ":")
	agentID, err := db.ParseUUID(id)
	if err != nil {
		return fmt.Errorf("read assigned_to %q: %w", assignedTo.String, err)
	}
	found, err := q.AssignedAgentExists(ctx, dbsqlc.AssignedAgentExistsParams{Kind: kind, AgentID: agentID})
	if err != nil {
		return fmt.Errorf("look up the assigned agent: %w", err)
	}
	if !found {
		noun := strings.ReplaceAll(kind, "_", " ")
		if kind == assignedMCP {
			noun = "connected agent"
		}
		return &InvalidError{Message: "assigned_to: no such " + noun + " in this workspace"}
	}
	return nil
}

func keepAssigned(ctx context.Context, q *dbsqlc.Queries, assignedTo pgtype.Text, page []activity.Event) ([]activity.Event, error) {
	if !assignedTo.Valid {
		return page, nil
	}
	kind, id, _ := strings.Cut(assignedTo.String, ":")
	agentID, err := db.ParseUUID(id)
	if err != nil {
		return nil, fmt.Errorf("read assigned_to %q: %w", assignedTo.String, err)
	}
	runs := make([]pgtype.UUID, 0, len(page))
	for _, e := range page {
		if run, ok := runOf(e); ok {
			runs = append(runs, run)
		}
	}
	if len(runs) == 0 {
		return nil, nil
	}
	matching, err := q.RunsAssignedTo(ctx, dbsqlc.RunsAssignedToParams{RunIds: runs, Kind: kind, AgentID: agentID})
	if err != nil {
		return nil, fmt.Errorf("read the agents of the runs: %w", err)
	}
	assigned := make(map[pgtype.UUID]bool, len(matching))
	for _, run := range matching {
		assigned[run] = true
	}
	kept := make([]activity.Event, 0, len(page))
	for _, e := range page {
		if run, ok := runOf(e); ok && assigned[run] {
			kept = append(kept, e)
		}
	}
	return kept, nil
}

func runOf(e activity.Event) (pgtype.UUID, bool) {
	if !strings.HasPrefix(e.Type, runEventPrefix) {
		return pgtype.UUID{}, false
	}
	run, err := db.ParseUUID(e.TargetID)
	return run, err == nil
}
