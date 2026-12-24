package grafana

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const altinityDS = `{"type":"vertamedia-clickhouse-datasource","uid":"a"}`

func targetsPanel(t *testing.T, ds string, targets ...string) []byte {
	t.Helper()
	return panelWith(t, `{"type":"timeseries","datasource":`+ds+`,"targets":[`+strings.Join(targets, ",")+`]}`)
}

func targetsWithVariable(t *testing.T, ds string, targets ...string) []byte {
	t.Helper()
	panel := overlay(t, basePanel, `{"type":"timeseries","datasource":`+ds+`,"targets":[`+strings.Join(targets, ",")+`]}`)
	raw, err := json.Marshal(map[string]any{"title": "D", "panels": []any{panel}, "templating": map[string]any{"list": []any{map[string]any{"name": "v", "type": "custom", "query": "a,b", "multi": true}}}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func promTargets(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf(`{"refId":"Q%d","expr":"up"}`, i)
	}
	return out
}

func TestPrometheusQueriesAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	promDS := `{"type":"prometheus","uid":"p"}`
	runImports(t, []importCase{
		{name: "legends, steps and resolution", raw: targetsPanel(t, promDS,
			`{"refId":"A","expr":"rate(x[[[interval]]])","legendFormat":"`+strings.Repeat("l", 201)+`","interval":"fast","intervalFactor":1.5}`,
			`{"refId":"B","expr":"up","step":0.5,"format":"heatmap"}`,
			`{"refId":"C","expr":"up","step":30,"format":"table","instant":true,"exemplar":true}`),
			lines:   []string{"panels[0] timeseries partial: It uses ${interval}, which Observebase does not support. | The step 0.5s cannot be kept; Observebase picks the step. [targets[0] targets[1].step]"},
			queries: []string{"A dropped: It uses ${interval}, which Observebase does not support.", "B", "C"},
			at:      map[string]string{"/panels/0/queries": `[{"format":"heatmap","query":"up","ref":"B"},{"format":"table","instant":true,"interval":"30s","query":"up","ref":"C"}]`}},
		{name: "a long legend, an unknown min step and an odd resolution", raw: targetsPanel(t, promDS,
			`{"refId":"A","expr":"up","legendFormat":"`+strings.Repeat("l", 201)+`","interval":"fast","intervalFactor":1.5}`),
			lines: []string{"panels[0] timeseries partial: The legend was cut to 200 characters. | The min step fast cannot be kept; Observebase picks the step. | The resolution factor of this query is not supported yet. [targets[0].legendFormat targets[0].interval targets[0].intervalFactor]"}},
		{name: "queries past the limit are dropped", raw: targetsPanel(t, promDS, promTargets(27)...),
			lines: []string{"panels[0] timeseries partial: A panel holds at most 26 queries. [targets[26]]"}},
		{name: "an instant and range query splits until the panel is full", raw: targetsPanel(t, promDS, append(promTargets(25), `{"refId":"Z","expr":"up","instant":true,"range":true}`)...),
			lines: []string{"panels[0] timeseries partial: Grafana runs an instant and a range query here; only the range query is kept. [targets[25].instant]"}},
		{name: "unreadable and unknown references drop the query", raw: targetsPanel(t, promDS,
			`{"refId":"A","expr":"up{a=\"${oops\"}"}`, `{"refId":"B","expr":"up{a=\"$__weird\"}"}`, `{"refId":"C","expr":"`+strings.Repeat("u", 20001)+`"}`, `{"refId":"D","expr":"up","hide":true,"extra":1}`),
			queries: []string{
				`A dropped: It uses ${oops"}, which Observebase does not support.`,
				"B dropped: It uses $__weird, which Observebase does not support.",
				"C dropped: Its query is longer than 20000 bytes.",
				"D",
			}},
	})
}

func TestAltinityQueriesAreRewritten(t *testing.T) {
	t.Parallel()
	q := func(ref, query, extra string) string {
		return `{"refId":"` + ref + `","query":"` + query + `","table":"events","database":"db","dateColDataType":"d","dateTimeColDataType":"t"` + extra + `}`
	}
	runImports(t, []importCase{
		{name: "simple macros", raw: targetsPanel(t, altinityDS, q("A", `SELECT $timeSeries, count() FROM $table WHERE $timeFilter AND $dateTimeCol > $from AND $dateCol < $to GROUP BY t ORDER BY t`, `,"round":"1m","dateTimeType":"DATETIME64"`)),
			queries: []string{"A rewrites: $timeSeries -> $__timeInterval_ms(t); $table -> db.events; $timeFilter -> ((d >= toDate(toDateTime(intDiv(${__from:date:seconds}, 60) * 60)) AND d <= toDate(toDateTime(intDiv(${__to:date:seconds} + 60 - 1, 60) * 60))) AND (t >= toDateTime(intDiv(${__from:date:seconds}, 60) * 60) AND t <= toDateTime(intDiv(${__to:date:seconds} + 60 - 1, 60) * 60))); $dateTimeCol -> t; $from -> (intDiv(${__from:date:seconds}, 60) * 60); $dateCol -> d; $to -> (intDiv(${__to:date:seconds} + 60 - 1, 60) * 60)"}},
		{name: "unsupported time types and rounding are reported", raw: targetsPanel(t, altinityDS, q("A", `SELECT 1`, `,"round":"1.5s","dateTimeType":"WEIRD","adHocValuesQuery":"x","format":"logs"`)),
			lines: []string{"panels[0] timeseries partial: The time column type WEIRD is not supported; the column is read as a DateTime. | The rounding 1.5s cannot be kept; the time range is not rounded. | The Altinity ad hoc values query is not part of Observebase. [targets[0].dateTimeType targets[0].round targets[0].adHocValuesQuery]"},
			at:    map[string]string{"/panels/0/queries/0/format": `"logs"`}},
		{name: "whole-query macros expand only at the start", raw: targetsPanel(t, altinityDS,
			q("A", `$rate(count() c) FROM $table`, ""), q("B", `SELECT 1 UNION ALL $rate(count() c) FROM $table`, ""), q("C", `$rate FROM $table`, "")),
			queries: []string{
				"A rewrites: $rate(count() c) FROM $table -> SELECT t, c / (toInt64(toUnixTimestamp(t)) - lagInFrame(toInt64(toUnixTimestamp(t)), 1, toInt64(toUnixTimestamp(t)) - $__interval_s) OVER w) AS cRate FROM (SELECT $__timeInterval(t) AS t, count() c\nFROM db.events\nWHERE $__dateTimeFilter(d, t)\nGROUP BY t ORDER BY t) WINDOW w AS (ORDER BY t) ORDER BY t",
				"B dropped: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL.",
				"C dropped: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL.",
			}},
		{name: "conditional tests, time filters by column and unescape", raw: targetsWithVariable(t, altinityDS,
			q("A", `SELECT 1 WHERE $timeFilterByColumn(ts) $conditionalTest(AND a IN ($v), $v) $conditionalTest(x, $v)`, ""),
			q("B", `SELECT 1 WHERE $conditionalTest(AND a, OR b, $v)`, ""),
			q("C", `SELECT 1 WHERE $timeFilterByColumn(1x)`, ""),
			q("D", `SELECT $unescape($v)`, ""), q("E", `SELECT $unescape(x)`, ""), q("F", `SELECT $conditionalTest`, "")),
			queries: []string{
				"A rewrites: $timeFilterByColumn(ts) -> $__timeFilter(ts); $conditionalTest(AND a IN ($v), $v) -> AND $__conditionalAll(a IN ($v), $v); $conditionalTest( -> $__conditionalAll(",
				"B dropped: Altinity macro $conditionalTest has different leading keywords in its two conditions and is not supported; rewrite it as SQL.",
				"C dropped: Altinity macro $timeFilterByColumn builds the whole query and is not supported; rewrite it as SQL.",
				"D rewrites: $unescape($v) -> ${v:raw}",
				"E dropped: It uses $unescape, which Observebase does not support.",
				"F dropped: It uses $conditionalTest, which Observebase does not support.",
			}},
		{name: "whole-query macros without a source, with filters the time filter is joined to, or with the wrong arguments", raw: targetsPanel(t, altinityDS,
			q("A", `$rate(count() c) SELECT 1`, ""), q("B", `$rate(count() c) FROM $table WHERE(a=1)`, ""), q("C", `$rate(count() c) FROM $table WHERE a=1 OR b=2`, ""),
			q("D", `$deltaColumns(1+, bytes) FROM $table`, ""), q("E", `$deltaColumns(status) FROM $table`, "")),
			lines: []string{"panels[0] timeseries partial: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL. | Altinity macro $deltaColumns builds the whole query and is not supported; rewrite it as SQL. [targets[0] targets[3] targets[4]]"},
			queries: []string{
				"A dropped: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL.",
				"B rewrites: $rate(count() c) FROM $table WHERE(a=1) -> SELECT t, c / (toInt64(toUnixTimestamp(t)) - lagInFrame(toInt64(toUnixTimestamp(t)), 1, toInt64(toUnixTimestamp(t)) - $__interval_s) OVER w) AS cRate FROM (SELECT $__timeInterval(t) AS t, count() c\nFROM db.events WHERE $__dateTimeFilter(d, t) AND (a=1)\nGROUP BY t ORDER BY t) WINDOW w AS (ORDER BY t) ORDER BY t",
				"C rewrites: $rate(count() c) FROM $table WHERE a=1 OR b=2 -> SELECT t, c / (toInt64(toUnixTimestamp(t)) - lagInFrame(toInt64(toUnixTimestamp(t)), 1, toInt64(toUnixTimestamp(t)) - $__interval_s) OVER w) AS cRate FROM (SELECT $__timeInterval(t) AS t, count() c\nFROM db.events WHERE $__dateTimeFilter(d, t) AND ( a=1 OR b=2\n) \nGROUP BY t ORDER BY t) WINDOW w AS (ORDER BY t) ORDER BY t",
				"D dropped: Altinity macro $deltaColumns builds the whole query and is not supported; rewrite it as SQL.",
				"E dropped: Altinity macro $deltaColumns builds the whole query and is not supported; rewrite it as SQL.",
			}},
	})
}

func TestQueriesPastTheReportedHundredAreCountedUnlessHidden(t *testing.T) {
	t.Parallel()
	targets := promTargets(maxPanelQueries)
	for i := len(targets); i < maxPanelPaths; i++ {
		targets = append(targets, fmt.Sprintf(`{"refId":"H%d","expr":"up","hide":true}`, i))
	}
	targets = append(targets, `{"refId":"V1","expr":"up"}`, `{"refId":"V2","expr":"up"}`, `{"refId":"H","expr":"up","hide":true}`)
	r := convertOK(t, targetsPanel(t, `{"type":"prometheus","uid":"p"}`, targets...))
	if got := panelLines(r); len(got) != 1 || got[0] != "panels[0] timeseries partial: 2 more queries were not imported. [targets]" {
		t.Errorf("panels = %q", got)
	}
	if got := len(queryLines(r)); got != maxPanelPaths {
		t.Errorf("%d query lines, want %d", got, maxPanelPaths)
	}
}

func TestQueriesWithoutARefIDPastTheLettersKeepNoImpliedRef(t *testing.T) {
	t.Parallel()
	targets := []string{`{"refId":"X","expr":""}`}
	for range maxPanelQueries {
		targets = append(targets, `{"expr":"up"}`)
	}
	runImports(t, []importCase{{name: "twenty-seven targets", raw: targetsPanel(t, `{"type":"prometheus","uid":"p"}`, targets...),
		lines: []string{"panels[0] timeseries imported"},
		at:    map[string]string{"/panels/0/queries/25": `{"query":"up"}`}}})
}

func TestClickHouseQueriesAreConvertedOrReported(t *testing.T) {
	t.Parallel()
	chDS := `{"type":"grafana-clickhouse-datasource","uid":"c"}`
	runImports(t, []importCase{
		{name: "official plugin queries", raw: targetsPanel(t, chDS, `{"refId":"A"}`,
			`{"refId":"B","rawSql":"SELECT $__timeGroup(1+1, 5m), $__timeGroup(t, fast), $__timeGroup(t, '5 minutes') FROM x"}`,
			`{"refId":"C","rawSql":"SELECT ${ FROM x"}`, `{"refId":"D","rawSql":"SELECT $__timeFilter($__weird) FROM x"}`,
			`{"refId":"E","rawSql":"SELECT ${__from:`+strings.Repeat("x", 70)+`} FROM x"}`,
			`{"refId":"F","rawSql":"SELECT $__interval_ms:raw","minInterval":"$__interval"}`, `{"refId":"G","rawSql":"SELECT 1","minInterval":"$v"}`,
			`{"refId":"H","rawSql":"SELECT ${__timeFilter:csv}"}`),
			lines: []string{"panels[0] timeseries partial: It uses $__timeGroup(1+1, 5m), which Observebase does not support. | It uses ${, which Observebase does not support. | It uses $__timeFilter($__weird), which Observebase does not support. | It uses ${__from:" + strings.Repeat("x", 51) + "..., which Observebase does not support. | The min step $v cannot be kept; Observebase picks the step. | It uses ${__timeFilter:csv}, which Observebase does not support. [targets[1] targets[2] targets[3] targets[4] targets[6].minInterval targets[7]]"},
			queries: []string{"A dropped: The query is empty.", "B dropped: It uses $__timeGroup(1+1, 5m), which Observebase does not support.", "C dropped: It uses ${, which Observebase does not support.",
				"D dropped: It uses $__timeFilter($__weird), which Observebase does not support.", "E dropped: It uses ${__from:" + strings.Repeat("x", 51) + "..., which Observebase does not support.", "F", "G",
				"H dropped: It uses ${__timeFilter:csv}, which Observebase does not support."}},
		{name: "Altinity queries that cannot be rewritten", raw: targetsPanel(t, altinityDS, `{"refId":"A","query":"","rawSql":""}`, `{"refId":"B","query":"SELECT 1","rawSql":"SELECT 2"}`,
			`{"refId":"C","query":"$rate(count() c"}`, `{"refId":"D","query":"$rate() FROM t"}`, `{"refId":"E","query":"SELECT 1 $conditionalTest(x)"}`,
			`{"refId":"F","query":"SELECT 1 $conditionalTest(AND $rate(x) FROM t, $v)"}`, `{"refId":"G","query":"SELECT $table"}`),
			lines: []string{"panels[0] timeseries partial: Some Grafana options of this query are not supported yet. | Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL. | It uses $__conditionalAll(x), which Observebase does not support. | It uses $table, which Observebase does not support. [targets[1].rawSql targets[2] targets[3] targets[4] targets[5] targets[6]]"},
			queries: []string{"A dropped: The query is empty.", "B", "C dropped: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL.",
				"D dropped: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL.", "E dropped: It uses $__conditionalAll(x), which Observebase does not support.",
				"F dropped: Altinity macro $rate builds the whole query and is not supported; rewrite it as SQL.", "G dropped: It uses $table, which Observebase does not support."}},
	})
}

func TestAltinityAdhocMacroNeedsOneFilterVariableOnItsDatasource(t *testing.T) {
	t.Parallel()
	panel := `{"id":1,"type":"timeseries","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":` + altinityDS + `,"targets":[{"refId":"A","query":"SELECT 1 WHERE $adhoc","table":"t"}]}`
	adhoc := func(name, ds string) string { return `{"name":"` + name + `","type":"adhoc","datasource":` + ds + `}` }
	notApplied := []string{"panels[0] timeseries partial: Ad hoc filters inside this query are not applied. [targets[0].query]"}
	outermost := func(name string) string {
		return "variable " + name + ": Grafana's Altinity plugin applies these filters to the outermost query only; Observebase applies them on every table a query reads, subqueries included. [panels[0].targets[0]]"
	}
	runImports(t, []importCase{
		{name: "two filter variables on the datasource", raw: dashboardWith(t, `{"templating":{"list":[`+adhoc("f", altinityDS)+`,`+adhoc("g", altinityDS)+`]},"panels":[`+panel+`]}`),
			notes: []string{outermost("f"), outermost("g")}, lines: notApplied, queries: []string{"A rewrites: $adhoc -> 1"}},
		{name: "a filter variable on another datasource", raw: dashboardWith(t, `{"templating":{"list":[`+adhoc("f", `{"type":"prometheus","uid":"p"}`)+`]},"panels":[`+panel+`]}`),
			lines: notApplied, queries: []string{"A rewrites: $adhoc -> 1"}},
	})
}

func TestLokiQueryEdgesAreKeptOrReported(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{
		{name: "empty, instant log, typed, unreadable, auto and stepped queries", raw: targetsPanel(t, `{"type":"loki","uid":"loki"}`,
			`{"refId":"A","expr":" "}`,
			`{"refId":"B","expr":"{a=\"b\"}","instant":true}`,
			`{"refId":"C","expr":"count_over_time({a=\"b\"}[1m])","queryType":"range","instant":false,"range":true}`,
			`{"refId":"D","expr":"count_over_time({a=\"b\"}[1m])","queryType":"weird"}`,
			`{"refId":"E","expr":"count_over_time({a=\"b\"}[${)"}`,
			`{"refId":"F","expr":"sum(rate({a=\"b\"}[$__auto])) / sum(rate({a=\"b\"}[$__auto]))"}`,
			`{"refId":"G","expr":"count_over_time({a=\"b\"}[1m])","step":"abc"}`),
			lines:   []string{"panels[0] timeseries partial: A Loki log query reads the whole time range. | The query type weird is not supported yet. | It uses ${), which Observebase does not support. | The min step abc cannot be kept; Observebase picks the step. [targets[1].instant targets[3].queryType targets[4] targets[6].step]"},
			queries: []string{"A dropped: The query is empty.", "B", "C", "D", "E dropped: It uses ${), which Observebase does not support.", "F rewrites: $__auto -> $__interval", "G"},
			at: map[string]string{
				"/panels/0/queries/0": `{"query":"{a=\"b\"}","ref":"B"}`,
				"/panels/0/queries/3": `{"query":"sum(rate({a=\"b\"}[$__interval])) / sum(rate({a=\"b\"}[$__interval]))","ref":"F"}`,
				"/panels/0/queries/4": `{"query":"count_over_time({a=\"b\"}[1m])","ref":"G"}`,
			}},
		{name: "an All value matching nothing used by a Loki query", raw: dashboardWith(t, `{"templating":{"list":[{"name":"v","type":"custom","query":"a","includeAll":true,"allValue":".*"}]},
			"panels":[{"id":1,"type":"timeseries","title":"P","gridPos":{"x":0,"y":0,"w":6,"h":4},"datasource":{"type":"loki","uid":"loki"},"targets":[{"refId":"A","expr":"count_over_time({a=~\"$v\"}[1m])"}]}]}`),
			notes: []string{"variable v: " + lokiEmptyAllValueReason + " []"},
			lines: []string{"panels[0] timeseries imported"}},
	})
}

func TestPanelsReusingAnotherPanelNeedOneSourceThatDoesNotRepeat(t *testing.T) {
	t.Parallel()
	dash := `"datasource":{"type":"datasource","uid":"-- Dashboard --"}`
	reuse := func(id int, extra, target string) string {
		return fmt.Sprintf(`{"id":%d,"type":"stat","title":"R","gridPos":{"x":0,"y":%d,"w":6,"h":1},%s%s,"targets":[%s]}`, id, id, dash, extra, target)
	}
	missing := "placeholder placeholder: None of this panel's queries can be imported. | The panel this one reuses could not be imported."
	runImports(t, []importCase{{name: "a missing id, a repeated source, own settings and a mixed panel", raw: dashboardWith(t, `{"templating":{"list":[{"name":"v","type":"custom","query":"a,b","multi":true}]},"panels":[`+basePanel+`,
		{"id":2,"type":"stat","title":"Rep","repeat":"v","gridPos":{"x":6,"y":0,"w":6,"h":4},"datasource":{"type":"prometheus","uid":"p"},"targets":[{"refId":"A","expr":"up"}]},
		`+reuse(3, "", `{"refId":"A",`+dash+`}`)+`,
		`+reuse(4, "", `{"refId":"A",`+dash+`,"panelId":2}`)+`,
		`+reuse(5, `,"interval":"1m","maxDataPoints":0`, `{"refId":"A",`+dash+`,"panelId":1}`)+`,
		{"id":6,"type":"stat","title":"Mixed","gridPos":{"x":0,"y":9,"w":6,"h":1},"datasource":{"type":"datasource","uid":"-- Mixed --"},"targets":[{"refId":"A",`+dash+`,"panelId":1},{"refId":"B","datasource":{"type":"prometheus","uid":"p"},"expr":"up"}]}]}`),
		lines: []string{"panels[0] stat imported", "panels[1] stat imported", "panels[2] " + missing, "panels[3] " + missing,
			"panels[4] stat partial: A panel that reuses another panel's results has no query settings of its own. [interval]",
			"panels[5] stat partial: A panel that reuses another panel's results has no other queries. [targets[0]]"},
		at: map[string]string{"/panels/4/queries": `[{"source":{"panel":"p1"}}]`, "/panels/5/queries": `[{"query":"up","ref":"B"}]`}}})
}

func TestTempoQueriesOfAnUnknownTypeOrEmptyAreDropped(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{{name: "an unknown type and an empty query", raw: targetsPanel(t, `{"type":"tempo","uid":"tempo"}`, `{"refId":"A","queryType":"weird","query":"{}"}`, `{"refId":"B","query":" "}`, `{"refId":"C","query":"{}"}`),
		lines:   []string{"panels[0] timeseries partial: The query type weird is not supported yet. [targets[0]]"},
		queries: []string{"A dropped: The query type weird is not supported yet.", "B dropped: The query is empty.", "C"}}})
}

func TestAnOverrideOnARangeAndInstantQueryAlsoMatchesItsInstantCopy(t *testing.T) {
	t.Parallel()
	runImports(t, []importCase{{name: "an override by query", raw: panelWith(t, `{"type":"timeseries","targets":[{"refId":"A","expr":"up","range":true,"instant":true}],
		"fieldConfig":{"defaults":{},"overrides":[{"matcher":{"id":"byFrameRefID","options":"A"},"properties":[{"id":"unit","value":"ms"}]}]}}`),
		queries: []string{"A rewrites: refId A (instant) -> B"},
		at:      map[string]string{"/panels/0/overrides": `[{"match":{"query":"A"},"unit":"ms"},{"match":{"query":"B"},"unit":"ms"}]`}}})
}
