package tools

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

func TestARunOrChatInputIsRefusedNamingTheFieldToFix(t *testing.T) {
	t.Parallel()
	text := func(s string) *string { return &s }
	names := func(n int, name string) *[]string {
		out := make([]string, n)
		for i := range out {
			out[i] = name
		}
		return &out
	}
	limit := func(n int) *int { return &n }
	id := "0190a5c0-0000-7000-8000-00000000abcd"
	long := strings.Repeat("x", maxScopeTimeBytes+1)
	for _, tc := range []struct {
		name  string
		parse func() (Result, bool)
		says  string
	}{
		{"list_runs scope", runs(listRunsInput{Scope: "team"}), "scope must be mine or all"},
		{"list_runs state", runs(listRunsInput{State: []string{"done"}}), "state must be queued"},
		{"list_runs q", runs(listRunsInput{Q: text(" ")}), "q must be 1 to"},
		{"list_runs dashboard", runs(listRunsInput{DashboardID: "x"}), "dashboard_id must be a UUID"},
		{"list_runs observation", runs(listRunsInput{ObservationID: "x"}), "observation_id must be a UUID"},
		{"list_runs limit", runs(listRunsInput{Limit: limit(51)}), "limit must be between 1 and 50"},
		{"list_runs cursor", runs(listRunsInput{Cursor: strings.Repeat("c", maxNameBytes+1)}), "cursor must be at most"},
		{"list_chats scope", chats(listChatsInput{Scope: "team"}), "scope must be mine or all"},
		{"list_chats q", chats(listChatsInput{Q: text("")}), "q must be 1 to"},
		{"list_chats dashboard", chats(listChatsInput{DashboardID: "x"}), "dashboard_id must be a UUID"},
		{"list_chats observation", chats(listChatsInput{ObservationID: "x"}), "observation_id must be a UUID"},
		{"list_chats limit", chats(listChatsInput{Limit: limit(0)}), "limit must be between"},
		{"list_chats subject", chats(listChatsInput{Subject: "folder:x"}), "subject must be home or kind:id"},
		{"list_chats subject id", chats(listChatsInput{Subject: "dashboard:x"}), "subject id must be a UUID"},
		{"list_chats visibility", chats(listChatsInput{Visibility: "public"}), "visibility must be private or shared"},
		{"list_chats custom agent", chats(listChatsInput{CustomAgent: "x"}), "custom_agent must be a UUID"},
		{"open_chat without a subject", opens(openChatInput{}), "subject is required"},
		{"set_chat_state chat id", states(setChatStateInput{ID: "x", Pinned: truth(true)}), "id must be a UUID"},
		{"set_chat_state without a change", states(setChatStateInput{ID: id}), "send pinned, archived, read or muted"},
		{"open_chat subject id", opens(openChatInput{Subject: &openChatSubject{Kind: "dashboard", ID: text("x")}}), "subject id must be a UUID"},
		{"continue_run id", continues(continueRunInput{ID: "x"}), "id must be a UUID"},
		{"continue_run note", continues(continueRunInput{ID: id, Note: text(strings.Repeat("n", revisions.MaxPromptRunes+1))}), "note"},
		{"rerun_run id", reruns(rerunRunInput{ID: "x"}), "id must be a UUID"},
		{"rerun_run as_of", reruns(rerunRunInput{ID: id, AsOf: []byte(`3`)}), "as_of must be a string or null"},
		{"rerun_run from alone", reruns(rerunRunInput{ID: id, From: text("now-1h")}), "from and to go together"},
		{"rerun_run long to", reruns(rerunRunInput{ID: id, From: text("now-1h"), To: text(long)}), "to must be at most"},
		{"rerun_run long zone", reruns(rerunRunInput{ID: id, TimeZone: text(long)}), "time_zone must be at most"},
		{"rerun_run nothing", reruns(rerunRunInput{ID: id}), "send at least one of from and to"},
		{"set_chat_scope id", scopes(setChatScopeInput{ID: "x"}), "id must be a UUID"},
		{"set_chat_scope window", scopes(setChatScopeInput{ID: id, To: text("now")}), "from and to go together"},
		{"set_chat_scope long as_of", scopes(setChatScopeInput{ID: id, AsOf: text(long)}), "as_of must be at most"},
		{"set_chat_scope many datasources", scopes(setChatScopeInput{ID: id, DatasourceUIDs: names(revisions.MaxScopeDatasources+1, "prom")}), "datasource_uids takes at most 20 names"},
		{"set_chat_scope empty service", scopes(setChatScopeInput{ID: id, Services: names(1, "")}), "services must not hold an empty name"},
		{"set_chat_scope long service", scopes(setChatScopeInput{ID: id, Services: names(1, strings.Repeat("s", maxScopeNameBytes+1))}), "services must be at most"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, ok := tc.parse()
			if ok {
				t.Fatal("accepted")
			}
			if body := errorOf(t, res); body.Code != codeInvalidRequest || !strings.Contains(body.Message, tc.says) {
				t.Errorf("refusal = %+v, want %q", body, tc.says)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		parse func() (Result, bool)
	}{
		{"list_runs with every filter", runs(listRunsInput{Scope: "all", State: []string{"failed"}, Q: text("latency"), DashboardID: id, ObservationID: id, Anchored: true, Limit: limit(50)})},
		{"list_chats with every filter", chats(listChatsInput{Scope: "mine", Q: text("latency"), DashboardID: id, ObservationID: id, Subject: "agent:" + id, Visibility: "shared", CustomAgent: id})},
		{"list_chats about every dashboard", chats(listChatsInput{Subject: "dashboard"})},
		{"set_chat_state with one field", states(setChatStateInput{ID: id, Muted: truth(false)})},
		{"set_chat_state with every field", states(setChatStateInput{ID: id, Pinned: truth(true), Archived: truth(false), Read: truth(true), Muted: truth(true)})},
		{"open_chat on home", opens(openChatInput{Subject: &openChatSubject{Kind: "home"}})},
		{"open_chat on a dashboard", opens(openChatInput{Subject: &openChatSubject{Kind: "dashboard", ID: text(id)}, Visibility: "private"})},
		{"continue_run with a note", continues(continueRunInput{ID: id, Note: text("look at the cart too")})},
		{"rerun_run clearing as_of", reruns(rerunRunInput{ID: id, AsOf: []byte(` null `)})},
		{"rerun_run with a model and effort", reruns(rerunRunInput{ID: id, Model: text("anthropic/haiku"), Effort: text("low")})},
		{"rerun_run at a time", reruns(rerunRunInput{ID: id, AsOf: []byte(`"2026-12-01T00:00:00Z"`), TimeZone: text("UTC")})},
		{"set_chat_scope with names", scopes(setChatScopeInput{ID: id, From: text("now-1h"), To: text("now"), DatasourceUIDs: names(2, "prom"), Services: names(1, "cart")})},
	} {
		if res, ok := tc.parse(); !ok {
			t.Errorf("%s refused: %+v", tc.name, res)
		}
	}
}

func runs(in listRunsInput) func() (Result, bool) {
	return func() (Result, bool) { _, _, res, ok := in.parse(); return res, ok }
}

func chats(in listChatsInput) func() (Result, bool) {
	return func() (Result, bool) { _, _, res, ok := in.parse(); return res, ok }
}

func opens(in openChatInput) func() (Result, bool) {
	return func() (Result, bool) { _, res, ok := in.parse(); return res, ok }
}

func states(in setChatStateInput) func() (Result, bool) {
	return func() (Result, bool) { _, _, res, ok := in.parse(); return res, ok }
}

func truth(v bool) *bool { return &v }

func TestSetChatStateTellsAKeyThatReadAndMuteNeedAUser(t *testing.T) {
	t.Parallel()
	d := failingDeps(revisions.ErrChatStateNeedsUser)
	d.Logger = slog.New(slog.DiscardHandler)
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: "11111111-1111-4111-8111-111111111111", Name: "Bot", Role: auth.RoleViewer}
	res, err := New(d).Call(auth.WithPrincipal(context.Background(), key), "set_chat_state", json.RawMessage(`{"id":"`+sweepID+`","muted":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if body := errorOf(t, res); body.Code != codeUserSessionRequired {
		t.Errorf("refusal = %+v, want %s", body, codeUserSessionRequired)
	}
}

func continues(in continueRunInput) func() (Result, bool) {
	return func() (Result, bool) { _, _, res, ok := in.parse(); return res, ok }
}

func reruns(in rerunRunInput) func() (Result, bool) {
	return func() (Result, bool) { _, _, res, ok := in.parse(); return res, ok }
}

func scopes(in setChatScopeInput) func() (Result, bool) {
	return func() (Result, bool) { _, _, res, ok := in.parse(); return res, ok }
}

func TestAnAgentReportIsCheckedBeforeItIsNoted(t *testing.T) {
	t.Parallel()
	step := func(phase, tool, status, message string) ReportedStep {
		return ReportedStep{Phase: phase, Tool: tool, Status: status, Message: message}
	}
	for _, tc := range []struct {
		name  string
		state *AgentState
		steps []ReportedStep
		says  string
	}{
		{"a large state", &AgentState{Session: make([]byte, MaxAgentStateBytes), Carry: []byte("{}")}, nil, "agent_state must be at most"},
		{"too many steps", nil, make([]ReportedStep, MaxReportedSteps+1), "steps takes at most 20 steps"},
		{"an unknown phase", nil, []ReportedStep{step(PhaseQuery, "query_instant", "ok", ""), step("nap", "", "ok", "")}, "steps[1].phase must be one of"},
		{"an unknown status", nil, []ReportedStep{step(PhaseLint, "lint_query", "done", "")}, "steps[0].status must be ok or error"},
		{"a long tool", nil, []ReportedStep{step(PhaseQuery, strings.Repeat("t", maxStepToolRunes+1), "ok", "")}, "steps[0].tool must be at most 64 characters"},
		{"a long message", nil, []ReportedStep{step(PhaseSave, "save_dashboard", "error", strings.Repeat("m", maxRunTextRunes+1))}, "steps[0].message must be at most 500 characters"},
	} {
		res, ok := checkAgentReport(tc.state, tc.steps)
		if ok {
			t.Errorf("%s accepted", tc.name)
			continue
		}
		if body := errorOf(t, res); !strings.Contains(body.Message, tc.says) {
			t.Errorf("%s = %+v", tc.name, body)
		}
	}
	if res, ok := checkAgentReport(&AgentState{Session: []byte("{}")}, []ReportedStep{step("repair", "update_panels", "error", "fixed a query")}); !ok {
		t.Errorf("a valid report refused: %+v", res)
	}
	if res, ok := checkRunText("note", strings.Repeat("n", maxRunTextRunes+1), maxRunTextRunes); ok || !strings.Contains(errorOf(t, res).Message, "note must be at most 500") {
		t.Errorf("a long note = %+v", res)
	}
}

func TestAnAnnotationListingChecksEachFilter(t *testing.T) {
	t.Parallel()
	limit := func(n int) *int { return &n }
	for _, tc := range []struct {
		name string
		in   listAnnotationsInput
		says string
	}{
		{"a limit", listAnnotationsInput{Limit: limit(0)}, "limit must be between"},
		{"a dashboard", listAnnotationsInput{DashboardID: "x"}, "dashboard_id must be a UUID"},
		{"a from", listAnnotationsInput{From: "yesterday"}, "from must be an RFC 3339 time"},
		{"a to", listAnnotationsInput{To: "now"}, "to must be an RFC 3339 time"},
		{"a window backwards", listAnnotationsInput{From: "2026-12-02T00:00:00Z", To: "2026-12-01T00:00:00Z"}, "to must not be before from"},
		{"a tag", listAnnotationsInput{Tags: []string{"Not A Tag"}}, "tags must be at most 10 lowercase tags"},
		{"a long cursor", listAnnotationsInput{Cursor: strings.Repeat("c", maxNameBytes+1)}, "cursor must be at most"},
		{"a cursor", listAnnotationsInput{Cursor: "not-a-cursor"}, "cursor is not valid"},
	} {
		_, res, ok := annotationQuery(tc.in)
		if ok {
			t.Errorf("%s accepted", tc.name)
			continue
		}
		if body := errorOf(t, res); !strings.Contains(body.Message, tc.says) {
			t.Errorf("%s = %+v", tc.name, body)
		}
	}
	cursor := httpapi.EncodeTimeCursor(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "0190a5c0-0000-7000-8000-00000000abcd")
	q, res, ok := annotationQuery(listAnnotationsInput{DashboardID: "0190a5c0-0000-7000-8000-00000000abcd", From: "2026-12-01T00:00:00Z", To: "2026-12-02T00:00:00Z", Tags: []string{"deploy"}, Cursor: cursor})
	if !ok || q.Limit != defaultListAnnotations || !q.DashboardID.Valid || q.From == nil || q.To == nil || len(q.Tags) != 1 || q.After == nil {
		t.Errorf("every filter = %+v, %+v", q, res)
	}
}
