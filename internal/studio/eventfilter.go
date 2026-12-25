package studio

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
)

type EventFilter struct {
	Types         []string `json:"types"`
	DashboardID   string   `json:"dashboard_id,omitempty"`
	FolderID      string   `json:"folder_id,omitempty"`
	ObservationID string   `json:"observation_id,omitempty"`
	AlertRuleID   string   `json:"alert_rule_id,omitempty"`
}

func (f EventFilter) activity() activity.Filter {
	filter := activity.Filter{Types: f.Types}
	filter.DashboardID, _ = db.ParseUUID(f.DashboardID)
	filter.FolderID, _ = db.ParseUUID(f.FolderID)
	filter.ObservationID, _ = db.ParseUUID(f.ObservationID)
	filter.ActorID, _ = db.ParseUUID(f.AlertRuleID)
	return filter
}

func cleanEvent(in EventFilter) (EventFilter, error) {
	if len(in.Types) == 0 || len(in.Types) > MaxEventTypes {
		return in, invalidTrigger("an event trigger needs between 1 and %d event types", MaxEventTypes)
	}
	seen := map[string]bool{}
	types := make([]string, 0, len(in.Types))
	for _, t := range in.Types {
		switch {
		case !activity.WakesAgents(t):
			return in, invalidTrigger("%q is not an event type a trigger can read", t)
		case seen[t]:
			continue
		}
		seen[t] = true
		types = append(types, t)
	}
	in.Types = types
	for field, raw := range map[string]string{"dashboard_id": in.DashboardID, "folder_id": in.FolderID, "observation_id": in.ObservationID, "alert_rule_id": in.AlertRuleID} {
		if raw == "" {
			continue
		}
		if _, err := db.ParseUUID(raw); err != nil {
			return in, invalidTrigger("%s must be a UUID", field)
		}
	}
	if in.AlertRuleID != "" && in.DashboardID+in.FolderID+in.ObservationID != "" {
		return in, invalidTrigger("a trigger on one alert rule takes no dashboard, folder or observation")
	}
	if in.AlertRuleID != "" && slices.ContainsFunc(types, func(t string) bool { return !aboutAlert(t) }) {
		return in, invalidTrigger("a trigger on one alert rule can read only alert.opened and alert.resolved")
	}
	return in, nil
}

func (s *Service) checkEventScope(ctx context.Context, owner auth.Principal, f EventFilter) error {
	if f.FolderID != "" {
		id, _ := db.ParseUUID(f.FolderID)
		levels, err := s.Access.Levels(ctx, owner)
		if err != nil && !errors.Is(err, folders.ErrForbidden) {
			return err
		}
		if !levels.Of(id).View {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "folder " + f.FolderID + " does not exist or its owner cannot read it"}
		}
	}
	if f.ObservationID != "" {
		id, _ := db.ParseUUID(f.ObservationID)
		if _, err := s.Observations.Access(ctx, owner, id); err != nil {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "observation " + f.ObservationID + " does not exist or its owner cannot read it"}
		}
	}
	if f.AlertRuleID != "" {
		id, _ := db.ParseUUID(f.AlertRuleID)
		_, err := s.store.db.Queries().GetAlertRule(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "alert rule " + f.AlertRuleID + " does not exist"}
		}
		if err != nil {
			return fmt.Errorf("read the alert rule of a trigger: %w", err)
		}
	}
	return nil
}
