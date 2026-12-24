package prompts

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
	"github.com/observebase/observebase/spec/examples"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("."), name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimRight(string(b), "\n")
}

func TestGuideForAddsOnlyTheSectionsOfTheGivenTypesInAFixedOrder(t *testing.T) {
	t.Parallel()
	base := read(t, "spec_guide.md")
	section := map[string]string{}
	for _, name := range []string{"prometheus", "clickhouse", "loki", "tempo", "jaeger", "search", "audit"} {
		section[name] = read(t, "guide/"+name+".md")
	}
	join := func(names ...string) string {
		parts := []string{base}
		for _, n := range names {
			parts = append(parts, section[n])
		}
		return strings.Join(parts, "\n\n") + "\n"
	}
	cases := []struct {
		types []spec.DatasourceType
		want  string
	}{
		{nil, join()},
		{[]spec.DatasourceType{"graphite"}, join()},
		{[]spec.DatasourceType{spec.Loki, spec.Prometheus}, join("prometheus", "loki")},
		{[]spec.DatasourceType{spec.OpenSearch}, join("search")},
		{[]spec.DatasourceType{spec.Elasticsearch, spec.OpenSearch}, join("search")},
		{GuideTypes(string(spec.OpenSearch), true), join("search", "audit")},
		{[]spec.DatasourceType{spec.Jaeger, spec.Tempo, spec.ClickHouse}, join("clickhouse", "tempo", "jaeger")},
	}
	for _, c := range cases {
		if got := GuideFor(c.types); got != c.want {
			t.Errorf("GuideFor(%v) picked the wrong sections", c.types)
		}
	}
	if got := SpecGuide(); got != join("prometheus", "clickhouse", "loki", "tempo", "jaeger", "search") {
		t.Errorf("SpecGuide does not hold every datasource section without the audit trail")
	}
}

func TestOnlyABuiltInDatasourceAddsTheAuditTrailGuide(t *testing.T) {
	t.Parallel()
	if got := GuideTypes("opensearch", true); len(got) != 2 || got[0] != spec.OpenSearch || got[1] != AuditTrail {
		t.Errorf("built in = %v", got)
	}
	if got := GuideTypes("loki", false); len(got) != 1 || got[0] != spec.Loki {
		t.Errorf("configured = %v", got)
	}
}

func TestBuildIsTheSystemPromptScopeGuideAndCompactExample(t *testing.T) {
	t.Parallel()
	if System() != read(t, "system.md")+"\n" || Scope() != read(t, "scope.md")+"\n" {
		t.Fatalf("System or Scope is not its embedded file")
	}
	var example bytes.Buffer
	if err := json.Compact(&example, examples.CheckoutServiceHealth); err != nil {
		t.Fatal(err)
	}
	types := []spec.DatasourceType{spec.Prometheus}
	want := read(t, "system.md") + "\n\n" + read(t, "scope.md") +
		"\n\n# Authoring guide\n" + strings.TrimRight(GuideFor(types), "\n") +
		"\n\n# Example Spec (format only)\n```json\n" + example.String() + "\n```\n"
	if got := Build(types); got != want {
		t.Errorf("Build differs from its parts")
	}
	if _, err := spec.Parse(example.Bytes()); err != nil {
		t.Errorf("the example in the prompt does not parse: %v", err)
	}
}

func TestInvestigateHoldsThePlaybooksInOrderThenTheScopeAndFullGuide(t *testing.T) {
	t.Parallel()
	parts := []string{read(t, "investigate.md")}
	for _, name := range []string{"full", "incident", "measure", "logs", "traces", "inventory", "explain"} {
		parts = append(parts, read(t, "playbook/"+name+".md"))
	}
	want := strings.Join(parts, "\n\n") + "\n\n" + read(t, "scope.md") + "\n\n# Authoring guide\n" + strings.TrimRight(SpecGuide(), "\n") + "\n"
	if got := Investigate(); got != want {
		t.Errorf("Investigate differs from its parts")
	}
}

func TestCompactJSONPanicsOnABrokenExample(t *testing.T) {
	t.Parallel()
	defer func() {
		if r := recover(); r == nil || !strings.HasPrefix(r.(string), "prompts: embedded example does not compact: ") {
			t.Errorf("recover = %v", r)
		}
	}()
	compactJSON([]byte("{"))
}
