package macros_test

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/macros"
)

var (
	from = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	vars = []datasource.Variable{
		{Name: "job", Values: []string{"api"}},
		{Name: "multi", Values: []string{"a", "b.c"}},
		{Name: "pair", Values: []string{"a", "b"}},
		{Name: "all", All: true, Values: []string{"x", "y"}},
		{Name: "allEmpty", All: true},
		{Name: "none"},
		{Name: "quote", Values: []string{`it's "q" \`}},
		{Name: "ctrl", Values: []string{"a\nb"}},
		{Name: "dot", Values: []string{"a.b"}},
		{Name: "num", Values: []string{"5m"}},
		{Name: "spaced", Values: []string{"a b"}},
		{Name: "tick", Values: []string{"a`b"}},
		{Name: "tbl", Values: []string{"events"}},
		{Name: "dash", Values: []string{"bad-name"}},
		{Name: "anything", AllValue: true, Values: []string{".*"}},
		{Name: "badAll", AllValue: true, Values: []string{"a", "b"}},
		{Name: "filters", Adhoc: true, Filters: []datasource.AdhocFilter{{Key: "host", Op: "=", Value: "a'b"}, {Key: "code", Op: ">", Value: "500"}}},
		{Name: "noFilters", Adhoc: true},
		{Name: "badFilters", Adhoc: true, Filters: []datasource.AdhocFilter{{Key: "a b", Op: "=", Value: "x"}}},
	}
)

func env() macros.Env {
	return macros.Env{
		Range:          datasource.TimeRange{From: from, To: from.Add(time.Hour)},
		Interval:       30 * time.Second,
		ScrapeInterval: 15 * time.Second,
		Variables:      vars,
		Dashboard:      "Ops",
		User:           datasource.QueryUser{ID: "u1", Login: "ada", Email: "ada@example.com", Name: "Ada L"},
	}
}

type expandCase struct {
	query, want string
}

func runExpand(t *testing.T, d macros.Dialect, e macros.Env, cases []expandCase) {
	t.Helper()
	for _, tc := range cases {
		got, err := macros.Expand(d, tc.query, e)
		if msg, isErr := strings.CutPrefix(tc.want, "error: "); isErr {
			if err == nil || err.Error() != "invalid query: "+msg || !errors.Is(err, datasource.ErrInvalidQuery) {
				t.Errorf("%q: got %q, %v; want error %q", tc.query, got.Text, err, msg)
			}
			continue
		}
		if err != nil || got.Text != tc.want {
			t.Errorf("%q: got %q, %v; want %q", tc.query, got.Text, err, tc.want)
		}
	}
}

func TestPromQLExpansion(t *testing.T) {
	t.Parallel()
	runExpand(t, macros.PromQL, env(), []expandCase{
		{`rate(x{job="$job"}[$__rate_interval])`, `rate(x{job="api"}[60s])`},
		{`x[$__interval] offset $__range`, `x[30s] offset 3600s`},
		{`$__interval_ms $__range_s $__range_ms`, `30000 3600 3600000`},
		{`$__from ${__to:date:seconds} ${__from:date}`, `1767323045000 1767326645 2026-01-02T03:04:05.000Z`},
		{`x{job=~"$multi"}`, `x{job=~"(a|b\\.c)"}`},
		{`x{job=~"$job"}`, `x{job=~"api"}`},
		{`x{job=~"$all"}`, `x{job=~".*"}`},
		{`x{job=~"${multi:csv}"}`, `x{job=~"a,b\\.c"}`},
		{`x{job=~"${multi:pipe}"}`, `x{job=~"a|b\\.c"}`},
		{`x{job=~"$anything"}`, `x{job=~".*"}`},
		{`x{job="${multi:pipe}"}`, `x{job="a|b.c"}`},
		{`x{job='$quote'}`, `x{job='it\'s "q" \\'}`},
		{`x{job="$quote"}`, `x{job="it's \"q\" \\"}`},
		{"x{job=`$job`}", "x{job=`api`}"},
		{`x{job!="$job"} == $num`, `x{job!="api"} == 5m`},
		{`x{job>="$job"}`, `x{job>="api"}`},
		{`topk($num, x) # $missing and $__nope`, `topk(5m, x) # $missing and $__nope`},
		{`x{a="$__dashboard", u="${__user.email}"} * ${__user.login}`, `x{a="Ops", u="ada@example.com"} * ada`},
		{`label_replace(x, "a", ${__user.name:doublequote}, "", "")`, `label_replace(x, "a", "Ada L", "", "")`},
		{`x{job="$multi"}`, `error: "$multi" has 2 values; use a multi-value format at offset 7`},
		{`x{job="$all"}`, `error: "$all" selects All; use a multi-value format at offset 7`},
		{`x{job=~"${multi:singlequote}"}`, `error: format "singlequote" is not allowed in a regex matcher for variable "$multi" at offset 8`},
		{`x{job=~"${dot:raw}"}`, `error: format "raw" is not allowed in a regex matcher for a value with regex metacharacters in "$dot" at offset 8`},
		{`x{job=~"${allEmpty:csv}"}`, `error: "$allEmpty" selects All but its value list is unavailable (empty, too many or too large values, or a value that cannot be substituted); use the regex format or narrow the variable query at offset 8`},
		{"x{job=`$tick`}", "error: variable \"$tick\" cannot contain a backtick in a raw string at offset 7"},
		{`x{job="\$job"}`, `error: variable "$job" must not follow an escaping backslash at offset 8`},
		{`x * ${job:regex}`, `error: format "regex" is not allowed in code for variable "$job" at offset 4`},
		{`x * $spaced`, `error: a value of "$spaced" is not a valid identifier, number or duration for use in code at offset 4`},
		{`x * ${__user.email}`, `error: a value of "$__user.email" is not a valid identifier, number or duration for use in code at offset 4`},
		{`x$job`, `error: reference "$job" must not touch a word character, "." or "$" at offset 1`},
		{`x:$job`, `error: reference "$job" must not touch a word character, "." or "$" at offset 2`},
		{`x * $nope`, `error: unknown variable "$nope" at offset 4`},
		{`x * $none`, `error: no value selected for "$none" at offset 4`},
		{`x{a="$ctrl"}`, `error: variable "$ctrl" has a value with a control character at offset 5`},
		{`x{a="$badAll"}`, `error: variable "$badAll" has an invalid allValue at offset 5`},
		{`x * $filters`, `error: adhoc variable "$filters" applies to every query on its datasource and cannot be referenced at offset 4`},
		{`x * ${__interval:csv}`, `error: macro $__interval does not take a format at offset 4`},
		{`x * $__interval(a)`, `error: macro $__interval does not take arguments; remove the parentheses at offset 4`},
		{`x * ${__from:bogus}`, `error: invalid reference "${__from:bogus}" at offset 4`},
		{`$__timeFilter(ts)`, `error: unknown macro "$__timeFilter" at offset 0`},
		{`x{a="b`, `error: unterminated string at offset 4`},
		{"x{a=`b", `error: unterminated raw string at offset 4`},
		{"x{a=\"b\nc\"}", `error: unterminated string at offset 4`},
		{`x * ${job`, `error: unterminated "${" at offset 4`},
		{`x * ${job:bogus}`, `error: unknown format "bogus" for variable "$job" at offset 4`},
		{"x{a=~ # c\n \"$multi\"}", "x{a=~ # c\n \"(a|b\\\\.c)\"}"},
		{`x{a~="$multi"}`, `x{a~="(a|b\\.c)"}`},
		{`x{a="b" "$multi"}`, `error: "$multi" has 2 values; use a multi-value format at offset 9`},
		{`x{a="b""$multi"}`, `error: "$multi" has 2 values; use a multi-value format at offset 8`},
		{`"$multi" == x`, `error: "$multi" has 2 values; use a multi-value format at offset 1`},
		{`x{a=="$multi"}`, `error: "$multi" has 2 values; use a multi-value format at offset 6`},
		{`x{a="${__user.id}"}`, `x{a="u1"}`},
		{`x{job="\\$job"}`, `x{job="\\api"}`},
		{`x{a="b"~"$multi"}`, `x{a="b"~"(a|b\\.c)"}`},
		{"x{a=``} * $job", "x{a=``} * api"},
	})
}

func TestARateIntervalCoversFourScrapes(t *testing.T) {
	t.Parallel()
	e := env()
	e.ScrapeInterval = 0
	e.Interval = 90*time.Second + 500*time.Millisecond
	runExpand(t, macros.PromQL, e, []expandCase{{`[$__rate_interval] [$__interval]`, `[105500ms] [90500ms]`}})
	e.Interval = time.Microsecond
	runExpand(t, macros.PromQL, e, []expandCase{{`[$__interval] $__interval_ms`, `[1ms] 1`}})
}

func TestLogQLAndTraceQLUsePromQLQuotingWithTheirOwnMacros(t *testing.T) {
	t.Parallel()
	runExpand(t, macros.LogQL, env(), []expandCase{
		{`{job=~"$all"} |~ "$all"`, `{job=~".+"} |~ ".*"`},
		{`{job="$job"} [$__interval]`, `{job="api"} [30s]`},
		{`{a="}"} |~ "$all"`, `{a="}"} |~ ".*"`},
		{"{a=`{`, job=~\"$all\"}", "{a=`{`, job=~\".+\"}"},
		{"{a=`x}`, job=~\"$all\"}", "{a=`x}`, job=~\".+\"}"},
		{`{a="\"{"} |~ "$all"`, `{a="\"{"} |~ ".*"`},
		{`rate({a="b"}[$__rate_interval])`, `error: unknown macro "$__rate_interval" at offset 13`},
	})
	runExpand(t, macros.TraceQL, env(), []expandCase{{`{ .service = "$job" }`, `{ .service = "api" }`}})
	runExpand(t, macros.Jaeger, env(), []expandCase{{`$job`, `api`}, {`$__range`, `error: unknown macro "$__range" at offset 0`}})
}

func TestClickHouseExpansion(t *testing.T) {
	t.Parallel()
	const tf = "(ts >= fromUnixTimestamp64Milli(toInt64(1767323045000), 'UTC') AND ts <= fromUnixTimestamp64Milli(toInt64(1767326645000), 'UTC'))"
	runExpand(t, macros.ClickHouse, env(), []expandCase{
		{`SELECT * FROM t WHERE $__timeFilter(ts)`, `SELECT * FROM t WHERE ` + tf},
		{`WHERE $__timeFilter_ms( ts )`, `WHERE ` + tf},
		{`SELECT $__timeGroup(ts), $__interval, $__interval_s, $__interval_ms`, `SELECT toStartOfInterval(ts, INTERVAL 30 SECOND), 30, 30, 30000`},
		{`WHERE $__dateFilter(d)`, `WHERE (d >= toDate('2026-01-02') AND d <= toDate('2026-01-02'))`},
		{`WHERE $__dt(d, ts)`, `WHERE ((d >= toDate('2026-01-02') AND d <= toDate('2026-01-02')) AND ` + tf + `)`},
		{`WHERE $__dateTimeFilter(d, ts)`, `WHERE ((d >= toDate('2026-01-02') AND d <= toDate('2026-01-02')) AND ` + tf + `)`},
		{`SELECT $__fromTime, $__toTime`, `SELECT toDateTime(1767323045), toDateTime(1767326645)`},
		{`SELECT $__fromTime_ms, $__toTime_ms`, `SELECT fromUnixTimestamp64Milli(toInt64(1767323045000)), fromUnixTimestamp64Milli(toInt64(1767326645000))`},
		{`SELECT $__timeInterval(ts), $__timeInterval_ms(ts)`, `SELECT toStartOfInterval(toDateTime(ts), INTERVAL 30 second), toStartOfInterval(toDateTime64(ts, 3), INTERVAL 30000 millisecond)`},
		{`WHERE host = $job AND h IN ($pair)`, `WHERE host = 'api' AND h IN ('a','b')`},
		{`WHERE host = '$job' AND q = '$quote'`, `WHERE host = 'api' AND q = 'it\'s "q" \\'`},
		{`WHERE h IN (${pair:doublequote})`, `error: format "doublequote" is not allowed in code for variable "$pair" at offset 12`},
		{`WHERE h IN (${pair:singlequote})`, `WHERE h IN ('a','b')`},
		{`SELECT * FROM db.$tbl`, `SELECT * FROM db.events`},
		{`SELECT * FROM $tbl.x`, `SELECT * FROM events.x`},
		{`SELECT * FROM db.${tbl:sqlstring}`, `error: reference "$tbl" must not touch a word character or "$"; next to a "." it takes the default format or raw at offset 17`},
		{`SELECT * FROM ${tbl:singlequote}.x`, `error: reference "$tbl" must not touch a word character or "$"; next to a "." it takes the default format or raw at offset 14`},
		{`SELECT * FROM db.$dash`, `error: a value of "$dash" is not a plain identifier, which a name next to a "." needs at offset 17`},
		{`SELECT ${job:raw}x`, `error: reference "$job" must not touch a word character or "$"; next to a "." it takes the default format or raw at offset 7`},
		{`SELECT x$job`, `error: expanded query does not tokenize: invalid query: unterminated string at offset 7`},
		{`SELECT $job, x$job`, `error: expanded query does not tokenize: invalid query: unterminated string at offset 13`},
		{`SELECT x$__interval`, `error: reference "$__interval" must not touch a word character, "." or "$" at offset 8`},
		{`SELECT ${pair:raw}`, `error: "$pair" has 2 values; use a multi-value format at offset 7`},
		{`SELECT ${num:raw}`, `error: a value of "$num" is not a valid identifier, number or duration for use in code at offset 7`},
		{`SELECT "$job"`, `error: variable "$job" is not allowed in a quoted identifier at offset 8`},
		{`SELECT "$__interval"`, `error: macro "$__interval" is not allowed in a quoted identifier at offset 8`},
		{`SELECT '$__timeFilter(ts)'`, `error: macro "$__timeFilter" is only allowed in code at offset 8`},
		{`SELECT '$__interval'`, `SELECT '30'`},
		{`SELECT $__timeFilter`, `error: macro $__timeFilter needs arguments, for example $__timeFilter(column) at offset 7`},
		{`SELECT $__timeFilter(1 + 1)`, `error: macro $__timeFilter argument must be a column name such as column or table.column at offset 7`},
		{`SELECT $__dt(a)`, `error: macro $__dt needs two column names, for example $__dt(date_column, time_column) at offset 7`},
		{`SELECT $__rate_interval`, `error: unknown macro "$__rate_interval" at offset 7`},
		{`SELECT 1 -- $missing`, `SELECT 1 -- $missing`},
		{`SELECT 1 /* $missing */`, `SELECT 1 /* $missing */`},
		{`SELECT $$ $job $$`, `error: reference "$job" is not allowed in a heredoc or unicode quoted literal at offset 10`},
		{`SELECT $tag$ body $tag$`, `SELECT $tag$ body $tag$`},
		{`SELECT ${job}$$ x $$`, `error: heredoc follows a reference at offset 13`},
		{"SELECT \u2018$job\u2019", "error: reference \"$job\" is not allowed in a heredoc or unicode quoted literal at offset 10"},
		{`SELECT a$`, `error: unexpected "$" at offset 8`},
		{`SELECT ${pair:sqlstring}'x'`, `error: expansion changes how the query around offset 24 is tokenized`},
		{`SELECT $__timeFilter(a/*)*/)`, `error: reference "$__timeFilter" crosses a string, comment or identifier boundary at offset 7`},
		{`WHERE $filters AND $noFilters`, `WHERE (host = 'a''b' AND if(match(toString(code), '^-?[0-9]+([.][0-9]+)?([eE][+-]?[0-9]+)?$'), toFloat64OrNull(toString(code)) > 500, toString(code) > '500')) AND 1 = 1`},
		{`WHERE '$filters'`, `error: adhoc variable "$filters" is only allowed in code at offset 7`},
		{`WHERE ${filters:raw}`, `error: adhoc variable "$filters" takes no format at offset 6`},
		{`WHERE $badFilters`, `error: adhoc variable "$badFilters" has an invalid filter at offset 6`},
		{`SELECT 'a`, `error: unterminated quoted literal at offset 7`},
		{"SELECT \u201ca\u201d, $job", "SELECT \u201ca\u201d, 'api'"},
		{`SELECT 'x'${job:sqlstring}`, `error: expansion changes how the query around offset 10 is tokenized`},
		{`SELECT ${pair:sqlstring}'x', $job`, `error: expansion changes how the query around offset 24 is tokenized`},
		{`SELECT $job$`, `error: unexpected "$" at offset 11`},
		{`SELECT $$$job $$`, `error: reference "$job" is not allowed in a heredoc or unicode quoted literal at offset 9`},
		{"SELECT ${job}\u2018x\u2019", "SELECT 'api'\u2018x\u2019"},
	})
	e := env()
	e.Interval = 1500 * time.Millisecond
	runExpand(t, macros.ClickHouse, e, []expandCase{{`SELECT $__interval, $__interval_s, $__timeInterval(t)`, `SELECT 2, 1, toStartOfInterval(toDateTime(t), INTERVAL 1 second)`}})
}

func TestConditionalAllDropsItsConditionWhenAllIsSelected(t *testing.T) {
	t.Parallel()
	runExpand(t, macros.ClickHouse, env(), []expandCase{
		{`WHERE $__conditionalAll(h IN (${pair:singlequote}), $pair)`, `WHERE (h IN ('a','b'))`},
		{`WHERE $__conditionalAll(h IN ($all), $all)`, `WHERE 1=1`},
		{`WHERE $__conditionalAll(h IN ($all), 1 = 0, $all)`, `WHERE (1 = 0)`},
		{`WHERE $__conditionalAll(h = $job, h != '', $job)`, `WHERE (h = 'api')`},
		{`WHERE $__conditionalAll(h = $job, $nope)`, `error: unknown variable "$nope" at offset 6`},
		{`WHERE $__conditionalAll(h = $job, $none)`, `error: no value selected for "$none" at offset 6`},
		{`WHERE $__conditionalAll(h = $nope, $job)`, `error: unknown variable "$nope" at offset 28`},
		{`WHERE $__conditionalAll(h = 1, $x + $nope, $job)`, `error: unknown variable "$x" at offset 31`},
		{"WHERE $__conditionalAll(h = 1 -- c\n, $job)", `error: the condition of "$__conditionalAll" must have balanced parentheses and no comment that reaches the end of it at offset 6`},
		{`WHERE $__conditionalAll(x$job = 1, $job)`, `error: expanded query does not tokenize: invalid query: unterminated string at offset 24`},
		{"WHERE $__conditionalAll(h = 1, 1 -- c\n, $job)", `error: the condition of "$__conditionalAll" must have balanced parentheses and no comment that reaches the end of it at offset 6`},
	})
}

func TestSearchExpansionQuotesValuesForKQLAndLucene(t *testing.T) {
	t.Parallel()
	cases := []expandCase{
		{`service:$job`, `service:"api"`},
		{`service:$multi`, `service:("a" OR "b.c")`},
		{`service:$quote`, `service:"it's \"q\" \\"`},
		{`service:"$job"`, `service:"api"`},
		{`service:"$quote"`, `service:"it's \"q\" \\"`},
		{`service:${multi:pipe}`, `service:a|b.c`},
		{`service:${job:doublequote}`, `service:"api"`},
		{`@timestamp >= $__from`, `@timestamp >= 1767323045000`},
		{`service:"$multi"`, `error: variable "$multi" needs one value inside a quoted string; use a format such as :pipe at offset 9`},
		{`service:$allEmpty`, `error: "$allEmpty" selects All but its value list is unavailable (empty, too many or too large values, or a value that cannot be substituted); use the regex format or narrow the variable query at offset 8`},
		{`service:${job:singlequote}`, `error: format "singlequote" is not allowed in code for variable "$job", because KQL and Lucene have no single-quoted strings; use the default format at offset 8`},
		{`service:${spaced:raw}`, `error: a value of "$spaced" is not a valid identifier, number or duration for use in code at offset 8`},
		{`service:$filters`, `error: adhoc variable "$filters" applies to every query on its datasource and cannot be referenced at offset 8`},
		{`service:"$job`, `error: unterminated string at offset 8`},
		{`{"query":{"query_string":{"query":"service:$job AND x:\"$job\""}},"size":$__interval_ms}`, `{"query":{"query_string":{"query":"service:\"api\" AND x:\"api\""}},"size":30000}`},
		{`{"query":{"query_string":{"query":"service:\\$job"}}}`, `error: reference "$job" must not follow an escaping backslash at offset 45`},
		{`{"query":{"query_string":{"query":"\u0022$job\u0022"}}}`, `{"query":{"query_string":{"query":"\u0022api\u0022"}}}`},
		{`{"query":{"match":{"service":"$job"}}}`, `{"query":{"match":{"service":"api"}}}`},
		{`{"\q":"$job"}`, `{"\q":"api"}`},
		{`{"query_string":{"query":"$nope"}}`, `error: unknown variable "$nope" at offset 26`},
		{`{"query_string":{"query":"\\x $job \u005cx $job \u1 $job"}}`, `{"query_string":{"query":"\\x \"api\" \u005cx \"api\" \u1 \"api\""}}`},
		{`{"query_string":{"query":"a\t $job"}}`, `{"query_string":{"query":"a\t \"api\""}}`},
		{`{"a":["$job"],"query_string":{"x":1,"query":"$job"}}`, `{"a":["api"],"query_string":{"x":1,"query":"\"api\""}}`},
		{`{"query_string":{"query":"\$job"}}`, `error: reference "$job" must not follow an escaping backslash at offset 27`},
		{`{}} $job`, `{}} "api"`},
		{`{},$job`, `{},"api"`},
		{`a$job`, `a"api"`},
	}
	runExpand(t, macros.Elasticsearch, env(), cases)
	runExpand(t, macros.OpenSearch, env(), cases[:2])
}

func TestExpandRefusesAnUnknownDialectOrABadEnvironment(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		d    macros.Dialect
		e    macros.Env
		want string
	}{
		{macros.Dialect(99), env(), "invalid query: unknown dialect 99"},
		{macros.PromQL, macros.Env{Interval: time.Second}, "invalid query: time range requires from and to"},
		{macros.PromQL, macros.Env{Range: env().Range}, "invalid query: interval must be positive"},
	} {
		if _, err := macros.Expand(tc.d, "x", tc.e); err == nil || err.Error() != tc.want {
			t.Errorf("got %v, want %q", err, tc.want)
		}
	}
}

func TestLocateMapsAnExpandedOffsetBackToTheQuery(t *testing.T) {
	t.Parallel()
	exp, err := macros.Expand(macros.PromQL, `x{a="$job"}[$__interval] + y`, env())
	if err != nil {
		t.Fatal(err)
	}
	if exp.Text != `x{a="api"}[30s] + y` {
		t.Fatalf("got %q", exp.Text)
	}
	type loc struct {
		start, end int
		inVar      bool
	}
	for _, tc := range []struct{ start, end int }{{0, 1}, {5, 8}, {6, 7}, {11, 14}, {18, 19}, {5, 5}, {3, 2}, {8, 9}, {5, 6}} {
		s, e, v := exp.Locate(tc.start, tc.end)
		got := loc{s, e, v}
		want := map[[2]int]loc{
			{0, 1}: {0, 1, false}, {5, 8}: {5, 9, true}, {6, 7}: {5, 9, true}, {11, 14}: {12, 23, false},
			{18, 19}: {27, 28, false}, {5, 5}: {5, 5, false}, {3, 2}: {3, 3, false}, {8, 9}: {9, 10, false}, {5, 6}: {5, 9, true},
		}[[2]int{tc.start, tc.end}]
		if got != want {
			t.Errorf("Locate(%d, %d) = %+v, want %+v", tc.start, tc.end, got, want)
		}
	}
	empty, err := macros.Expand(macros.PromQL, `x{a="$blank"}`, macros.Env{Range: env().Range, Interval: time.Second, Variables: []datasource.Variable{{Name: "blank", Values: []string{""}}}})
	if err != nil {
		t.Fatal(err)
	}
	if s, e, v := empty.Locate(5, 5); s != 11 || e != 11 || !v {
		t.Errorf("an empty value: %d %d %v", s, e, v)
	}
}

func TestExpandedReferencesSkipCommentsAndHeredocDelimiters(t *testing.T) {
	t.Parallel()
	refs, err := macros.ExpandedReferences(macros.ClickHouse, "SELECT $a, $__interval -- $b\n FROM $tag$ $c $tag$")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range refs {
		names = append(names, r.Name)
	}
	if strings.Join(names, ",") != "a,__interval,c" {
		t.Fatalf("got %v", names)
	}
	if _, err := macros.ExpandedReferences(macros.LogQL, `{a="b`); err == nil || err.Error() != "invalid query: unterminated string at offset 3" {
		t.Fatalf("got %v", err)
	}
	if _, err := macros.ExpandedReferences(macros.LogQL, `${a`); err == nil || err.Error() != `invalid query: unterminated "${" at offset 0` {
		t.Fatalf("got %v", err)
	}
}

func TestExpandForLintSubstitutesAPlaceholderForEveryVariable(t *testing.T) {
	t.Parallel()
	exp, err := macros.ExpandForLint(macros.ClickHouse, `SELECT $a, $a, $__conditionalAll(x = $b, $c) FROM t WHERE u = ${__user.login}`)
	if err != nil {
		t.Fatal(err)
	}
	if exp.Text != `SELECT 'x', 'x', (x = 'x') FROM t WHERE u = 'user'` {
		t.Fatalf("got %q", exp.Text)
	}
	if _, err := macros.ExpandForLint(macros.PromQL, `${x`); err == nil {
		t.Fatal("a scan failure was not reported")
	}
}

func TestExpandRegexQuotesValuesForAVariableRegex(t *testing.T) {
	t.Parallel()
	for _, tc := range []expandCase{
		{`/^$job-(.*)$/`, `/^api-(.*)$/`},
		{`/^${multi:regex}$/`, `/^(a|b\.c)$/`},
		{`/$all/`, `/.*/`},
		{`/$anything/ $unknown $__interval`, `/.*/ $unknown $__interval`},
		{`/$slash/`, `/a\/b/`},
		{`/${job:csv}/`, `error: format "csv" is not available in a variable regex for "$job"; use regex at offset 1`},
		{`/$filters/`, `error: adhoc variable "$filters" cannot be referenced in a variable regex at offset 1`},
		{`/$badAll/`, `error: variable "$badAll" has an invalid allValue at offset 1`},
		{`/$none/`, `error: no value selected for "$none" at offset 1`},
		{`/$ctrl/`, `error: variable "$ctrl" has a value with a control character at offset 1`},
		{`/$allEmpty/`, `/.*/`},
		{`/${job/`, `error: unterminated "${" at offset 1`},
	} {
		got, err := macros.ExpandRegex(tc.query, append(vars, datasource.Variable{Name: "slash", Values: []string{"a/b"}}))
		if msg, isErr := strings.CutPrefix(tc.want, "error: "); isErr {
			if err == nil || err.Error() != "invalid query: "+msg {
				t.Errorf("%q: got %q %v, want %q", tc.query, got, err, msg)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q %v, want %q", tc.query, got, err, tc.want)
		}
	}
}

func TestClickHouseAdhocConditionRendersEveryOperatorAndGroup(t *testing.T) {
	t.Parallel()
	f := func(key, op, value, condition string, scope int) datasource.AdhocFilter {
		return datasource.AdhocFilter{Key: key, Op: op, Value: value, Condition: condition, Scope: scope}
	}
	got, ok := macros.ClickHouseAdhocCondition([]datasource.AdhocFilter{
		f("a", "=", `x\'`, "", 0),
		f("t.b", "!=", "y", "", 0),
		f("c", "=~", "p.*", datasource.AdhocOr, 0),
		f("d", "!~", "q", "", 1),
		f("e", "<", "abc", "", 1),
	})
	want := `(((a = 'x\\''' AND t.b != 'y') OR (match(c, '^(?s:p.*)$'))) AND (NOT match(d, '^(?s:q)$') AND toString(e) < 'abc'))`
	if !ok || got != want {
		t.Fatalf("got %q %v\nwant %q", got, ok, want)
	}
	for _, bad := range []datasource.AdhocFilter{f("a b", "=", "x", "", 0), f("a", "=", "x\x00", "", 0), f("a", "LIKE", "x", "", 0)} {
		if got, ok := macros.ClickHouseAdhocCondition([]datasource.AdhocFilter{bad}); ok || got != "" {
			t.Errorf("%+v rendered %q", bad, got)
		}
	}
}

func TestWrapsExactlyNeedsOneOuterPair(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"(a)":         true,
		"((a) + (b))": true,
		"(a) + (b)":   false,
		"(a":          false,
		")(":          false,
		"(a -- )":     false,
		"('a)')":      true,
		"(#x)":        false,
		"(a ''":       false,
	} {
		if got := macros.WrapsExactly(text); got != want {
			t.Errorf("%q: got %v", text, got)
		}
	}
}

func TestClickHouseTablesListsTablesButNotCTEsOrFunctions(t *testing.T) {
	t.Parallel()
	for query, want := range map[string][]string{
		"WITH c AS (SELECT 1), d AS (SELECT 2) SELECT * FROM db.t1 AS a, c, \"q\".`x` JOIN t2 ON a.x = t2.x WHERE extract(y FROM z) ARRAY JOIN arr": {"db.t1", "q.x", "t2"},
		"SELECT * FROM numbers(10), t1 LEFT JOIN (SELECT * FROM t3) USING id UNION ALL SELECT * FROM t1":                                            {"t1", "t3"},
		"SELECT * FROM a.b.c, `bad\\x`, t4 SETTINGS x = 1":                                                                                          {"t4"},
		"WITH RECURSIVE r AS (SELECT 1) SELECT * FROM r":                                                                                            nil,
		"SELECT 'unterminated":                                      nil,
		"SELECT trim(BOTH ' ' FROM name) FROM t5)":                  {"t5"},
		"(SELECT a AS (SELECT 1) FROM t7) + (1)":                    {"t7"},
		"(SELECT * FROM t1), t2":                                    {"t1"},
		"SELECT a.from FROM t1":                                     {"t1"},
		"trim(BOTH ' ' FROM name)":                                  nil,
		"SELECT trim(' ' FROM name) FROM t5":                        {"t5"},
		"SELECT * FROM t6.":                                         {"t6"},
		"WITH c AS (SELECT 1), d AS (SELECT 2) SELECT * FROM d, t9": {"t9"},
		"SELECT 1) FROM t9":                                         {"t9"},
	} {
		if got := macros.ClickHouseTables(query); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, want %q", query, got, want)
		}
	}
}

func TestTokenizeClickHouseKindsAndNames(t *testing.T) {
	t.Parallel()
	q := "SELECT 0x1F_FF, 0b1_0, 1_000.5e-3, .5, t.1, x'0A', b'01', `a\\x41\\x4a\\x4B\\N\\n\\q\\a\\b\\e\\f\\r\\t\\v\\0`, \"a\"\"b\", $h$ x $h$, a <=> b -> c, \u2212 #! c\n" +
		"/* a /* b */ */ // d\n\u00a0\u2018s\u2019 \u201cid\u201d \u20ac"
	tokens, err := macros.TokenizeClickHouse(q)
	if err == nil {
		t.Fatalf("a stray euro sign was tokenized: %v", tokens)
	}
	if err.Error() != "invalid query: unexpected character at offset "+strconv.Itoa(strings.Index(q, "\u20ac")) {
		t.Fatalf("got %v", err)
	}
	q = strings.TrimSuffix(q, " \u20ac")
	tokens, err = macros.TokenizeClickHouse(q)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tok := range tokens {
		if tok.Kind == macros.TokenWhitespace {
			continue
		}
		text := q[tok.Start:tok.End]
		if tok.Kind == macros.TokenQuotedIdent {
			text += "=" + tok.Name
			if !tok.NameExact {
				text += "!"
			}
		}
		got = append(got, kindName[tok.Kind]+":"+text)
	}
	want := []string{
		"word:SELECT", "number:0x1F_FF", "punct:,", "number:0b1_0", "punct:,", "number:1_000.5e-3", "punct:,", "number:.5", "punct:,",
		"word:t", "punct:.", "number:1", "punct:,", "string:x'0A'", "punct:,", "string:b'01'", "punct:,",
		"ident:`a\\x41\\x4a\\x4B\\N\\n\\q\\a\\b\\e\\f\\r\\t\\v\\0`=aAJK\n\\q\a\b\x1b\f\r\t\v\x00", "punct:,", "ident:\"a\"\"b\"=a\"b", "punct:,", "heredoc:$h$ x $h$", "punct:,",
		"word:a", "punct:<=>", "word:b", "punct:->", "word:c", "punct:,", "punct:\u2212", "comment:#! c",
		"comment:/* a /* b */ */", "comment:// d", "string:\u2018s\u2019", "ident:\u201cid\u201d=id",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}

var kindName = map[macros.TokenKind]string{
	macros.TokenComment: "comment", macros.TokenWord: "word", macros.TokenQuotedIdent: "ident", macros.TokenString: "string",
	macros.TokenHeredoc: "heredoc", macros.TokenNumber: "number", macros.TokenPunct: "punct",
}

func TestTokenizeClickHouseRefusesMalformedInput(t *testing.T) {
	t.Parallel()
	for q, want := range map[string]string{
		"a #b":              `unexpected "#" at offset 2`,
		"/* a":              "unterminated block comment at offset 0",
		"a ! b":             `unexpected "!" at offset 2`,
		`a \ b`:             `unexpected "\" at offset 2`,
		"\u2018abc":         "unterminated unicode quoted literal at offset 0",
		"x'0G'":             "unterminated string at offset 0",
		"1a$":               "",
		"1x.":               "",
		"\"abc":             "unterminated quoted literal at offset 0",
		"1.5abc":            "wrong number at offset 0",
		"a - b / c -":       "",
		"$a-b$ x":           "",
		"\u00a0 \t":         "",
		"SELECT \x01":       "unexpected character at offset 7",
		"a \t":              "",
		"a \xe2":            "unexpected character at offset 2",
		"\u2018ab":          "unexpected character at offset 0",
		"\u2018abc\xe2\x80": "unterminated unicode quoted literal at offset 0",
		"x'":                "unterminated quoted literal at offset 1",
		"x'0A":              "unterminated string at offset 0",
	} {
		_, err := macros.TokenizeClickHouse(q)
		if want == "" {
			if err != nil {
				t.Errorf("%q: %v", q, err)
			}
			continue
		}
		if err == nil || err.Error() != "invalid query: "+want {
			t.Errorf("%q: got %v, want %q", q, err, want)
		}
	}
	tokens, err := macros.TokenizeClickHouse("`a\\x4`")
	if err != nil || len(tokens) != 1 || tokens[0].Kind != macros.TokenQuotedIdent || tokens[0].NameExact || tokens[0].Name != "" {
		t.Fatalf("a malformed escape was trusted: %+v %v", tokens, err)
	}
}

func TestTokenizeClickHouseShortInputs(t *testing.T) {
	t.Parallel()
	for q, want := range map[string][]string{
		".x":       {"number:.", "word:x"},
		"a \u2212": {"word:a", "punct:\u2212"},
		"$a$$a$":   {"heredoc:$a$$a$"},
		"X'0A'":    {"string:X'0A'"},
		"a = 1":    {"word:a", "punct:=", "number:1"},
		"1e":       {"word:1e"},
		"1ex)":     {"word:1ex", "punct:)"},
		"1e+":      {"number:1e", "punct:+"},
		"1_":       {"word:1_"},
		"1_)":      {"word:1_", "punct:)"},
		"0x1_)":    {"word:0x1_", "punct:)"},
		"19":       {"number:19"},
		"0xff":     {"number:0xff"},
		"Z":        {"word:Z"},
		"a\u200db": {"word:a", "word:b"},
	} {
		tokens, err := macros.TokenizeClickHouse(q)
		var got []string
		for _, tok := range tokens {
			if tok.Kind != macros.TokenWhitespace {
				got = append(got, kindName[tok.Kind]+":"+q[tok.Start:tok.End])
			}
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q %v, want %q", q, got, err, want)
		}
	}
	tokens, err := macros.TokenizeClickHouse("a \t b")
	want := []macros.Token{{Kind: macros.TokenWord, Start: 0, End: 1}, {Kind: macros.TokenWhitespace, Start: 1, End: 4}, {Kind: macros.TokenWord, Start: 4, End: 5}}
	if err != nil || !reflect.DeepEqual(tokens, want) {
		t.Errorf("a whitespace run: %+v %v", tokens, err)
	}
	for q, name := range map[string]string{"`\\x41`": "A", "`\\\x1f`": "\x1f"} {
		tokens, err := macros.TokenizeClickHouse(q)
		if err != nil || len(tokens) != 1 || !tokens[0].NameExact || tokens[0].Name != name {
			t.Errorf("%q: %+v %v, want the name %q", q, tokens, err, name)
		}
	}
}
