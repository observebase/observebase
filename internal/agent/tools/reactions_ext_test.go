package tools_test

import (
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/revisions"
)

func TestARunReactsAsItsAgentOnlyInItsOwnConversation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	chatRun := w.chatRun(w.editor)
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: chatRun.run, ChatID: chatRun.chat}

	got := w.okIn(w.editor, run, "react", map[string]any{"emoji": "👀"})
	if !got.Reacted || got.str("message_id") != chatRun.run {
		t.Fatalf("react without message_id = %v %s", got.Reacted, got.raw)
	}
	wantIn(t, got, `"emoji":"👀","count":1,"mine":true`)
	if n := w.count(`SELECT count(*) FROM message_reactions WHERE message_id = $1 AND actor_kind = 'agent'`, chatRun.run); n != 1 {
		t.Errorf("agent reactions = %d, want 1", n)
	}
	if n := w.count(`SELECT count(*) FROM message_reactions WHERE actor_kind = 'user'`); n != 0 {
		t.Errorf("user reactions = %d, want none", n)
	}

	again := w.okIn(w.editor, run, "react", map[string]any{"message_id": chatRun.run, "emoji": "👀"})
	wantIn(t, again, `"count":1`)
	took := w.okIn(w.editor, run, "unreact", map[string]any{"emoji": "👀"})
	if took.Reacted {
		t.Error("taking a reaction back counts against the run's limit")
	}
	wantIn(t, took, `"reactions":[]`)

	if noop := w.okIn(w.editor, run, "unreact", map[string]any{"emoji": "✅"}); noop.Reacted {
		t.Error("an unreact counts as a reaction")
	}
	w.okIn(w.editor, run, "react", map[string]any{"emoji": "✅"})
	if twice := w.okIn(w.editor, run, "react", map[string]any{"emoji": "✅"}); twice.Reacted {
		t.Error("reacting again with the same emoji counts against the run's limit")
	}

	id := w.dashboard(w.editor, w.general, "Shop")
	opened := w.ok(w.editor, "open_thread", map[string]any{"target": "dashboard:" + id, "body": "Why is this flat?"})
	comment, _ := opened.body["comment"].(map[string]any)["id"].(string)
	wantCode(t, w.callIn(w.editor, run, "react", map[string]any{"message_id": comment, "emoji": "👀"}), "outside_run")
	wantCode(t, w.callIn(w.editor, run, "react", map[string]any{"emoji": "not an emoji"}), "invalid_emoji")

	private := tools.Run{Mode: tools.ModeInvestigate, RequestID: chatRun.run, ChatID: chatRun.chat, DashboardID: id}
	w.okIn(w.editor, private, "react", map[string]any{"emoji": "✅"})
	suggest := tools.Run{Mode: tools.ModeSuggest, RequestID: chatRun.run, PanelID: "note"}
	wantCode(t, w.callIn(w.editor, suggest, "react", map[string]any{"emoji": "✅"}), "out_of_scope")
}

func TestAConnectedAgentReactsAsItselfAndAUserUsesTheWebApp(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.dashboard(w.editor, w.general, "Shop")
	opened := w.ok(w.editor, "open_thread", map[string]any{"target": "dashboard:" + id, "body": "Why is this flat?"})
	comment, _ := opened.body["comment"].(map[string]any)["id"].(string)

	wantCode(t, w.call(w.editor, "react", map[string]any{"message_id": comment, "emoji": "👀"}), "agent_only")
	wantCode(t, w.call(w.editor, "react", map[string]any{"emoji": "👀"}), "invalid_request")

	w.exec(`INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ('claude-code', 'claude-code', ARRAY['https://client.example.com/cb'])`)
	grant := w.text(`INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', 'claude-code', $1, 'https://observebase.example.com/mcp', now() + interval '1 day') RETURNING id::text`, w.editor.ID)
	ctx := claims.WithClaimer(as(t.Context(), w.editor), claims.Claimer{Kind: revisions.AssignMCP, ID: grant})
	got := w.callCtx(ctx, "react", map[string]any{"message_id": comment, "emoji": "👀"})
	if got.IsError || got.Reacted {
		t.Fatalf("react over MCP = %v %s", got.Reacted, got.raw)
	}
	wantIn(t, got, `"emoji":"👀","count":1,"mine":true`)
	if name := w.text(`SELECT actor_name FROM message_reactions WHERE message_id = $1 AND actor_kind = 'agent'`, comment); name == "" {
		t.Error("the reaction names no agent")
	}

	viewer := claims.WithClaimer(as(t.Context(), w.viewer), claims.Claimer{Kind: revisions.AssignMCP, ID: "not-a-uuid"})
	wantCode(t, w.callCtx(viewer, "react", map[string]any{"message_id": comment, "emoji": "👀"}), "agent_only")
	wantCode(t, w.callCtx(ctx, "unreact", map[string]any{"message_id": unknownID, "emoji": "👀"}), "not_found")
}
