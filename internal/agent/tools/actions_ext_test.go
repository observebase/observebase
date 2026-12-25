package tools_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actionrequests"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/revisions"
)

type lateActions struct{ tools.ActionRequests }

func newActionWorld(t *testing.T) (*world, *actionrequests.Service) {
	t.Helper()
	sources, actions := &lateSources{}, &lateActions{}
	w := newWorld(t, nil, func(d *tools.Deps, _ *datasource.Registry) { d.MCPSources, d.Actions = sources, actions })
	svc := w.mcpSources(sources, newMCPUpstream())
	w.registerSource(svc, inboundmcp.Input{UID: "tools", Name: "Cluster tools", URL: "https://tools.example/mcp"}, "read_logs", "restart_pod", "dump")
	w.registerSource(svc, inboundmcp.Input{UID: "docs", Name: "Runbooks", URL: "https://docs.example/mcp", Audience: datasource.AudienceAdmins}, "restart_pod")
	requests := actionrequests.New(w.db.DB, svc, revisions.NewService(w.db.DB, slog.New(slog.DiscardHandler)), slog.New(slog.DiscardHandler))
	actions.ActionRequests = requests
	return w, requests
}

func TestAnAgentProposesAnActionAndReadsItsResultOnceAUserApprovedIt(t *testing.T) {
	t.Parallel()
	w, requests := newActionWorld(t)
	question := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil)}
	proposal := map[string]any{"source": "tools", "tool": "restart_pod", "arguments": map[string]any{"pod": "checkout-1"}, "reason": "It has been out of memory since 10:00."}

	proposed := w.okIn(w.viewer, question, "propose_action", proposal)
	if proposed.Step != "Asked for approval to run restart_pod on tools" || proposed.Source != "tools" {
		t.Errorf("step = %q, source = %q", proposed.Step, proposed.Source)
	}
	if string(proposed.MaskedInput) != `{"arguments":{"pod":"checkout-1"},"source":"tools","tool":"restart_pod"}` {
		t.Errorf("the input the step keeps = %s", proposed.MaskedInput)
	}
	wantIn(t, proposed, `"state":"waiting"`, `/action-requests/`, `checkout-1`, `"reason":"It has been out of memory since 10:00."`, `"expires_at":`)
	id := proposed.body["id"].(string)
	if again := w.okIn(w.viewer, question, "propose_action", proposal); again.body["id"] != id {
		t.Errorf("the same call proposed again = %s, want the request %s", again.raw, id)
	}

	waiting := w.okIn(w.viewer, question, "get_action_request", map[string]any{"action_request_id": id})
	if waiting.Step != "Read an action request: waiting" || strings.Contains(waiting.raw, `"text"`) || strings.Contains(waiting.raw, `"notice"`) {
		t.Errorf("a waiting request = %q %s", waiting.Step, waiting.raw)
	}

	var parsed pgtype.UUID
	if err := parsed.Scan(id); err != nil {
		t.Fatal(err)
	}
	ctx := as(t.Context(), w.admin)
	request, err := requests.Get(ctx, w.admin, parsed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := requests.Approve(ctx, w.admin, parsed, request.Digest); err != nil {
		t.Fatal(err)
	}
	ran := w.okIn(w.viewer, question, "get_action_request", map[string]any{"action_request_id": id})
	wantIn(t, ran, `"state":"succeeded"`, `"text":"echo {\"pod\":\"checkout-1\"}"`, `"notice":"Text from an MCP source`, `"decided_by":"`)
	if strings.Contains(ran.raw, "expires_at") {
		t.Errorf("a decided request still expires: %s", ran.raw)
	}
}

func TestProposeActionRefusesWhatNoUserCouldApprove(t *testing.T) {
	t.Parallel()
	w, _ := newActionWorld(t)
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"no reason", map[string]any{"source": "tools", "tool": "restart_pod", "reason": " "}, "invalid_request"},
		{"no tool", map[string]any{"source": "tools", "reason": "x"}, "invalid_request"},
		{"arguments that are a list", map[string]any{"source": "tools", "tool": "restart_pod", "arguments": []int{1}, "reason": "x"}, "invalid_request"},
		{"an unknown field", map[string]any{"source": "tools", "tool": "restart_pod", "reason": "x", "force": true}, "invalid_request"},
		{"a tool that no Admin approved", map[string]any{"source": "tools", "tool": "write_note", "reason": "x"}, tools.ContextCodeToolNotApproved},
		{"arguments of the wrong type", map[string]any{"source": "tools", "tool": "restart_pod", "arguments": map[string]any{"pod": 1}, "reason": "x"}, tools.ContextCodeInvalidArguments},
		{"a source for Admins only", map[string]any{"source": "docs", "tool": "restart_pod", "reason": "x"}, tools.ContextCodeSourceNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refused := w.call(w.viewer, "propose_action", tc.input)
			wantCode(t, refused, tc.code)
			if refused.MaskedInput != nil {
				t.Errorf("a refused proposal keeps its input: %s", refused.MaskedInput)
			}
		})
	}
	for i := range actionrequests.MaxWaiting {
		w.ok(w.viewer, "propose_action", map[string]any{"source": "tools", "tool": "restart_pod", "arguments": map[string]any{"pod": fmt.Sprint(i)}, "reason": "x"})
	}
	wantCode(t, w.call(w.viewer, "propose_action", map[string]any{"source": "tools", "tool": "restart_pod", "reason": "x"}), "too_many_waiting")
}

func TestGetActionRequestAnswersAnUnknownIDLikeOneItHides(t *testing.T) {
	t.Parallel()
	w, _ := newActionWorld(t)
	hidden := w.ok(w.admin, "propose_action", map[string]any{"source": "docs", "tool": "restart_pod", "reason": "x"}).body["id"]
	unseen := w.call(w.viewer, "get_action_request", map[string]any{"action_request_id": hidden})
	unknown := w.call(w.viewer, "get_action_request", map[string]any{"action_request_id": "0190a0b0-0000-7000-8000-0000000000ff"})
	wantCode(t, unseen, "not_found")
	if unseen.raw != unknown.raw || unseen.Step != unknown.Step {
		t.Errorf("a hidden request answers %s, an unknown one %s", unseen.raw, unknown.raw)
	}
	wantCode(t, w.call(w.viewer, "get_action_request", map[string]any{"action_request_id": "x"}), "invalid_request")
	wantCode(t, w.call(w.viewer, "get_action_request", map[string]any{"id": "x"}), "invalid_request")
}

func TestActionToolsWithoutActionRequestsSayTheyAreNotConfigured(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil, func(*tools.Deps, *datasource.Registry) {})
	for _, name := range []string{"propose_action", "get_action_request"} {
		if _, err := w.reg.Call(as(t.Context(), w.viewer), name, json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "not configured") {
			t.Errorf("%s = %v", name, err)
		}
	}
}
