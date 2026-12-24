package cli

import (
	"encoding/json"
	"testing"
)

func TestAnActorKeepsWhoAnAgentActedForInText(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		`{"label":"Ada"}`: "Ada",
		`{"label":"Ada","acting_for":null,"agent":null}`:                                                                                  "Ada",
		`{"label":"Observer","acting_for":{"name":"Ada"},"agent":{"kind":"builtin","name":"Observer"}}`:                                   "Observer for Ada",
		`{"label":"Ada","acting_for":{"name":"Ada"},"agent":{"kind":"mcp","name":"Cursor"}}`:                                              "Ada (via Cursor)",
		`{"label":"Ada","acting_for":{"name":"Ada"},"agent":{"kind":"mcp","name":"MCP","client":"Cursor"},"run_id":null}`:                 "Ada (via Cursor)",
		`{"label":"Claude Code","acting_for":{"name":"Ada"},"agent":{"kind":"mcp","name":"Claude Code","client":"Cursor"},"run_id":"r1"}`: "Claude Code (Ada's agent)",
		`{"label":"Pager","acting_for":{"name":"Ada"},"agent":{"kind":"a2a","name":"Pager"}}`:                                             "Pager",
	} {
		var a actorText
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			t.Fatal(err)
		}
		if got := a.String(); got != want {
			t.Errorf("%s = %q, want %q", raw, got, want)
		}
	}
}
