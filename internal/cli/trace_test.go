package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestADurationTooLargeForAFloatIsNotAFilter(t *testing.T) {
	t.Parallel()
	if ns, ok := parseDuration(strings.Repeat("9", 400) + "ms"); ok {
		t.Errorf("parseDuration = %d, want no duration", ns)
	}
}

func TestClickHouseTraceConditionsMatchTheSpanName(t *testing.T) {
	t.Parallel()
	got := clickhouseTraceConditions(traceFilters{Span: "GET /"})
	if want := []string{"otel_traces.SpanName = 'GET /'"}; !slices.Equal(got, want) {
		t.Errorf("conditions = %q, want %q", got, want)
	}
}

func TestAnAscendingSortSendsTheColumnAlone(t *testing.T) {
	t.Parallel()
	if got := (traceSort{column: "Spans"}).param(); got != "Spans" {
		t.Errorf("param = %q, want Spans", got)
	}
}

func TestTraceSearchCellsShowAStartThatIsNotANumberAndNoMissingDuration(t *testing.T) {
	t.Parallel()
	var f frame
	if err := json.Unmarshal([]byte(`{"fields":[{"name":"StartTime","type":"string","values":["soon"]},{"name":"Duration","type":"number","values":[]}]}`), &f); err != nil {
		t.Fatal(err)
	}
	if got := startedText(f, 0, 0); got != "soon" {
		t.Errorf("startedText = %q, want soon", got)
	}
	if got := durationText(f, 1, 0); got != "" {
		t.Errorf("durationText = %q, want nothing", got)
	}
}
