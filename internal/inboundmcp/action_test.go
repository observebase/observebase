package inboundmcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/sealed"
)

const scaleSchema = `{"type":"object","properties":{"service":{"type":"string","x-mcp-header":"service"},"replicas":{"type":"integer"},"pin":{"type":"string","writeOnly":true}},"required":["service"]}`

func (e *env) actionable() {
	e.t.Helper()
	e.up.set(append(standardTools(), mcp.NewToolWithRawSchema("scale", "Scale a service.", json.RawMessage(scaleSchema)), plain("fail_check", "Fail."), plain("slow", "Be slow."))...)
	e.ready()
	for _, name := range []string{"scale", "write_note", "fail_check", "slow"} {
		e.approved("tools", name)
	}
}

func (e *env) plan(tool, arguments string) (Action, error) {
	return e.svc.PlanAction(e.as("Vic"), "tools", tool, json.RawMessage(arguments))
}

func (e *env) lock(a Action) (LockedAction, error) {
	var locked LockedAction
	err := e.d.InTx(e.as("Vic"), func(q *dbsqlc.Queries) error {
		var err error
		locked, err = e.svc.LockAction(e.as("Vic"), q, a)
		return err
	})
	return locked, err
}

func (e *env) locked(tool, arguments string) LockedAction {
	e.t.Helper()
	action, err := e.plan(tool, arguments)
	if err != nil {
		e.t.Fatal(err)
	}
	locked, err := e.lock(action)
	if err != nil {
		e.t.Fatal(err)
	}
	return locked
}

func TestAPlannedActionShowsTheArgumentsThatAreSent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.actionable()
	action, err := e.plan("scale", ` {"replicas":12345678901234567890,"service":"a<b\u202e\u200b\ufe0f\u2800\ud83d\ude00é","service":"api\u202e\u200b\ufe0f\u2800\ud83d\ude00é<"}`)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"replicas\": 12345678901234567890,\n  \"service\": \"api\\u202e\\u200b\\ufe0f\\u2800😀é<\"\n}"
	if action.Arguments != want {
		t.Errorf("arguments = %s\nwant %s", action.Arguments, want)
	}
	locked, err := e.lock(action)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.svc.RunAction(e.t.Context(), locked); got.Failure != "" || !strings.HasPrefix(got.Text, "echo ") {
		t.Errorf("result = %+v", got)
	}
	sent := e.up.calledWith()
	if len(sent) != 1 || sent[0]["service"] != "api\u202e\u200b\ufe0f\u2800😀é<" {
		t.Errorf("sent = %v", sent)
	}
	if action.SourceUID != "tools" || action.SourceName != "Tools" || action.SourceURL != toolsURL || action.Audience != datasource.AudienceEveryone || action.ToolHash != e.tools("tools")["scale"].Hash {
		t.Errorf("action = %+v", action)
	}
}

func TestTheDigestOfAnActionCoversEverythingThatDecidesWhatRuns(t *testing.T) {
	t.Parallel()
	base := Action{SourceID: newID(), SourceURL: "https://a", Tool: "b", ToolHash: "c", Arguments: "d"}
	for name, change := range map[string]func(*Action){
		"source":    func(a *Action) { a.SourceID = newID() },
		"address":   func(a *Action) { a.SourceURL = "https://a2" },
		"tool":      func(a *Action) { a.Tool = "bc"; a.ToolHash = "" },
		"tool hash": func(a *Action) { a.ToolHash = "c2" },
		"arguments": func(a *Action) { a.Arguments = "d2" },
	} {
		other := base
		change(&other)
		if other.Digest() == base.Digest() {
			t.Errorf("%s does not change the digest", name)
		}
	}
	renamed := base
	renamed.SourceName = "Other"
	if renamed.Digest() != base.Digest() {
		t.Error("a new display name changes the digest")
	}
}

func TestAnActionIsPlannedOnlyForAnApprovedToolThatMayWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.actionable()
	e.add("private", "https://tools.example/private", `,"audience":"admins"`)
	for _, tc := range []struct{ name, tool, arguments, code, message string }{
		{"a read-only tool", "read_logs", `{"query":"x"}`, "invalid_arguments", "call it with call_mcp_tool"},
		{"a tool nobody approved", "restart_pod", `{}`, "tool_not_approved", "an Admin has not approved it"},
		{"an unknown tool", "nothing", `{}`, "tool_not_approved", "no approved tool"},
		{"a missing argument", "scale", ``, "invalid_arguments", "do not match"},
		{"null", "scale", `null`, "invalid_arguments", "do not match"},
		{"a list", "scale", `[]`, "invalid_arguments", "JSON object"},
		{"broken JSON", "scale", `{`, "invalid_arguments", "JSON object"},
		{"a huge number", "scale", `{"service":"a","replicas":1e999999999}`, "invalid_arguments", "in range"},
		{"too many bytes", "scale", `{"service":"` + strings.Repeat("a", MaxArgumentBytes) + `"}`, "invalid_arguments", "byte limit"},
		{"an argument marked secret", "scale", `{"service":"a","pin":"1"}`, "invalid_arguments", `"pin" holds a secret`},
		{"a nested argument named like a secret", "write_note", `{"items":[{"api_key":"k"}]}`, "invalid_arguments", `"api_key" holds a secret`},
	} {
		_, err := e.plan(tc.tool, tc.arguments)
		if f := failureOf(t, err); f.Code != tc.code || !strings.Contains(f.Message, tc.message) {
			t.Errorf("%s = %+v", tc.name, f)
		}
	}
	for _, uid := range []string{"private", "missing"} {
		_, err := e.svc.PlanAction(e.as("Vic"), uid, "scale", nil)
		if f := failureOf(t, err); f.Code != "source_not_found" || !strings.Contains(f.Message, uid) {
			t.Errorf("%s = %+v", uid, f)
		}
	}
	if _, err := e.svc.PlanAction(t.Context(), "tools", "scale", nil); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("without access = %v", err)
	}
}

func TestAnActionIsStaleOnceItsSourceOrToolChanged(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*env){
		"the approval is taken back": func(e *env) {
			if _, err := e.svc.Revoke(e.t.Context(), e.users["Root"], "tools", "scale"); err != nil {
				e.t.Fatal(err)
			}
		},
		"the tool changed and was approved again": func(e *env) {
			e.up.set(mcp.NewToolWithRawSchema("scale", "Scale every service.", json.RawMessage(scaleSchema)))
			e.discover("tools")
			decode[toolJSON](e.t, e.approve("tools", "scale", e.tools("tools")["scale"].Seen.Hash), http.StatusOK)
		},
		"the address changed": func(e *env) {
			e.api("Root", http.MethodPatch, "/tools", `{"url":"https://tools.example/other"}`)
		},
		"only Admins may use the source now": func(e *env) {
			e.api("Root", http.MethodPatch, "/tools", `{"audience":"admins"}`)
		},
		"the source was deleted": func(e *env) { e.api("Root", http.MethodDelete, "/tools", "") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.actionable()
			action, err := e.plan("scale", `{"service":"api"}`)
			if err != nil {
				t.Fatal(err)
			}
			change(e)
			if _, err := e.lock(action); !errors.Is(err, ErrActionStale) {
				t.Errorf("lock = %v", err)
			}
		})
	}
}

func TestTheResultOfAnActionSaysWhetherItMayHaveRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.actionable()
	note := e.locked("write_note", `{}`)
	fail := e.locked("fail_check", `{}`)
	check := func(name string, got, want ActionResult) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
	check("a tool that failed", e.svc.RunAction(t.Context(), fail), ActionResult{Text: "check failed", Failure: "tool_error"})

	e.up.requireKey("another key")
	check("a refused secret", e.svc.RunAction(t.Context(), note), ActionResult{Failure: "unauthorized"})
	e.up.requireKey(apiKey)

	answers := map[string]server.ToolHandlerFunc{
		"it asks for input": func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Result: mcp.Result{ResultType: mcp.ResultTypeInputRequired}}, nil
		},
		"the connection breaks": func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			e.up.answer(http.StatusBadGateway)
			return nil, errors.New("broken")
		},
	}
	wants := map[string]ActionResult{
		"it asks for input":     {Failure: "refused"},
		"the connection breaks": {Failure: "unreachable", Unanswered: true},
	}
	for name, answer := range answers {
		sent := 0
		e.up.mcp.SetTools(server.ServerTool{Tool: plain("write_note", "Write a note on the incident."), Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			sent++
			return answer(ctx, req)
		}})
		check(name, e.svc.RunAction(t.Context(), note), wants[name])
		if sent != 1 {
			t.Errorf("%s: sent %d times", name, sent)
		}
		e.up.answer(0)
	}
	e.up.mcp.SetTools()
	check("a tool that is gone", e.svc.RunAction(t.Context(), note), ActionResult{Failure: "refused"})

	e.up.answer(http.StatusBadGateway)
	check("a server that is down", e.svc.RunAction(t.Context(), note), ActionResult{Failure: "unreachable"})

	e.svc.key = sealed.OrUnset(nil)
	check("a secret that cannot be read", e.svc.RunAction(t.Context(), note), ActionResult{Failure: "secret_key_missing"})
}

func TestAnActionRunsOnAfterItsCallerLeft(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.actionable()
	slow := e.locked("slow", `{}`)
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan ActionResult)
	go func() { done <- e.svc.RunAction(ctx, slow) }()
	<-e.up.started
	leave()
	close(e.up.release)
	if got := <-done; got.Text != "late" || got.Failure != "" {
		t.Errorf("result = %+v", got)
	}
}
