package studio

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/folders"
)

func TestAProposalAppliesAsTheDefinitionItWasDraftedFrom(t *testing.T) {
	e := newTriggerEnv(t)
	start := withTriggers(Input{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}}, ruleInput("checkout", 5), schedule(300), eventInput("observation.created", "dashboard.created"))
	agent := e.create("Ed", start)
	base, err := e.service.ChangeBase(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}

	same := withTriggers(start, eventInput("dashboard.created", "observation.created", "dashboard.created"), ruleInput("checkout", 5), schedule(300))
	same.DatasourceUIDs = []string{"prom", "prom"}
	if p := base.Propose(same); !p.Change.Empty() || len(p.Fields) != 0 {
		t.Errorf("the same definition proposed %+v", p)
	}

	cheaper := 0.1
	wanted := withTriggers(start, ruleInput("checkout", 9), schedule(300), schedule(900))
	wanted.Instructions = "Watch checkout and cart."
	wanted.CostCapUSD = LimitOf(&cheaper)
	p := base.Propose(wanted)
	if !slices.Equal(p.Fields, []string{"instructions", "budget", "triggers"}) || !slices.Equal(p.Added, []int{0, 2}) || len(p.Change.RemoveTriggers) != 2 || p.Change.BaseVersion != 1 {
		t.Fatalf("proposal %+v", p)
	}
	got, err := e.service.Apply(t.Context(), e.users["Ed"], e.id(agent), p.Change)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 2 || got.Instructions != wanted.Instructions || !SameLimit(got.CostCapUSD, &cheaper) || !SameLimit(got.MonthlyCapUSD, agent.MonthlyCapUSD) {
		t.Errorf("applied %+v", got)
	}
	after, err := e.service.ChangeBase(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	if p := after.Propose(wanted); !p.Change.Empty() {
		t.Errorf("after applying, the same definition still proposes %+v", p)
	}
	if len(after.Triggers) != 3 {
		t.Errorf("triggers %+v, want the kept schedule, the new rule and the new schedule", after.Triggers)
	}
	for _, tr := range after.Triggers {
		if back := TriggerRequestOf(tr).Input(); triggerKey(back.Kind, back.Event, back.Rule, back.Schedule, back.CooldownSeconds) != triggerKey(tr.Kind, tr.Event, tr.Rule, tr.Schedule, &tr.CooldownSeconds) {
			t.Errorf("trigger %+v does not survive a round trip as a request", tr)
		}
	}
}

func TestOnlyWhoMayEditAnAgentGetsABaseForAChange(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	if _, err := e.service.ChangeBase(t.Context(), e.users["Ada"], e.id(agent)); err != nil {
		t.Errorf("an Admin: %v", err)
	}
	if _, err := e.service.ChangeBase(t.Context(), e.users["Eve"], e.id(agent)); !errors.Is(err, ErrNotFound) && !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("another editor: %v", err)
	}
}

func TestCheckForAnAgentLetsItKeepItsOwnName(t *testing.T) {
	e := newTriggerEnv(t)
	agent := e.create("Ed", basic("Checkout"))
	other := e.create("Ed", basic("Payments"))
	if err := e.service.CheckFor(t.Context(), e.users["Ed"], e.id(agent), basic("Checkout")); err != nil {
		t.Errorf("keeping its name: %v", err)
	}
	wantInvalid(t, e.service.Check(t.Context(), e.users["Ed"], basic("Checkout")), CodeNameTaken)
	wantInvalid(t, e.service.CheckFor(t.Context(), e.users["Ed"], e.id(other), basic("Checkout")), CodeNameTaken)
}

func TestATriggerMatchesItsStoredFormWhateverTheDraftLeftOut(t *testing.T) {
	e := newTriggerEnv(t)
	board := e.scalar(`SELECT gen_random_uuid()::text`)
	onBoard := eventInput("dashboard.created")
	onBoard.Event.DashboardID = board
	unsetInterval := ruleInput("checkout", 5)
	unsetInterval.Rule.IntervalSeconds = 0
	agent := e.create("Ed", withTriggers(Input{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}}, onBoard, unsetInterval, schedule(300)))
	base, err := e.service.ChangeBase(t.Context(), e.users["Ed"], e.id(agent))
	if err != nil {
		t.Fatal(err)
	}
	upper := eventInput("dashboard.created")
	upper.Event.DashboardID = strings.ToUpper(board)
	stray := schedule(300)
	stray.Event = &EventFilter{Types: []string{"observation.created"}}
	if p := base.Propose(withTriggers(Input{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}}, upper, ruleInput("checkout", 5), stray)); !p.Change.Empty() {
		t.Errorf("the stored triggers in another form proposed %+v", p)
	}
}

func TestAChangeHasNoBaseForAMissingOrA2AAgent(t *testing.T) {
	e := newEnv(t)
	if _, err := e.service.ChangeBase(t.Context(), e.users["Ed"], e.id(Agent{ID: e.scalar(`SELECT gen_random_uuid()::text`)})); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing agent: %v", err)
	}
	fake := e.withA2A(a2atest.Script{Bearer: testSecret, Binding: a2a.BindingHTTPJSON})
	remote := e.create("Ada", a2aInput(fake, a2a.AuthBearer, testSecret))
	_, err := e.service.ChangeBase(t.Context(), e.users["Ada"], e.id(remote))
	wantInvalid(t, err, CodeInvalid)
}

func TestAProposalNamesEveryFieldThatMoves(t *testing.T) {
	folder := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	base := Base{Agent: Agent{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}, Tools: []string{"query"}, Version: 3}}
	in := Input{Name: "Cart", Instructions: "Watch checkout.", DatasourceUIDs: []string{"loki"}, FolderIDs: []pgtype.UUID{folder}, Tools: []string{"query", "logs"}}
	p := base.Propose(in)
	if !slices.Equal(p.Fields, []string{"name", "datasources", "folders", "tools"}) || *p.Change.Patch.Name != "Cart" || p.Change.BaseVersion != 3 {
		t.Fatalf("proposal %+v", p)
	}
	if !slices.Equal(*p.Change.Patch.DatasourceUIDs, in.DatasourceUIDs) || !slices.Equal(*p.Change.Patch.FolderIDs, in.FolderIDs) || !slices.Equal(*p.Change.Patch.Tools, in.Tools) {
		t.Errorf("patch %+v", p.Change.Patch)
	}

	long := strings.Repeat("x", MaxNameRunes+1)
	if p := base.Propose(Input{Name: long, Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}, Tools: []string{"query"}}); !slices.Equal(p.Fields, []string{"name"}) || *p.Change.Patch.Name != long {
		t.Errorf("a name the rules refuse is proposed as written, for the check to refuse: %+v", p)
	}
}

func TestAnUnsetScheduleIntervalMatchesTheShortestOne(t *testing.T) {
	unset, shortest := schedule(0), schedule(seconds(MinInterval))
	if triggerKey(unset.Kind, unset.Event, unset.Rule, unset.Schedule, unset.CooldownSeconds) != triggerKey(shortest.Kind, shortest.Event, shortest.Rule, shortest.Schedule, shortest.CooldownSeconds) {
		t.Error("an unset schedule interval does not match the shortest one")
	}
}

func rowOf(rows []ChangeRow, field, state string) *ChangeRow {
	for i := range rows {
		if rows[i].Field == field && rows[i].State == state {
			return &rows[i]
		}
	}
	return nil
}

func sameBudget(value any, perRun, perMonth float64) bool {
	budget, ok := value.(BudgetValue)
	return ok && SameLimit(budget.CostCapUSD, &perRun) && SameLimit(budget.MonthlyCapUSD, &perMonth)
}

func TestAProposalListsOneRowForEachFieldAndTriggerThatMoves(t *testing.T) {
	folder := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	user := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	kept, dropped := eventInput("dashboard.created"), schedule(300)
	base := Base{
		Agent: Agent{
			Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}, Tools: []string{"query"},
			Tell: Tell{Teams: []User{{ID: "team-1", Name: "Checkout team"}}}, Model: ptr("sonnet"), CostCapUSD: ptr(1.0), MonthlyCapUSD: ptr(10.0), Version: 3,
		},
		Triggers: []Trigger{
			{ID: "11111111-1111-1111-1111-111111111111", Kind: KindEvent, Event: kept.Event},
			{ID: "22222222-2222-2222-2222-222222222222", Kind: KindSchedule, Schedule: dropped.Schedule},
		},
	}
	cheaper, monthly := 0.5, 10.0
	in := Input{
		Name: "Cart", Instructions: "Watch the cart.", DatasourceUIDs: []string{"prom", "loki"}, FolderIDs: []pgtype.UUID{folder}, Tools: []string{},
		TellUserIDs: []pgtype.UUID{user}, Model: ptr(""), Effort: ptr("high"), CostCapUSD: LimitOf(&cheaper), MonthlyCapUSD: LimitOf(&monthly),
		Triggers: []TriggerInput{kept, ruleInput("cart", 5)},
	}
	p := base.Propose(in)
	if len(p.Rows) != 9 {
		t.Fatalf("rows %+v", p.Rows)
	}
	if row := rowOf(p.Rows, RowName, RowChanged); row == nil || row.Before != "Checkout" || row.After != "Cart" {
		t.Errorf("name row %+v", row)
	}
	if row := rowOf(p.Rows, RowInstructions, RowChanged); row == nil || row.After != "Watch the cart." {
		t.Errorf("instructions row %+v", row)
	}
	reads := rowOf(p.Rows, RowReads, RowAdded)
	if reads == nil || !slices.Equal(reads.Before.(ReadsValue).DatasourceUIDs, []string{"prom"}) || !slices.Equal(reads.After.(ReadsValue).DatasourceUIDs, []string{"prom", "loki"}) || len(reads.After.(ReadsValue).FolderIDs) != 1 {
		t.Errorf("reads row %+v", reads)
	}
	if row := rowOf(p.Rows, RowTools, RowRemoved); row == nil || len(row.After.([]string)) != 0 || len(row.Before.([]string)) != 1 {
		t.Errorf("tools row %+v", row)
	}
	tell := rowOf(p.Rows, RowTell, RowAdded)
	if tell == nil || !slices.Equal(tell.Before.(TellValue).TeamIDs, []string{"team-1"}) || !slices.Equal(tell.After.(TellValue).TeamIDs, []string{"team-1"}) || len(tell.After.(TellValue).UserIDs) != 1 {
		t.Errorf("tell row %+v", tell)
	}
	model := rowOf(p.Rows, RowModel, RowChanged)
	if model == nil || *model.Before.(ModelValue).Model != "sonnet" || model.After.(ModelValue).Model != nil || *model.After.(ModelValue).Effort != "high" {
		t.Errorf("model row %+v", model)
	}
	if row := rowOf(p.Rows, RowBudget, RowChanged); row == nil || !sameBudget(row.Before, 1, 10) || !sameBudget(row.After, 0.5, 10) {
		t.Errorf("budget row %+v", row)
	}
	removed := rowOf(p.Rows, RowTrigger, RowRemoved)
	if removed == nil || *removed.TriggerID != "22222222-2222-2222-2222-222222222222" || removed.After != nil || removed.Before.(TriggerRequest).Kind != KindSchedule {
		t.Errorf("removed trigger row %+v", removed)
	}
	added := rowOf(p.Rows, RowTrigger, RowAdded)
	if added == nil || *added.TriggerIndex != 1 || added.Before != nil || added.After.(TriggerRequest).Kind != KindRule || added.After.(TriggerRequest).Rule.Service != "cart" {
		t.Errorf("added trigger row %+v", added)
	}
}

func TestAListRowIsAddedWhenItOnlyGainsItemsRemovedWhenItOnlyLosesThemAndChangedWhenBoth(t *testing.T) {
	base := Base{Agent: Agent{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom", "loki"}, Tools: []string{"a", "b"}, Version: 1}}
	for _, c := range []struct {
		name  string
		tools []string
		reads []string
		want  string
	}{
		{"gains", []string{"a", "b", "c"}, []string{"prom", "loki", "tempo"}, RowAdded},
		{"loses", []string{"a"}, []string{"prom"}, RowRemoved},
		{"swaps", []string{"a", "c"}, []string{"prom", "tempo"}, RowChanged},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := base.Propose(Input{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: c.reads, Tools: c.tools})
			if rowOf(p.Rows, RowTools, c.want) == nil || rowOf(p.Rows, RowReads, c.want) == nil {
				t.Errorf("rows %+v, want tools and reads %s", p.Rows, c.want)
			}
		})
	}
}

func TestAnAddedValueIsAddedAndAClearedOneRemoved(t *testing.T) {
	bare := Base{Agent: Agent{Name: "Checkout", Instructions: "Watch checkout.", CostCapUSD: ptr(1.0), MonthlyCapUSD: ptr(10.0), Version: 1}}
	p := bare.Propose(Input{Name: "Checkout", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom"}, Tools: []string{"query"}, Model: ptr("sonnet")})
	for _, field := range []string{RowReads, RowTools, RowModel} {
		if rowOf(p.Rows, field, RowAdded) == nil {
			t.Errorf("no added %s row in %+v", field, p.Rows)
		}
	}
	if p := bare.Propose(Input{Name: "Checkout", Instructions: "Watch checkout."}); len(p.Rows) != 0 {
		t.Errorf("no change listed rows %+v", p.Rows)
	}
	p = bare.Propose(Input{Name: "Checkout", Instructions: "Watch checkout.", CostCapUSD: LimitOf(nil)})
	row := rowOf(p.Rows, RowBudget, RowChanged)
	if row == nil || row.After.(BudgetValue).CostCapUSD != nil || !SameLimit(row.After.(BudgetValue).MonthlyCapUSD, ptr(10.0)) {
		t.Errorf("turning off the cost limit proposed %+v, want only that limit gone", row)
	}
}
