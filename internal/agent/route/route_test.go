package route_test

import (
	"testing"

	"github.com/observebase/observebase/internal/agent/route"
)

func TestParseAcceptsOnlyTheFullRunAndTheNamedTaskTypes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw  string
		want route.Task
		ok   bool
		name string
	}{
		{"", route.Full, true, "full"},
		{"measure", route.Measure, true, "measure"},
		{"logs", route.Logs, true, "logs"},
		{"traces", route.Traces, true, "traces"},
		{"incident", route.Incident, true, "incident"},
		{"inventory", route.Inventory, true, "inventory"},
		{"explain", route.Explain, true, "explain"},
		{"search", route.Search, true, "search"},
		{"full", "full", false, "full"},
		{"Logs", "Logs", false, "Logs"},
		{"metrics", "metrics", false, "metrics"},
	} {
		got, ok := route.Parse(tc.raw)
		if got != tc.want || ok != tc.ok || got.Name() != tc.name {
			t.Errorf("Parse(%q) = %q, %v, name %q; want %q, %v, name %q", tc.raw, got, ok, got.Name(), tc.want, tc.ok, tc.name)
		}
	}
}

func TestTasksListsEveryNarrowingTypeOnceAndNeverTheFullRun(t *testing.T) {
	t.Parallel()
	seen := map[route.Task]bool{}
	for _, task := range route.Tasks {
		if task == route.Full || seen[task] {
			t.Errorf("Tasks holds %q twice or the full run", task)
		}
		seen[task] = true
		if parsed, ok := route.Parse(task.Name()); !ok || parsed != task {
			t.Errorf("%q does not round-trip through its name", task)
		}
	}
	if len(route.Tasks) != 7 {
		t.Errorf("Tasks = %v", route.Tasks)
	}
}
