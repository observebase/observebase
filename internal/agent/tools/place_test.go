package tools

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

func moveText(moves []spec.PanelPlacement) []string {
	var out []string
	for _, m := range moves {
		row := "-"
		if m.Row != nil {
			row = *m.Row
		}
		out = append(out, m.ID+" "+row+" "+string(m.GridPos))
	}
	return out
}

func TestTheServerPlacesEveryBuildPanel(t *testing.T) {
	t.Parallel()
	const (
		empty    = `{"panels":[]}`
		oneStat  = `{"panels":[{"id":"s1","type":"stat","gridPos":{"x":0,"y":0,"w":6,"h":4}}]}`
		twoRows  = `{"panels":[{"id":"A","type":"row","gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[{"id":"a1","type":"timeseries","gridPos":{"x":0,"y":1,"w":24,"h":8}}]},{"id":"B","type":"row","gridPos":{"x":0,"y":9,"w":24,"h":1},"panels":[{"id":"b1","type":"table","gridPos":{"x":0,"y":10,"w":24,"h":8}}]}]}`
		folded   = `{"panels":[{"id":"top","type":"stat","gridPos":{"x":0,"y":0,"w":6,"h":4}},{"id":"C","type":"row","collapsed":true,"gridPos":{"x":0,"y":4,"w":24,"h":1},"panels":[{"id":"c1","type":"stat","gridPos":{"x":0,"y":5,"w":24,"h":4}}]},{"id":"D","type":"row","gridPos":{"x":0,"y":5,"w":24,"h":1},"panels":[]}]}`
		looseAll = `{"panels":[{"id":"s1","type":"stat","gridPos":{"x":0,"y":0,"w":6,"h":4}},{"id":"t1","type":"timeseries","gridPos":{"x":0,"y":4,"w":24,"h":8}}]}`
	)
	at := func(x, y, w, h int) *spec.GridPos { return &spec.GridPos{X: x, Y: y, W: w, H: h} }
	for _, tc := range []struct {
		name    string
		doc     string
		slots   []slot
		want    map[string]spec.GridPos
		newRows map[string]spec.GridPos
		moves   []string
	}{
		{"the first panel takes its default size at the top", empty, []slot{{ID: "n", Type: spec.Stat}},
			map[string]spec.GridPos{"n": {X: 0, Y: 0, W: 6, H: 4}}, nil, nil},
		{"a second stat joins the open line", oneStat, []slot{{ID: "n", Type: spec.Stat}},
			map[string]spec.GridPos{"n": {X: 6, Y: 0, W: 6, H: 4}}, nil, nil},
		{"a free preferred spot is kept", oneStat, []slot{{ID: "n", Type: spec.Stat, W: 6, H: 4, Prefer: at(12, 0, 0, 0)}},
			map[string]spec.GridPos{"n": {X: 12, Y: 0, W: 6, H: 4}}, nil, nil},
		{"a taken preferred spot falls back to the first free one", oneStat, []slot{{ID: "n", Type: spec.Stat, W: 6, H: 4, Prefer: at(2, 0, 0, 0)}},
			map[string]spec.GridPos{"n": {X: 6, Y: 0, W: 6, H: 4}}, nil, nil},
		{"a preferred spot off the grid is ignored", oneStat, []slot{{ID: "n", Type: spec.Stat, W: 6, H: 4, Prefer: at(20, 0, 0, 0)}},
			map[string]spec.GridPos{"n": {X: 6, Y: 0, W: 6, H: 4}}, nil, nil},
		{"a new row goes below everything", oneStat, []slot{{ID: "n", Row: "R", Type: spec.Table}},
			map[string]spec.GridPos{"n": {X: 0, Y: 5, W: 24, H: 8}}, map[string]spec.GridPos{"R": {X: 0, Y: 4, W: 24, H: 1}}, nil},
		{"a full row pushes the rows below it down", twoRows, []slot{{ID: "n", Row: "A", Type: spec.Timeseries, W: 24, H: 8}},
			map[string]spec.GridPos{"n": {X: 0, Y: 9, W: 24, H: 8}}, nil,
			[]string{`B - {"x":0,"y":17,"w":24,"h":1}`, `b1 - {"x":0,"y":18,"w":24,"h":8}`}},
		{"a panel moved to another row is recorded as a move", twoRows, []slot{{ID: "a1", Row: "B", Type: spec.Timeseries, W: 12, H: 8}},
			map[string]spec.GridPos{"a1": {X: 0, Y: 18, W: 12, H: 8}}, nil,
			[]string{`a1 B {"x":0,"y":18,"w":12,"h":8}`}},
		{"a panel in a collapsed row pushes nothing", folded, []slot{{ID: "n", Row: "C", Type: spec.Stat, W: 24, H: 4}},
			map[string]spec.GridPos{"n": {X: 0, Y: 9, W: 24, H: 4}}, nil, nil},
		{"a panel above the rows pushes the rows and their hidden panels down", folded, []slot{{ID: "n", Type: spec.Table}},
			map[string]spec.GridPos{"n": {X: 0, Y: 4, W: 24, H: 8}}, nil,
			[]string{`C - {"x":0,"y":12,"w":24,"h":1}`, `c1 - {"x":0,"y":13,"w":24,"h":4}`, `D - {"x":0,"y":13,"w":24,"h":1}`}},
		{"a panel that fits no hole goes below the last line", looseAll, []slot{{ID: "n", Type: spec.Timeseries}},
			map[string]spec.GridPos{"n": {X: 0, Y: 12, W: 12, H: 8}}, nil, nil},
		{"a panel fills a hole above a full-width line", looseAll, []slot{{ID: "n", Type: spec.Gauge, W: 6, H: 4}},
			map[string]spec.GridPos{"n": {X: 6, Y: 0, W: 6, H: 4}}, nil, nil},
	} {
		plan := place(dashboardOf(t, tc.doc), tc.slots)
		if fmt.Sprint(plan.Positions) != fmt.Sprint(tc.want) || len(plan.NewRows) != len(tc.newRows) || fmt.Sprint(plan.NewRows) != fmt.Sprint(map[string]spec.GridPos(tc.newRows)) && tc.newRows != nil ||
			!slices.Equal(moveText(plan.Moves), tc.moves) {
			t.Errorf("%s:\n got %v rows %v moves %q\nwant %v rows %v moves %q", tc.name, plan.Positions, plan.NewRows, moveText(plan.Moves), tc.want, tc.newRows, tc.moves)
		}
	}
}

func TestGapsAreHolesWithPanelsBelowThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, doc string
		want      []gap
	}{
		{"a trailing gap is not a hole", `{"panels":[{"id":"s","type":"stat","gridPos":{"x":0,"y":0,"w":6,"h":4}}]}`, nil},
		{"a gap with a panel below is", `{"panels":[{"id":"s","type":"stat","gridPos":{"x":0,"y":0,"w":6,"h":4}},{"id":"t","type":"timeseries","gridPos":{"x":0,"y":4,"w":24,"h":8}}]}`,
			[]gap{{Pos: spec.GridPos{X: 6, Y: 0, W: 18, H: 4}}}},
		{"a gap inside a row names it", `{"panels":[{"id":"R","type":"row","gridPos":{"x":0,"y":0,"w":24,"h":1},"panels":[{"id":"s","type":"stat","gridPos":{"x":6,"y":1,"w":6,"h":4}},{"id":"t","type":"table","gridPos":{"x":0,"y":5,"w":24,"h":4}}]},{"id":"F","type":"row","collapsed":true,"gridPos":{"x":0,"y":9,"w":24,"h":1},"panels":[{"id":"h","type":"stat","gridPos":{"x":0,"y":10,"w":6,"h":4}}]}]}`,
			[]gap{{Row: "R", Pos: spec.GridPos{X: 0, Y: 1, W: 6, H: 4}}, {Row: "R", Pos: spec.GridPos{X: 12, Y: 1, W: 12, H: 4}}}},
		{"an empty dashboard has none", `{"panels":[]}`, nil},
	} {
		if got := gaps(dashboardOf(t, tc.doc)); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestAnEmptyReadNamesTheClosestRealNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		typ   spec.DatasourceType
		query string
		want  []string
	}{
		{spec.Prometheus, `sum(rate(http_requests_total{job="api"}[5m])) / sum(rate(http_requests_total{job="api"}[5m])) + up`, []string{`http_requests_total{job="api"}`, "up"}},
		{spec.Prometheus, `{__name__="up",env!="dev"}`, []string{`{__name__="up",env!="dev"}`}},
		{spec.Prometheus, `sum(`, nil},
		{spec.Loki, "{app=\"cart\"} |= \"{not a selector}\" | json\n{app=`x`} or {bad", []string{`{app="cart"}`, "{app=`x`}"}},
		{spec.Loki, `{app="cart} unterminated`, nil},
		{spec.ClickHouse, `SELECT 1`, nil},
	} {
		var got []string
		for _, s := range emptySelectors(tc.typ, tc.query) {
			got = append(got, s.text)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %q: %q, want %q", tc.typ, tc.query, got, tc.want)
		}
	}
	sels := emptySelectors(spec.Prometheus, `{__name__="up",env!="dev"}`)
	if sels[0].metric != "up" || len(sels[0].matchers) != 1 {
		t.Errorf("selector = %+v", sels[0])
	}
	candidates := []string{"service_name", "checkout", "checkout_service", "http_server_duration", "HTTP.Server.Duration", "chekout", "zzz", "svc"}
	for target, want := range map[string][]string{
		"http_server_duration": {"HTTP.Server.Duration"},
		"checkout":             {"checkout_service", "chekout"},
		"service":              {"service_name", "checkout_service"},
		"server_duration_ms":   {"HTTP.Server.Duration", "http_server_duration"},
		"qqqq":                 {},
	} {
		if got := closest(target, candidates, 2); !slices.Equal(got, want) {
			t.Errorf("closest(%s) = %q, want %q", target, got, want)
		}
	}
	if editDistance("kitten", "sitting") != 3 || editDistance("", "abc") != 3 {
		t.Error("editDistance")
	}
	if quotedList([]string{"a", `b"c`}) != `"a", "b\"c"` || !slices.Equal(firstNames([]string{"a", "b", "c"}, 2), []string{"a", "b"}) {
		t.Error("quotedList or firstNames")
	}
	start := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		rng      datasource.TimeRange
		now      time.Time
		from, to time.Time
	}{
		{datasource.TimeRange{From: start, To: start.Add(time.Hour)}, start.Add(time.Hour), start.Add(-diagnosisAround), start.Add(time.Hour)},
		{datasource.TimeRange{From: start, To: start.Add(time.Hour)}, start.Add(48 * time.Hour), start.Add(-diagnosisAround), start.Add(48 * time.Hour)},
		{datasource.TimeRange{From: start, To: start.Add(time.Hour)}, start.Add(30 * 24 * time.Hour), start.Add(-diagnosisAround), start.Add(time.Hour + diagnosisAround)},
		{datasource.TimeRange{From: start.Add(-30 * 24 * time.Hour), To: start}, start, start.Add(-maxDiagnosisSpan), start},
	} {
		got := aroundWindow(tc.rng, tc.now)
		if !got.From.Equal(tc.from) || !got.To.Equal(tc.to) {
			t.Errorf("aroundWindow(%v, %v) = %v", tc.rng, tc.now, got)
		}
	}
}
