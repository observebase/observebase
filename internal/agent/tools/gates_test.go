package tools

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

const runID = "00000000-0000-0000-0000-0000000000aa"

func user(role auth.Role) auth.Principal {
	return auth.Principal{Kind: auth.KindUser, ID: "u1", Name: "Ada", Role: role}
}

func key(role auth.Role) auth.Principal {
	return auth.Principal{Kind: auth.KindServiceAccount, ID: "k1", Name: "bot", Role: role}
}

func errorOf(t *testing.T, res Result) errorBody {
	t.Helper()
	eb, ok := res.Content.(errorBody)
	if !ok || !res.IsError {
		t.Fatalf("result = %+v, want an error", res)
	}
	return eb
}

func TestTheRegistryRefusesCallsItMustNotRun(t *testing.T) {
	t.Parallel()
	r := registry(true)
	investigate := &Run{Mode: ModeInvestigate, RequestID: runID}
	for _, tc := range []struct {
		name      string
		principal auth.Principal
		run       *Run
		tool      string
		input     string
		code      string
		message   string
		step      string
	}{
		{"an unknown tool", user(auth.RoleAdmin), nil, "drop_everything", `{}`, codeUnknownTool,
			`unknown tool "drop_everything"`, "Rejected an unknown tool"},
		{"a tool above a user's role", user(auth.RoleViewer), nil, "search_audit_events", `{}`, codeForbiddenRole,
			"your role (viewer) cannot use search_audit_events; an admin can change your role", "Refused search_audit_events: forbidden_role"},
		{"a tool above a key's role", key(auth.RoleEditor), nil, "run_dashboard_health", `{}`, codeForbiddenRole,
			"this key's role (editor) cannot use run_dashboard_health; an admin can change the service account's role", "Refused run_dashboard_health: forbidden_role"},
		{"the finding outside a run", user(auth.RoleEditor), nil, "save_answer", `{}`, codeNotInThisRun,
			"save_answer runs inside the agent; MCP clients use create_observation", "Refused save_answer: not_in_this_run"},
		{"the ledger outside a run", user(auth.RoleViewer), nil, "note_hypotheses", `{}`, codeNotInThisRun,
			"note_hypotheses runs inside the agent; outside an investigate run, keep the hypotheses in your own notes", "Refused note_hypotheses: not_in_this_run"},
		{"list_more_tools outside a run", user(auth.RoleViewer), nil, "list_more_tools", `{}`, codeNotInThisRun,
			"list_more_tools runs inside the agent; MCP clients cannot call it", "Refused list_more_tools: not_in_this_run"},
		{"a result card outside a run", user(auth.RoleViewer), nil, "save_result", `{}`, codeNotInThisRun,
			"save_result runs inside the agent; MCP clients cannot call it", "Refused save_result: not_in_this_run"},
		{"a Spec writer in an investigation", user(auth.RoleEditor), investigate, "update_panels", `{}`, codeNotInThisRun,
			"an investigate run never edits a dashboard's panels, variables or settings and ends with save_answer; it cannot use update_panels, so if the request asks for such a change, say in the finding that it has to be asked for as a change on the dashboard, not as an investigation", "Refused update_panels: not_in_this_run"},
		{"the finding in a suggestion", user(auth.RoleEditor), &Run{Mode: ModeSuggest, RequestID: runID}, "save_answer", `{}`, codeNotInThisRun,
			"save_answer cannot end a suggest run; propose the panel instead", "Refused save_answer: not_in_this_run"},
		{"an investigate-only read in a build", user(auth.RoleViewer), &Run{Mode: ModeCreate, RequestID: runID}, "read_series", `{}`, codeNotInThisRun,
			"read_series works only in an investigate run", "Refused read_series: not_in_this_run"},
		{"an MCP source read in a revision", user(auth.RoleViewer), &Run{Mode: ModeRevise, RequestID: runID}, "call_mcp_tool", `{}`, codeNotInThisRun,
			"call_mcp_tool works only in an investigation or a chat question, not when a dashboard is built or revised or a panel is suggested", "Refused call_mcp_tool: not_in_this_run"},
		{"a write in a suggestion", user(auth.RoleViewer), &Run{Mode: ModeSuggest, RequestID: runID}, "create_folder", `{"name":"x"}`, codeOutOfScope,
			"create_folder cannot run here: a suggest run proposes one panel and changes nothing else. A user does this with New folder", "Refused create_folder: out_of_scope"},
		{"a write to what the run is not about", user(auth.RoleViewer), &Run{Mode: ModeCreate, RequestID: runID, DashboardID: "d1"}, "move_dashboard", `{"dashboard_id":"d2"}`, codeOutOfScope,
			"move_dashboard cannot run here: a run may change only what it is about, what it created and the dashboard it built. A user does this with Move on the dashboard's menu", "Refused move_dashboard: out_of_scope"},
		{"a write that names no target", user(auth.RoleViewer), &Run{Mode: ModeCreate, RequestID: runID}, "keep_block", `{}`, codeOutOfScope,
			"keep_block cannot run here: it names no target: block_id is empty, and inside a run a write names what it changes. A user does this with Keep on the block", "Refused keep_block: out_of_scope"},
		{"a tool outside the task type", user(auth.RoleViewer), &Run{Mode: ModeInvestigate, RequestID: runID, Task: route.Inventory}, "get_trace", `{}`, codeUnknownTool,
			"unknown tool \"get_trace\".\nThis run is a inventory question and offers call_mcp_tool, describe, find_mcp_tools, get_action_request, get_knowledge, get_service_map, list_dashboards, list_datasources, list_label_values, list_labels, list_mcp_sources, list_metrics, list_more_tools, list_observations, list_services, note_hypotheses, propose_action, react, save_answer, save_result, search_workspace, unreact; call list_more_tools to offer every investigation tool for the rest of the run.",
			"Refused get_trace: not a tool of the inventory task type"},
		{"list_more_tools in a run with no task type", user(auth.RoleViewer), investigate, "list_more_tools", `{}`, codeUnknownTool,
			"unknown tool \"list_more_tools\".\nThis run is a full question and offers", "Refused list_more_tools: not a tool of the full task type"},
		{"an alias that disagrees with its field", user(auth.RoleViewer), nil, "get_panels", `{"ids":["a"],"panel_ids":["b"]}`, codeInvalidRequest,
			`"ids" and "panel_ids" name the same field with different values; send only "ids"`, ""},
		{"an unknown field", user(auth.RoleViewer), nil, "get_spec_guide", `{"type":"prometheus"}`, codeInvalidRequest,
			`unknown field "type"; get_spec_guide takes no fields`, "The get_spec_guide call was sent back for a fix: it used an option the tool does not take (unknown field \"type\"; get_spec_guide takes no fields)"},
		{"a ledger that is not valid", user(auth.RoleViewer), investigate, "note_hypotheses", `{"hypotheses":[]}`, codeInvalidRequest,
			"send 1 to 6 hypotheses, the whole ledger each time", "The note_hypotheses call was sent back for a fix: send 1 to 6 hypotheses, the whole ledger each time"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := auth.WithPrincipal(context.Background(), tc.principal)
			if tc.run != nil {
				ctx = WithRun(ctx, *tc.run)
			}
			res, err := r.Call(ctx, tc.tool, json.RawMessage(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			eb := errorOf(t, res)
			if eb.Code != tc.code || !strings.HasPrefix(eb.Message, tc.message) || res.Step != tc.step {
				t.Errorf("got %s %q step %q\nwant %s %q step %q", eb.Code, eb.Message, res.Step, tc.code, tc.message, tc.step)
			}
		})
	}
}

func TestARoleRefusalNamesTheRoleItNeeds(t *testing.T) {
	t.Parallel()
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleEditor))
	res, err := registry(false).Call(ctx, "get_audit_event", json.RawMessage(`{}`))
	if err != nil || errorOf(t, res).NeededRole != "admin" {
		t.Errorf("got %+v, %v", res, err)
	}
	if !allowed(user(auth.RoleViewer), true, Tool{Answers: true, MinRole: auth.RoleEditor}) ||
		allowed(user(auth.RoleViewer), false, Tool{Answers: true, MinRole: auth.RoleEditor}) ||
		allowed(user(auth.RoleViewer), true, Tool{MinRole: auth.RoleEditor}) {
		t.Error("only an Answers tool inside a run skips the role check")
	}
}

func TestTheLedgerToolIsUnknownWhenTheLoopIsOff(t *testing.T) {
	t.Parallel()
	ctx := WithRun(auth.WithPrincipal(context.Background(), user(auth.RoleViewer)), Run{Mode: ModeInvestigate, RequestID: runID})
	res, err := registry(false).Call(ctx, nameNoteHypotheses, json.RawMessage(`{}`))
	if err != nil || errorOf(t, res).Code != codeUnknownTool {
		t.Errorf("got %+v, %v", res, err)
	}
}

func TestOnlyTheClaimConnectionReachesClaimTools(t *testing.T) {
	t.Parallel()
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleAdmin))
	res, err := registry(false).CallClaim(ctx, nameGetDashboard, json.RawMessage(`{}`))
	if err != nil || errorOf(t, res).Code != codeUnknownTool {
		t.Errorf("got %+v, %v", res, err)
	}
}

func TestARunWithoutAPrincipalBreaksAnInvariant(t *testing.T) {
	t.Parallel()
	_, err := registry(false).Call(WithRun(context.Background(), Run{Mode: ModeCreate}), nameGetSpecGuide, nil)
	if !errors.Is(err, ErrInvariant) || FailureCode(err) != FailureToolFailed {
		t.Errorf("err = %v", err)
	}
}

func TestGetSpecGuideReturnsOnlyTheSchemaInARun(t *testing.T) {
	t.Parallel()
	r := registry(false)
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleViewer))
	res, err := r.Call(ctx, nameGetSpecGuide, json.RawMessage(`null`))
	if err != nil {
		t.Fatal(err)
	}
	if out, ok := res.Content.(guideOut); !ok || out.Guide == "" || !json.Valid(out.Schema) || !json.Valid(out.Example) || res.Step != "Read the Spec guide" {
		t.Errorf("outside a run: %T %s", res.Content, res.Step)
	}
	res, err = r.Call(WithRun(ctx, Run{Mode: ModeCreate, RequestID: runID}), nameGetSpecGuide, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if out, ok := res.Content.(schemaOut); !ok || !json.Valid(out.Schema) || res.Step != "Read the Spec schema" {
		t.Errorf("in a run: %T %s", res.Content, res.Step)
	}
}

func TestListMoreToolsOffersWhatTheTaskTypeLeftOut(t *testing.T) {
	t.Parallel()
	r := registry(true)
	ctx := auth.WithPrincipal(context.Background(), user(auth.RoleViewer))
	for _, tc := range []struct {
		run   Run
		added []string
	}{
		{Run{Mode: ModeInvestigate, RequestID: runID, Task: route.Measure, DashboardID: "d"}, nil},
		{Run{Mode: ModeInvestigate, RequestID: runID, Task: route.Measure, AllTools: true}, []string{}},
	} {
		res, err := r.Call(WithRun(ctx, tc.run), nameListMoreTools, nil)
		if err != nil {
			t.Fatal(err)
		}
		out := res.Content.(moreToolsOut)
		want := tc.added
		if want == nil {
			for _, tl := range r.List() {
				widened := tc.run
				widened.AllTools = true
				if tl.OfferedInRun(widened) && !tl.OfferedInRun(tc.run) {
					want = append(want, tl.Name)
				}
			}
			if !slices.Contains(want, nameGetTrace) || slices.Contains(want, nameQueryRange) || slices.Contains(want, nameGetPanels) {
				t.Errorf("tools a measure task leaves out = %v", want)
			}
		}
		if !res.AllTools || out.Task != "measure" || !slices.Equal(out.Added, want) || res.Step != stepAllTools {
			t.Errorf("list_more_tools in %+v = %+v %+v", tc.run, res, out)
		}
	}
}

func TestNoteHypothesesKeepsTheWholeLedger(t *testing.T) {
	t.Parallel()
	ctx := WithRun(auth.WithPrincipal(context.Background(), user(auth.RoleViewer)), Run{Mode: ModeInvestigate, RequestID: runID})
	input := `{"hypotheses":[
		{"id":"db","text":"  The   database pool ran out. ","status":"supported","closing":"cause","evidence":["pool at 100% from 14:02"]},
		{"id":"cache","text":"The cache missed.","status":"ruled_out","closing":"knock_on","knock_on_of":"db","evidence":["misses follow the pool"]},
		{"id":"net","text":"The network dropped.","status":"open","next_check":" read  the drops "}]}`
	res, err := registry(true).Call(ctx, nameNoteHypotheses, json.RawMessage(input))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != (ledgerOut{Hypotheses: 3, Open: 1, Supported: 1, RuledOut: 1}) || res.Step != "3 hypotheses: 1 supported, 1 ruled out, 1 open" {
		t.Errorf("got %+v %q", res.Content, res.Step)
	}
	if len(res.Ledger) != 3 || res.Ledger[0].Text != "The database pool ran out." || res.Ledger[2].Next != "read the drops" || res.Ledger[1].KnockOnOf != "db" {
		t.Errorf("ledger = %+v", res.Ledger)
	}
}

func TestALedgerIsRefusedWithTheFirstProblem(t *testing.T) {
	t.Parallel()
	ok := hypothesisInput{ID: "h1", Text: "It broke.", Status: revisions.HypothesisOpen}
	with := func(change func(*hypothesisInput)) []hypothesisInput {
		h := ok
		change(&h)
		return []hypothesisInput{h}
	}
	long := strings.Repeat("x", 161)
	for _, tc := range []struct {
		in   []hypothesisInput
		want string
	}{
		{slices.Repeat([]hypothesisInput{ok}, 7), "send 1 to 6 hypotheses, the whole ledger each time"},
		{[]hypothesisInput{ok, ok}, `hypotheses[1].id "h1" is used twice`},
		{with(func(h *hypothesisInput) { h.ID = "h 1" }), "hypotheses[0].id must be 1 to 16 characters of letters, digits, - _ or ."},
		{with(func(h *hypothesisInput) { h.Text = long }), "hypotheses[0].text must be one sentence of at most 160 characters"},
		{with(func(h *hypothesisInput) { h.Status = "maybe" }), "hypotheses[0].status must be open, supported or ruled_out"},
		{with(func(h *hypothesisInput) { h.Evidence = []string{"a", "b", "c", "d"} }), "hypotheses[0].evidence takes at most 3 lines"},
		{with(func(h *hypothesisInput) { h.Evidence = []string{" "} }), "hypotheses[0].evidence[0] must be 1 to 200 characters"},
		{with(func(h *hypothesisInput) { h.Status = revisions.HypothesisSupport }), "hypotheses[0] is supported with no evidence line; say what you read and what it showed, or keep it open"},
		{with(func(h *hypothesisInput) { h.Next = long }), "hypotheses[0].next_check must be at most 160 characters"},
		{with(func(h *hypothesisInput) { h.KnockOnOf = "h2" }), "hypotheses[0].knock_on_of goes only with closing knock_on"},
		{with(func(h *hypothesisInput) { h.Closing = "fixed" }), "hypotheses[0].closing must be one of cause, knock_on, background, transient, unrelated"},
		{with(func(h *hypothesisInput) { h.Closing = "cause" }), "hypotheses[0] is open, so it takes no closing; close it as cause with status supported"},
		{with(func(h *hypothesisInput) { h.Closing, h.Status = "unrelated", "supported" }), "hypotheses[0] is closed as unrelated, so its status must be ruled_out"},
		{with(func(h *hypothesisInput) { h.Closing, h.Status = "unrelated", "ruled_out" }), "hypotheses[0] is closed as unrelated with no evidence line; say what you read and what it showed, or keep it open"},
		{with(func(h *hypothesisInput) { h.Closing, h.Status, h.Evidence = "transient", "ruled_out", []string{"gone"} }), "hypotheses[0] is closed as transient with one evidence line; give the read that showed it and a later read that shows it gone, or keep it open"},
		{with(func(h *hypothesisInput) {
			h.Closing, h.Status, h.Evidence, h.KnockOnOf = "unrelated", "ruled_out", []string{"x"}, "h2"
		}), "hypotheses[0].knock_on_of goes only with closing knock_on"},
		{with(func(h *hypothesisInput) {
			h.Closing, h.Status, h.Evidence, h.KnockOnOf = "knock_on", "ruled_out", []string{"x"}, "h1"
		}), "hypotheses[0] is closed as knock_on, so knock_on_of must name another hypothesis of this ledger by its id"},
	} {
		if _, got := checkLedger(tc.in); got != tc.want {
			t.Errorf("checkLedger = %q\nwant %q", got, tc.want)
		}
	}
	var big []hypothesisInput
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		line := strings.Repeat("z", 200)
		big = append(big, hypothesisInput{ID: id, Text: strings.Repeat("t", 160), Status: "ruled_out", Evidence: []string{line, line, line}})
	}
	if _, got := checkLedger(big); !strings.HasPrefix(got, "the ledger is ") || !strings.Contains(got, "over the 4096 byte limit") {
		t.Errorf("an oversized ledger = %q", got)
	}
}
