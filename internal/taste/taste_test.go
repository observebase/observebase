package taste_test

import (
	"reflect"
	"testing"

	"github.com/observebase/observebase/internal/taste"
	"github.com/observebase/observebase/pkg/spec"
)

func at(x, y, w, h int) spec.GridPos { return spec.GridPos{X: x, Y: y, W: w, H: h} }

func steps() []spec.Threshold {
	v := 80.0
	return []spec.Threshold{{Color: "green"}, {Value: &v, Color: "red"}}
}

func stat(id string, x int) spec.Panel {
	return spec.Panel{ID: id, Type: spec.Stat, Title: "Requests", Description: "Requests a second.", GridPos: at(x, 0, 6, 4), FieldProps: spec.FieldProps{Unit: "reqps", Thresholds: steps()}}
}

func judged(t *testing.T, d *spec.Dashboard, want map[string]taste.Judgement) {
	t.Helper()
	got := taste.Judge(d)
	if len(got) != len(taste.Rules) {
		t.Fatalf("Judge returned %d judgements", len(got))
	}
	for i, j := range got {
		w := want[taste.Rules[i]]
		w.Rule = taste.Rules[i]
		if !reflect.DeepEqual(j, w) {
			t.Errorf("%s:\n got %+v\nwant %+v", w.Rule, j, w)
		}
	}
}

func TestATastefulDashboardPassesEveryRule(t *testing.T) {
	t.Parallel()
	d := &spec.Dashboard{Panels: []spec.Panel{
		stat("p_s1", 0), stat("p_s2", 6), stat("p_s3", 12), stat("p_s4", 18),
		{ID: "r_latency", Type: spec.Row, Title: "Is latency normal?", GridPos: at(0, 4, 24, 1), Panels: []spec.Panel{
			{ID: "p_by_pod", Type: spec.Timeseries, Title: "By pod", GridPos: at(0, 5, 12, 8), FieldProps: spec.FieldProps{Unit: "s"},
				Queries: []spec.Query{{Query: "sum by (pod) (rate(x[5m]))", Legend: "{{pod}}"}}},
			{ID: "p_p90", Type: spec.Timeseries, Title: "p90", GridPos: at(12, 5, 12, 8), FieldProps: spec.FieldProps{Unit: "s"},
				Queries: []spec.Query{{Query: "histogram_quantile(0.9, sum by (le) (rate(x[5m])))"}}},
			{ID: "p_logs", Type: spec.Logs, Title: "Logs", GridPos: at(0, 13, 24, 8)},
		}},
		{ID: "r_more", Type: spec.Row, Title: "Anything else?", GridPos: at(0, 21, 24, 1), Collapsed: true},
	}}
	judged(t, d, map[string]taste.Judgement{
		taste.Titles: {Checked: 7}, taste.Units: {Checked: 6}, taste.Legends: {Checked: 1}, taste.Descriptions: {Checked: 4},
		taste.Thresholds: {Checked: 4}, taste.FullLines: {Checked: 3}, taste.Headline: {Checked: 5}, taste.RowQuestions: {Checked: 2},
		taste.LonePanels: {Checked: 1}, taste.Stacking: {Checked: 5}, taste.IDs: {Checked: 9},
	})
}

func TestAnUntidyDashboardFailsEachRuleWithTheReason(t *testing.T) {
	t.Parallel()
	text := func(id string, x int) spec.Panel {
		return spec.Panel{ID: id, Type: spec.Text, Title: "Note", GridPos: at(x, 20, 4, 2)}
	}
	d := &spec.Dashboard{Panels: []spec.Panel{
		{ID: "a", Type: spec.Stat, GridPos: at(0, 0, 8, 4), FieldProps: spec.FieldProps{Thresholds: steps()}},
		{ID: "p_b", Type: spec.Timeseries, Title: "B", GridPos: at(8, 0, 8, 4), FieldProps: spec.FieldProps{Unit: "s", Thresholds: steps()},
			Queries: []spec.Query{{Query: "up"}, {Query: "down", Legend: "x"}, {Query: "off", Hide: true}}},
		{ID: "p_c", Type: spec.Gauge, Title: "C", Description: " ", GridPos: at(16, 0, 6, 3), FieldProps: spec.FieldProps{Unit: "percent"}},
		{ID: "p_d", Type: spec.Table, Title: "D", GridPos: at(0, 4, 24, 6)},
		{ID: "row1", Type: spec.Row, Title: "Latency", GridPos: at(0, 10, 24, 1), Panels: []spec.Panel{
			{ID: "p_e", Type: spec.BarChart, Title: "E", GridPos: at(0, 12, 24, 8), Queries: []spec.Query{{Query: "sum without (pod) (x)"}}},
			text("p_f", 0), text("p_g", 5), text("p_h", 9), text("p_i", 13), text("p_j", 17),
			{ID: "p_k", Type: spec.Timeseries, Title: "K", GridPos: at(0, 22, 24, 8), FieldProps: spec.FieldProps{Unit: "s"}, Display: &spec.Display{LegendMode: "table"},
				Queries: []spec.Query{{Query: "up", Legend: "{{job}}"}, {Expression: &spec.Expression{Type: spec.ExpressionMath, Math: "$A*2"}}}},
		}},
	}}
	judged(t, d, map[string]taste.Judgement{
		taste.Titles:       {Checked: 11, Failed: []string{"a: a stat needs a title"}},
		taste.Units:        {Checked: 4, Failed: []string{"a: a stat needs a unit"}},
		taste.Legends:      {Checked: 4, Failed: []string{"p_b: query A needs a legend", "p_e: query A needs a legend"}},
		taste.Descriptions: {Checked: 2, Failed: []string{"a: a stat needs a description", "p_c: a gauge needs a description"}},
		taste.Thresholds:   {Checked: 2, Failed: []string{"p_b: a timeseries does not show thresholds"}},
		taste.FullLines: {Checked: 5, Failed: []string{
			"a: line at y 0 in the top level has p_c 3 high where a is 4 high and spans 22 of 24 columns",
			"p_f: line at y 20 in row1 has p_g at x 5 where the panel before it ends at x 4 and spans 20 of 24 columns and holds 5 panels, not 2, 3, 4 or 6",
		}},
		taste.Headline: {Checked: 4, Failed: []string{
			"p_b: the headline holds only stat panels, not timeseries",
			"p_c: the headline holds only stat panels, not gauge and headline width 6 differs from a's width 8",
		}},
		taste.RowQuestions: {Checked: 2, Failed: []string{"p_d: a table below the headline must sit in a row", `row1: row title "Latency" does not end with ?`}},
		taste.LonePanels: {Checked: 3, Failed: []string{
			"p_e: a barchart alone on its line must be a logs, table, traces, state-timeline, status-history, nodeGraph or text panel, or a timeseries with a table or right legend",
		}},
		taste.Stacking: {Checked: 6, Failed: []string{"p_e: starts at y 12, but the line above ends at y 11"}},
		taste.IDs:      {Checked: 12, Failed: []string{"a: a stat id starts with p_", "row1: a row id starts with r_"}},
	})
}

func TestAnEmptyDashboardHasNoHeadline(t *testing.T) {
	t.Parallel()
	judged(t, &spec.Dashboard{}, map[string]taste.Judgement{
		taste.Headline: {Checked: 1, Failed: []string{"the top line holds 0 panels at y 0, not 3, 4 or 6 stats"}},
	})
}
