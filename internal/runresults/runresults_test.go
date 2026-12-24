package runresults_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/runresults"
)

func body(signal, language string, snapshot string) runresults.Body {
	return runresults.Body{
		Signal: signal, DatasourceUID: "loki", Language: language, Query: `{app="shop"} |= "timeout"`,
		From: "now-1h", To: "now", Summary: "1,512 lines · 3 patterns", Snapshot: json.RawMessage(snapshot),
	}
}

func repeat(item string, n int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
}

func refusal(t *testing.T, err error, want string) {
	t.Helper()
	var invalid *runresults.Invalid
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Message, want) {
		t.Fatalf("err = %v, want an invalid body naming %q", err, want)
	}
}

func TestAnEmptySnapshotOfEachSignalIsKept(t *testing.T) {
	for _, tc := range []struct{ signal, language, snapshot, want string }{
		{runresults.Logs, "logql", `{}`, `{"histogram":[],"patterns":[],"lines":[]}`},
		{runresults.Traces, "traceql", `{}`, `{"traces":[]}`},
		{runresults.Metrics, "promql", `{}`, `{"series":[]}`},
	} {
		got, err := runresults.Check(body(tc.signal, tc.language, tc.snapshot))
		if err != nil {
			t.Fatalf("%s: %v", tc.signal, err)
		}
		if string(got.Snapshot) != tc.want {
			t.Errorf("%s snapshot = %s, want %s", tc.signal, got.Snapshot, tc.want)
		}
	}
}

func TestACardKeepsOnlyWhatItsSignalDraws(t *testing.T) {
	snapshot := `{"histogram":[{"at":"2026-12-12T10:00:00Z","count":4}],"patterns":[{"pattern":"timeout <n>","count":9,"new":true}],"lines":[{"at":"2026-12-12T10:00:01Z","text":"upstream timeout"}]}`
	got, err := runresults.Check(body(runresults.Logs, "logql", snapshot))
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Snapshot) != snapshot {
		t.Errorf("snapshot = %s, want it unchanged", got.Snapshot)
	}
	encoded, err := runresults.Encode(got)
	if err != nil || !strings.Contains(string(encoded), `"datasource_uid":"loki"`) {
		t.Errorf("encoded = %s, %v", encoded, err)
	}
	_, err = runresults.Check(body(runresults.Logs, "logql", `{"rows":[]}`))
	refusal(t, err, "snapshot")
	_, err = runresults.Check(body(runresults.Logs, "logql", `{} {}`))
	refusal(t, err, "more than one")
	_, err = runresults.Check(body(runresults.Logs, "logql", `  `))
	refusal(t, err, "snapshot is required")
}

func TestTheLogSnapshotCaps(t *testing.T) {
	bucket := `{"at":"2026-12-12T10:00:00Z","count":1}`
	pattern := `{"pattern":"p","count":1,"new":false}`
	line := `{"at":"2026-12-12T10:00:00Z","text":"x"}`
	for _, tc := range []struct{ name, snapshot, want string }{
		{"buckets", `{"histogram":` + repeat(bucket, runresults.MaxLogBuckets+1) + `}`, "histogram"},
		{"patterns", `{"patterns":` + repeat(pattern, runresults.MaxLogPatterns+1) + `}`, "patterns"},
		{"lines", `{"lines":` + repeat(line, runresults.MaxLogLines+1) + `}`, "lines"},
		{"bucket time", `{"histogram":[{"at":"yesterday","count":1}]}`, "RFC 3339"},
		{"line time", `{"lines":[{"at":"","text":"x"}]}`, "RFC 3339"},
		{"negative bucket", `{"histogram":[{"at":"2026-12-12T10:00:00Z","count":-1}]}`, "not negative"},
		{"negative pattern", `{"patterns":[{"pattern":"p","count":-1,"new":false}]}`, "not negative"},
		{"empty pattern", `{"patterns":[{"pattern":"","count":1,"new":false}]}`, "pattern is required"},
		{"long line", `{"lines":[{"at":"2026-12-12T10:00:00Z","text":"` + strings.Repeat("x", 501) + `"}]}`, "text is at most"},
	} {
		_, err := runresults.Check(body(runresults.Logs, "logql", tc.snapshot))
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		refusal(t, err, tc.want)
	}
	atCaps := `{"histogram":` + repeat(bucket, runresults.MaxLogBuckets) + `,"patterns":` + repeat(pattern, runresults.MaxLogPatterns) + `,"lines":` + repeat(line, runresults.MaxLogLines) + `}`
	if _, err := runresults.Check(body(runresults.Logs, "logql", atCaps)); err != nil {
		t.Errorf("a snapshot at its caps: %v", err)
	}
}

func TestTheTraceSnapshotCaps(t *testing.T) {
	trace := `{"id":"abc","root_span":"GET /cart","duration_ms":12.5,"spans":4,"error":false}`
	if _, err := runresults.Check(body(runresults.Traces, "traceql", `{"traces":`+repeat(trace, runresults.MaxTraces)+`}`)); err != nil {
		t.Errorf("a snapshot at its cap: %v", err)
	}
	for _, tc := range []struct{ name, snapshot, want string }{
		{"count", `{"traces":` + repeat(trace, runresults.MaxTraces+1) + `}`, "at most 10 traces"},
		{"id", `{"traces":[{"id":"","root_span":"a","duration_ms":1,"spans":1,"error":false}]}`, "id is required"},
		{"root", `{"traces":[{"id":"a","root_span":"` + strings.Repeat("x", 501) + `","duration_ms":1,"spans":1,"error":false}]}`, "root_span"},
		{"duration", `{"traces":[{"id":"a","root_span":"a","duration_ms":-1,"spans":1,"error":false}]}`, "not negative"},
		{"spans", `{"traces":[{"id":"a","root_span":"a","duration_ms":1,"spans":-1,"error":false}]}`, "not negative"},
	} {
		_, err := runresults.Check(body(runresults.Traces, "traceql", tc.snapshot))
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		refusal(t, err, tc.want)
	}
}

func TestTheMetricSnapshotCaps(t *testing.T) {
	series := func(points int) string {
		return `{"name":"up","points":` + repeat(`[1,2]`, points) + `}`
	}
	if _, err := runresults.Check(body(runresults.Metrics, "promql", `{"series":`+repeat(series(runresults.MaxPoints), runresults.MaxSeries)+`}`)); err != nil {
		t.Errorf("a snapshot at its caps: %v", err)
	}
	labels := make([]string, 0, 17)
	for i := range 17 {
		labels = append(labels, fmt.Sprintf(`"l%d":"v"`, i))
	}
	for _, tc := range []struct{ name, snapshot, want string }{
		{"series", `{"series":` + repeat(series(1), runresults.MaxSeries+1) + `}`, "at most 4 series"},
		{"points", `{"series":[` + series(runresults.MaxPoints+1) + `]}`, "points are at most 120"},
		{"labels", `{"series":[{"name":"up","labels":{` + strings.Join(labels, ",") + `},"points":[]}]}`, "labels are at most"},
		{"name", `{"series":[{"name":"` + strings.Repeat("x", 501) + `","points":[]}]}`, "name is at most"},
		{"no name", `{"series":[{"name":"","points":[]}]}`, "name is required"},
		{"long label", `{"series":[{"name":"up","labels":{"a":"` + strings.Repeat("v", 129) + `"},"points":[]}]}`, "label names and values"},
		{"empty label name", `{"series":[{"name":"up","labels":{"":"v"},"points":[]}]}`, "label names and values"},
		{"a point of three", `{"series":[{"name":"up","points":[[1,2,3]]}]}`, "[time, value]"},
		{"a point of one", `{"series":[{"name":"up","points":[[1]]}]}`, "[time, value]"},
	} {
		_, err := runresults.Check(body(runresults.Metrics, "promql", tc.snapshot))
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		refusal(t, err, tc.want)
	}
}

func TestACardOver64KBIsRefused(t *testing.T) {
	huge := `{"lines":[{"at":"2026-12-12T10:00:00Z","text":"` + strings.Repeat("x", runresults.MaxBytes) + `"}]}`
	_, err := runresults.Check(body(runresults.Logs, "logql", huge))
	if !errors.Is(err, runresults.ErrTooLarge) {
		t.Errorf("a snapshot over 64 KB: %v", err)
	}

	line := `{"at":"2026-12-12T10:00:00Z","text":"` + strings.Repeat("x", 500) + `"}`
	in := body(runresults.Logs, "logql", `{"lines":`+repeat(line, runresults.MaxLogLines)+`}`)
	in.Query = strings.Repeat("q", 4000)
	if _, err := runresults.Check(in); err != nil {
		t.Errorf("a card within 64 KB: %v", err)
	}

	wide := `{"at":"2026-12-12T10:00:00Z","text":"` + strings.Repeat("\U0001F600", 500) + `"}`
	pattern := `{"pattern":"` + strings.Repeat("\U0001F600", 500) + `","count":1,"new":true}`
	in = body(runresults.Logs, "logql", `{"patterns":`+repeat(pattern, runresults.MaxLogPatterns)+`,"lines":`+repeat(wide, runresults.MaxLogLines)+`}`)
	in.Query = strings.Repeat("\U0001F600", 4000)
	if _, err := runresults.Check(in); !errors.Is(err, runresults.ErrTooLarge) {
		t.Errorf("a card of wide characters over 64 KB: %v", err)
	}
}

func TestTheEnvelopeIsChecked(t *testing.T) {
	good := body(runresults.Logs, "logql", `{}`)
	for _, tc := range []struct {
		name   string
		change func(*runresults.Body)
		want   string
	}{
		{"signal", func(b *runresults.Body) { b.Signal = "events" }, "signal must be one of"},
		{"language of another signal", func(b *runresults.Body) { b.Language = "promql" }, "not a logs language"},
		{"no datasource", func(b *runresults.Body) { b.DatasourceUID = "" }, "datasource is required"},
		{"no query", func(b *runresults.Body) { b.Query = "" }, "query is required"},
		{"long query", func(b *runresults.Body) { b.Query = strings.Repeat("q", 4001) }, "query is at most"},
		{"no from", func(b *runresults.Body) { b.From = "" }, "from is required"},
		{"no to", func(b *runresults.Body) { b.To = "" }, "to is required"},
		{"long summary", func(b *runresults.Body) { b.Summary = strings.Repeat("s", 201) }, "summary is at most"},
		{"no summary", func(b *runresults.Body) { b.Summary = "" }, "summary is required"},
		{"long language", func(b *runresults.Body) { b.Language = strings.Repeat("l", 100) }, "not a logs language"},
	} {
		in := good
		tc.change(&in)
		_, err := runresults.Check(in)
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		refusal(t, err, tc.want)
	}
}

func TestEverySignalHasItsLanguages(t *testing.T) {
	if got := runresults.Signals(); !slices.Equal(got, []string{"logs", "traces", "metrics"}) {
		t.Errorf("signals = %v", got)
	}
	for signal, want := range map[string][]string{
		"logs":    {"logql", "lucene", "kql", "sql"},
		"traces":  {"traceql", "tags", "sql"},
		"metrics": {"promql", "sql"},
	} {
		if got := runresults.Languages(signal); !slices.Equal(got, want) {
			t.Errorf("%s languages = %v, want %v", signal, got, want)
		}
	}
	if (&runresults.Invalid{Message: "x"}).Error() != "x" {
		t.Error("Invalid does not read as its message")
	}
}

func TestEachDatasourceTypeReadsItsOwnLanguages(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		signal, kind string
		want         []string
	}{
		{runresults.Logs, "loki", []string{"logql"}},
		{runresults.Traces, "tempo", []string{"traceql"}},
		{runresults.Traces, "jaeger", []string{"tags"}},
		{runresults.Metrics, "prometheus", []string{"promql"}},
		{runresults.Logs, "elasticsearch", []string{"lucene", "kql", "sql"}},
		{runresults.Metrics, "loki", nil},
	} {
		if got := runresults.LanguagesFor(c.signal, c.kind); !slices.Equal(got, c.want) {
			t.Errorf("%s on %s reads %v, want %v", c.signal, c.kind, got, c.want)
		}
	}
	if got := runresults.LanguagesOfType("clickhouse"); !slices.Equal(got, []string{"sql"}) {
		t.Errorf("clickhouse reads %v", got)
	}
	if got := runresults.LanguagesOfType("elasticsearch"); !slices.Equal(got, []string{"lucene", "kql", "sql"}) {
		t.Errorf("elasticsearch reads %v", got)
	}
	if got := runresults.LanguagesOfType("mysql"); len(got) != 0 {
		t.Errorf("an unknown type reads %v", got)
	}
}
