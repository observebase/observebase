package filter

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestAggregateRanksTermsWithinEachParentBucketAndComputesMetrics(t *testing.T) {
	t.Parallel()
	q := mustParse(t, `{"query":{"term":{"outcome":"denied"}},"aggs":{"over_time":{"date_histogram":{"field":"occurred_at","fixed_interval":"1h","time_zone":"Europe/Berlin"},`+
		`"aggs":{"by_outcome":{"terms":{"field":"outcome","size":3,"order":{"_key":"asc"}},"aggs":{"by_actor":{"terms":{"field":"actor","size":5,"order":[{"_count":"asc"}],"min_doc_count":1},`+
		`"aggs":{"p":{"percentiles":{"field":"duration","percents":[50,99.5],"keyed":false}},"users":{"cardinality":{"field":"actor_id"}},"n":{"value_count":{"field":"status"}},"c":{"count":{}},"slow":{"max":{"field":"duration_ms"}}}}}}}}}}`)
	got, err := q.Aggregate(window)
	if err != nil {
		t.Fatal(err)
	}
	want := Aggregation{
		SQL: "WITH matched AS (SELECT (date_bin(make_interval(secs => $4::double precision), occurred_at AT TIME ZONE $5::text, $6::timestamp) AT TIME ZONE $5::text) AS k1, " +
			"outcome::text AS k2, actor_name AS k3, status AS m2, duration_ms AS m3, duration_ms AS m4, actor_id AS m5 FROM audit_events " +
			"WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace' AND COALESCE((outcome = $3), false) AND outcome IS NOT NULL AND actor_name IS NOT NULL), " +
			"t1 AS (SELECT k1, k2 FROM (SELECT matched.k1, matched.k2, row_number() OVER (PARTITION BY matched.k1 ORDER BY matched.k2 ASC) AS rn FROM matched GROUP BY matched.k1, matched.k2) ranked WHERE rn <= $9), " +
			"t2 AS (SELECT k1, k2, k3 FROM (SELECT matched.k1, matched.k2, matched.k3, row_number() OVER (PARTITION BY matched.k1, matched.k2 ORDER BY count(*) ASC, matched.k3) AS rn " +
			"FROM matched JOIN t1 ON matched.k1 = t1.k1 AND matched.k2 = t1.k2 GROUP BY matched.k1, matched.k2, matched.k3) ranked WHERE rn <= $10) " +
			"SELECT matched.k1, matched.k2, matched.k3, count(*)::double precision AS doc_count, count(*)::double precision, count(matched.m2)::double precision, " +
			"percentile_cont($7::double precision) WITHIN GROUP (ORDER BY matched.m3), percentile_cont($8::double precision) WITHIN GROUP (ORDER BY matched.m3), " +
			"max(matched.m4)::double precision, count(DISTINCT matched.m5)::double precision " +
			"FROM matched JOIN t2 ON matched.k1 = t2.k1 AND matched.k2 = t2.k2 AND matched.k3 = t2.k3 GROUP BY 1, 2, 3 ORDER BY 1, 2, 3 LIMIT $11",
		Args: []any{day(1, 0), day(2, 0), "denied", 3600.0, "Europe/Berlin", "1970-01-01 00:00:00", 0.5, 0.995, 3, 5, MaxAggRows + 1},
		Levels: []Level{
			{Name: "over_time", Type: "date_histogram", Field: occurredField},
			{Name: "by_outcome", Type: "terms", Field: "outcome"},
			{Name: "by_actor", Type: "terms", Field: "actor_name"},
		},
		Metrics: []Metric{
			{Name: "c", Type: "count"}, {Name: "n", Type: "value_count"}, {Name: "p", Type: "percentiles", Key: "50"},
			{Name: "p", Type: "percentiles", Key: "99.5"}, {Name: "slow", Type: "max"}, {Name: "users", Type: "cardinality"},
		},
		RowLimit: MaxAggRows + 1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Aggregate =\n%+v\nwant\n%+v", got, want)
	}
}

func TestAggregateWithoutBucketsReadsOneRowOfMetrics(t *testing.T) {
	t.Parallel()
	got, err := mustParse(t, `{"aggregations":{"a":{"avg":{"field":"status"}},"p":{"percentiles":{"field":"status"}}}}`).Aggregate(window)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.SQL, "WITH matched AS (SELECT status AS m1, status AS m2 FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace') SELECT count(*)::double precision AS doc_count, avg(matched.m1)::double precision, ") ||
		!strings.HasSuffix(got.SQL, " FROM matched LIMIT $10") || got.HasTimeBucket() || len(got.Levels) != 0 {
		t.Errorf("SQL = %s", got.SQL)
	}
	var keys []string
	for _, m := range got.Metrics[1:] {
		keys = append(keys, m.Key)
	}
	if want := []string{"1", "5", "25", "50", "75", "95", "99"}; !reflect.DeepEqual(keys, want) || !reflect.DeepEqual(got.Args[2:9], []any{0.01, 0.05, 0.25, 0.5, 0.75, 0.95, 0.99}) {
		t.Errorf("default percents = %q %v", keys, got.Args)
	}

	count, err := mustParse(t, `{"aggs":{"t":{"terms":{"field":"category","order":{"_key":"desc"}},"meta":{}}}}`).Aggregate(window)
	if err != nil || !strings.Contains(count.SQL, "row_number() OVER (ORDER BY matched.k1 DESC)") || count.Args[2] != defaultSize {
		t.Errorf("terms by key = %s %v, %v", count.SQL, count.Args, err)
	}
	byCount, err := mustParse(t, `{"aggs":{"t":{"terms":{"field":"action","order":{"_count":"desc"}}}}}`).Aggregate(window)
	if err != nil || !strings.Contains(byCount.SQL, "row_number() OVER (ORDER BY count(*) DESC, matched.k1)") {
		t.Errorf("terms by count = %s, %v", byCount.SQL, err)
	}
	counted, err := mustParse(t, `{"aggs":{"c":{"count":{}}}}`).Aggregate(window)
	if want := "WITH matched AS (SELECT 1 AS one FROM audit_events WHERE occurred_at >= $1 AND occurred_at < $2 AND scope = 'workspace') SELECT count(*)::double precision AS doc_count, count(*)::double precision FROM matched LIMIT $3"; err != nil || counted.SQL != want {
		t.Errorf("count alone = %s, %v", counted.SQL, err)
	}
	daily, err := mustParse(t, `{"aggs":{"h":{"date_histogram":{"calendar_interval":"day","time_zone":"utc"}}}}`).Aggregate(window)
	if err != nil || daily.Args[2] != 86400.0 || !strings.Contains(daily.SQL, "occurred_at, $4::timestamptz)") {
		t.Errorf("daily = %s %v, %v", daily.SQL, daily.Args, err)
	}
	if _, err := (Query{Aggs: []Agg{{Name: "c", Type: "count"}}}).Aggregate(Window{}); !errors.Is(err, ErrWindow) {
		t.Errorf("an empty window = %v", err)
	}
	if _, err := mustParse(t, `{"aggs":{}}`).Aggregate(window); err == nil || err.Error() != "the query has no aggs; use a Query DSL body with aggs" {
		t.Errorf("no aggs = %v", err)
	}
}

func TestAggregationsOutsideWhatTheSQLCanAnswerAreRefused(t *testing.T) {
	t.Parallel()
	agg := func(body string) string { return `{"aggs":{"x":` + body + `}}` }
	cases := []struct {
		query    string
		pos, end int
		msg      string
	}{
		{agg(`1`), 9, 12, `aggregation "x" must be an object`},
		{agg(`{"terms":{"field":"status"},"avg":{"field":"status"}}`), 9, 12, `aggregation "x" has more than one type`},
		{agg(`{"nope":{}}`), 9, 12, `unsupported aggregation "x" (type nope); supported: ` + supportedAggs},
		{agg(`{"terms":1}`), 9, 12, `unsupported aggregation "x" (type terms); supported: ` + supportedAggs},
		{agg(`{"avg":{"field":"status"},"aggs":{"y":{"avg":{"field":"status"}}}}`), 9, 12, `avg aggregation "x" takes no sub-aggregations`},
		{agg(`{"date_histogram":{"field":"seq","fixed_interval":"1h"}}`), 9, 12, `date_histogram can only bucket occurred_at, not "seq"`},
		{agg(`{"date_histogram":{"fixed_interval":"1h","time_zone":"Mars/X"}}`), 9, 12, `date_histogram time_zone must be UTC or a named zone such as Europe/Berlin, not "Mars/X"`},
		{agg(`{"date_histogram":{"fixed_interval":"1w"}}`), 9, 12, `date_histogram "x" needs a fixed_interval such as 30s, 5m, 1h or 1d, or a calendar_interval of minute, hour or day`},
		{agg(`{"date_histogram":{"fixed_interval":"367d"}}`), 9, 12, `date_histogram interval is longer than 366 days`},
		{agg(`{"date_histogram":{"fixed_interval":"99999999999999999999ms"}}`), 9, 12, `date_histogram interval is longer than 366 days`},
		{agg(`{"date_histogram":{"fixed_interval":"1h","offset":"1h"}}`), 54, 62, `unsupported key "offset" in date_histogram x; supported: field, fixed_interval, calendar_interval, min_doc_count, extended_bounds, time_zone, format`},
		{agg(`{"terms":{"field":"target"}}`), 9, 12, `terms "x" needs a field with values to group by, not target`},
		{agg(`{"terms":{"field":"zz"}}`), 9, 12, `terms "x" needs a field: unknown field "zz"; did you mean "id" or "ip"?`},
		{agg(`{"terms":{"field":"status","size":0}}`), 9, 12, `terms size must be a whole number from 1 to 1000`},
		{agg(`{"terms":{"field":"status","min_doc_count":0}}`), 9, 12, `terms supports only min_doc_count 1`},
		{agg(`{"terms":{"field":"status","order":{"_term":"asc"}}}`), 9, 12, `terms order must be one of _count or _key with asc or desc`},
		{agg(`{"terms":{"field":"status","order":[]}}`), 9, 12, `terms order must be one of _count or _key with asc or desc`},
		{agg(`{"terms":{"field":"status","shard_size":1}}`), 40, 52, `unsupported key "shard_size" in terms x; supported: field, size, order, min_doc_count`},
		{agg(`{"avg":{"field":"action"}}`), 9, 12, `avg needs a numeric field such as duration_ms, not action`},
		{agg(`{"percentiles":{"field":"action"}}`), 9, 12, `percentiles needs a numeric field such as duration_ms, not action`},
		{agg(`{"sum":{"field":"actor_email"}}`), 9, 12, `sum "x" needs a field with values to group by, not actor_email`},
		{agg(`{"percentiles":{"field":"status","percents":[]}}`), 9, 12, `percents must be a list of 1 to 20 numbers between 0 and 100`},
		{agg(`{"percentiles":{"field":"status","percents":[101]}}`), 9, 12, `percents must be a list of 1 to 20 numbers between 0 and 100`},
		{agg(`{"percentiles":{"field":"status","percents":["5"]}}`), 9, 12, `percents must be a list of 1 to 20 numbers between 0 and 100`},
		{agg(`{"percentiles":{"field":"status","tdigest":{}}}`), 46, 55, `unsupported key "tdigest" in percentiles x; supported: field, percents, keyed`},
		{agg(`{"cardinality":{"field":"status","missing":1}}`), 46, 55, `unsupported key "missing" in cardinality x; supported: field, precision_threshold`},
		{`{"aggs":{"a":{"terms":{"field":"status"}},"b":{"terms":{"field":"action"}}}}`, 42, 45, `one bucket aggregation per level; "b" is the second`},
		{`{"aggs":{"a":{"terms":{"field":"status"},"aggs":{"m":{"avg":{"field":"status"}},"b":{"terms":{"field":"action"}}}}}}`, 49, 52, `put the metric "m" inside the innermost bucket aggregation`},
		{`{"aggs":{"a":{"terms":{"field":"status"},"aggs":{"b":{"terms":{"field":"action"},"aggs":{"c":{"terms":{"field":"tool"}}}}}}}}`, 0, 125, `at most two terms levels are supported`},
		{`{"aggs":{"a":{"date_histogram":{"fixed_interval":"1h"},"aggs":{"b":{"date_histogram":{"fixed_interval":"1h"}}}}}}`, 0, 113, `only one date_histogram is supported`},
		{`{"aggs":{"a":{"date_histogram":{"fixed_interval":"1h"},"aggs":{"b":{"terms":{"field":"action"},"aggs":{"c":{"terms":{"field":"tool"},"aggs":{"d":{"terms":{"field":"route"}}}}}}}}}}`, 0, 180, `aggregations nest at most three levels`},
		{`{"aggs":{"a":{"terms":{"field":"status","size":100},"aggs":{"b":{"terms":{"field":"action","size":11}}}}}}`, 0, 106, `the terms sizes multiply to more than 1000 groups`},
		{`{"aggs":{` + manyAggs(maxAggNodes+1) + `}}`, 959, 964, `too many aggregations; at most 50`},
	}
	for _, c := range cases {
		_, err := Parse(c.query)
		var got *Error
		if !errors.As(err, &got) || *got != (Error{Pos: c.pos, End: c.end, Msg: c.msg}) {
			t.Errorf("Parse(%s) = %#v, want %d-%d %s", c.query, err, c.pos, c.end, c.msg)
		}
	}

	tooMany := []struct{ query, want string }{
		{`{"aggs":{"a":{"date_histogram":{"fixed_interval":"1s"}}}}`, "interval too small: more than 11000 buckets in the window"},
		{`{"aggs":{"a":{"date_histogram":{"fixed_interval":"1m"},"aggs":{"b":{"terms":{"field":"action","size":100}}}}}}`,
			"the date_histogram buckets and terms sizes multiply to more than 100000 rows; use a larger interval, a smaller size or a shorter window"},
	}
	for _, c := range tooMany {
		if _, err := mustParse(t, c.query).Aggregate(window); err == nil || err.Error() != c.want {
			t.Errorf("Aggregate(%s) = %v", c.query, err)
		}
	}
	if _, err := (Query{Aggs: []Agg{{Name: "a", Type: "terms", Size: 1}, {Name: "b", Type: "terms", Size: 1}}}).Aggregate(window); err == nil {
		t.Errorf("two buckets on one level were planned")
	}
}

func manyAggs(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = `"c` + string(rune('A'+i/26)) + string(rune('a'+i%26)) + `":{"count":{}}`
	}
	return strings.Join(parts, ",")
}

func TestNamedZoneAcceptsOnlyIANANames(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "Local", "../etc/passwd", "Europe/Berlin\x00", "Mars/Olympus"} {
		if _, err := NamedZone(name); err == nil {
			t.Errorf("NamedZone(%q) was accepted", name)
		}
	}
	if loc, err := NamedZone("Asia/Kolkata"); err != nil || loc.String() != "Asia/Kolkata" {
		t.Errorf("NamedZone(Asia/Kolkata) = %v, %v", loc, err)
	}
}
