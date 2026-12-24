package filter

import (
	"reflect"
	"testing"

	"github.com/observebase/observebase/internal/kql"
)

func TestFieldsAreCopiesAndKnownAcceptsNamesAliasesAndGlobs(t *testing.T) {
	t.Parallel()
	list := Fields()
	if len(list) != len(fieldList) || list[0].Name != occurredField {
		t.Fatalf("Fields() = %d fields", len(list))
	}
	for i := range list {
		if list[i].Name == "category" {
			list[i].Values[0] = "changed"
		}
		if list[i].Name == "actor_name" {
			list[i].Aliases[0] = "changed"
		}
	}
	if fieldIndex["category"].Values[0] != "auth" || fieldIndex["actor_name"].Aliases[0] != "actor" {
		t.Errorf("Fields() shares its slices with the index")
	}
	for name, want := range map[string]bool{
		"status": true, "ACTOR.Email": true, "ip": true, "agent_*": true, "*_id": true, "target*": true, "a*e*l": true,
		"seq": false, "data": false, "zz*": false, "target": true, "*": true, "": false,
	} {
		if Known(name) != want {
			t.Errorf("Known(%q) = %v", name, !want)
		}
	}
	for _, f := range Fields() {
		if want := f.Name != targetFieldKey && f.Name != "actor_email"; f.Groupable() != want {
			t.Errorf("%s groupable = %v", f.Name, !want)
		}
	}
	if !fieldIndex["actor"].Groupable() || fieldIndex["actor"].email != emailOrName || fieldIndex["actor.name"].email != emailNone {
		t.Errorf("only the short name actor also matches the email")
	}
}

func TestGlobsMatchWholeNames(t *testing.T) {
	t.Parallel()
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"status", "status", true}, {"stat", "status", false}, {"*", "x", true}, {"a*", "abc", true}, {"*c", "abc", true},
		{"a*b*c", "abxbc", true}, {"a*b*c", "ac", false}, {"ab*bc", "abc", false}, {"a*x*c", "abc", false},
	}
	for _, c := range cases {
		if globMatch(c.pattern, c.name) != c.want {
			t.Errorf("globMatch(%q, %q) = %v", c.pattern, c.name, !c.want)
		}
	}
}

func TestUnknownFieldsSuggestTheNearestNames(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"agent":        `unknown field "agent"; did you mean "agent_id" or "agent_name"?`,
		"target_":      `unknown field "target_"; did you mean "target_kind", "target_id" or "target_name"?`,
		"actor_emial":  `unknown field "actor_emial"; did you mean "actor_email"?`,
		"actor.emial":  `unknown field "actor.emial"; did you mean "actor.email"?`,
		"trace_foo":    `unknown field "trace_foo"; did you mean "trace_id"?`,
		"qqqqqqqqqqqq": `unknown field "qqqqqqqqqqqq"`,
	}
	for name, want := range cases {
		if got := unknownFieldMessage(name); got != want {
			t.Errorf("unknownFieldMessage(%q) = %s", name, got)
		}
	}
	if got := nearest("APi", originValues); got != "api" {
		t.Errorf("nearest(APi) = %q", got)
	}
	if got := nearest("webb", originValues); got != "web" {
		t.Errorf("nearest(webb) = %q", got)
	}
	if got := nearest("zzzz", originValues); got != "" {
		t.Errorf("nearest(zzzz) = %q", got)
	}
}

func TestEveryEventColumnIsAFieldOrInternal(t *testing.T) {
	t.Parallel()
	columns := map[string]bool{}
	for _, f := range fieldList {
		if f.column != "" {
			columns[f.column] = true
		}
	}
	var internal []string
	for _, c := range eventColumns {
		if !columns[c] {
			internal = append(internal, c)
		}
	}
	if want := []string{"seq", "data"}; !reflect.DeepEqual(internal, want) {
		t.Errorf("columns with no field = %q", internal)
	}
	kinds := kqlFields()
	if len(kinds) != len(fieldIndex) || kinds["duration"] != kql.Number || kinds["occurred_at"] != kql.Date || kinds["client_ip"] != kql.IP || kinds["target"] != kql.Keyword {
		t.Errorf("kqlFields = %v", kinds)
	}
}
