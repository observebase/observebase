package revisions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func filled(t *testing.T, row any, salt byte) {
	t.Helper()
	stamp := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	value := reflect.ValueOf(row).Elem()
	for i := range value.NumField() {
		field, name := value.Field(i), value.Type().Field(i).Name
		switch field.Type() {
		case reflect.TypeFor[pgtype.UUID]():
			field.Set(reflect.ValueOf(pgtype.UUID{Bytes: [16]byte{byte(i + 1), salt, 7}, Valid: true}))
		case reflect.TypeFor[pgtype.Text]():
			field.Set(reflect.ValueOf(pgtype.Text{String: "text-" + name, Valid: true}))
		case reflect.TypeFor[pgtype.Int4]():
			field.Set(reflect.ValueOf(pgtype.Int4{Int32: int32(i + 1), Valid: true}))
		case reflect.TypeFor[pgtype.Timestamptz]():
			field.Set(reflect.ValueOf(pgtype.Timestamptz{Time: stamp.Add(time.Duration(i) * time.Minute), Valid: true}))
		case reflect.TypeFor[string]():
			field.SetString("string-" + name)
		case reflect.TypeFor[int32]():
			field.SetInt(int64(i + 1))
		case reflect.TypeFor[int64]():
			field.SetInt(int64(i + 1))
		case reflect.TypeFor[bool]():
			field.SetBool(true)
		case reflect.TypeFor[[]byte]():
			field.SetBytes([]byte(`{"field":"` + name + `"}`))
		case reflect.TypeFor[dbsqlc.Run]():
		default:
			t.Fatalf("column %s has the type %s, which this test cannot fill", name, field.Type())
		}
	}
}

var (
	runColumnsLeftOff = map[string]bool{
		"Input": true, "BaseVersion": true, "SubjectObservationID": true, "Session": true, "PushConfig": true,
		"LastEventSeq": true, "LastOutputSeq": true, "AgentKind": true, "AgentName": true, "Kind": true, "RerunOf": true,
	}
	runColumnsRenamed  = map[string]string{"Attempt": "Attempts", "Usage": "RunUsage", "Origin": "RunOrigin"}
	readColumnsRenamed = map[string]string{"RerunRoot": "RerunOf", "RequestedByEmail": "", "Prompt": "", "Run": ""}
)

func filledRunRow(t *testing.T) dbsqlc.GetRunsRow {
	t.Helper()
	var row dbsqlc.GetRunsRow
	filled(t, &row, 1)
	filled(t, &row.Run, 2)
	row.Run.Kind = runKindInvestigate
	row.Run.Input = []byte(`{"panel_id":"latency","prompt":"stored in the input","retry":true}`)
	return row
}

func TestARunKeepsEveryColumnOfItsRow(t *testing.T) {
	t.Parallel()
	row := filledRunRow(t)
	run, err := runOf(row)
	if err != nil {
		t.Fatal(err)
	}
	runValue := reflect.ValueOf(run)
	same := func(source reflect.Value, renamed map[string]string, skip map[string]bool) {
		for i := range source.NumField() {
			name := source.Type().Field(i).Name
			if skip[name] {
				continue
			}
			if to, ok := renamed[name]; ok {
				if to == "" {
					continue
				}
				name = to
			}
			got := runValue.FieldByName(name)
			if !got.IsValid() {
				t.Errorf("the column %s has no field on Run", source.Type().Field(i).Name)
				continue
			}
			if !reflect.DeepEqual(got.Interface(), source.Field(i).Interface()) {
				t.Errorf("%s = %v, want %v", name, got.Interface(), source.Field(i).Interface())
			}
		}
	}
	same(reflect.ValueOf(row.Run), runColumnsRenamed, runColumnsLeftOff)
	same(reflect.ValueOf(row), readColumnsRenamed, nil)
	switch {
	case run.Input.Prompt != row.Prompt || run.Input.PanelID.String != "latency":
		t.Errorf("input = %+v, want the prompt %q", run.Input, row.Prompt)
	case run.Input.SubjectObservationID != row.Run.SubjectObservationID || run.Input.BaseVersion != row.Run.BaseVersion:
		t.Errorf("the promoted columns did not reach the input: %+v", run.Input)
	case run.RequestedByEmail.String != row.RequestedByEmail || !run.RequestedByEmail.Valid:
		t.Errorf("requested_by_email = %v", run.RequestedByEmail)
	case run.RetriesID != row.Run.RerunOf || run.RunKind != runKindInvestigate || run.Kind != runKindInvestigate || !run.Investigation:
		t.Errorf("derived = retries %v kind %q/%q investigation %v", run.RetriesID, run.RunKind, run.Kind, run.Investigation)
	case run.Status != string(StatusFailed):
		t.Errorf("status = %q", run.Status)
	}
}

func TestARunDerivesWhatItsColumnsImply(t *testing.T) {
	t.Parallel()
	row := dbsqlc.GetRunsRow{Run: dbsqlc.Run{Kind: runKindRevise, State: string(StateInputRequired), RerunOf: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}}}
	run, err := runOf(row)
	if err != nil {
		t.Fatal(err)
	}
	if run.Kind != runKindBuild || run.Investigation || run.Status != string(StatusRunning) || run.RetriesID.Valid || run.RequestedByEmail.Valid {
		t.Errorf("run = kind %q investigation %v status %q retries %v email %v", run.Kind, run.Investigation, run.Status, run.RetriesID, run.RequestedByEmail)
	}
}

func TestARunWhoseInputCannotBeReadIsAnError(t *testing.T) {
	t.Parallel()
	if _, err := runOf(dbsqlc.GetRunsRow{Run: dbsqlc.Run{Input: []byte(`{"colour":"red"}`)}}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("an unknown input key = %v", err)
	}
	for _, key := range []string{"base_version", "subject_observation_id", "thread_context"} {
		if _, err := runOf(dbsqlc.GetRunsRow{Run: dbsqlc.Run{Input: []byte(`{"` + key + `":"1"}`)}}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("the input key %s, now a column or gone, = %v", key, err)
		}
	}
	if run, err := runOf(dbsqlc.GetRunsRow{Prompt: "asked"}); err != nil || run.Input.Prompt != "asked" {
		t.Errorf("a run with no input = %+v, %v", run.Input, err)
	}
}

const backfilledInput = `{
	"scope": {"agent": {"id": "5b0b7a8e-0a62-4b2d-9d2e-6f2b8d5b9a11", "trigger_id": "3f1c5a42-3e7a-4a52-8d5e-0d8f3f0b3c10"}, "names": ["web"]},
	"context": [{"kind": "dashboard", "id": "7c2d3f6e-9b0a-4f43-bb6c-1a5d2e8f9a01", "name": "Checkout"}],
	"window": {"from": "2026-12-01T10:00:00+00:00", "to": "2026-12-01T11:30:00.123456+00:00"},
	"time_zone": "Asia/Kolkata",
	"as_of": "2026-12-01T10:30:00.5+00:00",
	"panel_id": "latency",
	"anchor": {"annotation_id": "0b8c1d2e-3f40-4a51-8b62-73849a5b6c70"},
	"block_id": "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d",
	"ask_dashboard_id": "66666666-7777-4888-8999-aaaaaaaaaaaa",
	"continue_note": "look at the cache",
	"extra_calls": 3,
	"build_new": true,
	"origin": "mcp",
	"origin_client": "claude-code",
	"prompt": "why is checkout slow",
	"comment_id": "21212121-3434-4565-8787-909090909090",
	"thread_message_id": "31313131-4545-4676-8989-a0a0a0a0a0a0",
	"retry": true
}`

func decodeInput(t *testing.T, raw string) Input {
	t.Helper()
	var in Input
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return in
}

func TestTheInputReadsEveryKeyTheBackfillsWrote(t *testing.T) {
	t.Parallel()
	in := decodeInput(t, backfilledInput)
	stamp := func(s string) time.Time {
		parsed, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	switch {
	case in.Prompt != "why is checkout slow", in.Origin.String != "mcp", in.OriginClient.String != "claude-code",
		in.TimeZone.String != "Asia/Kolkata", in.PanelID.String != "latency", in.ContinueNote.String != "look at the cache",
		in.ExtraCalls != 3, !in.BuildNew, !in.Retry,
		in.CommentID.String() != "21212121-3434-4565-8787-909090909090", in.ThreadMessageID.String() != "31313131-4545-4676-8989-a0a0a0a0a0a0":
		t.Errorf("scalars = %+v", in)
	case !in.ContextFrom.Time.Equal(stamp("2026-12-01T10:00:00Z")) || !in.ContextTo.Time.Equal(stamp("2026-12-01T11:30:00.123456Z")) || !in.AsOf.Time.Equal(stamp("2026-12-01T10:30:00.5Z")):
		t.Errorf("times = %v %v %v", in.ContextFrom, in.ContextTo, in.AsOf)
	case in.BlockID.String() != "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d" || in.AskDashboardID.String() != "66666666-7777-4888-8999-aaaaaaaaaaaa":
		t.Errorf("ids = %v %v", in.BlockID, in.AskDashboardID)
	case !bytes.Contains(in.Scope, []byte("trigger_id")) || !bytes.Contains(in.Context, []byte("Checkout")) || !bytes.Contains(in.Anchor, []byte("annotation_id")):
		t.Errorf("raw parts = %s %s %s", in.Scope, in.Context, in.Anchor)
	}
	if err := in.Validate(); err != nil {
		t.Errorf("the backfilled shape is refused: %v", err)
	}

	encoded, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	again := decodeInput(t, string(encoded))
	reencoded, err := json.Marshal(again)
	if err != nil || !bytes.Equal(encoded, reencoded) {
		t.Errorf("round trip changed the input:\n%s\n%s", encoded, reencoded)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &keys); err != nil || len(keys) != 18 {
		t.Errorf("an input with every key writes %d keys, %v", len(keys), err)
	}
}

func TestTwoIdKeysWithOneValueAreBothKept(t *testing.T) {
	t.Parallel()
	const id = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	in := decodeInput(t, `{"block_id": "`+id+`", "comment_id": "`+id+`", "ask_dashboard_id": "`+id+`"}`)
	if in.BlockID.String() != id || in.CommentID.String() != id || in.AskDashboardID.String() != id {
		t.Errorf("ids = %v %v %v", in.BlockID, in.CommentID, in.AskDashboardID)
	}
}

func TestTheInputNamesAPickedAgentWithoutAScheduledScope(t *testing.T) {
	t.Parallel()
	const agent = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	in := decodeInput(t, `{"agent_id": "`+agent+`"}`)
	if in.AgentID.String() != agent || in.Scope != nil {
		t.Errorf("a picked agent = %+v", in)
	}
	encoded, err := json.Marshal(in)
	if err != nil || string(encoded) != `{"agent_id":"`+agent+`"}` {
		t.Errorf("a picked agent writes %s, %v", encoded, err)
	}
	var bad Input
	if err := json.Unmarshal([]byte(`{"agent_id": "nope"}`), &bad); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a malformed agent id answers %v", err)
	}
	ctx := WithPickedAgent(t.Context(), in.AgentID)
	if got := requestInput(ctx, "why").AgentID; got != in.AgentID {
		t.Errorf("a request in a picked context carries %v", got)
	}
	if got := requestInput(t.Context(), "why").AgentID; got.Valid {
		t.Errorf("a request with no pick carries %v", got)
	}
}

func TestAnInputWritesOnlyTheKeysItHas(t *testing.T) {
	t.Parallel()
	encoded, err := json.Marshal(Input{})
	if err != nil || string(encoded) != "{}" {
		t.Errorf("an empty input = %s, %v", encoded, err)
	}
	in := decodeInput(t, `{"window": {"from": "2026-12-01T10:00:00+00:00", "to": null}, "extra_calls": 0, "build_new": false}`)
	if !in.ContextFrom.Valid || in.ContextTo.Valid || in.ExtraCalls != 0 || in.BuildNew {
		t.Errorf("an open window = %+v", in)
	}
	encoded, err = json.Marshal(in)
	if err != nil || string(encoded) != `{"window":{"from":"2026-12-01T10:00:00Z","to":null}}` {
		t.Errorf("an open window writes %s, %v", encoded, err)
	}
	if got := decodeInput(t, `{"scope": null, "context": null}`); got.Scope != nil || got.Context != nil {
		t.Errorf("null parts = %s %s", got.Scope, got.Context)
	}
}

func TestTheInputRefusesWhatItDoesNotKnow(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"an unknown key":          `{"colour": "red"}`,
		"a key of the wrong type": `{"extra_calls": "many"}`,
		"a bad id":                `{"block_id": "not-a-uuid"}`,
		"trailing data":           `{} {}`,
		"an array":                `[]`,
	} {
		var in Input
		if err := json.Unmarshal([]byte(raw), &in); err == nil {
			t.Errorf("%s was read as %+v", name, in)
		}
	}
	var in Input
	if err := json.Unmarshal([]byte(`{"colour": 1}`), &in); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("an unknown key answers %v", err)
	}
}

func TestTheInputRefusesWhatIsTooLargeOrMalformed(t *testing.T) {
	t.Parallel()
	refs := strings.TrimSuffix(strings.Repeat(`{"kind":"dashboard"},`, MaxContextRefs+1), ",")
	for name, in := range map[string]Input{
		"a prompt over the limit":       {Prompt: strings.Repeat("a", MaxPromptRunes+1)},
		"a note over the limit":         {ContinueNote: pgtype.Text{String: strings.Repeat("a", MaxPromptRunes+1), Valid: true}},
		"a prompt that is not text":     {Prompt: "a\xffb"},
		"a panel id over the limit":     {PanelID: pgtype.Text{String: strings.Repeat("p", MaxPanelIDRunes+1), Valid: true}},
		"a time zone over the limit":    {TimeZone: pgtype.Text{String: strings.Repeat("z", maxTimeZoneBytes+1), Valid: true}},
		"too many extra calls":          {ExtraCalls: MaxExtraCalls + 1},
		"negative extra calls":          {ExtraCalls: -1},
		"too many context references":   {Context: []byte("[" + refs + "]")},
		"a context that is not a list":  {Context: []byte(`{}`)},
		"a scope that is not an object": {Scope: []byte(`[]`)},
		"an anchor that is not JSON":    {Anchor: []byte(`{`)},
		"a window that ends first": {
			ContextFrom: pgtype.Timestamptz{Time: time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), Valid: true},
			ContextTo:   pgtype.Timestamptz{Time: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Valid: true},
		},
		"a value over the size cap": {Scope: []byte(`{"names":"` + strings.Repeat("n", MaxInputBytes) + `"}`)},
	} {
		if err := in.Validate(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: Validate = %v", name, err)
		}
		if _, err := in.Encode(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: Encode = %v", name, err)
		}
	}
	full := Input{Prompt: strings.Repeat("a", MaxPromptRunes), ExtraCalls: MaxExtraCalls, Context: []byte("[" + strings.TrimSuffix(strings.Repeat(`{"kind":"dashboard"},`, MaxContextRefs), ",") + "]")}
	if _, err := full.Encode(); err != nil {
		t.Errorf("an input at every limit is refused: %v", err)
	}
}

func recordedSteps(t *testing.T) []Step {
	t.Helper()
	at := time.Date(2026, 12, 1, 10, 0, 5, 123456000, time.UTC)
	return []Step{
		{
			At: at, Attempt: 1, Phase: "query", Tool: "query_metrics", Source: "mcp", Status: "ok", Message: "read the latency panel", Code: "refused",
			DurationMS: 42,
			Budget:     &StepBudget{From: 1, To: 2, Ceiling: 9, Hypotheses: []string{"cache", "db"}},
			Query:      &StepQuery{DatasourceUID: "prom", DatasourceName: "Prometheus", Text: "up", Rows: 3},
			StepCall:   StepCall{Input: `{"query":"up"}`, Output: `{"series":3}`, OutputTruncated: true},
		},
		{At: at.Add(time.Second), Attempt: 1, Phase: "save", Tool: "", Status: "error", Message: "no observation"},
		{At: at.Add(2 * time.Second), Attempt: 2, Phase: "discover", Tool: "report_run", Status: "ok"},
	}
}

func eventsOf(t *testing.T, steps []Step) []Event {
	t.Helper()
	events := make([]Event, len(steps))
	for i, st := range steps {
		columns, err := stepEventOf(st)
		if err != nil {
			t.Fatal(err)
		}
		events[i] = Event{Kind: stepEvent, Tool: columns.tool.String, Status: columns.status.String, Data: columns.data, At: st.At}
	}
	return events
}

func TestAStepEventLiftsTheToolAndStatusAndLeavesTheTimeToTheEvent(t *testing.T) {
	t.Parallel()
	steps := recordedSteps(t)
	for i, st := range steps {
		columns, err := stepEventOf(st)
		if err != nil {
			t.Fatal(err)
		}
		if columns.tool.String != st.Tool || columns.tool.Valid != (st.Tool != "") || columns.status.String != st.Status {
			t.Errorf("step %d columns = %+v", i, columns)
		}
		var data map[string]json.RawMessage
		if err := json.Unmarshal(columns.data, &data); err != nil {
			t.Fatal(err)
		}
		for _, lifted := range []string{"tool", "status", "at"} {
			if _, ok := data[lifted]; ok {
				t.Errorf("step %d keeps %s in its data", i, lifted)
			}
		}
		if _, ok := data["phase"]; !ok {
			t.Errorf("step %d lost its phase: %s", i, columns.data)
		}
	}
}

func TestTheStepsOfARunAreTheStepsItRecorded(t *testing.T) {
	t.Parallel()
	steps := recordedSteps(t)
	events := append([]Event{{Kind: "state", Data: []byte(`{"state":"running"}`)}}, eventsOf(t, steps)...)
	got, err := stepsOf(events, true)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.Marshal(got)
	if err != nil || !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("steps differ:\n%s\n%s", gotJSON, wantJSON)
	}
}

func TestEveryStepReadButTheRunReadLeavesOutTheCalls(t *testing.T) {
	t.Parallel()
	steps := recordedSteps(t)
	got, err := StepsOf(eventsOf(t, steps))
	if err != nil {
		t.Fatal(err)
	}
	for i := range steps {
		steps[i].StepCall = StepCall{}
	}
	wantJSON, _ := json.Marshal(steps)
	gotJSON, _ := json.Marshal(got)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Errorf("steps differ:\n%s\n%s", gotJSON, wantJSON)
	}
	if bytes.Contains(gotJSON, []byte(`"input`)) || bytes.Contains(gotJSON, []byte(`"output`)) {
		t.Errorf("steps carry a call: %s", gotJSON)
	}
}

func TestARunWithNoStepsHasNoneAndABadStepIsAnError(t *testing.T) {
	t.Parallel()
	steps, err := StepsOf(nil)
	if err != nil || steps == nil || len(steps) != 0 {
		t.Errorf("no events read as %#v, %v", steps, err)
	}
	for _, raw := range []string{"{", `[]`, `{"attempt": "one"}`, `{"duration_ms": "long"}`} {
		if _, err := StepsOf([]Event{{Kind: stepEvent, Data: []byte(raw)}}); err == nil {
			t.Errorf("step data %s was read", raw)
		}
	}
}

func TestStepsKeepTheLatestOfEachAttempt(t *testing.T) {
	t.Parallel()
	var steps []Step
	for attempt := 1; attempt <= 2; attempt++ {
		for i := range 5 {
			steps = append(steps, Step{Attempt: attempt, Message: fmt.Sprint(attempt, "-", i)})
		}
	}
	got := latestStepsOfEachAttempt(steps, 3)
	var messages []string
	for _, st := range got {
		messages = append(messages, st.Message)
	}
	if want := []string{"1-2", "1-3", "1-4", "2-2", "2-3", "2-4"}; !reflect.DeepEqual(messages, want) {
		t.Errorf("kept %v, want %v", messages, want)
	}
	if got := latestStepsOfEachAttempt(steps, MaxSteps); len(got) != len(steps) {
		t.Errorf("under the limit kept %d of %d", len(got), len(steps))
	}
}
