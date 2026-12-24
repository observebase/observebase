package catalogue

import (
	"slices"
	"testing"
)

func TestEachClaudeModelOffersOnlyTheEffortsItTakes(t *testing.T) {
	cases := []struct {
		model string
		want  []string
	}{
		{"claude-haiku-4-5", []string{}},
		{"claude-haiku-4-5-20251001", []string{}},
		{"claude-sonnet-4-5", []string{}},
		{"claude-sonnet-4-20250514", []string{}},
		{"claude-3-5-haiku-20241022", []string{}},
		{"claude-opus-4-1", []string{}},
		{"claude-opus-4-5", []string{"low", "medium", "high"}},
		{"claude-opus-4-6", []string{"low", "medium", "high", "max"}},
		{"claude-sonnet-4-6", []string{"low", "medium", "high", "max"}},
		{"claude-opus-4-7", everyClaudeEffort},
		{"claude-opus-5", everyClaudeEffort},
		{"claude-sonnet-5-5", everyClaudeEffort},
		{"claude-haiku-5-5", everyClaudeEffort},
		{"claude-fable-5-2", everyClaudeEffort},
		{"gpt-5", everyClaudeEffort},
	}
	for _, c := range cases {
		if got := modelEfforts(c.model, everyClaudeEffort); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.model, got, c.want)
		}
	}
}

func TestAModelThatTakesNoEffortHasNoDefaultAndRunsWithoutOne(t *testing.T) {
	c := New(Input{
		Provider:       "anthropic",
		Models:         []string{"claude-haiku-4-5", "claude-opus-4-5"},
		Efforts:        everyClaudeEffort,
		Effort:         "medium",
		QuestionEffort: "xhigh",
	})
	haiku, opus := "anthropic/claude-haiku-4-5", "anthropic/claude-opus-4-5"
	view := c.View()
	if len(view.Models[0].Efforts) != 0 || view.Models[0].DefaultEffort != nil {
		t.Fatalf("haiku offers %v with default %v", view.Models[0].Efforts, view.Models[0].DefaultEffort)
	}
	if got := c.RunEffort(haiku, "high", true); got != "" {
		t.Errorf("haiku investigation runs at %q", got)
	}
	if _, err := c.Resolve(&haiku, new("low")); err == nil {
		t.Error("haiku accepted an effort")
	}
	if got := c.RunEffort(opus, "", false); got != "medium" {
		t.Errorf("opus ask runs at %q", got)
	}
	if got := c.RunEffort(opus, "", true); got != "" {
		t.Errorf("opus investigation runs at %q, a level it does not take", got)
	}
}
