package studio

import (
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/httpapi"
)

const (
	RowAdded   = "added"
	RowRemoved = "removed"
	RowChanged = "changed"

	RowName         = "name"
	RowInstructions = "instructions"
	RowReads        = "reads"
	RowTools        = "tools"
	RowTell         = "tell"
	RowModel        = "model"
	RowBudget       = "budget"
	RowTrigger      = "trigger"
)

type ChangeRow struct {
	Field        string  `json:"field"`
	State        string  `json:"state"`
	Before       any     `json:"before"`
	After        any     `json:"after"`
	TriggerID    *string `json:"trigger_id"`
	TriggerIndex *int    `json:"trigger_index"`
}

type ReadsValue struct {
	DatasourceUIDs []string `json:"datasource_uids"`
	FolderIDs      []string `json:"folder_ids"`
}

type TellValue struct {
	UserIDs []string `json:"user_ids"`
	TeamIDs []string `json:"team_ids"`
}

type ModelValue struct {
	Model  *string `json:"model"`
	Effort *string `json:"effort"`
}

type BudgetValue struct {
	CostCapUSD    float64 `json:"cost_cap_usd"`
	MonthlyCapUSD float64 `json:"monthly_cap_usd"`
}

func (b Base) rowsOf(p Proposal) []ChangeRow {
	rows := []ChangeRow{}
	patch := p.Change.Patch
	if patch.Name != nil {
		rows = append(rows, ChangeRow{Field: RowName, State: RowChanged, Before: b.Agent.Name, After: *patch.Name})
	}
	if patch.Instructions != nil {
		rows = append(rows, ChangeRow{Field: RowInstructions, State: RowChanged, Before: b.Agent.Instructions, After: *patch.Instructions})
	}
	for _, row := range []*ChangeRow{b.readsRow(patch), b.toolsRow(patch), b.tellRow(patch), b.modelRow(patch), b.budgetRow(patch)} {
		if row != nil {
			rows = append(rows, *row)
		}
	}
	return append(rows, b.triggerRows(p)...)
}

func (b Base) readsRow(patch Patch) *ChangeRow {
	if patch.DatasourceUIDs == nil && patch.FolderIDs == nil {
		return nil
	}
	before := ReadsValue{DatasourceUIDs: nonNil(b.Agent.DatasourceUIDs), FolderIDs: nonNil(b.Agent.FolderIDs)}
	after := before
	if patch.DatasourceUIDs != nil {
		after.DatasourceUIDs = nonNil(*patch.DatasourceUIDs)
	}
	if patch.FolderIDs != nil {
		after.FolderIDs = uuidStrings(*patch.FolderIDs)
	}
	return &ChangeRow{Field: RowReads, State: itemState(before.items(), after.items()), Before: before, After: after}
}

func (b Base) toolsRow(patch Patch) *ChangeRow {
	if patch.Tools == nil {
		return nil
	}
	return &ChangeRow{Field: RowTools, State: itemState(b.Agent.Tools, *patch.Tools), Before: nonNil(b.Agent.Tools), After: nonNil(*patch.Tools)}
}

func (b Base) tellRow(patch Patch) *ChangeRow {
	if patch.TellUserIDs == nil && patch.TellTeamIDs == nil {
		return nil
	}
	before := TellValue{UserIDs: userIDs(b.Agent.Tell.Users), TeamIDs: userIDs(b.Agent.Tell.Teams)}
	after := before
	if patch.TellUserIDs != nil {
		after.UserIDs = uuidStrings(*patch.TellUserIDs)
	}
	if patch.TellTeamIDs != nil {
		after.TeamIDs = uuidStrings(*patch.TellTeamIDs)
	}
	return &ChangeRow{Field: RowTell, State: itemState(before.items(), after.items()), Before: before, After: after}
}

func (b Base) modelRow(patch Patch) *ChangeRow {
	if patch.Model == nil && patch.Effort == nil {
		return nil
	}
	before := ModelValue{Model: choiceOf(b.Agent.Model), Effort: choiceOf(b.Agent.Effort)}
	after := before
	if patch.Model != nil {
		after.Model = choiceOf(patch.Model)
	}
	if patch.Effort != nil {
		after.Effort = choiceOf(patch.Effort)
	}
	return &ChangeRow{Field: RowModel, State: stateOf(before.Model == nil && before.Effort == nil, after.Model == nil && after.Effort == nil), Before: before, After: after}
}

func (b Base) budgetRow(patch Patch) *ChangeRow {
	if patch.CostCapUSD == nil && patch.MonthlyCapUSD == nil {
		return nil
	}
	return &ChangeRow{
		Field: RowBudget, State: RowChanged,
		Before: BudgetValue{CostCapUSD: b.Agent.CostCapUSD, MonthlyCapUSD: b.Agent.MonthlyCapUSD},
		After:  BudgetValue{CostCapUSD: valueOr(patch.CostCapUSD, b.Agent.CostCapUSD), MonthlyCapUSD: valueOr(patch.MonthlyCapUSD, b.Agent.MonthlyCapUSD)},
	}
}

func (b Base) triggerRows(p Proposal) []ChangeRow {
	var rows []ChangeRow
	for _, id := range p.Change.RemoveTriggers {
		i := slices.IndexFunc(b.Triggers, func(t Trigger) bool { return t.ID == id.String() })
		if i < 0 {
			continue
		}
		removed := id.String()
		rows = append(rows, ChangeRow{Field: RowTrigger, State: RowRemoved, Before: TriggerRequestOf(b.Triggers[i]), TriggerID: &removed})
	}
	for i, in := range p.Change.AddTriggers {
		index := p.Added[i]
		rows = append(rows, ChangeRow{Field: RowTrigger, State: RowAdded, After: requestOfInput(in), TriggerIndex: &index})
	}
	return rows
}

func (v ReadsValue) items() []string {
	return append(prefixed("datasource:", v.DatasourceUIDs), prefixed("folder:", v.FolderIDs)...)
}

func (v TellValue) items() []string {
	return append(prefixed("user:", v.UserIDs), prefixed("team:", v.TeamIDs)...)
}

func prefixed(prefix string, items []string) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = prefix + item
	}
	return out
}

func itemState(before, after []string) string {
	gained := slices.ContainsFunc(after, func(item string) bool { return !slices.Contains(before, item) })
	lost := slices.ContainsFunc(before, func(item string) bool { return !slices.Contains(after, item) })
	switch {
	case gained && !lost:
		return RowAdded
	case lost && !gained:
		return RowRemoved
	}
	return RowChanged
}

func stateOf(beforeEmpty, afterEmpty bool) string {
	switch {
	case beforeEmpty && !afterEmpty:
		return RowAdded
	case afterEmpty && !beforeEmpty:
		return RowRemoved
	}
	return RowChanged
}

func choiceOf(v *string) *string {
	if v == nil || strings.TrimSpace(*v) == "" {
		return nil
	}
	return v
}

func requestOfInput(in TriggerInput) TriggerRequest {
	out := TriggerRequest{Kind: in.Kind, CooldownSeconds: in.CooldownSeconds, State: in.State}
	if e := in.Event; e != nil {
		out.Event = &eventFilterJSON{Types: nonNil(e.Types), DashboardID: httpapi.OptionalString(e.DashboardID), FolderID: httpapi.OptionalString(e.FolderID), ObservationID: httpapi.OptionalString(e.ObservationID)}
	}
	if r := in.Rule; r != nil {
		rule := ruleJSON(*r)
		out.Rule = &rule
	}
	if s := in.Schedule; s != nil {
		schedule := scheduleJSON(*s)
		out.Schedule = &schedule
	}
	return out
}
