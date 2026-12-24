package tools

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

const toolsReferencePath = "../../../reference/tools.json"

type toolReference struct {
	Name           string    `json:"name"`
	MinRole        auth.Role `json:"min_role"`
	AgentOnly      bool      `json:"agent_only,omitempty"`
	Destructive    bool      `json:"destructive,omitempty"`
	LeftOutOfRuns  bool      `json:"left_out_of_runs,omitempty"`
	OnlyWithLedger bool      `json:"only_with_investigation_loop,omitempty"`
}

func renderToolsReference(t *testing.T) string {
	t.Helper()
	base, loop := registry(false), registry(true)
	offers := func(r *Registry, run Run) int {
		return len(toolNames(r.List(), func(t Tool) bool { return t.OfferedInMode(run) }))
	}
	line := func(v any) string {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	always := toolNames(base.List(), func(Tool) bool { return true })
	var rows []string
	for _, tl := range loop.List() {
		rows = append(rows, "    "+line(toolReference{
			Name: tl.Name, MinRole: tl.MinRole, AgentOnly: tl.AgentOnly, Destructive: tl.Destructive,
			LeftOutOfRuns: leftOutOfRuns[tl.Name] != "", OnlyWithLedger: !slices.Contains(always, tl.Name),
		}))
	}
	offered := line(map[string]int{
		"create":                offers(base, Run{Mode: ModeCreate}),
		"revise":                offers(base, Run{Mode: ModeRevise}),
		"suggest":               offers(base, Run{Mode: ModeSuggest}),
		"investigate":           offers(base, Run{Mode: ModeInvestigate}),
		"investigate_with_loop": offers(loop, Run{Mode: ModeInvestigate}),
		"chat_question":         offers(base, Run{Mode: ModeCreate, ChatID: "c"}),
	})
	return "{\n  \"offered\": " + offered + ",\n  \"tools\": [\n" + strings.Join(rows, ",\n") + "\n  ]\n}\n"
}

func TestToolsReferenceIsCurrent(t *testing.T) {
	want := renderToolsReference(t)
	if *update {
		if err := os.WriteFile(toolsReferencePath, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(toolsReferencePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("reference/tools.json is out of date with the tool registry; run make generate")
	}
}
