package grafana

import (
	"testing"
)

func altinityTarget(timeType, round string, extrapolate bool) *targetBuild {
	return &targetBuild{
		t:            map[string]any{"table": "events", "dateTimeColDataType": "ts", "dateColDataType": "d"},
		timeType:     timeColumnTypes[timeType],
		roundSeconds: round,
		extrapolate:  extrapolate,
	}
}

func TestAltinityWholeQueryMacrosExpand(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, macro string
		args        []string
		rest        string
		want        string
	}{
		{"columns with a tail", "columns", []string{"host", "count() c"}, " FROM $table WHERE a = 1 OR b = 2 GROUP BY t, host HAVING c > 1 ORDER BY t",
			"SELECT t, toString(host) AS host, c AS Value FROM (SELECT $__timeInterval(ts) AS t, host, count() c\n FROM $table WHERE $__dateTimeFilter(d, ts) AND ( a = 1 OR b = 2\n) \nGROUP BY t, host\nHAVING c > 1\nORDER BY t) ORDER BY t, host"},
		{"columns with clauses out of order", "columns", []string{"host", "c"}, " FROM $table ORDER BY t GROUP BY t", ""},
		{"columns with the wrong number of arguments", "columns", []string{"host"}, " FROM $table", ""},
		{"columns with a bad column", "columns", []string{"host +", "c"}, " FROM $table", ""},
		{"delta per key", "deltaColumns", []string{"host", "bytes"}, " FROM $table HAVING max_0 > 0",
			"SELECT t, toString(host) AS host, if((row_number() OVER w) = 1, nan, max_0 - lagInFrame(max_0, 1, max_0) OVER w) AS Value FROM (SELECT $__timeInterval(ts) AS t, host, toFloat64(max(bytes)) AS max_0\n FROM $table\nWHERE $__dateTimeFilter(d, ts)\nGROUP BY t, host\nHAVING max_0 > 0\nORDER BY host, t) WINDOW w AS (PARTITION BY host ORDER BY t) ORDER BY t, host"},
		{"delta per key with a group by", "deltaColumns", []string{"host", "bytes"}, " FROM $table GROUP BY host", ""},
		{"rate per key with an expression value", "rateColumns", []string{"value", "sum(x) / 2"}, " FROM $table",
			"SELECT t, toString(value) AS value, if((row_number() OVER w) = 1, nan, value_1 / (toInt64(toUnixTimestamp(t)) - lagInFrame(toInt64(toUnixTimestamp(t)), 1, toInt64(toUnixTimestamp(t)) - $__interval_s) OVER w)) AS Value FROM (SELECT $__timeInterval(ts) AS t, value, sum(x) / 2 AS value_1\n FROM $table\nWHERE $__dateTimeFilter(d, ts)\nGROUP BY t, value\nORDER BY t, value) WINDOW w AS (PARTITION BY value ORDER BY t) ORDER BY t, value"},
		{"rate per key with a dangling value", "rateColumns", []string{"host", "x +"}, " FROM $table", ""},
		{"rate per key with a bad key", "rateColumns", []string{"1x", "x"}, " FROM $table", ""},
		{"aggregated increase", "increaseColumnsAggregated", []string{"host", "disk", "sum", "bytes"}, " FROM $table HAVING 1",
			"SELECT t, toString(host) AS host, sum(bytesIncrease) AS bytesIncreaseAgg FROM (SELECT t, host, disk, if((row_number() OVER w) = 1, nan, if((bytes - lagInFrame(bytes, 1, bytes) OVER w) < 0, 0, bytes - lagInFrame(bytes, 1, bytes) OVER w)) AS bytesIncrease FROM (SELECT $__timeInterval(ts) AS t, host, disk, toFloat64(max(bytes)) AS bytes\n FROM $table\nWHERE $__dateTimeFilter(d, ts)\nGROUP BY host, disk, t\nHAVING 1\nORDER BY host, disk, t) WINDOW w AS (PARTITION BY host, disk ORDER BY t)) GROUP BY host, t ORDER BY t, host"},
		{"aggregated with an odd argument count", "rateColumnsAggregated", []string{"host", "disk", "sum"}, " FROM $table", ""},
		{"aggregated with a bad function", "rateColumnsAggregated", []string{"host", "disk", "su m", "x"}, " FROM $table", ""},
		{"aggregated with a bad key", "rateColumnsAggregated", []string{"1", "disk", "sum", "x"}, " FROM $table", ""},
		{"lttb", "lttbMs", []string{"auto", "host", "ts", "v"}, " FROM $table ORDER BY ts",
			"SELECT point.1 AS ts, host, point.2 AS v FROM (SELECT host, arrayJoin(largestTriangleThreeBuckets(toUInt64((${__to:date:seconds} - ${__from:date:seconds}) / $__interval_s))(ts, v)) AS point\n FROM $table\nWHERE $__timeFilter_ms(ts)\nORDER BY ts) ORDER BY ts"},
		{"lttb with too few arguments", "lttb", []string{"10", "ts"}, " FROM $table", ""},
		{"lttb with a bad column", "lttb", []string{"10", "ts", "v +"}, " FROM $table", ""},
		{"a counter with a tail", "delta", []string{"x"}, " FROM $table ORDER BY t", ""},
		{"a rate with a bad column", "rate", []string{"x +"}, " FROM $table", ""},
		{"an unknown macro", "median", nil, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, ok := altinityTarget("DATETIME", "", false).expandAltinity(c.macro, c.args, c.rest)
			if ok != (c.want != "") || got != c.want {
				t.Errorf("got %v %q,\nwant %q", ok, got, c.want)
			}
		})
	}
}

func TestAltinityTimeMacrosFollowTheColumnType(t *testing.T) {
	t.Parallel()
	cases := []struct {
		timeType, round                    string
		filter, filterMs, series, seriesMs string
		from                               string
	}{
		{"DATETIME", "", "$__dateTimeFilter(d, ts)", "$__timeFilter_ms(ts)", "$__timeInterval(ts)", "$__timeInterval_ms(ts)", "${__from:date:seconds}"},
		{"TIMESTAMP", "", "($__dateFilter(d) AND (ts >= $__from / 1000 AND ts <= $__to / 1000))", "(ts >= $__from / 1000 AND ts <= $__to / 1000)",
			"toStartOfInterval(toDateTime(ts), INTERVAL $__interval_s second)", "toStartOfInterval(toDateTime64(ts, 3), INTERVAL $__interval_ms millisecond)", "${__from:date:seconds}"},
		{"TIMESTAMP64_3", "", "($__dateFilter(d) AND (ts >= $__from AND ts <= $__to))", "(ts >= $__from AND ts <= $__to)",
			"toStartOfInterval(toDateTime(fromUnixTimestamp64Milli(toInt64(ts))), INTERVAL $__interval_s second)", "toStartOfInterval(fromUnixTimestamp64Milli(toInt64(ts)), INTERVAL $__interval_ms millisecond)", "${__from:date:seconds}"},
		{"TIMESTAMP64_9", "60", "((d >= toDate(toDateTime(intDiv(${__from:date:seconds}, 60) * 60)) AND d <= toDate(toDateTime(intDiv(${__to:date:seconds} + 60 - 1, 60) * 60))) AND (ts >= (intDiv(${__from:date:seconds}, 60) * 60) * 1000000000 AND ts <= (intDiv(${__to:date:seconds} + 60 - 1, 60) * 60) * 1000000000))",
			"(ts >= (intDiv(${__from:date:seconds}, 60) * 60) * 1000000000 AND ts <= (intDiv(${__to:date:seconds} + 60 - 1, 60) * 60) * 1000000000)",
			"toStartOfInterval(toDateTime(fromUnixTimestamp64Nano(toInt64(ts))), INTERVAL $__interval_s second)", "toStartOfInterval(fromUnixTimestamp64Nano(toInt64(ts)), INTERVAL $__interval_ms millisecond)", "(intDiv(${__from:date:seconds}, 60) * 60)"},
		{"TIMESTAMP64_6", "", "($__dateFilter(d) AND (ts >= $__from * 1000 AND ts <= $__to * 1000))", "(ts >= $__from * 1000 AND ts <= $__to * 1000)",
			"toStartOfInterval(toDateTime(fromUnixTimestamp64Micro(toInt64(ts))), INTERVAL $__interval_s second)", "toStartOfInterval(fromUnixTimestamp64Micro(toInt64(ts)), INTERVAL $__interval_ms millisecond)", "${__from:date:seconds}"},
		{"FLOAT", "60", "((d >= toDate(toDateTime(intDiv(${__from:date:seconds}, 60) * 60)) AND d <= toDate(toDateTime(intDiv(${__to:date:seconds} + 60 - 1, 60) * 60))) AND (ts >= intDiv(${__from:date:seconds}, 60) * 60 AND ts <= intDiv(${__to:date:seconds} + 60 - 1, 60) * 60))",
			"(ts >= intDiv(${__from:date:seconds}, 60) * 60 AND ts <= intDiv(${__to:date:seconds} + 60 - 1, 60) * 60)",
			"toStartOfInterval(toDateTime(ts), INTERVAL $__interval_s second)", "toStartOfInterval(toDateTime64(ts, 3), INTERVAL $__interval_ms millisecond)", "(intDiv(${__from:date:seconds}, 60) * 60)"},
	}
	for _, c := range cases {
		t.Run(c.timeType+" "+c.round, func(t *testing.T) {
			t.Parallel()
			tb := altinityTarget(c.timeType, c.round, true)
			got := []string{}
			for _, name := range []string{"timeFilter", "timeFilterMs", "timeSeries", "timeSeriesMs", "from"} {
				value, _ := tb.altinitySimple(name)
				got = append(got, value)
			}
			want := []string{c.filter, c.filterMs, c.series, c.seriesMs, c.from}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("macro %d = %q, want %q", i, got[i], want[i])
				}
			}
		})
	}
	tb := altinityTarget("DATETIME", "", true)
	tb.t = map[string]any{"table": "events"}
	for _, name := range []string{"timeFilter", "dateTimeCol", "dateCol"} {
		if value, ok := tb.altinitySimple(name); ok {
			t.Errorf("%s without a time column = %q", name, value)
		}
	}
	if got, _ := tb.altinitySimple("table"); got != "events" {
		t.Errorf("table = %q", got)
	}
	if got := altinityTarget("TIMESTAMP", "", true).naturalTimeSeriesOn("ts"); got != "multiIf($__range_s >= 94608000, toDateTime(toStartOfYear(toDateTime(ts))), $__range_s >= 15552000, toDateTime(toStartOfMonth(toDateTime(ts))), $__range_s >= 2592000, toDateTime(toStartOfWeek(toDateTime(ts), 1)), $__range_s >= 604800, toStartOfDay(toDateTime(ts)), toStartOfInterval(toDateTime(ts), INTERVAL $__interval_s second))" {
		t.Errorf("natural time series = %q", got)
	}
}

func TestSQLScanningSkipsQuotesAndComments(t *testing.T) {
	t.Parallel()
	cases := []struct {
		text  string
		blank bool
		paren int
	}{
		{"-- a\n/* b */ # c", true, -1},
		{"/* open", false, -1},
		{"-- only", true, -1},
		{"(a ')' \"x\"\"y\" `q\\`` -- )\n /* ) */ #! )\n)", false, 39},
		{"(unclosed 'quote)", false, -1},
		{"(a /* unclosed", false, -1},
	}
	for _, c := range cases {
		t.Run(c.text, func(t *testing.T) {
			t.Parallel()
			if got := blankOrComments(c.text); got != c.blank {
				t.Errorf("blankOrComments = %v, want %v", got, c.blank)
			}
			if got := closingParen(c.text, 0); got != c.paren {
				t.Errorf("closingParen = %d, want %d", got, c.paren)
			}
		})
	}
	if words := sqlWords("SELECT a FROM t WHERE ${x WHERE"); len(words) != 5 || words[4].text != "where" {
		t.Errorf("an unterminated reference stops the scan: %+v", words)
	}
}
