package inboundmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
)

func reading(t mcp.Tool) mcp.Tool {
	return marked(t, new(true), nil)
}

func callTools() []mcp.Tool {
	return append(standardTools(),
		plain("too_long", strings.Repeat("d", 4001)),
		reading(plain("fail_check", "Run a check that fails.")),
		reading(plain("snapshot", "Take a snapshot.")),
		reading(plain("stats", "Read stats.")),
		reading(plain("slow", "Answer slowly.")),
		reading(mcp.NewToolWithRawSchema("remote_ref", "Loads another schema.", json.RawMessage(`{"type":"object","properties":{"a":{"$ref":"https://schemas.example/a.json"}}}`))),
	)
}

func (e *env) callable() {
	e.t.Helper()
	e.up.set(callTools()...)
	e.addTools()
	e.discover("tools")
	for _, name := range []string{"read_logs", "fail_check", "snapshot", "stats", "slow", "remote_ref"} {
		e.approved("tools", name)
	}
}

func TestACallReachesOnlyAnApprovedToolWithArgumentsItsSchemaAccepts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.callable()
	big := `{"query":"` + strings.Repeat("q", MaxArgumentBytes) + `"}`
	for _, tc := range []struct {
		name, uid, tool, args string
		code, message         string
	}{
		{"an unknown source", "nope", "read_logs", `{}`, "source_not_found", `no MCP source "nope"; call list_mcp_sources`},
		{"an unknown tool", "tools", "nothing", `{}`, "tool_not_approved", `the source tools has no approved tool "nothing"; approved tools are fail_check, read_logs, remote_ref, slow, snapshot, stats`},
		{"a refused tool", "tools", "too_long", `{}`, "tool_not_approved", "the tool too_long of tools is not approved: it is refused: The description is longer than 4000 characters."},
		{"an offered tool", "tools", "write_note", `{}`, "tool_not_approved", "the tool write_note of tools is not approved: an Admin has not approved it"},
		{"a missing argument", "tools", "read_logs", `{"limit":2}`, "invalid_arguments", "arguments do not match the tool's input schema: /: missing property 'query'"},
		{"a wrong type", "tools", "read_logs", `{"query":"x","limit":"two"}`, "invalid_arguments", "arguments do not match the tool's input schema: /limit: got string, want integer"},
		{"not an object", "tools", "stats", `[1]`, "invalid_arguments", "arguments do not match the tool's input schema: /: got array, want object"},
		{"broken JSON", "tools", "stats", `{`, "invalid_arguments", "arguments must be a JSON object"},
		{"a number with a huge exponent", "tools", "read_logs", `{"query":"x","limit":1e1000001}`, "invalid_arguments", "arguments hold a number that is out of range"},
		{"too large", "tools", "read_logs", big, "invalid_arguments", "arguments are over the 8192 byte limit"},
		{"an unusable schema", "tools", "remote_ref", `{}`, "schema_unusable", "the pinned input schema of this tool cannot be checked, so the tool cannot be called; an Admin has to look at the source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.svc.Call(e.as("Vic"), tc.uid, tc.tool, json.RawMessage(tc.args))
			if f := failureOf(t, err); f.Code != tc.code || f.Message != tc.message {
				t.Errorf("failure = %+v", f)
			}
		})
	}
	if len(e.up.calledWith()) != 0 {
		t.Errorf("refused calls reached the server: %v", e.up.calledWith())
	}
	if _, err := e.svc.Call(t.Context(), "tools", "stats", nil); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("a call without access = %v", err)
	}

	for _, tc := range []struct{ tool, args, text string }{
		{"read_logs", `{"query":"error","limit":5}`, `echo {"limit":5,"query":"error"}`},
		{"stats", "null", `{"up":3}`},
		{"snapshot", "", "before\n[a part of the result that is not text was left out]\npackage main\n[a part of the result that is not text was left out]"},
	} {
		res, err := e.svc.Call(e.as("Vic"), "tools", tc.tool, json.RawMessage(tc.args))
		if err != nil || res.Text != tc.text || res.Bytes != len(tc.text) || res.Cut || res.IsError || !res.ReadOnly {
			t.Errorf("%s = %+v %v", tc.tool, res, err)
		}
	}
	if res, err := e.svc.Call(e.as("Vic"), "tools", "fail_check", nil); err != nil || !res.IsError || res.Text != "check failed" {
		t.Errorf("a tool error = %+v %v", res, err)
	}
	if args := e.up.calledWith(); len(args) != 4 || fmt.Sprint(args[0]) != "map[limit:5 query:error]" {
		t.Errorf("the server got %v", args)
	}
	for _, key := range e.up.keysSeen() {
		if key != apiKey {
			t.Fatalf("a request went without the stored secret: %q", key)
		}
	}
	e.logs.AssertAbsent(t, apiKey, "error")
}

func TestASourceForAdminsAnswersOthersAsUnknown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.callable()
	if _, err := e.svc.Update(t.Context(), e.users["Root"], "tools", Patch{Audience: new(datasource.AudienceAdmins)}); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Call(e.as("Vic"), "tools", "stats", nil)
	if f := failureOf(t, err); f.Code != "source_not_found" {
		t.Errorf("a viewer = %+v", f)
	}
	root := e.users["Root"]
	scoped := datasource.WithAccess(auth.WithPrincipal(t.Context(), root), datasource.Access{By: root, Audience: datasource.AudienceEveryone})
	if _, err := e.svc.Call(scoped, "tools", "stats", nil); !errors.Is(err, datasource.ErrWithheld) {
		t.Errorf("an admin in an everyone scope = %v", err)
	}
	ctx, restricted := datasource.NotingRestrictedReads(e.as("Root"))
	if res, err := e.svc.Call(ctx, "tools", "stats", nil); err != nil || res.Text != `{"up":3}` || !restricted() {
		t.Errorf("an admin = %+v %v, restricted read noted %v", res, err, restricted())
	}
}

func TestACallKeepsTheSourcesReachabilityCurrent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.callable()
	e.up.answer(http.StatusBadGateway)
	_, err := e.svc.Call(e.as("Vic"), "tools", "stats", nil)
	if f := failureOf(t, err); f.Message != "the MCP source tools is not available: it could not be reached. Say in your answer that it could not be read, and go on without it" {
		t.Errorf("failure = %+v", f)
	}
	source := decode[sourceJSON](t, e.api("Root", http.MethodGet, "/tools", ""), http.StatusOK)
	if source.State != "unreachable" || *source.Failure != FailureUnreachable {
		t.Errorf("source after a failed call = %+v", source)
	}
	e.up.answer(0)
	if _, err := e.svc.Call(e.as("Vic"), "tools", "stats", nil); err != nil {
		t.Fatal(err)
	}
	if source := decode[sourceJSON](t, e.api("Root", http.MethodGet, "/tools", ""), http.StatusOK); source.State != "ready" || source.Failure != nil {
		t.Errorf("source after a call that worked = %+v", source)
	}
}

func TestACallIsBoundedInTimeInFlightAndResultSize(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(o *options) { o.limits = Limits{Timeout: time.Second, InFlight: 1, ResultBytes: 12} })
	e.callable()
	ctx, cancel := context.WithCancel(e.as("Vic"))
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.Call(ctx, "tools", "slow", nil)
		done <- err
	}()
	<-e.up.started
	_, err := e.svc.Call(e.as("Vic"), "tools", "stats", nil)
	if f := failureOf(t, err); f.Code != "source_busy" || f.Message != "the MCP source tools already has 1 calls in flight from this server; wait for them or go on without it" {
		t.Errorf("a second call = %+v", f)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled call = %v", err)
	}
	_, err = e.svc.Call(e.as("Vic"), "tools", "slow", nil)
	if f := failureOf(t, err); f.Reason != FailureTimeout || !strings.Contains(f.Message, "it did not answer within 1 seconds") {
		t.Errorf("a slow call = %+v", f)
	}
	res, err := e.svc.Call(e.as("Vic"), "tools", "read_logs", json.RawMessage(`{"query":"ééééé"}`))
	if err != nil || !res.Cut || res.Text != "echo {\"quer" || res.Bytes != len(`echo {"query":"ééééé"}`) {
		t.Errorf("a long result = %+v %v", res, err)
	}
}

func TestEveryCallIsAuditedWithMaskedArguments(t *testing.T) {
	e := newEnv(t)
	e.callable()
	uninstall := installAudit(t, e.d)
	calls := []struct{ tool, args string }{
		{"read_logs", `{"query":"rate(http_requests_total[5m])","limit":5,"token":"tok-123","password":"pw-456"}`},
		{"read_logs", `{"query":"x","extra":[1,2],"nested":{"a":1}}`},
		{"read_logs", `{"limit":2}`},
		{"fail_check", ""},
		{"nothing", ""},
	}
	for _, c := range calls {
		_, _ = e.svc.Call(e.as("Vic"), "tools", c.tool, json.RawMessage(c.args))
	}
	_, _ = e.svc.Call(e.as("Vic"), "gone", "x", nil)
	uninstall()
	var got []string
	for _, ev := range e.d.AuditEvents(t, "mcp_source.call") {
		got = append(got, fmt.Sprintf("%s %s %s %v", ev.Outcome, ev.Reason, ev.TargetID, ev.Data))
	}
	want := []string{
		"success  tools map[arguments:map[limit:5 password:[secret] query:rate(http_requests_total[5m]) token:[secret]] host:tools.example tool:read_logs]",
		"success  tools map[arguments:map[extra:[2 values] nested:[object] query:x] host:tools.example tool:read_logs]",
		"failed invalid_arguments tools map[host:tools.example tool:read_logs]",
		"failed tool_error tools map[host:tools.example tool:fail_check]",
		"failed tool_not_approved tools map[host:tools.example tool:nothing]",
		"denied source_not_found gone map[tool:x]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("call audit =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if strings.Contains(fmt.Sprint(got), "tok-123") || strings.Contains(fmt.Sprint(got), "pw-456") {
		t.Error("a secret argument was recorded")
	}
}

func TestOffersAndFindNameOnlyApprovedToolsTheCallerMayRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.ready()
	e.approved("tools", "write_note")
	e.add("ops", "https://tools.example/ops", `,"name":"Ops","audience":"admins","secret_header":"X-Api-Key","secret":"`+apiKey+`"`)
	e.discover("ops")
	e.approved("ops", "read_logs")
	e.add("idle", "https://tools.example/idle", `,"secret_header":"X-Api-Key","secret":"`+apiKey+`"`)
	e.discover("idle")

	offers, err := e.svc.Offers(e.as("Vic"))
	if err != nil {
		t.Fatal(err)
	}
	want := []tools.ContextOffer{{UID: "tools", Name: "Tools", Description: "Cluster tools", Host: "tools.example", Tools: []tools.ContextOfferedTool{
		{Name: "read_logs", Description: "Read recent log lines.", Arguments: "query (string, required), limit (integer), token (string)", ReadOnly: true},
		{Name: "write_note", Description: "Write a note on the incident."},
	}}}
	if fmt.Sprint(offers) != fmt.Sprint(want) {
		t.Errorf("viewer offers = %+v", offers)
	}
	if offers, err := e.svc.Offers(e.as("Root")); err != nil || len(offers) != 2 || offers[0].UID != "ops" {
		t.Errorf("admin offers = %+v %v", offers, err)
	}
	if _, err := e.svc.Offers(t.Context()); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("offers without access = %v", err)
	}

	for _, tc := range []struct {
		as, query, uid string
		want           string
		total          int
	}{
		{"Vic", "log lines", "", "tools/read_logs", 1},
		{"Root", "reading the logs", "", "ops/read_logs tools/read_logs", 2},
		{"Root", "notes", "tools", "tools/write_note", 1},
		{"Root", "query", "", "ops/read_logs tools/read_logs", 2},
		{"Root", "the of and", "", "", 0},
	} {
		found, err := e.svc.Find(e.as(tc.as), tc.query, tc.uid, 5)
		var names []string
		for _, m := range found.Matches {
			names = append(names, m.Source+"/"+m.Name)
		}
		if err != nil || strings.Join(names, " ") != tc.want || found.Total != tc.total {
			t.Errorf("Find(%s %q %q) = %v %d %v", tc.as, tc.query, tc.uid, names, found.Total, err)
		}
	}
	if found, _ := e.svc.Find(e.as("Root"), "logs", "", 1); len(found.Matches) != 1 || found.Total != 2 || found.Matches[0].Arguments == "" || len(found.Matches[0].InputSchema) == 0 {
		t.Errorf("a limited find = %+v", found)
	}
	for _, uid := range []string{"ops", "nope"} {
		_, err := e.svc.Find(e.as("Vic"), "logs", uid, 5)
		if f := failureOf(t, err); f.Code != "source_not_found" {
			t.Errorf("Find in %s = %+v", uid, f)
		}
	}
	if _, err := e.svc.Find(t.Context(), "logs", "", 5); !errors.Is(err, datasource.ErrNoAccess) {
		t.Errorf("find without access = %v", err)
	}
}

func TestToolArgumentsAreSummarizedRequiredFirst(t *testing.T) {
	t.Parallel()
	props := make([]string, 10)
	for i := range props {
		props[i] = fmt.Sprintf(`"p%d":{"type":"string"}`, i)
	}
	for _, tc := range []struct{ schema, want string }{
		{`{"type":"object"}`, ""},
		{`not json`, ""},
		{`{"properties":{"b":{"type":"number"},"a":{},"c":{"type":["string","null"]}},"required":["c","a"]}`, "a (required), c (required), b (number)"},
		{`{"properties":{` + strings.Join(props, ",") + `}}`, "p0 (string), p1 (string), p2 (string), p3 (string), p4 (string), p5 (string), p6 (string), p7 (string), and 2 more"},
	} {
		if got := argumentsOf(json.RawMessage(tc.schema)); got != tc.want {
			t.Errorf("argumentsOf(%s) = %q, want %q", tc.schema, got, tc.want)
		}
	}
	if got := firstLine("  " + strings.Repeat("w", 300) + "\nmore"); got != strings.Repeat("w", maxOfferedDescription)+"..." {
		t.Errorf("firstLine = %q", got)
	}
}

func TestSearchSplitsNamesIntoStemmedWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ text, want string }{
		{"getHTTPStatusCodes", "get http status code"},
		{"list_queries running", "list query run"},
		{"boxes classes statuses wishes", "box class status wish"},
		{"stopping mapping is", "stop map is"},
		{"Ünïcode wörds 42", "ünïcode wörd 42"},
	} {
		if got := strings.Join(words(tc.text), " "); got != tc.want {
			t.Errorf("words(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
	if got := queryTerms("How do I read the logs of the logs?"); fmt.Sprint(got) != "[read log]" {
		t.Errorf("queryTerms = %v", got)
	}
}

func TestASecretArgumentIsMaskedWhateverTheOtherPropertiesLookLike(t *testing.T) {
	t.Parallel()
	for _, schema := range []string{
		`{"properties":{"pin":{"writeOnly":true},"any":true}}`,
		`{"properties":{"pin":{"format":"password"},"any":{"writeOnly":"yes","format":1}}}`,
		`{"properties":{"pin":{"writeOnly":true,"format":1}}}`,
	} {
		logged := loggedArguments(json.RawMessage(schema), json.RawMessage(`{"pin":"1234","any":"x"}`))
		if fmt.Sprint(logged) != "map[any:x pin:[secret]]" {
			t.Errorf("logged under %s = %v", schema, logged)
		}
	}
}
