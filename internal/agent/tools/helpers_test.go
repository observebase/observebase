package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

type decodeProbe struct {
	Name   string   `json:"name"`
	Limit  int      `json:"limit"`
	Offset *int     `json:"offset"`
	Tags   []string `json:"tags"`
	Ratio  float64  `json:"ratio"`
	On     bool     `json:"on"`
	Nested struct {
		A string `json:"a"`
	} `json:"nested"`
	Items []struct {
		Text string `json:"text"`
		Deep *struct {
			N int `json:"n"`
		} `json:"deep"`
	} `json:"items"`
	ByName map[string]struct {
		V string `json:"v"`
	} `json:"by_name"`
	Raw     json.RawMessage `json:"raw"`
	Skipped string          `json:"-"`
	Plain   string
	hidden  string
	embeddedProbe
}

type embeddedProbe struct {
	Extra string `json:"extra"`
}

func TestDecodeInputNamesWhatIsWrongWithTheInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input   string
		message string
		unknown bool
	}{
		{``, "", false},
		{`null`, "", false},
		{`{"limit":2.0,"offset":-3e0,"extra":"x","Plain":"p"}`, "", false},
		{`{"limit":2.5}`, `field "limit" must be an integer`, false},
		{`{"offset":1e300}`, `field "offset" must be an integer`, false},
		{`{"skipped":"x"}`, `unknown field "skipped"`, true},
		{`{"hidden":"x"}`, `unknown field "hidden"`, true},
		{`{} {}`, "input must be a single JSON object", false},
		{`[1]`, "input must be a JSON object", false},
		{`{"name":`, "input is not valid JSON", false},
		{`{"name":1}`, `field "name" must be a string, not a number`, false},
		{`{"tags":{}}`, `field "tags" must be an array, not an object`, false},
		{`{"limit":"3"}`, `field "limit" must be an integer, not a string`, false},
		{`{"on":[]}`, `field "on" must be a boolean, not an array`, false},
		{`{"ratio":true}`, `field "ratio" must be a number, not a boolean`, false},
		{`{"nested":"x"}`, `field "nested" must be an object, not a string`, false},
		{`{"nested":{"b":1}}`, `unknown field "nested.b"; nested takes a`, false},
		{`{"items":[{"text":"x"},{"txt":"y"}]}`, `unknown field "items[1].txt"; items[1] takes deep and text`, false},
		{`{"items":[{"deep":{"m":1}}]}`, `unknown field "items[0].deep.m"; items[0].deep takes n`, false},
		{`{"by_name":{"k":{"w":"x"}}}`, `unknown field "by_name.k.w"; by_name.k takes v`, false},
		{`{"raw":{"anything":1},"items":[]}`, "", false},
	} {
		var dst decodeProbe
		res, ok := decodeInput(json.RawMessage(tc.input), &dst)
		if tc.message == "" {
			if !ok {
				t.Errorf("%s: refused %+v", tc.input, res.Content)
			}
			continue
		}
		eb := errorOf(t, res)
		if ok || eb.Code != codeInvalidRequest || eb.Message != tc.message || eb.unknownField != tc.unknown {
			t.Errorf("%s: got %+v, want %q", tc.input, eb, tc.message)
		}
	}
	var dst decodeProbe
	if _, ok := decodeInput(json.RawMessage(`{"limit":2.0,"offset":-3e0,"extra":"x"}`), &dst); !ok || dst.Limit != 2 || *dst.Offset != -3 || dst.Extra != "x" || dst.hidden != "" {
		t.Errorf("decoded %+v", dst)
	}
}

func TestInputMessagesNameTheJSONKinds(t *testing.T) {
	t.Parallel()
	if got := inputMessage(&json.UnmarshalTypeError{Field: "x", Value: "weird"}); got != `field "x" has the wrong type` {
		t.Errorf("unknown value kind = %q", got)
	}
	if got := inputMessage(errors.New("boom")); got != "input is not valid" {
		t.Errorf("other error = %q", got)
	}
	if jsonTypeName(nil) != "" || jsonTypeName(reflect.TypeOf(make(chan int))) != "" || jsonTypeName(reflect.TypeOf(new(*uint8))) != "an integer" {
		t.Error("a nil or channel type has a name")
	}
}

func TestFieldListsReadAsASentence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		names []string
		want  string
	}{
		{nil, "no fields"},
		{[]string{"a"}, "a"},
		{[]string{"a", "b"}, "a and b"},
		{[]string{"a", "b", "c"}, "a, b and c"},
	} {
		if got := fieldList(tc.names); got != tc.want {
			t.Errorf("fieldList(%v) = %q", tc.names, got)
		}
	}
	if propertyNames(json.RawMessage(`[`)) != nil || !slices.Equal(propertyNames(json.RawMessage(`{"properties":{"b":{},"a":{}}}`)), []string{"a", "b"}) {
		t.Error("propertyNames")
	}
}

func TestSentBackStepsSayWhyACallWasSentBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		message string
		want    string
	}{
		{"input is not valid JSON", "its input was not valid JSON"},
		{`field "x" must be a string, not a number`, "a value had the wrong type"},
		{"title is required", "a required value was missing"},
		{"from must be before to: time range", "its time range was not valid"},
		{"title takes at most 200 characters", "a value was too long"},
		{"id is not a valid UUID", "a value was not in the allowed form"},
		{"this run cannot do that", "that is not available in this kind of run"},
		{"something else", ""},
	} {
		if got := rejectionReason(errorBody{Message: tc.message}); got != tc.want {
			t.Errorf("%q: reason %q, want %q", tc.message, got, tc.want)
		}
	}
	if got := callErrorStep("get_run", errorBody{Code: "not_found"}); got != "Could not run get_run: not_found" {
		t.Errorf("step = %q", got)
	}
	if got := errorStep("get_run", codeInvalidRequest); got != "The get_run call was sent back for a fix" {
		t.Errorf("step = %q", got)
	}
	for _, tc := range []struct {
		message string
		want    string
	}{
		{"markdown must be at most 4000 characters", "The save_answer call was sent back for a fix: a value was too long (markdown must be at most 4000 characters)"},
		{`unknown field "claims[0].foo"; claims[0] takes text`, `The save_answer call was sent back for a fix: it used an option the tool does not take (unknown field "claims[0].foo"; claims[0] takes text)`},
		{"something else", "The save_answer call was sent back for a fix: something else"},
		{"", "The save_answer call was sent back for a fix"},
	} {
		if got := callErrorStep("save_answer", errorBody{Code: codeInvalidRequest, Message: tc.message}); got != tc.want {
			t.Errorf("step for %.50q = %q, want %q", tc.message, got, tc.want)
		}
	}
	long := callErrorStep("save_answer", errorBody{Code: codeInvalidRequest, Message: strings.Repeat("x", 1000)})
	if len(long) > len("The save_answer call was sent back for a fix: ")+maxStepMessageBytes+len("...") {
		t.Errorf("a long message makes a step of %d bytes", len(long))
	}
}

func TestAFailedToolSaysOnlyWhatIsSafe(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	r := New(Deps{Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	ctx := WithRun(context.Background(), Run{RequestID: runID})
	call := func(h handler) (Result, error) {
		return r.handle(ctx, entry{handle: h}, "probe", nil)
	}

	res, err := call(func(context.Context, json.RawMessage) (Result, error) {
		return Result{}, errors.New("secret upstream text")
	})
	if err != nil || errorOf(t, res).Code != FailureToolFailed || errorOf(t, res).Message != "probe failed: "+datasourceSilent {
		t.Errorf("a failure = %+v, %v", res, err)
	}
	if strings.Contains(logs.String(), "secret upstream text") || !strings.Contains(logs.String(), "agent_request_id="+runID) {
		t.Errorf("log = %s", logs.String())
	}

	_, err = call(func(context.Context, json.RawMessage) (Result, error) { panic("secret panic text") })
	if !errors.Is(err, ErrPanicked) || FailureCode(err) != FailurePanicked || strings.Contains(logs.String(), "secret panic text") || !strings.Contains(logs.String(), "panic_type=string") {
		t.Errorf("a panic = %v, log %s", err, logs.String())
	}

	_, err = call(func(context.Context, json.RawMessage) (Result, error) { return Result{}, errFindingsNotConfigured })
	if !errors.Is(err, ErrInvariant) || !errors.Is(err, errFindingsNotConfigured) {
		t.Errorf("a run-ending error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.handle(canceled, entry{handle: func(context.Context, json.RawMessage) (Result, error) { return Result{}, errors.New("x") }}, "probe", nil); !errors.Is(err, ErrInvariant) {
		t.Errorf("a failure after cancel = %v", err)
	}
	if FailureCode(fmt.Errorf("x: %w", ErrResultTooLarge)) != FailureResultTooLarge {
		t.Error("FailureCode of a too large result")
	}
}

func TestAResultOverItsLimitIsTrimmedOrRefusedWithAHint(t *testing.T) {
	t.Parallel()
	r := New(Deps{Logger: slog.New(slog.DiscardHandler)})
	ctx := context.Background()
	big := strings.Repeat("x", maxContentBytes)

	res, err := r.capped(ctx, nameListMetrics, success("", map[string]string{"a": big}))
	if err != nil || errorOf(t, res).Code != FailureResultTooLarge ||
		errorOf(t, res).Message != fmt.Sprintf("the list_metrics result is %d bytes, over the %d byte limit; %s", maxContentBytes+8, maxContentBytes, narrowing[nameListMetrics]) ||
		res.Step != "Result too large: list_metrics" {
		t.Errorf("list_metrics = %+v, %v", res, err)
	}
	res, _ = r.capped(ctx, "probe", success("", big))
	if !strings.HasSuffix(errorOf(t, res).Message, "; "+defaultNarrowing) {
		t.Errorf("default hint = %+v", res)
	}
	if res, err := r.capped(ctx, nameGetDashboard, success("ok", big)); err != nil || res.IsError {
		t.Errorf("get_dashboard has a larger limit: %+v %v", res, err)
	}
	if _, err := r.capped(ctx, "probe", success("", func() {})); !errors.Is(err, ErrInvariant) {
		t.Errorf("an unmarshalable result = %v", err)
	}

	panels := make([]panelOut, 2000)
	for i := range panels {
		panels[i] = panelOut{ID: fmt.Sprintf("p%04d", i), Title: "Requests per second", Type: spec.Timeseries}
	}
	ids := make([]string, 2000)
	for i := range ids {
		ids[i] = fmt.Sprintf("p%04d", i)
	}
	res, err = r.capped(ctx, nameCreateDashboard, success("saved", savedOut{DashboardID: "d", Panels: panels, UnverifiedPanels: ids}))
	saved, ok := res.Content.(savedOut)
	if err != nil || !ok || !saved.Truncated || len(saved.Panels) == 0 || len(saved.Panels) == len(panels) || len(saved.UnverifiedPanels) == 0 || jsonSize(saved) > maxContentBytes {
		t.Errorf("a trimmed save: %d panels, %d unverified, %d bytes, %v", len(saved.Panels), len(saved.UnverifiedPanels), jsonSize(saved), err)
	}

	layout := &layoutOut{Rows: slices.Repeat([]string{strings.Repeat("r", 100)}, 200)}
	res, err = r.capped(ctx, "probe", success("built", buildOut{ChangedPanels: panels, Reverified: ids, Layout: layout}))
	built, ok := res.Content.(buildOut)
	if err != nil || !ok || built.Layout != nil || len(built.ChangedPanels) == 0 || len(built.ChangedPanels) == len(panels) || jsonSize(built) > maxContentBytes {
		t.Errorf("a trimmed build: %d panels, layout %v, %v", len(built.ChangedPanels), built.Layout != nil, err)
	}
	if jsonSize(func() {}) != int(^uint(0)>>1) {
		t.Error("jsonSize of an unmarshalable value")
	}
}

func TestPagesStopAtTheByteBudgetOrTheUpstreamLimit(t *testing.T) {
	t.Parallel()
	items := []string{"aaaa", "bbbb", "cccc"}
	kept, tr := page(items, 1, false, 13)
	if !slices.Equal(kept, []string{"bbbb"}) || !tr.Truncated || tr.TruncatedBy != truncatedByBytes || *tr.NextOffset != 2 {
		t.Errorf("byte cut = %v %+v", kept, tr)
	}
	kept, tr = page(items, 0, true, 1000)
	if len(kept) != 3 || tr.TruncatedBy != truncatedByLimit || *tr.NextOffset != 3 {
		t.Errorf("limit cut = %v %+v", kept, tr)
	}
	kept, tr = page(items, 9, false, 1000)
	if len(kept) != 0 || tr.Truncated {
		t.Errorf("past the end = %v %+v", kept, tr)
	}
	if kept, cut := fit([]any{"a", func() {}}, 100); len(kept) != 1 || !cut {
		t.Errorf("an unmarshalable item = %v %v", kept, cut)
	}
	if plural(1, "panel", "panels") != "1 panel" || plural(2, "panel", "panels") != "2 panels" {
		t.Error("plural")
	}
}

func TestChooseSizeFillsOnlyWhatTheModelLeftOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		typ   spec.PanelType
		given size
		open  openLine
		want  spec.GridPos
	}{
		{"a sent size is kept", spec.Stat, size{W: 5, H: 9}, openLine{W: 12, H: 4, Type: spec.Stat, LastW: 6}, spec.GridPos{W: 5, H: 9}},
		{"a stat takes its default", spec.Stat, size{}, openLine{}, spec.GridPos{W: 6, H: 4}},
		{"an unknown type takes the fallback", "mystery", size{}, openLine{}, spec.GridPos{W: 12, H: 8}},
		{"a full-width time series is a headline", spec.Timeseries, size{W: 24}, openLine{}, spec.GridPos{W: 24, H: headlineHeight}},
		{"the same type follows the open line", spec.Stat, size{}, openLine{W: 18, H: 5, Type: spec.Stat, LastW: 4}, spec.GridPos{W: 4, H: 5}},
		{"a wider last panel than the gap keeps the default width", spec.Stat, size{}, openLine{W: 3, H: 5, Type: spec.Stat, LastW: 6}, spec.GridPos{W: 6, H: 4}},
		{"another type matches a taller line", spec.Gauge, size{}, openLine{W: 12, H: 8, Type: spec.Timeseries, LastW: 12}, spec.GridPos{W: 6, H: 8}},
		{"another type keeps its height on a shorter line", spec.Timeseries, size{}, openLine{W: 12, H: 4, Type: spec.Stat, LastW: 6}, spec.GridPos{W: 12, H: 8}},
	} {
		if got := chooseSize(tc.typ, tc.given, tc.open); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	for raw, want := range map[string]size{`{"w":6,"h":3}`: {6, 3}, `{"w":6.5,"h":0}`: {}, `{"w":25,"h":101}`: {}, `[`: {}, `{}`: {}} {
		if got := givenSize(json.RawMessage(raw)); got != want {
			t.Errorf("givenSize(%s) = %+v", raw, got)
		}
	}
	if w, h := (size{W: 3}).or(spec.GridPos{W: 9, H: 7}); w != 3 || h != 7 {
		t.Errorf("or = %d %d", w, h)
	}
	if w, h := (size{H: 2}).or(spec.GridPos{W: 9, H: 7}); w != 9 || h != 2 {
		t.Errorf("or = %d %d", w, h)
	}
}

func TestAFindingInUTCIsSentBackForTheUsersZone(t *testing.T) {
	t.Parallel()
	winter, summer := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC), time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	berlin, _ := time.LoadLocation("Europe/Berlin")
	kolkata, _ := time.LoadLocation("Asia/Kolkata")
	if ZoneLabel(berlin, winter) != "CET" || ZoneLabel(berlin, summer) != "CEST" || ZoneLabel(kolkata, winter) != "IST" {
		t.Error("named zones")
	}
	if got := ZoneLabel(time.FixedZone("", -(3*3600+30*60)), winter); got != "UTC-03:30" {
		t.Errorf("an unnamed zone = %q", got)
	}
	if got := zoneLabels(berlin, winter, winter, summer); !slices.Equal(got, []string{"CET", "CEST"}) {
		t.Errorf("labels = %v", got)
	}
	for _, tc := range []struct {
		markdown, zone string
		refused        bool
	}{
		{"Errors rose at 14:05 UTC.", "Europe/Berlin", true},
		{"Errors rose at 2026-01-15T14:05:00Z.", "Europe/Berlin", true},
		{"Errors rose at 14:05 UTC (15:05 CET).", "Europe/Berlin", false},
		{"Errors rose at 14:05 UTC+1.", "Europe/Berlin", false},
		{"Errors rose at 15:05.", "Europe/Berlin", false},
		{"Errors rose at 14:05 UTC.", "", false},
		{"Errors rose at 14:05 UTC.", "Not/AZone", false},
	} {
		res, refused := zoneMismatch(tc.markdown, tc.zone, winter)
		if refused != tc.refused {
			t.Errorf("%q in %q: refused %v", tc.markdown, tc.zone, refused)
			continue
		}
		if refused && (errorOf(t, res).Code != codeWrongZone || errorOf(t, res).Message != "the finding labels times UTC, but the user reads times in Europe/Berlin: write each time in that zone with its label, such as 14:05 CET" ||
			res.Step != "Finding gave times in UTC instead of Europe/Berlin; the agent must convert them") {
			t.Errorf("refusal = %+v", res)
		}
	}
}

func dashboardOf(t *testing.T, raw string) *spec.Dashboard {
	t.Helper()
	var d spec.Dashboard
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(err)
	}
	return &d
}

func TestImportOnlyEditsAreRefusedAndImportedOnesKept(t *testing.T) {
	t.Parallel()
	parent := dashboardOf(t, `{"panels":[
		{"id":"ph","type":"placeholder","title":"Old","reason":"unsupported","sourceType":"flamegraph"},
		{"id":"note","type":"text","mode":"html","content":"<b>hi</b>"},
		{"id":"cv","type":"canvas","display":{"elements":[{"id":"e1","actions":[{"title":"Go","url":"https://x"}]}]}},
		{"id":"ts","type":"timeseries","actions":[{"title":"Go","url":"https://x"}],"overrides":[{"match":{"field":"a"},"actions":[{"title":"Go","url":"https://x"}]}]},
		{"id":"row","type":"row","panels":[{"id":"md","type":"text","content":"plain"}]}]}`)
	if issues := importOnlyIssues(parent, parent); len(issues) != 0 {
		t.Errorf("an unchanged import = %+v", issues)
	}
	if !needsImportOnlyCheck(parent) || needsImportOnlyCheck(dashboardOf(t, `{"panels":[{"id":"md","type":"text","content":"plain"}]}`)) {
		t.Error("needsImportOnlyCheck")
	}
	for _, tc := range []struct {
		name, next string
		parent     *spec.Dashboard
		want       []string
	}{
		{"a new placeholder", `{"panels":[{"id":"ph","type":"placeholder","title":"Old"}]}`, nil,
			[]string{"/panels/0 placeholder_not_allowed the agent cannot create placeholder panels; remove this panel"}},
		{"a changed placeholder", `{"panels":[{"id":"ph","type":"placeholder","title":"New","reason":"unsupported","sourceType":"flamegraph"}]}`, parent,
			[]string{`/panels/0 placeholder_not_allowed placeholder "ph" can only be moved or deleted; keep its id, title, description, reason and sourceType`}},
		{"a placeholder where none was", `{"panels":[{"id":"md2","type":"placeholder"}]}`, parent,
			[]string{`/panels/0 placeholder_not_allowed placeholder "md2" can only be moved or deleted; keep its id, title, description, reason and sourceType`}},
		{"HTML in a new text panel", `{"panels":[{"id":"t","type":"text","content":"a <div>b</div>"}]}`, parent,
			[]string{"/panels/0 html_not_allowed the agent cannot write HTML; write Markdown without tags, with a Markdown table for a table, or leave this imported panel unchanged"}},
		{"a changed HTML panel", `{"panels":[{"id":"note","type":"text","mode":"html","content":"<b>bye</b>"}]}`, parent,
			[]string{"/panels/0 html_not_allowed the agent cannot write HTML; write Markdown without tags, with a Markdown table for a table, or leave this imported panel unchanged"}},
		{"a changed canvas action", `{"panels":[{"id":"cv","type":"canvas","display":{"elements":[{"id":"e1","actions":[{"title":"Go","url":"https://y"}]},{"id":"e2"}]}}]}`, parent,
			[]string{"/panels/0/display/elements/0/actions action_not_allowed the agent cannot add or change canvas actions; keep them as they are or remove the element"}},
		{"a canvas action on a panel that was not a canvas", `{"panels":[{"id":"ts","type":"canvas","display":{"elements":[{"id":"e1","actions":[{"title":"Go","url":"https://x"}]}]}}]}`, parent,
			[]string{"/panels/0/display/elements/0/actions action_not_allowed the agent cannot add or change canvas actions; keep them as they are or remove the element"}},
		{"a new canvas element with actions", `{"panels":[{"id":"cv","type":"canvas","display":{"elements":[{"id":"e9","actions":[{"title":"Go","url":"https://x"}]}]}}]}`, parent,
			[]string{"/panels/0/display/elements/0/actions action_not_allowed the agent cannot add or change canvas actions; keep them as they are or remove the element"}},
		{"changed field actions", `{"panels":[{"id":"ts","type":"timeseries","actions":[{"title":"Stop","url":"https://x"}],"overrides":[{"match":{"field":"b"},"actions":[{"title":"Go","url":"https://x"}]}]}]}`, parent,
			[]string{
				"/panels/0/actions action_not_allowed the agent cannot add or change field actions; keep them as they are or remove them",
				"/panels/0/overrides/0/actions action_not_allowed the agent cannot add or change field actions; keep them as they are or remove them",
			}},
		{"a moved import keeps its import-only parts", `{"panels":[{"id":"row","type":"row","panels":[{"id":"ph","type":"placeholder","title":"Old","reason":"unsupported","sourceType":"flamegraph"},{"id":"note","type":"text","mode":"html","content":"<b>hi</b>"}]}]}`, parent, nil},
	} {
		var got []string
		for _, issue := range importOnlyIssues(dashboardOf(t, tc.next), tc.parent) {
			got = append(got, issue.Path+" "+string(issue.Code)+" "+issue.Message)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

func TestHTMLIsMarkupNotAComparison(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{
		"<b>": true, "a <br/>": true, "<img src=x>": true, "</p>": true, "<!-- c -->": true, "<!DOCTYPE html>": true,
		"<![CDATA[x]]>": true, "<?xml?>": true, "<div": true,
		"a < b": false, "x <5": false, "p99 <= 3s": false, "<<": false, "->": false,
	} {
		if containsHTML(s) != want {
			t.Errorf("containsHTML(%q) = %v", s, !want)
		}
	}
}

func TestRunForMapsARequestToTheAgentsMode(t *testing.T) {
	t.Parallel()
	from, to, asOf := time.Unix(100, 0), time.Unix(200, 0), time.Unix(150, 0)
	dash := "00000000-0000-0000-0000-0000000000d1"
	for _, tc := range []struct {
		name string
		req  revisions.Request
		want Run
	}{
		{"a suggestion keeps only its panel", revisions.Request{ID: "r", Intent: revisions.IntentSuggest, PanelID: "p", ChatID: "c", Prompt: "x", DashboardID: dash},
			Run{Mode: ModeSuggest, RequestID: "r", PanelID: "p", DashboardID: dash, PrivateInvestigation: false}},
		{"an apply revises with a build", revisions.Request{ID: "r", Intent: revisions.IntentApply, DashboardID: dash, From: &from, To: &to, Assignee: revisions.AssignBuiltin},
			Run{Mode: ModeRevise, Build: true, RequestID: "r", DashboardID: dash, BuiltIn: true}},
		{"an /observebase ask creates with a build", revisions.Request{ID: "r", Intent: revisions.IntentAsk, Source: revisions.SourceObservebase, Prompt: "p", TimeZone: "UTC", ClaimEpoch: 3},
			Run{Mode: ModeCreate, Build: true, RequestID: "r", Prompt: "p", TimeZone: "UTC", ClaimEpoch: 3}},
		{"an investigation of an observation", revisions.Request{ID: "r", Intent: revisions.IntentAsk, Source: revisions.SourceInvestigate, Investigation: true, ObservationID: "o", PanelID: "p", From: &from, To: &to, AsOf: &asOf, DatasourceUIDs: []string{"prom"}, Services: []string{"cart"}},
			Run{Mode: ModeInvestigate, RequestID: "r", PanelID: "p", Investigation: true, From: from, To: to, AsOf: asOf, Observations: []string{"o"}, Datasources: []string{"prom"}, Services: []string{"cart"}}},
		{"a private investigation from a chat", revisions.Request{ID: "r", Intent: revisions.IntentAsk, Investigation: true, ChatID: "c", SubjectObservationID: "s"},
			Run{Mode: ModeInvestigate, RequestID: "r", Investigation: true, ChatID: "c", PrivateInvestigation: true, Observations: []string{"s"}}},
		{"a chat question about a dashboard", revisions.Request{ID: "r", Intent: revisions.IntentAsk, ChatID: "c", ThreadAsk: true, DashboardID: dash},
			Run{Mode: ModeInvestigate, RequestID: "r", ChatID: "c", ThreadAsk: true, DashboardID: dash}},
	} {
		got, err := RunFor(tc.req)
		if err != nil || fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", tc.want) {
			t.Errorf("%s:\n got %+v, %v\nwant %+v", tc.name, got, err, tc.want)
		}
	}
	for _, req := range []revisions.Request{{Intent: "dance"}, {Intent: revisions.IntentAsk, DashboardID: "not-a-uuid"}} {
		if _, err := RunFor(req); !errors.Is(err, ErrInvariant) {
			t.Errorf("RunFor(%+v) = %v", req, err)
		}
	}
}

func TestARunsAudienceFollowsWhereItWrites(t *testing.T) {
	t.Parallel()
	admin := auth.Principal{Role: auth.RoleAdmin}
	for _, tc := range []struct {
		writes   RunWrites
		audience datasource.Audience
		withheld bool
	}{
		{RunWrites{}, datasource.AudienceCaller, false},
		{RunWrites{Shared: true, AdminsOnly: true}, datasource.AudienceAdmins, false},
		{RunWrites{Shared: true}, datasource.AudienceEveryone, true},
	} {
		access := RunAccess(revisions.Request{RequestedBy: admin}, tc.writes)
		if access.Audience != tc.audience || access.By.Role != auth.RoleAdmin || Withheld(access) != tc.withheld {
			t.Errorf("%+v: %+v withheld %v", tc.writes, access, Withheld(access))
		}
	}
	if Withheld(datasource.Access{By: auth.Principal{Role: auth.RoleEditor}, Audience: datasource.AudienceEveryone}) {
		t.Error("an Editor's run is never withheld")
	}
}

func TestARunReadsOnlyTheDatasourcesItWasScopedTo(t *testing.T) {
	t.Parallel()
	scoped := WithRun(context.Background(), Run{Datasources: []string{"prom", "loki"}})
	res, refused := datasourceScopeRefusal(scoped, "tempo")
	if !refused || errorOf(t, res).Code != CodeOutOfScopeDatasource ||
		errorOf(t, res).Message != `datasource "tempo" is outside this run's scope: this run may read only prom, loki; say in the answer when the question needs another` {
		t.Errorf("tempo = %+v", res)
	}
	for _, ctx := range []context.Context{scoped, WithRun(context.Background(), Run{}), context.Background()} {
		if _, refused := datasourceScopeRefusal(ctx, "prom"); refused {
			t.Error("prom was refused")
		}
	}
	statuses := []datasource.Status{{UID: "prom"}, {UID: "tempo"}, {UID: "loki"}}
	if got := inRunScope(scoped, slices.Clone(statuses), statusUID); len(got) != 2 || got[1].UID != "loki" {
		t.Errorf("in scope = %+v", got)
	}
	if got := inRunScope(context.Background(), statuses, statusUID); len(got) != 3 {
		t.Errorf("outside a run = %+v", got)
	}
	if instanceUID(datasource.Instance{UID: "x"}) != "x" {
		t.Error("instanceUID")
	}
}

func TestARunWritesOnlyWhatItIsAbout(t *testing.T) {
	t.Parallel()
	inChat := func(id string) bool { return id == "r-chat" }
	build := Run{Mode: ModeCreate, RequestID: "r-1", DashboardID: "D1", Observations: []string{"o1"}}
	chat := Run{Mode: ModeCreate, RequestID: "r-1", ChatID: "c"}
	privateAsk := Run{Mode: ModeInvestigate, ChatID: "c", DashboardID: "d1"}
	full := WriteScope{Created: make([]string, MaxCreatedIDs)}
	for _, tc := range []struct {
		name    string
		tool    string
		run     Run
		scope   WriteScope
		targets []Target
		want    string
	}{
		{"its own dashboard, in any case", nameMoveDashboard, build, WriteScope{}, []Target{{Kind: TargetDashboard, ID: " d1 "}}, ""},
		{"its observation", nameResolveObservation, build, WriteScope{}, []Target{{Kind: TargetObservation, ID: "o1"}}, ""},
		{"what it created", nameRenameFolder, build, WriteScope{Created: []string{"f1"}}, []Target{{Kind: TargetOwned, ID: "F1"}}, ""},
		{"the dashboard it committed", nameMoveDashboard, build, WriteScope{Committed: "d9"}, []Target{{Kind: TargetDashboard, ID: "d9"}}, ""},
		{"a block of its page it may edit", nameUpdateBlock, build, WriteScope{Editable: "b1"}, []Target{{Kind: TargetPageBlock, ID: "B1"}}, ""},
		{"a block it created", nameUpdateBlock, build, WriteScope{Created: []string{"b1"}}, []Target{{Kind: TargetPageBlock, ID: "b1"}}, ""},
		{"a block it may not edit", nameUpdateBlock, build, WriteScope{Editable: "b2"}, []Target{{Kind: TargetPageBlock, ID: "b1"}},
			"update_block cannot run here: " + reasonSuggestInstead + ". A user does this with editing the block on the observation page"},
		{"an empty page block", "probe", build, WriteScope{}, []Target{{Kind: TargetPageBlock}}, "probe cannot run here: it names no target"},
		{"a new object", nameCreateFolder, build, WriteScope{}, []Target{{Kind: TargetNew}}, ""},
		{"an annotation on a named dashboard", nameCreateAnnotation, build, WriteScope{}, annotationTarget(json.RawMessage(`{"dashboard_id":"D1"}`)), ""},
		{"its own run", nameRenameRun, chat, WriteScope{}, []Target{{Kind: TargetRun, ID: "R-1"}}, ""},
		{"a run of its chat", nameRenameRun, chat, WriteScope{}, []Target{{Kind: TargetRun, ID: "r-chat"}}, ""},
		{"a pin in a chat", namePinDashboard, chat, WriteScope{}, userState(nil), ""},
		{"a user write in a private ask", namePinDashboard, privateAsk, WriteScope{}, userState(nil), ""},
		{"another dashboard", nameMoveDashboard, build, WriteScope{}, []Target{{Kind: TargetDashboard, ID: "d2"}},
			"move_dashboard cannot run here: a run may change only what it is about, what it created and the dashboard it built. A user does this with Move on the dashboard's menu"},
		{"something it did not create", nameUpdateSavedSearch, build, WriteScope{}, []Target{{Kind: TargetOwned, ID: "s1"}},
			"update_saved_search cannot run here: a run may change only what it created. A user does this with editing the saved search"},
		{"a run of another chat", namePinRun, chat, WriteScope{}, []Target{{Kind: TargetRun, ID: "r-other"}},
			"pin_run cannot run here: a run may change only runs of its own chat. A user does this with Pin on the chat"},
		{"a run outside any chat", nameArchiveRun, Run{Mode: ModeCreate, ChatID: "c"}, WriteScope{}, []Target{{Kind: TargetRun, ID: "x"}},
			"archive_run cannot run here: a run may change only runs of its own chat. A user does this with Archive on the chat"},
		{"an annotation on every dashboard", nameCreateAnnotation, build, WriteScope{}, annotationTarget(json.RawMessage(`{}`)),
			"create_annotation cannot run here: without dashboard_id it would land on every dashboard. A user does this with adding an annotation on the dashboard"},
		{"a pin outside a chat", namePinDashboard, build, WriteScope{}, userState(nil),
			"pin_dashboard cannot run here: it changes the requester's own pins, inbox or run list, which only a chat run may do. A user does this with the pin on the dashboard"},
		{"a shared write in a private ask", nameAddBlock, privateAsk, WriteScope{}, []Target{{Kind: TargetObservation, ID: "o"}},
			"add_block cannot run here: a private ask writes nothing shared; ask in a thread on the page, or do it on the page. A user does this with Add a block on the observation page"},
		{"a creation past the cap", nameSaveSearch, build, full, newObject(nil),
			"save_search cannot run here: this run already created 256 objects, the most it may track. A user does this with Save search on the search page"},
		{"an empty pin target", namePinObservation, build, WriteScope{}, pinObservationTarget(json.RawMessage(`{"observation_id":"o1"}`)),
			"pin_observation cannot run here: it names no target: dashboard_id is empty, and inside a run a write names what it changes. A user does this with Pin on the observation page"},
		{"empty ids without a field", "probe", build, WriteScope{}, []Target{{Kind: TargetDashboard}},
			"probe cannot run here: it names no target"},
		{"an empty owned id", "probe", build, WriteScope{}, []Target{{Kind: TargetOwned}}, "probe cannot run here: it names no target"},
		{"an empty run id", "probe", chat, WriteScope{}, []Target{{Kind: TargetRun}}, "probe cannot run here: it names no target"},
	} {
		var got string
		if tc.name == "a run outside any chat" {
			got = writeScopeViolation(tc.tool, tc.run, tc.scope, tc.targets, nil)
		} else {
			got = writeScopeViolation(tc.tool, tc.run, tc.scope, tc.targets, inChat)
		}
		if got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	if stringField(json.RawMessage(`[`), "x") != "" || stringField(json.RawMessage(`{"x":1}`), "x") != "" {
		t.Error("stringField of a bad input")
	}
}

func TestOnlyAChatRunIsAChatAndOnlyAPrivateAskIsPrivate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		run         Run
		chat, ask   bool
		about       string
		aboutResult bool
	}{
		{Run{Mode: ModeCreate, ChatID: "c"}, true, false, "", false},
		{Run{Mode: ModeInvestigate, ChatID: "c", ThreadAsk: true, DashboardID: "d"}, false, false, "d", true},
		{Run{Mode: ModeInvestigate, ChatID: "c", DashboardID: "d"}, true, true, "x", false},
		{Run{Mode: ModeInvestigate, ChatID: "c", Observations: []string{"o"}}, true, true, "o", true},
		{Run{Mode: ModeInvestigate, ChatID: "c"}, true, false, "", false},
		{Run{Mode: ModeInvestigate, ChatID: "c", Investigation: true, PrivateInvestigation: true}, false, true, "", false},
		{Run{Mode: ModeInvestigate, ChatID: "c", Investigation: true}, false, false, "", false},
		{Run{Mode: ModeCreate, ChatID: "c", DashboardID: "d"}, true, false, "d", true},
	} {
		if tc.run.Chat() != tc.chat || tc.run.privateAsk() != tc.ask || tc.run.about(tc.about) != tc.aboutResult {
			t.Errorf("%+v: chat %v, private ask %v, about %v", tc.run, tc.run.Chat(), tc.run.privateAsk(), tc.run.about(tc.about))
		}
	}
}

func TestTheRunContextCarriesItsClockAndNotes(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	ctx := WithRun(context.Background(), Run{AsOf: asOf})
	if !Now(ctx).Equal(asOf) || !datasource.Now(ctx).Equal(asOf) || *(Run{AsOf: asOf}).asOf() != asOf || (Run{}).asOf() != nil {
		t.Error("as of")
	}
	if time.Since(Now(context.Background())) > time.Minute {
		t.Error("Now outside a run")
	}
	ctx = WithReadsRefused(WithUnchecked(ctx, []Unchecked{{Datasource: "prom", Code: "timeout"}}), 2)
	if ReadsRefused(ctx) != 2 || ReadsRefused(context.Background()) != 0 || len(UncheckedReads(ctx)) != 1 || UncheckedReads(context.Background()) != nil {
		t.Error("reads refused or unchecked")
	}
	ctx = WithWriteScope(ctx, WriteScope{Committed: "d"})
	if WriteScopeFrom(ctx).Committed != "d" || WriteScopeFrom(context.Background()).Committed != "" {
		t.Error("write scope")
	}
	noteRange(context.Background(), datasource.TimeRange{})
	noted, ranges := NotingRanges(context.Background())
	noteRange(noted, datasource.TimeRange{From: asOf, To: asOf.Add(time.Hour)})
	if got := ranges(); len(got) != 1 || !got[0].From.Equal(asOf) {
		t.Errorf("ranges = %+v", got)
	}
}

func TestAliasesAreAcceptedOnlyWhereTheyApply(t *testing.T) {
	t.Parallel()
	r := registry(false)
	for _, tc := range []struct {
		tool, input, want string
	}{
		{nameGetDashboard, `{"id":"d1"}`, `{"dashboard_id":"d1"}`},
		{nameGetDashboard, `{"id":"d1","dashboard_id":"d1"}`, `{"dashboard_id":"d1"}`},
		{nameDiffDashboardVersions, `{"from_version":1,"to_version":2,"dashboard_id":"d"}`, `{"dashboard_id":"d","from":1,"to":2}`},
		{nameQueryRange, `{"datasource_uid":"prom"}`, `{"datasource":"prom"}`},
		{nameGetDashboard, `{"dashboard_id":"d1"}`, `{"dashboard_id":"d1"}`},
		{nameGetDashboard, `[`, `[`},
		{nameListDatasources, `{"id":"x"}`, `{"id":"x"}`},
	} {
		got, _, ok := r.canonicalInput(tc.tool, json.RawMessage(tc.input))
		if !ok || string(got) != tc.want {
			t.Errorf("%s %s = %s", tc.tool, tc.input, got)
		}
	}
	if got := aliasesOf("get_run", []string{"run_id"}); got["id"] != "run_id" {
		t.Errorf("get_run aliases = %v", got)
	}
	if got := aliasesOf("get_run", []string{"id"}); got["run_id"] != "id" {
		t.Errorf("a tool whose field is the alias = %v", got)
	}
}

func TestPhasesClassifyEveryCall(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		nameUpdatePanels: PhaseSave, nameSaveAnswer: PhaseSave, nameLintQuery: PhaseLint, nameMeasure: PhaseQuery,
		nameGetDashboard: PhaseDiscover, nameCreateFolder: PhaseWrite, nameNoteHypotheses: PhaseLedger, "not_a_tool": PhaseDiscover,
	} {
		if got := Phase(name); got != want {
			t.Errorf("Phase(%s) = %s, want %s", name, got, want)
		}
	}
}

func TestAFolderRefusalBecomesItsOwnCode(t *testing.T) {
	t.Parallel()
	admin := auth.WithPrincipal(context.Background(), user(auth.RoleAdmin))
	viewer := auth.WithPrincipal(context.Background(), user(auth.RoleViewer))
	for _, tc := range []struct {
		ctx  context.Context
		err  error
		code string
		tail string
	}{
		{viewer, fmt.Errorf("x: %w", folders.ErrRestrictedAnswer), folders.CodeRestrictedAnswer, ""},
		{viewer, folders.ErrLinkedFolder, folders.CodeAdminsOnlyFolder, ""},
		{viewer, folders.ErrProvisioned, codeProvisioned, " (duplicate_dashboard makes an editable copy)"},
		{admin, &folders.RestrictedContentError{}, codeRestrictedContent, "or you can set a folder to Admins only with `observebase folders permissions admins-only`"},
		{viewer, &folders.RestrictedContentError{}, codeRestrictedContent, "or ask an Admin to set a folder to Admins only with `observebase folders permissions admins-only`"},
	} {
		res, ok := restrictedRefusal(tc.ctx, tc.err)
		if !ok || errorOf(t, res).Code != tc.code || !strings.HasSuffix(errorOf(t, res).Message, tc.tail) {
			t.Errorf("%v: %+v", tc.err, res)
		}
	}
	if _, ok := restrictedRefusal(viewer, errors.New("other")); ok {
		t.Error("an unrelated error was taken as a folder refusal")
	}
}

func TestToolFailuresKeepOnlyCodesFromTheError(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("dial: %w", syscall.ECONNREFUSED), "x failed: errno connection refused"},
		{fmt.Errorf("query: %w", &pgconn.PgError{Code: "57014", Message: "secret"}), "x failed: sqlstate 57014"},
		{errors.New("secret"), "x failed: " + datasourceSilent},
	} {
		if got := errorOf(t, handlerFailed("x", tc.err)).Message; got != tc.want {
			t.Errorf("%v: %q, want %q", tc.err, got, tc.want)
		}
	}
	eb := errorOf(t, forbiddenBy(forbidden.Need(errors.New("no"), forbidden.NeedsAccess("edit", "Ops")), "you cannot"))
	if eb.Code != codeForbiddenRole || eb.Message != "you cannot" || eb.NeededAccess != "edit" {
		t.Errorf("forbiddenBy = %+v", eb)
	}
}

func TestAnyActionNeedsTheImportOnlyCheck(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		`{"panels":[{"id":"a","type":"timeseries","overrides":[{"match":{"field":"x"},"actions":[{"title":"Go","url":"https://x"}]}]}]}`: true,
		`{"panels":[{"id":"a","type":"canvas","display":{"elements":[{"id":"e","actions":[{"title":"Go","url":"https://x"}]}]}}]}`:       true,
		`{"panels":[{"id":"a","type":"canvas","display":{"elements":[{"id":"e"}]}}]}`:                                                    false,
		`{"panels":[{"id":"a","type":"canvas"}]}`:                                   false,
		`{"panels":[{"id":"a","type":"text","mode":"markdown","content":"a < b"}]}`: false,
	} {
		if got := needsImportOnlyCheck(dashboardOf(t, raw)); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}

type chatRuns struct {
	RunDesk
	chats map[string]string
}

func (c chatRuns) Run(_ context.Context, id pgtype.UUID, _ auth.Principal, _ int) (json.RawMessage, error) {
	chat, ok := c.chats[id.String()]
	switch {
	case !ok:
		return nil, errors.New("not found")
	case chat == "":
		return json.RawMessage(`{"chat_id":null}`), nil
	}
	return json.RawMessage(`{"chat_id":"` + chat + `"}`), nil
}

func TestARunListWriteReachesOnlyRunsOfItsOwnChat(t *testing.T) {
	t.Parallel()
	same, other, none := "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002", "00000000-0000-0000-0000-000000000003"
	r := New(Deps{Runs: chatRuns{chats: map[string]string{same: "C1", other: "c2", none: ""}}})
	inChat := r.runInChat(context.Background(), Run{ChatID: "c1"})
	for id, want := range map[string]bool{same: true, other: false, none: false, "00000000-0000-0000-0000-000000000009": false, "nope": false} {
		if got := inChat(id); got != want {
			t.Errorf("run %s in chat c1 = %v", id, got)
		}
	}
	if registry(false).runInChat(context.Background(), Run{ChatID: "c1"})(same) {
		t.Error("a registry without runs found a run")
	}
	ctx := WithRun(auth.WithPrincipal(context.Background(), user(auth.RoleViewer)), Run{Mode: ModeCreate, RequestID: runID, ChatID: "c1"})
	res, err := r.Call(ctx, nameRenameRun, json.RawMessage(`{"id":"`+other+`","title":"x"}`))
	if err != nil || errorOf(t, res).Code != codeOutOfScope {
		t.Errorf("renaming another chat's run = %+v, %v", res, err)
	}
}
