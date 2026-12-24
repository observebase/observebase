package db

import (
	"slices"
	"testing"
)

func TestLeavesFirstPutsEveryTableBeforeTheTablesItsKeysPointAt(t *testing.T) {
	t.Parallel()
	tables := []string{"dashboards", "folders", "observations", "runs", "run_events", "saved_searches"}
	keys := []key{
		{"dashboards", "folders"}, {"observations", "folders"}, {"saved_searches", "folders"},
		{"run_events", "runs"}, {"run_events", "runs"}, {"runs", "dashboards"},
		{"runs", "unrelated"}, {"unrelated", "folders"},
	}
	got := leavesFirst(tables, keys)
	want := []string{"observations", "run_events", "saved_searches", "runs", "dashboards", "folders"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestLeavesFirstKeepsEveryTableWhenKeysFormACycle(t *testing.T) {
	t.Parallel()
	tables := []string{"a", "b", "c", "d"}
	got := leavesFirst(tables, []key{{"a", "b"}, {"b", "a"}, {"c", "a"}})
	want := []string{"c", "d", "a", "b"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}
