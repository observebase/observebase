package studio

import (
	"testing"
)

func withTriggers(in Input, triggers ...TriggerInput) Input {
	in.Triggers = triggers
	return in
}

func TestCheckRunsEveryCheckCreateRunsAndSavesNothing(t *testing.T) {
	e := newTriggerEnv(t)
	e.create("Ed", basic("Checkout watcher"))
	before := e.scalar(`SELECT count(*)::text FROM agents`)

	good := withTriggers(Input{Name: "Cart watcher", Instructions: "Watch the cart.", DatasourceUIDs: []string{"prom"}}, ruleInput("cart", 5), eventInput("observation.created"))
	if err := e.service.Check(t.Context(), e.users["Ed"], good); err != nil {
		t.Fatalf("check of a good draft: %v", err)
	}

	if err := e.service.Check(t.Context(), e.users["Vic"], good); err == nil {
		t.Error("a viewer checked a draft")
	}
	wantInvalid(t, e.service.Check(t.Context(), e.users["Ed"], withTriggers(basic("checkout WATCHER"))), CodeNameTaken)
	wantInvalid(t, e.service.Check(t.Context(), e.users["Ed"], Input{Name: " ", Instructions: "x"}), CodeInvalid)
	wantInvalid(t, e.service.Check(t.Context(), e.users["Ed"], withTriggers(basic("Fast"), schedule(5))), CodeInvalidTrigger)
	e.hidden["loki"] = true
	wantInvalid(t, e.service.Check(t.Context(), e.users["Ed"], Input{Name: "Logs", Instructions: "x", DatasourceUIDs: []string{"loki"}}), CodeScopeNotRead)
	e.tools.refuse["grafana_query"] = "grafana_query is not open to its owner"
	wantInvalid(t, e.service.Check(t.Context(), e.users["Ed"], Input{Name: "Tool", Instructions: "x", Tools: []string{"grafana_query"}}), CodeToolNotAllow)

	if after := e.scalar(`SELECT count(*)::text FROM agents`); after != before {
		t.Errorf("check changed custom agents from %s to %s", before, after)
	}
	if n := e.scalar(`SELECT count(*)::text FROM agent_triggers`); n != "0" {
		t.Errorf("check saved %s triggers", n)
	}
}

func TestMatchingFindsACustomAgentWithTheSameRuleOrEventAndScope(t *testing.T) {
	e := newTriggerEnv(t)
	saved := e.create("Ed", withTriggers(
		Input{Name: "Checkout watcher", Instructions: "Watch checkout.", DatasourceUIDs: []string{"prom", "loki"}},
		ruleInput("checkout", 5), eventInput("run.failed", "dashboard.created"),
	))
	openAgent := e.create("Ed", withTriggers(Input{Name: "Open reader", Instructions: "Watch it all."}, eventInput("thread.opened")))
	scheduleOnly := e.create("Ed", withTriggers(Input{Name: "Hourly", Instructions: "Check in.", DatasourceUIDs: []string{"prom"}}, schedule(3600)))

	draft := func(datasources []string, triggers ...TriggerInput) Input {
		return withTriggers(Input{Name: "Draft", Instructions: "x", DatasourceUIDs: datasources}, triggers...)
	}
	for _, tc := range []struct {
		name  string
		input Input
		want  string
		kind  string
	}{
		{"the same rule", draft([]string{"prom"}, ruleInput("checkout", 5)), saved.ID, KindRule},
		{"the same events in another order", draft([]string{"prom"}, eventInput("dashboard.created", "run.failed")), saved.ID, KindEvent},
		{"a rule among others", draft([]string{"prom"}, schedule(3600), ruleInput("checkout", 5)), saved.ID, KindRule},
		{"another threshold", draft([]string{"prom"}, ruleInput("checkout", 6)), "", ""},
		{"another service", draft([]string{"prom"}, ruleInput("cart", 5)), "", ""},
		{"other events", draft([]string{"prom"}, eventInput("run.failed")), "", ""},
		{"a datasource the custom agent lacks", draft([]string{"prom", "tempo"}, ruleInput("checkout", 5)), "", ""},
		{"only a schedule", draft([]string{"prom"}, schedule(3600)), "", ""},
		{"no triggers", draft([]string{"prom"}), "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := e.service.Matching(t.Context(), e.users["Ed"], tc.input)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(got) != 0 {
					t.Errorf("matched %+v, want nothing", got)
				}
				return
			}
			if len(got) != 1 || got[0].AgentID != tc.want || got[0].TriggerKind != tc.kind || got[0].Name != "Checkout watcher" || got[0].State != saved.State {
				t.Errorf("matched %+v, want %s by %s", got, tc.want, tc.kind)
			}
		})
	}
	if got, err := e.service.Matching(t.Context(), e.users["Ed"], draft([]string{"loki", "tempo"}, eventInput("thread.opened"))); err != nil || len(got) != 1 || got[0].AgentID != openAgent.ID {
		t.Errorf("a custom agent that reads everything matched %+v %v, want %s", got, err, openAgent.ID)
	}
	if scheduleOnly.ID == "" {
		t.Fatal("no agent")
	}

	if got, err := e.service.Matching(t.Context(), e.users["Vic"], draft([]string{"prom"}, ruleInput("checkout", 5))); err != nil || len(got) != 0 {
		t.Errorf("a member who cannot view the observation matched %+v %v", got, err)
	}
	_, err := e.service.Matching(t.Context(), e.users["Ed"], draft([]string{"prom"}, schedule(5)))
	wantInvalid(t, err, CodeInvalidTrigger)
}

func TestCreateRecordsABuildNewChoiceOnTheCreateEventOnly(t *testing.T) {
	e := newEnv(t)
	plain := e.create("Ed", basic("Plain"))
	chosen := basic("Chosen")
	chosen.BuildNew = true
	built := e.create("Ed", chosen)

	data := map[string]map[string]any{}
	for _, event := range e.d.AuditEvents(t, "custom_agent.create") {
		data[event.TargetID] = event.Data
	}
	if _, ok := data[plain.ID]["build_new"]; ok {
		t.Errorf("a create without the choice recorded %+v", data[plain.ID])
	}
	if data[built.ID]["build_new"] != true {
		t.Errorf("the create event of a chosen build holds %+v, want build_new true", data[built.ID])
	}
	if n := e.scalar(`SELECT count(*)::text FROM audit_events WHERE action = 'custom_agent.draft_build_new'`); n != "0" {
		t.Errorf("%s separate build_new events, want none", n)
	}
}
