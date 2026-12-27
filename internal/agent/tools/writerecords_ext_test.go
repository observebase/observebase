package tools_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
)

func inCall(ctx context.Context, tool string) context.Context {
	ctx = audit.Open(ctx, audit.Scope{Actor: audit.Actor{Kind: audit.ActorSystem}, Initiator: audit.InitiatorAgent, Origin: audit.Origin{Kind: string(origin.MCP)}})
	audit.BeginCall(ctx, tool)
	return ctx
}

func (w *world) auditedActions() []string {
	w.t.Helper()
	var actions []string
	if err := json.Unmarshal([]byte(w.text(`SELECT coalesce(jsonb_agg(action ORDER BY seq), '[]')::text FROM audit_events`)), &actions); err != nil {
		w.t.Fatal(err)
	}
	return actions
}

func (w *world) recorded(ctx context.Context, name string, input any) []string {
	w.t.Helper()
	before := len(w.auditedActions())
	if o := w.callCtx(inCall(ctx, name), name, input); o.IsError {
		w.t.Fatalf("%s: %s", name, o.raw)
	}
	return w.auditedActions()[before:]
}

func TestAWriteWithNoEventOfItsOwnRecordsItsCallInItsTransaction(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	board := map[string]any{"dashboard_id": w.dashboard(w.editor, w.general, "Shop")}
	started := w.ok(w.editor, "start_run", map[string]any{"prompt": "why is checkout slow", "new_chat": true})
	run, chat := map[string]any{"id": started.str("id")}, started.str("chat_id")
	asked := w.chatRun(w.editor)
	inChat := inRun(t.Context(), w.editor, tools.Run{Mode: tools.ModeInvestigate, RequestID: asked.run, ChatID: asked.chat})
	building := inRun(t.Context(), w.editor, tools.Run{Mode: tools.ModeCreate, Build: true, ExistingChecked: true, RequestID: w.request(w.editor, "ask", nil)})
	searchID, search := w.searchRun(t)
	searching := inRun(t.Context(), w.editor, search)
	w.exec(`UPDATE runs SET claim_epoch = 0 WHERE id = $1`, searchID)
	editor := as(t.Context(), w.editor)

	for _, tc := range []struct {
		tool  string
		ctx   context.Context
		input any
		want  string
	}{
		{"pin_dashboard", editor, board, "agent.tool_call"},
		{"unpin_dashboard", editor, board, "agent.tool_call"},
		{"set_home_dashboard", editor, board, "home_dashboard.set"},
		{"clear_home_dashboard", editor, nil, "home_dashboard.clear"},
		{"set_inbox_item_done", editor, map[string]any{"seq": w.count(`SELECT max(seq) FROM activity`)}, "agent.tool_call"},
		{"set_chat_state", editor, map[string]any{"id": chat, "pinned": true}, "agent.tool_call"},
		{"set_chat_state", editor, map[string]any{"id": chat, "pinned": false, "archived": true}, "chat.archive"},
		{"set_chat_state", editor, map[string]any{"id": chat, "archived": false}, "agent.tool_call"},
		{"rename_run", editor, map[string]any{"id": run["id"], "title": "Checkout"}, "run.update"},
		{"pin_run", editor, run, "run.update"},
		{"unpin_run", editor, run, "run.update"},
		{"archive_run", editor, run, "run.archive"},
		{"unarchive_run", editor, run, "run.unarchive"},
		{"react", inChat, map[string]any{"emoji": "👀"}, "agent.tool_call"},
		{"unreact", inChat, map[string]any{"emoji": "👀"}, "agent.tool_call"},
		{"save_answer", inChat, map[string]any{"title": "Slow", "markdown": "It is slow.", "from": "2026-12-04T00:00:00Z", "to": "2026-12-04T01:00:00Z"}, "agent.tool_call"},
		{"save_result", searching, metricsCard(vectorQuery), "agent.tool_call"},
		{"create_dashboard", building, map[string]any{"spec": rawJSON(promSpec("Built"))}, "agent.tool_call"},
	} {
		if got := w.recorded(tc.ctx, tc.tool, tc.input); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%s recorded %v, want one %s", tc.tool, got, tc.want)
		}
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND target_kind = 'tool' AND target_id = 'pin_dashboard' AND dashboard_id = $1 AND tool = 'pin_dashboard'`, board["dashboard_id"]); n != 1 {
		t.Errorf("%d events name the pinned dashboard and the tool, want 1", n)
	}
}

func TestAConcludedRunIsRecordedWithTheRequestToConclude(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.ok(w.editor, "start_run", map[string]any{"prompt": "why is checkout slow", "new_chat": true}).str("id")
	w.exec(`UPDATE runs SET kind = 'investigate', state = 'running', lease_until = now() + interval '1 hour', started_at = now(), attempt = 1 WHERE id = $1`, id)
	if got := w.recorded(as(t.Context(), w.editor), "conclude_run", map[string]any{"id": id}); !slices.Equal(got, []string{"run.conclude"}) {
		t.Errorf("conclude_run recorded %v", got)
	}
}

func TestAnAnswerToARunsQuestionIsRecordedWithoutItsWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.ok(w.editor, "start_run", map[string]any{"prompt": "why is checkout slow", "new_chat": true}).str("id")
	w.exec(`UPDATE runs SET state = 'running', lease_until = now() + interval '1 hour', started_at = now(), attempt = 1, claim_epoch = 1 WHERE id = $1`, id)
	run, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	questions := []revisions.Question{{Label: "Region", Question: "Which region?", Options: []revisions.QuestionOption{{Label: "eu-west", Description: "Ireland"}, {Label: "us-east", Description: "Virginia"}}}}
	if err := w.runs.AskPerson(t.Context(), run, 1, questions, nil); err != nil {
		t.Fatal(err)
	}
	answer := map[string]any{"id": id, "answers": []map[string]any{{"text": "the northern one"}}}
	if got := w.recorded(as(t.Context(), w.editor), "answer_question", answer); !slices.Equal(got, []string{"run.answer", "run.queue"}) {
		t.Errorf("answer_question recorded %v", got)
	}
	if n := w.count(`SELECT count(*) FROM audit_events e WHERE to_jsonb(e)::text LIKE '%northern%'`); n != 0 {
		t.Errorf("%d audit events hold the answer", n)
	}
	wantCode(t, w.callCtx(inCall(as(t.Context(), w.editor), "answer_question"), "answer_question", answer), "question_settled")
}

func TestAWriteThatFailsAtItsCommitLeavesNoRecordAndAnUnrecordedWriteDoesNotHappen(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	board := map[string]any{"dashboard_id": w.dashboard(w.editor, w.general, "Shop")}
	editor := as(t.Context(), w.editor)
	before := w.auditedActions()
	pin := func() out { return w.callCtx(inCall(editor, "pin_dashboard"), "pin_dashboard", board) }

	w.exec(`CREATE FUNCTION refuse_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
	w.exec(`CREATE CONSTRAINT TRIGGER refuse_commit AFTER INSERT ON user_bookmarks DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_commit()`)
	wantCode(t, pin(), "tool_failed")
	if after := w.auditedActions(); !slices.Equal(after, before) {
		t.Errorf("a pin that rolled back left %v", after[len(before):])
	}

	w.exec(`DROP TRIGGER refuse_commit ON user_bookmarks`)
	w.exec(`CREATE TRIGGER refuse_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION refuse_commit()`)
	wantCode(t, pin(), "tool_failed")
	if n := w.count(`SELECT count(*) FROM user_bookmarks WHERE kind = 'star'`); n != 0 {
		t.Errorf("%d pins saved without a record", n)
	}
}
