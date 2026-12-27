package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
)

func (w *world) page(by auth.Principal, title string) (observation, text, panel string) {
	w.t.Helper()
	made := w.ok(by, "create_observation", map[string]any{"title": title, "folder_id": w.general.String(), "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z",
		"blocks": []any{map[string]any{"kind": "text", "markdown": "Started"}, map[string]any{"kind": "panel", "panel": rawJSON(upPanel)}}})
	observation = made.str("observation_id")
	blocks := w.ok(by, "get_observation", map[string]any{"observation_id": observation}).list("blocks")
	return observation, blocks[0].(map[string]any)["id"].(string), blocks[1].(map[string]any)["id"].(string)
}

func TestAnAgentSuggestsAChangeAndTheBlockStaysAsItIs(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	commenter := w.user("co", auth.RoleCommenter)
	page, text, panel := w.page(w.editor, "Checkout")
	other, _, _ := w.page(w.editor, "Other")
	send := func(block string, fields map[string]any) map[string]any {
		input := map[string]any{"observation_id": page, "block_id": block, "version": 1}
		for name, value := range fields {
			input[name] = value
		}
		return input
	}
	empty := strings.Replace(upPanel, "vector(1)", "absent_x", 1)
	for _, tc := range []struct {
		name  string
		by    auth.Principal
		input map[string]any
		code  string
	}{
		{"a viewer", w.viewer, send(text, map[string]any{"markdown": "x"}), "forbidden_role"},
		{"nothing", commenter, send(text, nil), "invalid_request"},
		{"a removal with content", commenter, send(text, map[string]any{"markdown": "x", "remove": true}), "invalid_request"},
		{"two contents", commenter, send(text, map[string]any{"markdown": "x", "panel": rawJSON(upPanel)}), "invalid_request"},
		{"no version", commenter, map[string]any{"observation_id": page, "block_id": text, "remove": true}, "invalid_request"},
		{"a bad observation", commenter, send(text, map[string]any{"observation_id": "x", "remove": true}), "invalid_request"},
		{"a bad block", commenter, send("x", map[string]any{"remove": true}), "invalid_request"},
		{"the content it has", commenter, send(text, map[string]any{"markdown": "Started"}), "invalid_request"},
		{"HTML", commenter, send(text, map[string]any{"markdown": "<b>x</b>"}), "html_not_allowed"},
		{"a panel without data", commenter, send(panel, map[string]any{"panel": rawJSON(empty)}), "invalid_spec"},
		{"a stale version", commenter, send(text, map[string]any{"version": 2, "remove": true}), "version_conflict"},
		{"a block of another observation", commenter, send(text, map[string]any{"observation_id": other, "remove": true}), "not_found"},
		{"an unknown block", commenter, send(unknownID, map[string]any{"remove": true}), "not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) { wantCode(t, w.call(tc.by, "suggest_block_change", tc.input), tc.code) })
	}

	made := w.ok(commenter, "suggest_block_change", send(text, map[string]any{"markdown": "Started at noon"}))
	wantIn(t, made, `"action":"replace"`, `"state":"open"`, `"url":"https://observebase.example.com/o/`+page+`"`)
	w.ok(commenter, "suggest_block_change", send(panel, map[string]any{"panel": rawJSON(strings.Replace(upPanel, `"Up"`, `"Up again"`, 1))}))
	w.ok(commenter, "suggest_block_change", send(panel, map[string]any{"remove": true}))
	wantIn(t, w.ok(w.viewer, "get_observation", map[string]any{"observation_id": page}), `"markdown":"Started"`, `"title":"Up"`)
	if n := w.count(`SELECT count(*) FROM observation_suggestions`); n != 3 {
		t.Errorf("%d suggestions, want 3", n)
	}
}

func TestARunSuggestsOnlyOnThePageItIsAbout(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	page, text, _ := w.page(w.editor, "Checkout")
	other, otherText, _ := w.page(w.editor, "Other")
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.editor, "ask", nil), Observations: []string{page}}
	suggest := func(observation, block string) out {
		return w.callIn(w.editor, run, "suggest_block_change", map[string]any{"observation_id": observation, "block_id": block, "version": 1, "markdown": "Better"})
	}
	if o := suggest(page, text); o.IsError {
		t.Fatalf("suggest_block_change = %s", o.raw)
	}
	if got := w.text(`SELECT agent_text::text || ' ' || run_id::text FROM observation_suggestions`); got != "true "+run.RequestID {
		t.Errorf("the suggestion = %s", got)
	}
	wantCode(t, suggest(other, otherText), "out_of_scope")
	wantCode(t, suggest(page, otherText), "not_found")
}
