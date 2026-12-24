package tools

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
)

func TestAQuerySummaryDescribesItsSeriesRowsAndLimits(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	rng := datasource.TimeRange{From: at.Add(-time.Hour), To: at}
	series := datasource.Frame{Labels: map[string]string{"job": "api"}, Fields: []datasource.Field{
		{Name: "time", Type: datasource.FieldTime, Values: []any{at, at, at, at, at}},
		{Name: "value", Type: datasource.FieldNumber, Values: []any{2.0, math.NaN(), math.Inf(1), nil, math.Inf(-1)}},
	}}
	stream := func(labels map[string]string, ns []any, times []any, lines ...any) datasource.Frame {
		return datasource.Frame{Labels: labels, Fields: []datasource.Field{
			{Name: "time", Type: datasource.FieldTime, Values: times},
			{Name: datasource.TimeNsFieldName, Type: datasource.FieldString, Values: ns},
			{Name: "line", Type: datasource.FieldString, Values: lines},
		}}
	}
	plain := datasource.Frame{Fields: []datasource.Field{{Name: "n", Type: datasource.FieldNumber, Values: []any{1.0, datasource.NonFinite(math.NaN()), true, struct{}{}}}}, Meta: &datasource.FrameMeta{Truncated: true, Partial: true, Warning: "slow", Hint: "sampled"}}
	wide := datasource.Frame{}
	for i := range maxTableColumns + 2 {
		wide.Fields = append(wide.Fields, datasource.Field{Name: fmt.Sprintf("c%d", i), Type: datasource.FieldString, Values: []any{"v"}})
	}
	many := datasource.Frame{Fields: []datasource.Field{{Name: "n", Type: datasource.FieldString, Values: make([]any, maxTableRows+1)}}}
	many.Fields[0].Values[0] = "x"
	for _, tc := range []struct {
		name   string
		frames []datasource.Frame
		want   string
	}{
		{"series count every non-finite value", []datasource.Frame{series},
			`1 series {"name":"value","labels":{"job":"api"},"points":5,"non_null":4,"min":2,"max":2,"last_non_finite":"-Inf","non_finite":{"nan":1,"inf":1,"neg_inf":1}} <nil>`},
		{"log streams merge newest first with their labels", []datasource.Frame{
			stream(map[string]string{"app": "a"}, []any{"300", nil, "100"}, []any{nil, nil, nil}, "a3", "a2", "a1"),
			stream(map[string]string{"app": "b"}, []any{nil, "x"}, []any{time.Unix(0, 250), nil}, "b2", "b1"),
			plain,
		}, `5 rows (sampled) (more rows exist than were returned; narrow from and to) (the datasource stopped before it searched everything, so some matches may be missing; narrow from and to or add a filter, then repeat; the datasource warned: slow) [[<nil> 300 a3 app=a] [<nil> <nil> a2 app=a] [1970-01-01T00:00:00.00000025Z <nil> b2 app=b] [<nil> x b1 app=b] [<nil> 100 a1 app=a]] truncated`},
		{"a plain table keeps its cells readable", []datasource.Frame{plain, stream(map[string]string{"app": "a"}, []any{"1"}, []any{nil}, "l")},
			`4 rows (sampled) (more rows exist than were returned; narrow from and to) (the datasource stopped before it searched everything, so some matches may be missing; narrow from and to or add a filter, then repeat; the datasource warned: slow) [[1] [NaN] [true] [{}]] truncated`},
		{"a wide table keeps its first columns", []datasource.Frame{wide}, fmt.Sprintf("1 row columns %d truncated", maxTableColumns)},
		{"a long table keeps its first rows", []datasource.Frame{many}, fmt.Sprintf("11 rows kept %d truncated", maxTableRows)},
		{"nothing but times is no data", []datasource.Frame{{Fields: []datasource.Field{{Type: datasource.FieldTime, Values: []any{at}}}}}, "no data"},
	} {
		s := summarize(queryproxy.Result{Queries: []queryproxy.QueryResult{{Ref: "A", Frames: tc.frames}}, Range: rng})
		got := s.describe()
		switch {
		case len(s.Series) > 0:
			raw, _ := json.Marshal(s.Series[0])
			got += " " + string(raw) + fmt.Sprintf(" %v", s.Table)
		case s.Table != nil && len(s.Table.Columns) > 1 && len(s.Table.Columns) >= maxTableColumns:
			got += fmt.Sprintf(" columns %d", len(s.Table.Columns))
		case s.Table != nil && len(s.Table.Rows) == maxTableRows:
			got += fmt.Sprintf(" kept %d", len(s.Table.Rows))
		case s.Table != nil:
			got += fmt.Sprintf(" %v", s.Table.Rows)
		}
		if s.Truncated {
			got += " truncated"
		}
		if got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
	both := querySummary{Series: []seriesOut{{}}, Table: &tableOut{TotalRows: 2}, MoreRows: true, canPage: true}
	if got := both.describe(); got != "1 series, 2 rows (more rows exist than were returned; repeat with page_size to read them in pages, or narrow from and to)" {
		t.Errorf("describe = %q", got)
	}
	if (querySummary{}).describeShape() != "no data" || limitsFor(5) != (tableLimits{rows: 5, plainBytes: pagedRowsBudget, logBytes: pagedRowsBudget}) {
		t.Error("describeShape or limitsFor")
	}
}

func TestAPageOfRowsStatesItsTotal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		info datasource.PageInfo
		want string
	}{
		{datasource.PageInfo{Page: 1, PageSize: 50, TotalRelation: datasource.TotalUnknown, HasNext: true}, " (page 1, total unknown; pass next as cursor for more)"},
		{datasource.PageInfo{Page: 2, Total: 10000, TotalRelation: datasource.TotalAtLeast}, " (page 2 of at least 10,000 rows)"},
		{datasource.PageInfo{Page: 3, Total: 1234567, TotalRelation: datasource.TotalExact}, " (page 3 of 1,234,567 rows)"},
		{datasource.PageInfo{Page: 1, Total: 999, TotalRelation: datasource.TotalExact}, " (page 1 of 999 rows)"},
	} {
		p := pageOutOf(queryproxy.PageResult{Info: tc.info, Next: "n"})
		if got := p.describe(); got != tc.want || p.Next != "n" || (p.Total == nil) != (tc.info.TotalRelation == datasource.TotalUnknown) {
			t.Errorf("%+v: %q", tc.info, got)
		}
	}
	if withCommas(0) != "0" || withCommas(-1234) != "-1,234" || withCommas(100000) != "100,000" {
		t.Errorf("withCommas = %q %q", withCommas(-1234), withCommas(100000))
	}
}

func TestAdviceNamesUncoveredFamiliesAndDroppedVariables(t *testing.T) {
	t.Parallel()
	d := dashboardOf(t, `{"panels":[{"id":"a","type":"timeseries","queries":[{"query":"rate(http_requests_total[5m])"},{"query":""}]},{"id":"b","type":"stat","queries":[{"query":"node:cpu_seconds:rate5m"}]}]}`)
	inventory := []datasource.Family{
		{Name: "http_requests", Type: "counter"}, {Name: "http_requests_total"}, {Name: "node"}, {Name: "cpu_seconds"},
		{Name: "go_gc_duration_seconds", Type: "summary"}, {Name: "up"},
	}
	got := adviceFor(d, inventory)
	if fmt.Sprint(got.Uncovered, got.UncoveredTotal) != "[node cpu_seconds go_gc_duration_seconds up] 4" ||
		strings.Join(got.Notes, "|") != "panel a has a query with no legend; set legend when it returns several series|panel a is numeric and has no unit|panel b is numeric and has no unit|stat panel b has no description" {
		t.Errorf("advice = %+v %+v", got.coverage, got.Notes)
	}
	if adviceFor(nil, inventory).coverage != nil || adviceFor(d, nil).coverage != nil {
		t.Error("no dashboard or no inventory has no coverage")
	}
	for _, tc := range []struct {
		text, name string
		want       bool
	}{
		{"rate(up[5m])", "up", true},
		{"upx + x_up", "up", false},
		{"upx + up", "up", true},
		{"", "up", false},
	} {
		if containsName(tc.text, tc.name) != tc.want {
			t.Errorf("containsName(%q, %q) = %v", tc.text, tc.name, !tc.want)
		}
	}
	const head = `{"variables":[{"name":"env","type":"custom"},{"name":"region","type":"textbox"},{"name":"ds","type":"datasource"},{"name":"r","type":"custom"},{"name":"tail","type":"custom"}],"panels":[`
	before := dashboardOf(t, head+`{"id":"a","type":"text","content":"${env:csv} [[region]] $ds $tail"},{"id":"b","type":"text","repeat":"r"}]}`)
	for _, tc := range []struct {
		after string
		want  string
	}{
		{head + `{"id":"a","type":"text","content":"${env} [[region:raw]] $tail"},{"id":"b","type":"text","repeat":"r"}]}`, ""},
		{head + `{"id":"a","type":"text","content":"$environment [[regional]] ${tails}"}]}`, "env region r tail"},
		{head + `{"id":"a","type":"text","content":"$env $region $r $tail"}]}`, ""},
		{head + `{"id":"a","type":"text","content":"x $tail"}],"title":"$env"}`, "region r"},
	} {
		var a advice
		a.noteDroppedVariables(before, dashboardOf(t, tc.after))
		var named []string
		for _, n := range a.Notes {
			named = append(named, strings.Fields(n)[1])
		}
		if strings.Join(named, " ") != tc.want {
			t.Errorf("%s: %q", tc.after, a.Notes)
		}
	}
	full := advice{Notes: make([]string, maxNotes)}
	full.noteDroppedVariables(before, dashboardOf(t, head+`]}`))
	full.noteDroppedVariables(nil, before)
	if len(full.Notes) != maxNotes {
		t.Error("notes stop at their cap")
	}
	if !mentionsVariable("x $env", "$env", "") || mentionsVariable("${env", "${env", "}", ":") != true || mentionsVariable("${envy}", "${env", "}", ":") {
		t.Error("mentionsVariable")
	}
}
