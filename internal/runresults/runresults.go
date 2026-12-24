package runresults

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
)

const (
	Kind = "result"

	MaxBytes = 64 << 10

	MaxLogBuckets  = 60
	MaxLogPatterns = 5
	MaxLogLines    = 20
	MaxTraces      = 10
	MaxSeries      = 4
	MaxPoints      = 120

	MaxCitedPerRun  = 2
	MaxSearchPerRun = 8

	maxQueryRunes   = 4000
	maxSummaryRunes = 200
	maxFieldRunes   = 128
	maxTextRunes    = 500
	maxLabels       = 16
	maxLabelRunes   = 128

	Logs    = "logs"
	Traces  = "traces"
	Metrics = "metrics"
)

var ErrTooLarge = errors.New("a result card is at most 64 KB")

type Invalid struct{ Message string }

func (e *Invalid) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &Invalid{Message: fmt.Sprintf(format, args...)}
}

var languages = map[string][]string{
	Logs:    {"logql", "lucene", "kql", "sql"},
	Traces:  {"traceql", "tags", "sql"},
	Metrics: {"promql", "sql"},
}

var languagesByType = map[string]map[string][]string{
	Logs: {
		"loki": {"logql"}, "elasticsearch": {"lucene", "kql", "sql"}, "opensearch": {"lucene", "kql", "sql"}, "clickhouse": {"sql"},
	},
	Traces: {
		"tempo": {"traceql"}, "jaeger": {"tags"}, "elasticsearch": {"lucene", "kql", "sql"}, "opensearch": {"lucene", "kql", "sql"}, "clickhouse": {"sql"},
	},
	Metrics: {
		"prometheus": {"promql"}, "clickhouse": {"sql"},
	},
}

func LanguagesFor(signal, datasourceType string) []string {
	return slices.Clone(languagesByType[signal][datasourceType])
}

func LanguagesOfType(datasourceType string) []string {
	var all []string
	for _, signal := range Signals() {
		for _, language := range languagesByType[signal][datasourceType] {
			if !slices.Contains(all, language) {
				all = append(all, language)
			}
		}
	}
	return all
}

func Signals() []string { return []string{Logs, Traces, Metrics} }

func Languages(signal string) []string { return slices.Clone(languages[signal]) }

type Body struct {
	Signal        string          `json:"signal"`
	DatasourceUID string          `json:"datasource_uid"`
	Language      string          `json:"language"`
	Query         string          `json:"query"`
	From          string          `json:"from"`
	To            string          `json:"to"`
	Summary       string          `json:"summary"`
	Snapshot      json.RawMessage `json:"snapshot"`
}

type Bucket struct {
	At    string `json:"at"`
	Count int    `json:"count"`
}

type Pattern struct {
	Pattern string `json:"pattern"`
	Count   int    `json:"count"`
	New     bool   `json:"new"`
}

type Line struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

type LogsSnapshot struct {
	Histogram []Bucket  `json:"histogram"`
	Patterns  []Pattern `json:"patterns"`
	Lines     []Line    `json:"lines"`
}

type TraceRow struct {
	ID         string  `json:"id"`
	RootSpan   string  `json:"root_span"`
	DurationMS float64 `json:"duration_ms"`
	Spans      int     `json:"spans"`
	Error      bool    `json:"error"`
}

type TracesSnapshot struct {
	Traces []TraceRow `json:"traces"`
}

type Point [2]float64

func (p *Point) UnmarshalJSON(raw []byte) error {
	var pair []float64
	if err := json.Unmarshal(raw, &pair); err != nil {
		return err
	}
	if len(pair) != len(p) {
		return fmt.Errorf("a point is [time, value], not %d numbers", len(pair))
	}
	copy(p[:], pair)
	return nil
}

type Series struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
	Points []Point           `json:"points"`
}

type MetricsSnapshot struct {
	Series []Series `json:"series"`
}

func Check(in Body) (Body, error) {
	if len(in.Snapshot) > MaxBytes {
		return Body{}, ErrTooLarge
	}
	allowed, ok := languages[in.Signal]
	switch {
	case !ok:
		return Body{}, invalid("signal must be one of %v", Signals())
	case !slices.Contains(allowed, in.Language):
		return Body{}, invalid("language %q is not a %s language; use one of %v", clip(in.Language), in.Signal, allowed)
	}
	if err := checkText("datasource", in.DatasourceUID, maxFieldRunes); err != nil {
		return Body{}, err
	}
	if err := checkText("query", in.Query, maxQueryRunes); err != nil {
		return Body{}, err
	}
	if err := checkText("from", in.From, maxFieldRunes); err != nil {
		return Body{}, err
	}
	if err := checkText("to", in.To, maxFieldRunes); err != nil {
		return Body{}, err
	}
	if err := checkText("summary", in.Summary, maxSummaryRunes); err != nil {
		return Body{}, err
	}
	snapshot, err := snapshotOf(in.Signal, in.Snapshot)
	if err != nil {
		return Body{}, err
	}
	in.Snapshot = snapshot
	encoded, err := json.Marshal(in)
	if err != nil {
		return Body{}, fmt.Errorf("encode a result card: %w", err)
	}
	if len(encoded) > MaxBytes {
		return Body{}, ErrTooLarge
	}
	return in, nil
}

func Encode(b Body) ([]byte, error) {
	return json.Marshal(b)
}

func clip(s string) string {
	if utf8.RuneCountInString(s) <= 40 {
		return s
	}
	return string([]rune(s)[:40])
}

func checkText(field, value string, limit int) error {
	switch n := utf8.RuneCountInString(value); {
	case n == 0:
		return invalid("%s is required", field)
	case n > limit:
		return invalid("%s is at most %d characters", field, limit)
	}
	return nil
}

func snapshotOf(signal string, raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, invalid("snapshot is required")
	}
	switch signal {
	case Logs:
		return strict(raw, checkLogs)
	case Traces:
		return strict(raw, checkTraces)
	}
	return strict(raw, checkMetrics)
}

func strict[T any](raw json.RawMessage, check func(*T) error) (json.RawMessage, error) {
	var snapshot T
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snapshot); err != nil {
		return nil, invalid("snapshot: %s", err.Error())
	}
	if dec.More() {
		return nil, invalid("snapshot: more than one JSON value")
	}
	if err := check(&snapshot); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(snapshot); err != nil {
		return nil, fmt.Errorf("encode a snapshot: %w", err)
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

func checkLogs(s *LogsSnapshot) error {
	switch {
	case len(s.Histogram) > MaxLogBuckets:
		return invalid("snapshot.histogram is at most %d buckets", MaxLogBuckets)
	case len(s.Patterns) > MaxLogPatterns:
		return invalid("snapshot.patterns is at most %d patterns", MaxLogPatterns)
	case len(s.Lines) > MaxLogLines:
		return invalid("snapshot.lines is at most %d lines", MaxLogLines)
	}
	s.Histogram, s.Patterns, s.Lines = nonNil(s.Histogram), nonNil(s.Patterns), nonNil(s.Lines)
	for _, b := range s.Histogram {
		if err := checkAt("snapshot.histogram at", b.At); err != nil {
			return err
		}
		if b.Count < 0 {
			return invalid("snapshot.histogram counts are not negative")
		}
	}
	for _, p := range s.Patterns {
		if p.Count < 0 {
			return invalid("snapshot.patterns counts are not negative")
		}
		if err := checkText("snapshot.patterns pattern", p.Pattern, maxTextRunes); err != nil {
			return err
		}
	}
	for _, l := range s.Lines {
		if err := checkAt("snapshot.lines at", l.At); err != nil {
			return err
		}
		if utf8.RuneCountInString(l.Text) > maxTextRunes {
			return invalid("snapshot.lines text is at most %d characters", maxTextRunes)
		}
	}
	return nil
}

func checkTraces(s *TracesSnapshot) error {
	if len(s.Traces) > MaxTraces {
		return invalid("snapshot.traces is at most %d traces", MaxTraces)
	}
	s.Traces = nonNil(s.Traces)
	for _, t := range s.Traces {
		if err := checkText("snapshot.traces id", t.ID, maxFieldRunes); err != nil {
			return err
		}
		if utf8.RuneCountInString(t.RootSpan) > maxTextRunes {
			return invalid("snapshot.traces root_span is at most %d characters", maxTextRunes)
		}
		if t.DurationMS < 0 || t.Spans < 0 {
			return invalid("snapshot.traces duration_ms and spans are not negative")
		}
	}
	return nil
}

func checkMetrics(s *MetricsSnapshot) error {
	if len(s.Series) > MaxSeries {
		return invalid("snapshot.series is at most %d series", MaxSeries)
	}
	s.Series = nonNil(s.Series)
	for i := range s.Series {
		series := &s.Series[i]
		if len(series.Points) > MaxPoints {
			return invalid("snapshot.series points are at most %d per series", MaxPoints)
		}
		if len(series.Labels) > maxLabels {
			return invalid("snapshot.series labels are at most %d per series", maxLabels)
		}
		if err := checkText("snapshot.series name", series.Name, maxTextRunes); err != nil {
			return err
		}
		for key, value := range series.Labels {
			if key == "" || utf8.RuneCountInString(key) > maxLabelRunes || utf8.RuneCountInString(value) > maxLabelRunes {
				return invalid("snapshot.series label names and values are 1 to %d characters", maxLabelRunes)
			}
		}
		series.Points = nonNil(series.Points)
	}
	return nil
}

func checkAt(field, value string) error {
	if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
		return invalid("%s must be an RFC 3339 time", field)
	}
	return nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
