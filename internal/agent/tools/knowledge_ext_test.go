package tools_test

import (
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/knowledge"
)

func TestAnAgentSuggestsKnowledgeAndAPersonMergesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	carl := w.user("carl", auth.RoleCommenter)
	lesson := map[string]any{"kind": "lesson", "title": "Pool is full", "body": "Raise the limit.", "services": []string{"checkout"}}
	wantCode(t, w.call(w.viewer, "suggest_knowledge", lesson), "forbidden_role")
	wantCode(t, w.call(carl, "suggest_knowledge", map[string]any{"title": "Pool is full"}), "invalid_request")
	suggested := w.ok(carl, "suggest_knowledge", lesson)
	if empty := w.ok(w.viewer, "list_knowledge", map[string]any{}); len(empty.str("knowledge")) != 0 {
		t.Errorf("a suggestion is listed: %s", empty.raw)
	}
	wantIn(t, w.ok(w.viewer, "get_proposal", map[string]any{"proposal_id": suggested.str("id")}), "Raise the limit.")
	wantIn(t, w.ok(w.viewer, "describe", map[string]any{"kind": "proposal", "id": suggested.str("id")}), "add a lesson")
	wantCode(t, w.call(w.editor, "merge_proposal", map[string]any{"proposal_id": suggested.str("id"), "revision": 1}), "forbidden_role")
	wantIn(t, w.ok(carl, "discard_proposal", map[string]any{"proposal_id": suggested.str("id")}), "discarded")
	if n := w.count(`SELECT count(*) FROM knowledge`); n != 0 {
		t.Errorf("agents made %d entries", n)
	}
}

func TestAgentsReadKnowledge(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	entry, err := w.entries.Create(t.Context(), w.editor, knowledge.Input{Kind: knowledge.KindRunbook, Title: "Pool is full", Body: "Raise the limit.", Services: []string{"checkout"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, narrow := range []map[string]any{{}, {"words": "pool"}, {"service": "Checkout"}, {"kind": "runbook"}} {
		wantIn(t, w.ok(w.viewer, "list_knowledge", narrow), entry.ID)
	}
	wantCode(t, w.call(w.viewer, "list_knowledge", map[string]any{"cursor": "x"}), "invalid_request")
	wantIn(t, w.ok(w.viewer, "get_knowledge", map[string]any{"id": entry.ID}), "Raise the limit.")
	wantIn(t, w.ok(w.viewer, "describe", map[string]any{"kind": "knowledge", "id": entry.ID}), "Runbook about checkout, version 1.")
	wantCode(t, w.call(w.viewer, "get_knowledge", map[string]any{"id": unknownID}), "not_found")
	wantCode(t, w.call(w.editor, "suggest_knowledge", map[string]any{"knowledge_id": entry.ID, "version": 2, "body": "x"}), "knowledge_changed")
	wantIn(t, w.ok(w.editor, "suggest_knowledge", map[string]any{"knowledge_id": entry.ID, "version": 1, "body": "Raise it to 50."}), entry.ID)
}
