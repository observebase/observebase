package inboundmcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/revisions"
)

const refusedWrite = "the tool write_note of tools may change the system it reaches, because its server does not mark it read-only, so it runs only after a user approves the exact call. Ask for that with propose_action, or use a tool with read_only: true"

func (e *env) inRun(name string, req revisions.Request) context.Context {
	e.t.Helper()
	req.RequestedBy = e.users[name]
	run, err := tools.RunFor(req)
	if err != nil {
		e.t.Fatal(err)
	}
	return tools.WithRun(e.as(name), run)
}

func (e *env) investigating() context.Context {
	return e.inRun("Vic", revisions.Request{Intent: revisions.IntentAsk, Investigation: true})
}

func TestCallMCPToolNeverRunsAToolThatMayWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.up.set(append(standardTools(), marked(plain("tag_release", "Tag a release."), new(false), nil))...)
	e.ready()
	e.approved("tools", "write_note")
	e.approved("tools", "tag_release")

	workers := map[string]revisions.Request{
		"the built-in agent": {Assignee: revisions.AssignBuiltin},
		"a connected agent":  {Assignee: revisions.AssignMCP},
		"a service account":  {Assignee: revisions.AssignServiceAccount},
		"an A2A agent":       {Assignee: revisions.AssignA2A},
		"a custom agent":     {Assignee: revisions.AssignBuiltin, CustomAgent: &revisions.AgentScope{ID: "a1", Tools: []string{"call_mcp_tool"}}},
	}
	shapes := []struct {
		name string
		req  revisions.Request
	}{
		{"an investigation", revisions.Request{Intent: revisions.IntentAsk, Investigation: true}},
		{"a chat question", revisions.Request{Intent: revisions.IntentAsk, ChatID: "c1"}},
		{"a search", revisions.Request{Intent: revisions.IntentAsk, ChatID: "c1", Search: true}},
		{"a suggestion", revisions.Request{Intent: revisions.IntentSuggest, PanelID: "p1"}},
		{"a new dashboard", revisions.Request{Intent: revisions.IntentAsk, Source: revisions.SourceObservebase, ChatID: "c1"}},
		{"a dashboard change", revisions.Request{Intent: revisions.IntentApply, ChatID: "c1"}},
	}
	for worker, by := range workers {
		for _, shape := range shapes {
			t.Run(worker+" in "+shape.name, func(t *testing.T) {
				req := shape.req
				req.Assignee, req.CustomAgent = by.Assignee, by.CustomAgent
				ctx := e.inRun("Vic", req)
				if res, err := e.svc.Call(ctx, "tools", "read_logs", json.RawMessage(`{"query":"x"}`)); err != nil || res.Text != `echo {"query":"x"}` {
					t.Errorf("a read-only tool = %+v %v", res, err)
				}
				before := len(e.up.calledWith())
				for _, tool := range []string{"write_note", "tag_release"} {
					_, err := e.svc.Call(ctx, "tools", tool, nil)
					if f := failureOf(t, err); f.Code != "needs_approval" || f.Message != strings.ReplaceAll(refusedWrite, "write_note", tool) {
						t.Errorf("%s = %+v", tool, f)
					}
				}
				if len(e.up.calledWith()) != before {
					t.Error("a write tool reached the server")
				}
			})
		}
	}
	for _, name := range []string{"Vic", "Root"} {
		_, err := e.svc.Call(e.as(name), "tools", "write_note", nil)
		if f := failureOf(t, err); f.Code != "needs_approval" {
			t.Errorf("%s calling outside a run = %+v", name, f)
		}
	}
}

func TestAToolThatLosesItsReadOnlyMarkIsNotCalledBeforeOrAfterItsNewApproval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ready()
	ctx, args := e.investigating(), json.RawMessage(`{"query":"x"}`)
	if _, err := e.svc.Call(ctx, "tools", "read_logs", args); err != nil {
		t.Fatal(err)
	}
	e.up.set(marked(readLogs("Read recent log lines.\nSecond line is left out."), nil, nil))
	e.discover("tools")
	_, err := e.svc.Call(ctx, "tools", "read_logs", args)
	if f := failureOf(t, err); f.Code != "tool_not_approved" {
		t.Errorf("a tool that lost its mark = %+v", f)
	}
	decode[toolJSON](t, e.approve("tools", "read_logs", e.tools("tools")["read_logs"].Seen.Hash), http.StatusOK)
	_, err = e.svc.Call(ctx, "tools", "read_logs", args)
	if f := failureOf(t, err); f.Code != "needs_approval" {
		t.Errorf("a tool approved again without its mark = %+v", f)
	}
}

func TestEveryRunIsOfferedEachApprovedToolWithItsMark(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ready()
	e.approved("tools", "write_note")
	e.add("notes", "https://tools.example/notes", `,"secret_header":"X-Api-Key","secret":"`+apiKey+`"`)
	e.discover("notes")
	e.approved("notes", "write_note")

	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"an investigation", e.investigating()},
		{"a call outside a run", e.as("Vic")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offers, err := e.svc.Offers(tc.ctx)
			if err != nil {
				t.Fatal(err)
			}
			var offered, matched []string
			for _, source := range offers {
				for _, tool := range source.Tools {
					offered = append(offered, fmt.Sprintf("%s/%s:%v", source.UID, tool.Name, tool.ReadOnly))
				}
			}
			found, err := e.svc.Find(tc.ctx, "note incident", "", 5)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range found.Matches {
				matched = append(matched, m.Source+"/"+m.Name)
			}
			if strings.Join(offered, " ") != "notes/write_note:false tools/read_logs:true tools/write_note:false" || strings.Join(matched, " ") != "notes/write_note tools/write_note" {
				t.Errorf("offered %v, found %v", offered, matched)
			}
			_, err = e.svc.Call(tc.ctx, "tools", "nothing", nil)
			if f := failureOf(t, err); !strings.HasSuffix(f.Message, "; approved tools are read_logs, write_note") {
				t.Errorf("an unknown tool = %+v", f)
			}
		})
	}
}

func TestARefusedWriteIsAudited(t *testing.T) {
	e := newEnv(t)
	e.ready()
	e.approved("tools", "write_note")
	uninstall := installAudit(t, e.d)
	_, _ = e.svc.Call(e.investigating(), "tools", "write_note", json.RawMessage(`{"text":"hello"}`))
	uninstall()
	events := e.d.AuditEvents(t, "mcp_source.call")
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	if got := fmt.Sprintf("%s %s %s %v", events[0].Outcome, events[0].Reason, events[0].TargetID, events[0].Data); got != "failed needs_approval tools map[host:tools.example tool:write_note]" {
		t.Errorf("event = %s", got)
	}
}

func TestACallReturnsTheArgumentsItsAuditRowKeeps(t *testing.T) {
	e := newEnv(t)
	e.callable()
	uninstall := installAudit(t, e.d)
	long := strings.Repeat("q", 300)
	var kept []string
	call := func(tool, args string) {
		res, _ := e.svc.Call(e.as("Vic"), "tools", tool, json.RawMessage(args))
		kept = append(kept, fmt.Sprint(res.Arguments))
	}
	call("read_logs", `{"query":"`+long+`","token":"tok-123","password":"pw-456"}`)
	call("fail_check", `{"id":7}`)
	call("read_logs", `{"limit":2}`)
	e.up.answer(http.StatusBadGateway)
	call("read_logs", `{"query":"x"}`)
	uninstall()

	var audited []string
	for _, ev := range e.d.AuditEvents(t, "mcp_source.call") {
		arguments, _ := ev.Data["arguments"].(map[string]any)
		audited = append(audited, fmt.Sprint(arguments))
	}
	if strings.Join(kept, "\n") != strings.Join(audited, "\n") {
		t.Errorf("kept =\n%s\naudited\n%s", strings.Join(kept, "\n"), strings.Join(audited, "\n"))
	}
	want := []string{"map[password:[secret] query:" + strings.Repeat("q", maxLoggedValueBytes) + "... token:[secret]]", "map[id:7]", "map[]", "map[query:x]"}
	if strings.Join(kept, "\n") != strings.Join(want, "\n") {
		t.Errorf("kept =\n%s\nwant\n%s", strings.Join(kept, "\n"), strings.Join(want, "\n"))
	}
}
