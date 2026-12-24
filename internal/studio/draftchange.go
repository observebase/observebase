package studio

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/usertext"
)

type Base struct {
	Agent    Agent
	Triggers []Trigger
}

type Proposal struct {
	Change Change
	Fields []string
	Added  []int
	Rows   []ChangeRow
}

func (s *Service) ChangeBase(ctx context.Context, by auth.Principal, id pgtype.UUID) (Base, error) {
	row, err := s.open(ctx, by, id)
	if err != nil {
		return Base{}, err
	}
	if isA2A(row) {
		return Base{}, &InvalidInputError{Code: CodeInvalid, Message: "an A2A agent is changed field by field, not by a draft"}
	}
	if err := permit(by, row, ActionUpdate); err != nil {
		return Base{}, err
	}
	agent, err := s.one(ctx, by, row)
	if err != nil {
		return Base{}, err
	}
	triggers, err := s.ListTriggers(ctx, by, id)
	if err != nil {
		return Base{}, err
	}
	return Base{Agent: agent, Triggers: triggers}, nil
}

func (b Base) Propose(in Input) Proposal {
	a := b.Agent
	var p Proposal
	field := func(name string, differs bool) bool {
		if differs {
			p.Fields = append(p.Fields, name)
		}
		return differs
	}
	if name := cleanedOr(in.Name, usertext.Line(MaxNameRunes)); field("name", name != a.Name) {
		p.Change.Patch.Name = &name
	}
	if instructions := cleanedOr(in.Instructions, usertext.Text(MaxInstructionRunes)); field("instructions", instructions != a.Instructions) {
		p.Change.Patch.Instructions = &instructions
	}
	if field("datasources", !sameSet(in.DatasourceUIDs, a.DatasourceUIDs)) {
		uids := slices.Clone(in.DatasourceUIDs)
		p.Change.Patch.DatasourceUIDs = &uids
	}
	folders := make([]string, len(in.FolderIDs))
	for i, id := range in.FolderIDs {
		folders[i] = id.String()
	}
	if field("folders", !sameSet(folders, a.FolderIDs)) {
		ids := slices.Clone(in.FolderIDs)
		p.Change.Patch.FolderIDs = &ids
	}
	if field("tools", !sameSet(in.Tools, a.Tools)) {
		tools := slices.Clone(in.Tools)
		p.Change.Patch.Tools = &tools
	}
	b.proposeTell(in, &p)
	b.proposeChoice(in, &p)
	cost, monthly := valueOr(in.CostCapUSD, a.CostCapUSD), valueOr(in.MonthlyCapUSD, a.MonthlyCapUSD)
	if field("budget", cost != a.CostCapUSD || monthly != a.MonthlyCapUSD) {
		p.Change.Patch.CostCapUSD, p.Change.Patch.MonthlyCapUSD = &cost, &monthly
	}
	b.proposeTriggers(in.Triggers, &p)
	if len(p.Change.AddTriggers) > 0 || len(p.Change.RemoveTriggers) > 0 {
		p.Fields = append(p.Fields, "triggers")
	}
	p.Change.BaseVersion = a.Version
	p.Rows = b.rowsOf(p)
	return p
}

func (b Base) proposeTell(in Input, p *Proposal) {
	users, teams := userIDs(b.Agent.Tell.Users), userIDs(b.Agent.Tell.Teams)
	differs := false
	if in.TellUserIDs != nil && !sameSet(uuidStrings(in.TellUserIDs), users) {
		ids := slices.Clone(in.TellUserIDs)
		p.Change.Patch.TellUserIDs, differs = &ids, true
	}
	if in.TellTeamIDs != nil && !sameSet(uuidStrings(in.TellTeamIDs), teams) {
		ids := slices.Clone(in.TellTeamIDs)
		p.Change.Patch.TellTeamIDs, differs = &ids, true
	}
	if differs {
		p.Fields = append(p.Fields, "tell")
	}
}

func (b Base) proposeChoice(in Input, p *Proposal) {
	differs := false
	if model := cleanedChoice(in.Model); model != nil && *model != valueOr(b.Agent.Model, "") {
		p.Change.Patch.Model, differs = model, true
	}
	if effort := cleanedChoice(in.Effort); effort != nil && *effort != valueOr(b.Agent.Effort, "") {
		p.Change.Patch.Effort, differs = effort, true
	}
	if differs {
		p.Fields = append(p.Fields, "model")
	}
}

func cleanedChoice(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	return &trimmed
}

func userIDs(users []User) []string {
	ids := make([]string, len(users))
	for i, p := range users {
		ids[i] = p.ID
	}
	return ids
}

func (b Base) proposeTriggers(wanted []TriggerInput, p *Proposal) {
	kept := make([]bool, len(b.Triggers))
	for i, in := range wanted {
		key := triggerKey(in.Kind, in.Event, in.Rule, in.Schedule, in.CooldownSeconds)
		found := false
		for j, t := range b.Triggers {
			cooldown := t.CooldownSeconds
			if !kept[j] && triggerKey(t.Kind, t.Event, t.Rule, t.Schedule, &cooldown) == key {
				kept[j], found = true, true
				break
			}
		}
		if !found {
			p.Change.AddTriggers = append(p.Change.AddTriggers, in)
			p.Added = append(p.Added, i)
		}
	}
	for j, t := range b.Triggers {
		if kept[j] {
			continue
		}
		if id, err := db.ParseUUID(t.ID); err == nil {
			p.Change.RemoveTriggers = append(p.Change.RemoveTriggers, id)
		}
	}
}

func triggerKey(kind string, event *EventFilter, rule *RuleFilter, schedule *ScheduleFilter, cooldown *int) string {
	fallback := seconds(DefaultCooldown)
	if kind == KindSchedule {
		fallback = 0
	}
	key := struct {
		Kind     string          `json:"kind"`
		Event    *EventFilter    `json:"event"`
		Rule     *RuleFilter     `json:"rule"`
		Schedule *ScheduleFilter `json:"schedule"`
		Cooldown int             `json:"cooldown"`
	}{Kind: kind, Cooldown: valueOr(cooldown, fallback)}
	switch {
	case kind == KindEvent && event != nil:
		e := *event
		e.Types = slices.Compact(slices.Sorted(slices.Values(e.Types)))
		e.DashboardID, e.FolderID, e.ObservationID = strings.ToLower(e.DashboardID), strings.ToLower(e.FolderID), strings.ToLower(e.ObservationID)
		key.Event = &e
	case kind == KindRule && rule != nil:
		r := *rule
		r.IntervalSeconds = intervalOr(r.IntervalSeconds)
		key.Rule = &r
	case kind == KindSchedule && schedule != nil:
		key.Schedule = &ScheduleFilter{IntervalSeconds: intervalOr(schedule.IntervalSeconds)}
	}
	raw, _ := json.Marshal(key)
	return string(raw)
}

func cleanedOr(raw string, rule usertext.Rule) string {
	if cleaned, err := usertext.Clean("", raw, rule); err == nil {
		return cleaned
	}
	return raw
}

func intervalOr(v int) int {
	if v == 0 {
		return seconds(MinInterval)
	}
	return v
}

func valueOr[T any](v *T, fallback T) T {
	if v == nil {
		return fallback
	}
	return *v
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Compact(slices.Sorted(slices.Values(a))), slices.Compact(slices.Sorted(slices.Values(b))))
}

func TriggerRequestOf(t Trigger) TriggerRequest {
	cooldown := t.CooldownSeconds
	out := TriggerRequest{Kind: t.Kind, CooldownSeconds: &cooldown}
	if e := t.Event; e != nil {
		out.Event = &eventFilterJSON{Types: nonNil(e.Types), DashboardID: httpapi.OptionalString(e.DashboardID), FolderID: httpapi.OptionalString(e.FolderID), ObservationID: httpapi.OptionalString(e.ObservationID)}
	}
	if r := t.Rule; r != nil {
		rule := ruleJSON(*r)
		out.Rule = &rule
	}
	if s := t.Schedule; s != nil {
		schedule := scheduleJSON(*s)
		out.Schedule = &schedule
	}
	return out
}
