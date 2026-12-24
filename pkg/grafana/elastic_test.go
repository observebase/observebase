package grafana

import (
	"strings"
	"testing"
)

func TestElasticsearchQueriesBecomeQueryDSL(t *testing.T) {
	t.Parallel()
	es := `{"type":"elasticsearch","uid":"e"}`
	runImports(t, []importCase{
		{name: "a default query counts documents over time", raw: targetsPanel(t, es, `{"refId":"A","timeField":"@timestamp","alias":"`+strings.Repeat("a", 201)+`"}`),
			lines: []string{"panels[0] timeseries partial: The legend was cut to 200 characters. [targets[0].alias]"},
			at:    map[string]string{"/panels/0/queries/0/query": `"lucene:*"`}},
		{name: "date histograms with calendar intervals, offsets and zones", raw: targetsPanel(t, es,
			`{"refId":"A","timeField":"ts","query":"status:500","metrics":[{"id":"1","type":"count"},{"id":"2","type":"moving_fn","pipelineAgg":"1","settings":{"script":{"inline":"MovingFunctions.max(values)"}}},{"id":"3","type":"serial_diff","pipelineAgg":"2","settings":{"lag":2}},{"id":"4","type":"cardinality","field":"u","settings":{"precision_threshold":"100"}},{"id":"5","type":"bucket_script","pipelineVariables":[{"name":"x","pipelineAgg":"1"}],"settings":{"script":{"source":"params.x"}}}],
				"bucketAggs":[{"id":"9","type":"date_histogram","settings":{"interval":"1M","offset":"1h","timeZone":"utc","min_doc_count":"x"}}]}`,
			`{"refId":"B","metrics":[{"type":"count"}],"bucketAggs":[{"type":"date_histogram"}]}`,
			`{"refId":"C","timeField":"ts","metrics":[{"type":"weird"}],"bucketAggs":[]}`,
			`{"refId":"D","timeField":"ts","metrics":[{"type":"count"}],"bucketAggs":[{"type":"adjacency"}]}`,
			`{"refId":"E","timeField":"ts","metrics":[{"type":"count"}],"bucketAggs":[{"type":"filters","settings":{"filters":[{"query":""},{"query":"a","label":"A"}]}},{"type":"date_histogram","field":"other"}]}`),
			lines:   []string{"panels[0] timeseries partial: A setting that is not a whole number was replaced by its default. | The metric weird is not supported yet. | The bucket aggregation adjacency is not supported yet. [targets[0].bucketAggs[0].settings.min_doc_count targets[2] targets[3]]"},
			queries: []string{"A", "B", "C dropped: The metric weird is not supported yet.", "D dropped: The bucket aggregation adjacency is not supported yet.", "E"},
			at: map[string]string{
				"/panels/0/queries/0/query": `"{\"aggs\":{\"9\":{\"aggs\":{\"2\":{\"moving_fn\":{\"buckets_path\":\"_count\",\"script\":\"MovingFunctions.max(values)\",\"window\":5}},\"3\":{\"serial_diff\":{\"buckets_path\":\"2\",\"lag\":2}},\"4\":{\"cardinality\":{\"field\":\"u\",\"precision_threshold\":100}},\"5\":{\"bucket_script\":{\"buckets_path\":{\"x\":\"_count\"},\"script\":\"params.x\"}}},\"date_histogram\":{\"calendar_interval\":\"1M\",\"extended_bounds\":{\"max\":\"$__to\",\"min\":\"$__from\"},\"field\":\"ts\",\"min_doc_count\":0,\"offset\":\"1h\",\"time_zone\":\"utc\"}}},\"query\":{\"query_string\":{\"analyze_wildcard\":true,\"query\":\"status:500\"}}}"`,
				"/panels/0/queries/1/query": `"lucene:*"`,
				"/panels/0/queries/2/query": `"{\"aggs\":{\"1\":{\"aggs\":{\"2\":{\"date_histogram\":{\"extended_bounds\":{\"max\":\"$__to\",\"min\":\"$__from\"},\"field\":\"other\",\"fixed_interval\":\"$__interval\",\"min_doc_count\":0}}},\"filters\":{\"filters\":{\"*\":{\"query_string\":{\"analyze_wildcard\":true,\"query\":\"*\"}},\"A\":{\"query_string\":{\"analyze_wildcard\":true,\"query\":\"a\"}}}}}},\"query\":{\"query_string\":{\"analyze_wildcard\":true,\"query\":\"*\"}}}"`,
			}},
		{name: "a pipeline keeps only the settings its aggregation takes", raw: targetsPanel(t, es,
			`{"refId":"A","timeField":"ts","metrics":[{"id":"1","type":"count"},{"id":"2","type":"derivative","pipelineAgg":"1","settings":{"unit":"1m","lag":2}},{"id":"3","type":"cumulative_sum","pipelineAgg":"1","settings":{"unit":"1m"}},{"id":"4","type":"serial_diff","pipelineAgg":"1","settings":{"lag":3,"unit":"1m"}}],"bucketAggs":[{"id":"9","type":"date_histogram"}]}`),
			lines: []string{"panels[0] timeseries partial: Some Grafana options of this query are not supported yet. [targets[0].metrics[1].settings.lag targets[0].metrics[2].settings.unit targets[0].metrics[3].settings.unit]"},
			at:    map[string]string{"/panels/0/queries/0/query": `"{\"aggs\":{\"9\":{\"aggs\":{\"2\":{\"derivative\":{\"buckets_path\":\"_count\",\"unit\":\"1m\"}},\"3\":{\"cumulative_sum\":{\"buckets_path\":\"_count\"}},\"4\":{\"serial_diff\":{\"buckets_path\":\"_count\",\"lag\":3}}},\"date_histogram\":{\"extended_bounds\":{\"max\":\"$__to\",\"min\":\"$__from\"},\"field\":\"ts\",\"fixed_interval\":\"$__interval\",\"min_doc_count\":0}}},\"query\":{\"query_string\":{\"analyze_wildcard\":true,\"query\":\"*\"}}}"`}},
	})
}

func TestElasticsearchHistogramsThatAreNotPlainCountsKeepTheirAggregations(t *testing.T) {
	t.Parallel()
	es := `{"type":"elasticsearch","uid":"e"}`
	histogram := func(field, extra string) string {
		return `{"date_histogram":{"extended_bounds":{"max":"$__to","min":"$__from"},"field":"` + field + `","fixed_interval":"$__interval","min_doc_count":0` + extra + `}`
	}
	dsl := func(aggs string) string {
		return `{"aggs":{"1":` + aggs + `},"query":{"query_string":{"analyze_wildcard":true,"query":"*"}}}`
	}
	quoted := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }
	runImports(t, []importCase{
		{name: "a histogram on another field, one with an offset and percentiles without usable percents", raw: targetsPanel(t, es,
			`{"refId":"A","timeField":"ts","metrics":[{"type":"count"}],"bucketAggs":[{"type":"date_histogram","field":"other"}]}`,
			`{"refId":"B","timeField":"ts","metrics":[{"type":"count"}],"bucketAggs":[{"type":"date_histogram","settings":{"offset":"1h"}}]}`,
			`{"refId":"C","timeField":"ts","metrics":[{"type":"percentiles","field":"d","settings":{"percents":["x"]}}],"bucketAggs":[{"type":"date_histogram"}]}`),
			lines: []string{"panels[0] timeseries imported"},
			at: map[string]string{
				"/panels/0/queries/0/query": quoted(dsl(histogram("other", "") + "}")),
				"/panels/0/queries/1/query": quoted(dsl(histogram("ts", `,"offset":"1h"`) + "}")),
				"/panels/0/queries/2/query": quoted(dsl(`{"aggs":{"1":{"percentiles":{"field":"d","percents":[25,50,75,95,99]}}},` + strings.TrimPrefix(histogram("ts", ""), "{") + "}")),
			}},
		{name: "a variable query that is not JSON", raw: varsWith(t, `{"name":"v","type":"query","datasource":`+es+`,"query":"{bad"}`),
			notes: []string{"variable v: This Elasticsearch variable query is not supported yet, and it has no saved values to keep. [templating.list[0]]"},
			at:    map[string]string{"/variables": "<missing>"}},
	})
}
