package revisions

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func TestAStepCallIsCompactJSONInTheToolsOrderWithSecretMembersMasked(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, in, want string
	}{
		{"compact in order", "{\n  \"zone\": \"a<b>&c\",\n  \"limit\": 20, \"ok\": true, \"none\": null, \"n\": 1.50}", `{"zone":"a<b>&c","limit":20,"ok":true,"none":null,"n":1.50}`},
		{"secret keys at any depth", `{"headers":{"Authorization":"Bearer abc","X-Trace":"1"},"items":[{"api_key":"k1","name":"x"}],"password":{"nested":"p"},"Cookie":"c","group_key":"g","keyword":"slow"}`,
			`{"headers":{"Authorization":"***","X-Trace":"1"},"items":[{"api_key":"***","name":"x"}],"password":"***","Cookie":"***","group_key":"g","keyword":"slow"}`},
		{"token counts are not tokens", `{"usage":{"input_tokens":12,"output_tokens":3,"max_tokens":100},"key":"k","accessToken":"t"}`, `{"usage":{"input_tokens":12,"output_tokens":3,"max_tokens":100},"key":"k","accessToken":"***"}`},
		{"a secret inside a string value", `{"lines":["{\"password\":\"hunter2\"}"]}`, `{"lines":["{\"password\":\"***\"}"]}`},
		{"a quoted secret inside a string value", `{"q":"run --password=\"hunter2\" now"}`, `{"q":"run --password=\"***\" now"}`},
		{"a name and value pair", `{"headers":[{"name":"Authorization","value":"Bearer abc"},{"name":"Accept","value":"json"},{"value":"v2","key":"X-Api-Key"}]}`,
			`{"headers":[{"name":"Authorization","value":"***"},{"name":"Accept","value":"json"},{"value":"***","key":"X-Api-Key"}]}`},
		{"a name and value pair holding an object", `{"name":"session_token","value":{"id":"s"}}`, `{"name":"session_token","value":"***"}`},
		{"secrets inside text", `{"query":"select * from url('https://bob:hunter2@db.example/x')"}`, `{"query":"select * from url('https://***@db.example/x')"}`},
		{"not json", `plain password=hunter2 text`, `plain password=*** text`},
		{"trailing data", `{"a":1} {"b":2}`, `{"a":1} {"b":2}`},
		{"nothing", ``, ``},
		{"a top level array", `[1,"two",[]]`, `[1,"two",[]]`},
	} {
		got, truncated := StepCallText([]byte(c.in))
		if got != c.want || truncated {
			t.Errorf("%s: got %s, %v\nwant %s", c.name, got, truncated, c.want)
		}
	}
}

func TestAStepCallMasksAPairWhoseNameFallsAfterTheCut(t *testing.T) {
	t.Parallel()
	in := `{"value":"hunter2","pad":"` + strings.Repeat("a", 3*MaxStepCallBytes) + `","name":"password"}`
	got, _ := StepCallText([]byte(in))
	if strings.Contains(got, "hunter2") {
		t.Errorf("the cut kept a secret: %.60s", got)
	}
	in = `{"items":[{"name":"password","value":"hunter2"},` + strings.Repeat(`{"pad":"aaaaaaaaaaaaaaaaaaaa"},`, 200) + `{"value":"hunter3","pad":"` + strings.Repeat("a", 3*MaxStepCallBytes) + `"}]}`
	if got, _ := StepCallText([]byte(in)); strings.Contains(got, "hunter") {
		t.Errorf("the cut kept a secret: %.80s", got)
	}
}

func TestAMemberNameReadsAsASecretByItsWords(t *testing.T) {
	t.Parallel()
	for _, name := range []string{
		"password", "Password", "db_password", "passwd", "secret", "client-secret", "token", "access_token", "accessToken", "refresh.token", "TOKEN",
		"apikey", "api_key", "apiKey", "APIKey", "X-Api-Key", "private_key", "privateKey", "access_key", "secret_key", "secret_access_key", "AWS_SECRET_ACCESS_KEY", "signing_key",
		"authorization", "Authorization", "auth", "auth_header", "cookie", "Set-Cookie", "credential", "credentials", "bearer", "session", "session_id",
	} {
		if !secretMember(name) {
			t.Errorf("%q is read as plain", name)
		}
	}
	for _, name := range []string{
		"input_tokens", "output_tokens", "max_tokens", "total_tokens", "tokens", "inputTokens", "key", "Key", "group_key", "partition_key", "keyword", "keys", "monkey", "author", "authority",
		"name", "value", "query", "passed", "secretary", "sessions", "cache_key", "sort_key", "",
	} {
		if secretMember(name) {
			t.Errorf("%q is read as a secret", name)
		}
	}
}

func TestAStepCallIsCutAt4KBOnARuneBoundaryAndSaysSo(t *testing.T) {
	t.Parallel()
	exact := `"` + strings.Repeat("a", MaxStepCallBytes-2) + `"`
	if got, truncated := StepCallText([]byte(exact)); got != exact || truncated {
		t.Errorf("a call of exactly 4 KB was cut: %d bytes, %v", len(got), truncated)
	}
	for _, in := range []string{
		`{"text":"` + strings.Repeat("é", 3*MaxStepCallBytes) + `"}`,
		`{"rows":[` + strings.Repeat(`{"v":"日本"},`, 2000) + `{"v":"end"}]}`,
		strings.Repeat("€", 10*MaxStepCallBytes),
	} {
		got, truncated := StepCallText([]byte(in))
		if !truncated || len(got) > MaxStepCallBytes || len(got) < MaxStepCallBytes-3 || !utf8.ValidString(got) {
			t.Errorf("a long call reads as %d bytes, truncated %v, valid %v", len(got), truncated, utf8.ValidString(got))
		}
	}
}

func TestAStepCallMasksASecretThatSitsAcrossTheCut(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("a", MaxStepCallBytes-16)
	in, _ := json.Marshal(map[string]string{"q": prefix + " password=hunter2hunter2hunter2hunter2"})
	got, truncated := StepCallText(in)
	if !truncated || strings.Contains(got, "hunter") {
		t.Errorf("the cut kept a secret: %q", got[len(prefix):])
	}
}

func TestANewStepCallKeepsNoOutputWhenTheCallReturnedNone(t *testing.T) {
	t.Parallel()
	call := NewStepCall([]byte(`{"token":"t","q":"up"}`), nil)
	if call != (StepCall{Input: `{"token":"***","q":"up"}`}) {
		t.Errorf("call = %+v", call)
	}
	call = NewStepCall(nil, []byte(`{"code":"invalid_request"}`))
	if call != (StepCall{Output: `{"code":"invalid_request"}`}) {
		t.Errorf("call = %+v", call)
	}
}

func TestAMaskedInputIsKeptAsItIsUpToTheStepLimit(t *testing.T) {
	t.Parallel()
	short := `{"arguments":{"token":"[secret]"}}`
	if got := MaskedStepCall([]byte(short)); got != (StepCall{Input: short}) {
		t.Errorf("a short input = %+v", got)
	}
	if got := MaskedStepCall([]byte(strings.Repeat("é", MaxStepCallBytes))); len(got.Input) != MaxStepCallBytes || !got.InputTruncated {
		t.Errorf("a long input keeps %d bytes, truncated %v", len(got.Input), got.InputTruncated)
	}
	if got := MaskedStepCall(nil); got != (StepCall{}) {
		t.Errorf("no input = %+v", got)
	}
}

func TestOnlyTheRunReadShowsAStepsCallAndOnlyToItsRequesterAndAdmins(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	ada, vic, root := w.user("Ada", auth.RoleCommenter), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	shared := w.dashboard("Checkout", pgtype.UUID{})
	id := w.start(ada, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": shared.String()})["id"].(string)
	held := w.claim(builtin)
	call := NewStepCall([]byte(`{"query":"up","api_key":"k"}`), []byte(`{"series":3}`))
	NewSteps(w.d.DB, w.svc.logger).RecordStep(t.Context(), held.Request, Step{At: time.Now(), Phase: "query", Tool: "query_range", Status: "ok", Message: "Read up", StepCall: call})
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, mustUUID(t, id))

	firstStep := func(view map[string]any) map[string]any {
		t.Helper()
		steps := view["steps"].([]any)
		if len(steps) != 1 {
			t.Fatalf("steps = %v", steps)
		}
		return steps[0].(map[string]any)
	}
	for _, p := range []auth.Principal{ada, root} {
		if s := firstStep(w.get(p, id)); s["input"] != `{"query":"up","api_key":"***"}` || s["output"] != `{"series":3}` {
			t.Errorf("%s reads the step as %v", p.Name, s)
		}
	}
	redacted := w.get(vic, id)
	if s := firstStep(redacted); redacted["redacted"] != true || s["input"] != nil || s["output"] != nil {
		t.Errorf("a redacted reader reads the step as %v", s)
	}
	w.d.Exec(t, `UPDATE conversations SET visibility = 'shared' WHERE id = (SELECT conversation_id FROM runs WHERE id = $1)`, mustUUID(t, id))
	full := w.get(vic, id)
	if s := firstStep(full); full["redacted"] != false || s["message"] != "Read up" || s["input"] != nil || s["output"] != nil {
		t.Errorf("another reader of the whole run reads the step as %v", s)
	}
	desk := NewRunDesk(w.svc, w.opts)
	for _, maxSteps := range []int{0, 20} {
		raw, err := desk.Run(t.Context(), mustUUID(t, id), ada, maxSteps)
		if err != nil || !strings.Contains(string(raw), `"Read up"`) || strings.Contains(string(raw), `"input"`) || strings.Contains(string(raw), `"output"`) {
			t.Errorf("the MCP read of the run = %s, %v", raw, err)
		}
	}
	if summary, found, err := w.svc.shownAnswer(t.Context(), mustUUID(t, id), ada); err != nil || !found || fmt.Sprint(summary.Tools) != "[{query_range }]" {
		t.Errorf("summary = %+v, %v, %v", summary, found, err)
	}
}

func TestTheRunReadCarriesStepCallsOnlyOnceTheRunHasEnded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	ada := w.user("Ada", auth.RoleCommenter)
	shared := w.dashboard("Checkout", pgtype.UUID{})
	id := w.start(ada, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": shared.String()})["id"].(string)
	held := w.claim(builtin)
	NewSteps(w.d.DB, w.svc.logger).RecordStep(t.Context(), held.Request, Step{At: time.Now(), Phase: "query", Tool: "query_range", Status: "ok", Message: "Read up", StepCall: NewStepCall([]byte(`{"query":"up"}`), []byte(`{"series":3}`))})
	for _, c := range []struct {
		state string
		shown bool
	}{
		{"running", false}, {"canceling", false}, {"input_required", false}, {"queued", false},
		{"succeeded", true}, {"failed", true}, {"canceled", true},
	} {
		w.d.Exec(t, `UPDATE runs SET state = $2, cancel_requested_at = now() WHERE id = $1`, mustUUID(t, id), c.state)
		steps := w.get(ada, id)["steps"].([]any)
		if len(steps) != 1 {
			t.Fatalf("%s: steps = %v", c.state, steps)
		}
		s := steps[0].(map[string]any)
		if shown := s["input"] != nil && s["output"] != nil; shown != c.shown || s["message"] != "Read up" || (!c.shown && (s["input"] != nil || s["output"] != nil)) {
			t.Errorf("a %s run reads its step as %v", c.state, s)
		}
	}
}

func TestARedactedRunKeepsNoStepCall(t *testing.T) {
	t.Parallel()
	out := agentRequestJSON{Steps: []Step{{Message: "Read up", StepCall: NewStepCall([]byte(`{"q":"up"}`), []byte(`{}`))}}}
	out.redact()
	if out.Steps[0].StepCall != (StepCall{}) || out.Steps[0].Message != "" {
		t.Errorf("redacted step = %+v", out.Steps[0])
	}
}

func TestOnlyTheRunReadAsksForTheStepCalls(t *testing.T) {
	t.Parallel()
	callers := map[string][]string{}
	repo := os.DirFS("../..")
	for _, root := range []string{"internal", "cmd"} {
		err := fs.WalkDir(repo, root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := fs.ReadFile(repo, path)
			if err != nil {
				return err
			}
			for _, use := range []string{".StepsWithCalls", "stepsWithCallsOf(events)", "read = stepsWithCallsOf", "renderRead(", "stepsOf(events, true)", ".Events(ctx"} {
				if strings.Contains(string(src), use) {
					callers[use] = append(callers[use], path)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	want := map[string][]string{
		".StepsWithCalls":          {"internal/runsession/repeats.go"},
		"stepsWithCallsOf(events)": {"internal/revisions/run.go"},
		"read = stepsWithCallsOf":  {"internal/revisions/runview.go"},
		"renderRead(":              {"internal/revisions/observebase_http.go", "internal/revisions/runview.go"},
		"stepsOf(events, true)":    {"internal/revisions/run.go"},
		".Events(ctx":              {"internal/revisions/run.go"},
	}
	if fmt.Sprint(callers) != fmt.Sprint(want) {
		t.Errorf("step call readers = %v\nwant %v", callers, want)
	}
}
