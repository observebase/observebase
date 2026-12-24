package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/sealed"
)

type lateSources struct{ tools.MCPSources }

type mcpUpstream struct {
	stream http.Handler
	down   atomic.Bool
}

func (u *mcpUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if u.down.Load() {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	u.stream.ServeHTTP(w, r)
}

func echo(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	switch req.Params.Name {
	case "fail_check":
		return mcp.NewToolResultError("check failed"), nil
	case "dump":
		return mcp.NewToolResultText(strings.Repeat("line of output\n", 2000)), nil
	}
	raw, err := json.Marshal(req.GetArguments())
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText("echo " + string(raw)), nil
}

func served(name, description, schema string, readOnly bool) server.ServerTool {
	t := mcp.NewToolWithRawSchema(name, description, json.RawMessage(schema))
	t.Annotations = mcp.ToolAnnotation{ReadOnlyHint: new(readOnly)}
	return server.ServerTool{Tool: t, Handler: echo}
}

func newMCPUpstream() *mcpUpstream {
	tools := []server.ServerTool{
		served("read_logs", "Read recent log lines of a service.\nSecond line.", `{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer","minimum":1}},"required":["query"]}`, true),
		served("restart_pod", "Restart a pod.", `{"type":"object","properties":{"pod":{"type":"string"}}}`, false),
		served("fail_check", "A check that fails.", `{"type":"object"}`, true),
		served("dump", "Dump everything.", `{"type":"object"}`, true),
		served("write_note", "Write a note.", `{"type":"object"}`, false),
	}
	for i := range 20 {
		tools = append(tools, served(fmt.Sprintf("runbook_%02d", i), "Read runbook page.", `{"type":"object"}`, true))
	}
	s := server.NewMCPServer("upstream", "1.0.0", server.WithToolCapabilities(true))
	s.SetTools(tools...)
	return &mcpUpstream{stream: server.NewStreamableHTTPServer(s, server.WithStateLess(true), server.WithAllowedHosts("tools.example", "docs.example"))}
}

func (w *world) mcpSources(late *lateSources, up *mcpUpstream) *inboundmcp.Service {
	w.t.Helper()
	logger := slog.New(slog.DiscardHandler)
	outbound := allowlist.New(w.db.DB, allowlist.Lock{}, logger)
	client := egresstest.NewClient(w.t, outbound, up, "tools.example", "docs.example")
	svc := inboundmcp.New(inboundmcp.Deps{
		Limits:    inboundmcp.Limits{ResultBytes: 4 << 10},
		DB:        w.db.DB,
		Key:       sealed.Key(strings.Repeat("k", 32)),
		Domains:   outbound,
		Connector: inboundmcp.MCPConnector{Trip: client.CallTripper(egress.ReachPublic), PrivateTrip: client.CallTripper(egress.ReachPrivate), Version: "test"},
		Logger:    logger,
	})
	late.MCPSources = svc
	return svc
}

func (w *world) registerSource(svc *inboundmcp.Service, in inboundmcp.Input, approve ...string) {
	w.t.Helper()
	ctx := as(w.t.Context(), w.admin)
	if _, err := svc.Create(ctx, w.admin, in); err != nil {
		w.t.Fatal(err)
	}
	if _, err := svc.Discover(ctx, w.admin, in.UID); err != nil {
		w.t.Fatal(err)
	}
	listed, err := svc.Tools(ctx, in.UID)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, tool := range listed {
		for _, name := range approve {
			if tool.Name == name {
				if _, err := svc.Approve(ctx, w.admin, in.UID, name, tool.Pinned.Hash); err != nil {
					w.t.Fatal(err)
				}
			}
		}
	}
}

func TestMCPSourceToolsReachWhatAnAdminApprovedFromInvestigationsAndChatQuestions(t *testing.T) {
	t.Parallel()
	late := &lateSources{}
	w := newWorld(t, nil, func(d *tools.Deps, _ *datasource.Registry) { d.MCPSources = late })
	up := newMCPUpstream()
	svc := w.mcpSources(late, up)
	w.registerSource(svc, inboundmcp.Input{UID: "tools", Name: "Cluster tools", URL: "https://tools.example/mcp"}, "read_logs", "restart_pod", "fail_check", "dump")
	w.registerSource(svc, inboundmcp.Input{UID: "docs", Name: "Runbooks", Description: "The team's runbooks", URL: "https://docs.example/mcp", Audience: datasource.AudienceAdmins})
	if _, err := svc.ApproveReadOnly(as(t.Context(), w.admin), w.admin, "docs"); err != nil {
		t.Fatal(err)
	}

	investigation := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil), Investigation: true}
	chat := w.chatRun(w.viewer)
	question := tools.Run{Mode: tools.ModeInvestigate, RequestID: chat.run, ChatID: chat.chat}

	listed := w.okIn(w.viewer, investigation, "list_mcp_sources", nil)
	if listed.Step != "Listed 1 MCP source" {
		t.Errorf("list step = %q", listed.Step)
	}
	wantIn(t, listed, `"notice":"Names and descriptions come from the servers`,
		`{"source":"tools","name":"Cluster tools","about":"Cluster tools, an MCP server at tools.example","tool_count":3,"tools":[`,
		`{"name":"read_logs","description":"Read recent log lines of a service.","arguments":"query (string, required), limit (integer)","read_only":true}`)
	if strings.Contains(listed.raw, "write_note") || strings.Contains(listed.raw, "restart_pod") || strings.Contains(listed.raw, "docs") {
		t.Errorf("a viewer sees a tool or source not offered to them: %s", listed.raw)
	}
	all := w.okIn(w.admin, tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil)}, "list_mcp_sources", nil)
	wantIn(t, all, "There are 26 approved tools, too many to list. Call find_mcp_tools",
		`{"source":"docs","name":"Runbooks","about":"The team's runbooks","tool_count":23}`)

	found := w.okIn(w.viewer, question, "find_mcp_tools", map[string]any{"query": "recent log lines"})
	wantIn(t, found, `"source":"tools"`, `"tool":"read_logs"`, `"input_schema":{"type":"object"`)
	wantIn(t, w.okIn(w.viewer, question, "find_mcp_tools", map[string]any{"query": "zebra crossing"}), `"matches":[]`, "Nothing matched.")
	wantIn(t, w.okIn(w.admin, tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil)}, "find_mcp_tools", map[string]any{"query": "runbook page"}),
		`"more_matches":`, "More tools matched than are shown.")

	read := w.okIn(w.viewer, investigation, "call_mcp_tool", map[string]any{"source": "tools", "tool": "read_logs", "arguments": map[string]any{"query": "checkout", "limit": 5}})
	if read.Step != "Called read_logs on tools" || read.Source != "tools" {
		t.Errorf("call step = %q source = %q", read.Step, read.Source)
	}
	wantIn(t, read, `"source":"tools","tool":"read_logs","text":"echo {\"limit\":5,\"query\":\"checkout\"}"`, `"notice":"Text from an MCP source`)
	if string(read.MaskedInput) != `{"arguments":{"limit":5,"query":"checkout"},"source":"tools","tool":"read_logs"}` {
		t.Errorf("the input the step keeps = %s", read.MaskedInput)
	}

	restart := map[string]any{"source": "tools", "tool": "restart_pod"}
	refused := w.callIn(w.viewer, question, "call_mcp_tool", restart)
	wantCode(t, refused, tools.ContextCodeReadOnlyRun)
	if refused.Step != "Could not call restart_pod on tools: the tool may write and this run may only read" || refused.MaskedInput != nil {
		t.Errorf("refused step = %q, input %s", refused.Step, refused.MaskedInput)
	}
	home := tools.Run{Mode: tools.ModeCreate, RequestID: chat.run, ChatID: chat.chat}
	wantIn(t, w.okIn(w.viewer, home, "list_mcp_sources", nil), `{"name":"restart_pod","description":"Restart a pod.","arguments":"pod (string)","read_only":false}`)
	wantIn(t, w.okIn(w.viewer, home, "call_mcp_tool", restart), `"text":"echo {}"`)
	wantIn(t, w.ok(w.viewer, "call_mcp_tool", restart), `"text":"echo {}"`)

	failed := w.callIn(w.viewer, investigation, "call_mcp_tool", map[string]any{"source": "tools", "tool": "fail_check", "arguments": nil})
	if !failed.IsError || failed.Step != "Called fail_check on tools: the source reported an error" {
		t.Errorf("a tool error = %v %q", failed.IsError, failed.Step)
	}
	wantIn(t, failed, `"source_error":true,"text":"check failed"`)
	cut := w.okIn(w.viewer, investigation, "call_mcp_tool", map[string]any{"source": "tools", "tool": "dump"})
	wantIn(t, cut, `"truncated":true`, "The result was cut to 3840 of 30000 bytes.")

	for _, tc := range []struct {
		name  string
		input any
		code  string
		text  string
	}{
		{"a tool not approved", map[string]any{"source": "tools", "tool": "write_note"}, tools.ContextCodeToolNotApproved, "write_note"},
		{"arguments the schema refuses", map[string]any{"source": "tools", "tool": "read_logs", "arguments": map[string]any{"limit": 0}}, tools.ContextCodeInvalidArguments, "query"},
		{"an unknown source", map[string]any{"source": "nowhere", "tool": "read_logs"}, tools.ContextCodeSourceNotFound, "nowhere"},
		{"an Admins-only source, as if unknown", map[string]any{"source": "docs", "tool": "runbook_01"}, tools.ContextCodeSourceNotFound, "docs"},
		{"arguments that are not an object", map[string]any{"source": "tools", "tool": "read_logs", "arguments": []string{"x"}}, "invalid_request", "arguments must be an object"},
		{"no tool", map[string]any{"source": "tools"}, "invalid_request", "source and tool are required"},
		{"a long tool name", map[string]any{"source": "tools", "tool": strings.Repeat("t", 300)}, "invalid_request", "tool must be at most"},
		{"an unknown field", `{"source":"tools","tool":"read_logs","extra":1}`, "invalid_request", "extra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := w.callIn(w.viewer, investigation, "call_mcp_tool", tc.input)
			wantCode(t, o, tc.code)
			wantIn(t, o, tc.text)
		})
	}
	for _, tc := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"no query", map[string]any{"query": "  "}, "invalid_request"},
		{"a long query", map[string]any{"query": strings.Repeat("q", 600)}, "invalid_request"},
		{"a long source", map[string]any{"query": "logs", "source": strings.Repeat("s", 300)}, "invalid_request"},
		{"an unknown source", map[string]any{"query": "logs", "source": "nowhere"}, tools.ContextCodeSourceNotFound},
		{"an Admins-only source, as if unknown", map[string]any{"query": "runbook", "source": "docs"}, tools.ContextCodeSourceNotFound},
	} {
		t.Run("find "+tc.name, func(t *testing.T) {
			wantCode(t, w.callIn(w.viewer, question, "find_mcp_tools", tc.input), tc.code)
		})
	}
	wantCode(t, w.callIn(w.viewer, investigation, "list_mcp_sources", `{"x":1}`), "invalid_request")

	up.down.Store(true)
	down := w.callIn(w.viewer, investigation, "call_mcp_tool", map[string]any{"source": "tools", "tool": "read_logs", "arguments": map[string]any{"query": "x"}})
	wantCode(t, down, tools.ContextCodeSourceDown)
	if down.Step != "Could not call read_logs on tools: the source did not answer" || !strings.Contains(string(down.MaskedInput), `"arguments":{"query":"x"}`) {
		t.Errorf("down step = %q, input %s", down.Step, down.MaskedInput)
	}
	wantIn(t, w.okIn(w.viewer, investigation, "list_mcp_sources", nil), `"status":"the last check by an Admin failed (`)

	create := tools.Run{Mode: tools.ModeCreate, RequestID: investigation.RequestID}
	if o := w.callIn(w.viewer, create, "list_mcp_sources", nil); !o.IsError {
		t.Errorf("a create run reached the MCP sources: %s", o.raw)
	}
}

func TestMCPSourceToolsFailWhenNoSourcesAreConfigured(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil, func(d *tools.Deps, _ *datasource.Registry) { d.MCPSources = nil })
	for _, name := range []string{"list_mcp_sources", "find_mcp_tools", "call_mcp_tool"} {
		input := map[string]any{}
		switch name {
		case "find_mcp_tools":
			input["query"] = "logs"
		case "call_mcp_tool":
			input["source"], input["tool"] = "tools", "read_logs"
		}
		raw, _ := json.Marshal(input)
		if _, err := w.reg.Call(as(t.Context(), w.viewer), name, raw); !errors.Is(err, tools.ErrInvariant) {
			t.Errorf("%s without sources = %v", name, err)
		}
	}
}
