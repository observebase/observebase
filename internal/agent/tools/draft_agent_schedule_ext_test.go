package tools_test

import (
	"strings"
	"testing"
)

var everyTenMinutes = map[string]any{"kind": "schedule", "schedule": map[string]any{"interval_seconds": 600}}

func scheduling(triggers ...any) scriptedTurn {
	return called("submit_agent", agentSubmission(map[string]any{"triggers": triggers}))
}

func TestDraftAgentIsToldTheAskersTimeZone(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)
	nightly := map[string]any{"kind": "schedule", "schedule": map[string]any{"cron": "0 2 * * *", "time_zone": "Asia/Kolkata"}}

	o := w.agentDraft(model, map[string]any{"request": "check checkout every night at 02:00", "time_zone": "Asia/Kolkata"}, scheduling(nightly))
	draftOf(t, o)
	wantContext(t, model, "the user's time zone: Asia/Kolkata")
	wantIn(t, o, `"schedule":{"cron":"0 2 * * *","time_zone":"Asia/Kolkata"}`)
	if hourly, _ := backtestsOf(t, o)[0]["backtest"].(map[string]any); hourly["would_wake"] != float64(7) {
		t.Errorf("a night schedule over a week = %v", hourly)
	}

	draftOf(t, w.agentDraft(model, map[string]any{"request": "check checkout every night"}, scheduling(nightly)))
	wantContext(t, model, "the user's time zone: UTC")
	wantCode(t, w.call(w.editor, "draft_agent", map[string]any{"request": "r", "time_zone": "Mars/Olympus"}), "invalid_request")
}

func TestDraftAgentWritesNewSchedulesAsCronAndKeepsASavedInterval(t *testing.T) {
	t.Parallel()
	model := &scriptedModel{}
	w := newWorld(t, nil, model.option)

	draftOf(t, w.agentDraft(model, map[string]any{"request": "watch checkout every hour"}, scheduling(everyTenMinutes), scheduling(everyHour)))
	if sent := model.replies[len(model.replies)-1]; len(sent) != 1 || !strings.Contains(sent[0].Content, "takes cron and time_zone") {
		t.Errorf("the correction sent = %+v", sent)
	}

	id := w.customAgent(map[string]any{"triggers": []any{everyTenMinutes}}).str("id")
	o := w.agentDraft(model, map[string]any{"request": "also run hourly", "agent_id": id}, scheduling(everyTenMinutes, everyHour))
	change := changeOf(t, draftOf(t, o))
	if added, _ := change["add_triggers"].([]any); len(added) != 1 {
		t.Errorf("add_triggers = %v, want the hourly one alone", change["add_triggers"])
	}
	if removed, _ := change["remove_triggers"].([]any); len(removed) != 0 {
		t.Errorf("remove_triggers = %v, want the saved interval kept", removed)
	}
}
