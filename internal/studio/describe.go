package studio

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	matchPages = 5
	matchLimit = 100
)

type Match struct {
	AgentID     string
	Name        string
	State       State
	TriggerKind string
}

func (s *Service) Check(ctx context.Context, by auth.Principal, in Input) error {
	return s.check(ctx, by, in, pgtype.UUID{})
}

func (s *Service) CheckFor(ctx context.Context, by auth.Principal, agentID pgtype.UUID, in Input) error {
	return s.check(ctx, by, in, agentID)
}

func (s *Service) check(ctx context.Context, by auth.Principal, in Input, self pgtype.UUID) error {
	if !by.Role.AtLeast(auth.RoleEditor) {
		return needEditor()
	}
	checked, err := clean(in)
	if err != nil {
		return err
	}
	if err := s.checkAll(ctx, by, &checked, checks{scope: true, tools: true, choice: true, price: true}); err != nil {
		return err
	}
	if err := s.checkTellOf(ctx, self, checked); err != nil {
		return err
	}
	taken, err := s.store.nameTaken(ctx, checked.name, self)
	switch {
	case err != nil:
		return err
	case taken:
		return errNameTaken(checked.name)
	}
	_, err = s.prepareTriggers(ctx, by, checked, in.Triggers)
	return err
}

func (s *Service) checkTellOf(ctx context.Context, self pgtype.UUID, checked checked) error {
	var users, teams []pgtype.UUID
	if self.Valid {
		row, err := s.store.get(ctx, self)
		if err != nil {
			return err
		}
		users, teams = row.TellUserIds, row.TellTeamIds
	}
	return s.checkTell(ctx, users, teams, checked)
}

func (s *Service) Matching(ctx context.Context, by auth.Principal, in Input) ([]Match, error) {
	checked, err := clean(in)
	if err != nil {
		return nil, err
	}
	params, err := s.prepareTriggers(ctx, by, checked, in.Triggers)
	if err != nil {
		return nil, err
	}
	wanted := watchedBy(params)
	if len(wanted) == 0 {
		return nil, nil
	}
	var found []Match
	cursor := ""
	for range matchPages {
		listing, err := s.List(ctx, by, ListFilter{}, httpapi.PageRequest{Limit: matchLimit, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		for _, agent := range listing.Agents {
			match, err := s.matchOf(ctx, agent, checked.datasources, wanted)
			if err != nil {
				return nil, err
			}
			if match != nil {
				found = append(found, *match)
			}
		}
		if listing.NextCursor == "" {
			break
		}
		cursor = listing.NextCursor
	}
	return found, nil
}

func (s *Service) matchOf(ctx context.Context, agent Agent, datasources []string, wanted []watch) (*Match, error) {
	if agent.Summary || !covers(agent.DatasourceUIDs, datasources) {
		return nil, nil
	}
	id, err := db.ParseUUID(agent.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.db.Queries().ListAgentTriggers(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list the triggers of a custom agent: %w", err)
	}
	for _, row := range rows {
		have, ok := watchOf(row.Kind, row.Filter)
		if ok && slices.ContainsFunc(wanted, have.same) {
			return &Match{AgentID: agent.ID, Name: agent.Name, State: agent.State, TriggerKind: row.Kind}, nil
		}
	}
	return nil, nil
}

func covers(have, wanted []string) bool {
	if len(have) == 0 {
		return true
	}
	for _, uid := range wanted {
		if !slices.Contains(have, uid) {
			return false
		}
	}
	return true
}

type watch struct {
	kind                                    string
	types                                   []string
	dashboard, folder, observation, rule    string
	datasource, signal, service, comparison string
	threshold                               float64
}

func (w watch) same(other watch) bool {
	return w.kind == other.kind && slices.Equal(w.types, other.types) &&
		w.dashboard == other.dashboard && w.folder == other.folder && w.observation == other.observation && w.rule == other.rule &&
		w.datasource == other.datasource && w.signal == other.signal && w.service == other.service &&
		w.comparison == other.comparison && w.threshold == other.threshold
}

func watchOf(kind string, filter []byte) (watch, bool) {
	switch kind {
	case KindEvent:
		event := decodeFilter[EventFilter](filter)
		if event == nil {
			return watch{}, false
		}
		types := slices.Clone(event.Types)
		slices.Sort(types)
		return watch{kind: kind, types: types, dashboard: event.DashboardID, folder: event.FolderID, observation: event.ObservationID, rule: event.AlertRuleID}, true
	case KindRule:
		rule := decodeFilter[RuleFilter](filter)
		if rule == nil {
			return watch{}, false
		}
		return watch{kind: kind, datasource: rule.DatasourceUID, signal: rule.Signal, service: rule.Service, comparison: rule.Comparison, threshold: rule.Threshold}, true
	}
	return watch{}, false
}

func watchedBy(params []dbsqlc.InsertAgentTriggerParams) []watch {
	var out []watch
	for _, p := range params {
		if w, ok := watchOf(p.Kind, p.Filter); ok {
			out = append(out, w)
		}
	}
	return out
}
