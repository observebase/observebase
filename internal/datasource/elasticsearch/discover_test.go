package elasticsearch_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/elasticsearch"
)

func TestDiscoverListsFieldsIndicesValuesAndSamples(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	ctx := datasource.WithNow(t.Context(), r1.To)

	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Search: "e", Limit: 4})
	if err != nil || !reflect.DeepEqual(cat.Labels, []string{"@timestamp", "event.ingested", "event.sequence", "http.response.status_code"}) {
		t.Errorf("labels = %+v %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverColumns, Search: "message"})
	if err != nil || !reflect.DeepEqual(cat.Columns, []datasource.Column{{Name: "message", Type: "text"}, {Name: "message.keyword", Type: "keyword"}}) {
		t.Errorf("columns = %+v %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Search: "SHOP"})
	if err != nil || !reflect.DeepEqual(cat.Tables, []datasource.Table{{Name: "logs-shop", Kind: "index"}}) {
		t.Errorf("tables = %+v %v", cat, err)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Limit: 2})
	if err != nil || !reflect.DeepEqual(cat.Tables, []datasource.Table{{Name: "logs", Kind: "alias"}, {Name: "logs-ds", Kind: "data_stream"}}) {
		t.Errorf("all tables = %+v %v", cat, err)
	}
	for _, kind := range []datasource.DiscoverKind{datasource.DiscoverMetrics, datasource.DiscoverInventory} {
		if cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: kind}); err != nil || !reflect.DeepEqual(cat, &datasource.Catalog{}) {
			t.Errorf("%s = %+v %v", kind, cat, err)
		}
	}
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: "graphs"}); err == nil || err.Error() != `invalid query: discover kind "graphs" is not supported by elasticsearch` {
		t.Errorf("unknown kind = %v", err)
	}

	f.answer(200, aggsJSON(0, `{"values":{"buckets":[{"key":"hello"},{"key":"bye"}],"sum_other_doc_count":4}}`))
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "message", Search: "h", Limit: 5})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"hello"}) {
		t.Errorf("values = %+v %v", cat, err)
	}
	body := f.lastSearch(t)
	wantRange := `{"range":{"@timestamp":{"format":"epoch_millis","gte":` + itoa(int(r1.To.Add(-24*time.Hour).UnixMilli())) + `,"lte":` + itoa(int(r1.To.UnixMilli())) + `}}}`
	if jsonOf(t, body["aggs"]) != `{"values":{"terms":{"field":"message.keyword","size":1000}}}` || jsonOf(t, body["query"]) != wantRange {
		t.Errorf("values body = %s", jsonOf(t, body))
	}
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "tags", Range: r1, Limit: 3}); err != nil {
		t.Fatal(err)
	}
	if body := f.lastSearch(t); !strings.Contains(jsonOf(t, body), `"size":3`) || !strings.Contains(jsonOf(t, body["query"]), itoa(int(r1.From.UnixMilli()))) {
		t.Errorf("ranged body = %s", jsonOf(t, body))
	}
	for label, want := range map[string]string{
		"nope":              "invalid query: field nope is not in the mapping",
		"error.stack_trace": "invalid query: field error.stack_trace is text and has no keyword subfield; values cannot be listed",
		"log":               "invalid query: field log is not aggregatable",
	} {
		if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: label}); err == nil || err.Error() != want {
			t.Errorf("%s = %v", label, err)
		}
	}
	f.answer(500, `{}`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "tags"}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}

	f.answer(200, hitsJSON(1, "eq", shopHit))
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Limit: 50})
	if err != nil || cat.Sample == nil || cat.Sample.Fields[2].Values[0] != "payment declined" {
		t.Errorf("sample = %+v %v", cat, err)
	}
	body = f.lastSearch(t)
	wantRange = `{"range":{"@timestamp":{"format":"epoch_millis","gte":` + itoa(int(r1.To.Add(-15*time.Minute).UnixMilli())) + `,"lte":` + itoa(int(r1.To.UnixMilli())) + `}}}`
	if body["size"] != 20.0 || jsonOf(t, body["query"]) != wantRange || jsonOf(t, body["sort"]) != `[{"@timestamp":{"order":"desc","unmapped_type":"date"}}]` {
		t.Errorf("sample body = %s", jsonOf(t, body))
	}
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows}); err != nil || f.lastSearch(t)["size"] != 5.0 {
		t.Errorf("default sample = %v", err)
	}
	f.answer(200, `{"hits":[]}`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows}); !unreadable(err) {
		t.Errorf("unreadable sample = %v", err)
	}
	f.answer(500, `{}`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("sample upstream = %v", err)
	}

	g := newFake(t)
	g.resolve = `{`
	g.fieldCaps = []string{`[`}
	broken := open(t, g)
	for _, kind := range []datasource.DiscoverKind{datasource.DiscoverTables, datasource.DiscoverSampleRows, datasource.DiscoverLabels} {
		if _, err := broken.Discover(ctx, datasource.DiscoverRequest{Kind: kind}); !unreadable(err) {
			t.Errorf("broken %s = %v", kind, err)
		}
	}
}

func TestVariableValuesComeFromLabelValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(200, aggsJSON(0, `{"values":{"buckets":[{"key":"b"},{"key":"a"},{"key":"b"}]}}`))
	d := open(t, f)
	values, err := d.VariableValues(t.Context(), datasource.Query{Text: ` label_values(log.level: error and tags: "$t", service.name) `, Variables: []datasource.Variable{{Name: "t", Values: []string{"x"}}}, Filters: []datasource.AdhocFilter{{Key: "tags", Op: "=", Value: "y"}}}, r1)
	if err != nil || !reflect.DeepEqual(values, []string{"a", "b"}) {
		t.Fatalf("values = %v %v", values, err)
	}
	body := f.lastSearch(t)
	query := jsonOf(t, body["query"])
	if !strings.Contains(query, `"log.level":"error"`) || !strings.Contains(query, `"tags":"x"`) || !strings.HasSuffix(query, `{"term":{"tags":"y"}}]}}`) || jsonOf(t, body["aggs"]) != `{"values":{"terms":{"field":"service.name","size":10000}}}` {
		t.Errorf("body = %s", jsonOf(t, body))
	}
	if _, err := d.VariableValues(t.Context(), datasource.Query{Text: "label_values(message)"}, r1); err != nil {
		t.Fatal(err)
	}
	if body := f.lastSearch(t); !strings.HasPrefix(jsonOf(t, body["query"]), `{"range"`) || !strings.Contains(jsonOf(t, body["aggs"]), "message.keyword") {
		t.Errorf("plain body = %s", jsonOf(t, body))
	}

	usage := "invalid query: unsupported variable query; use label_values(field)"
	for name, tc := range map[string]struct {
		q    datasource.Query
		r    datasource.TimeRange
		want string
	}{
		"range":       {datasource.Query{Text: "label_values(tags)"}, datasource.TimeRange{From: r1.To, To: r1.From}, ""},
		"not a call":  {datasource.Query{Text: "tags"}, r1, usage},
		"empty":       {datasource.Query{Text: "label_values(a: b, )"}, r1, usage},
		"two names":   {datasource.Query{Text: "label_values(a b)"}, r1, usage},
		"bad field":   {datasource.Query{Text: "label_values(nope)"}, r1, "invalid query: field nope is not in the mapping"},
		"bad filter":  {datasource.Query{Text: "label_values(a:(, tags)"}, r1, ""},
		"bad adhoc":   {datasource.Query{Text: "label_values(tags)", Filters: []datasource.AdhocFilter{{Key: "tags", Op: "~"}}}, r1, ""},
		"bad macro":   {datasource.Query{Text: "label_values(${x:nope})", Variables: []datasource.Variable{{Name: "x", Values: []string{"a"}}}}, r1, ""},
		"many values": {datasource.Query{Text: "label_values(tags)"}, r1, "query limit exceeded: variable returned more than 10000 values"},
	} {
		if name == "many values" {
			f.answer(200, aggsJSON(0, `{"values":{"buckets":[],"sum_other_doc_count":1}}`))
		}
		_, err := d.VariableValues(t.Context(), tc.q, tc.r)
		if err == nil || (tc.want != "" && err.Error() != tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(502, `{}`)
	if _, err := d.VariableValues(t.Context(), datasource.Query{Text: "label_values(tags)"}, r1); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("upstream = %v", err)
	}
	g := newFake(t)
	g.fieldCaps = []string{`[`}
	if _, err := open(t, g).VariableValues(t.Context(), datasource.Query{Text: "label_values(tags)"}, r1); !unreadable(err) {
		t.Errorf("no mapping = %v", err)
	}
}

func TestLintPlacesProblemsInTheQueryText(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	ctx := t.Context()

	diags, err := d.Lint(ctx, "service.name: checkout and nope: 1")
	if err != nil || len(diags) != 1 || diags[0].Severity != datasource.SeverityWarning || diags[0].Message != `unknown field "nope"` || diags[0].Start != 27 || diags[0].End != 31 {
		t.Errorf("kql = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, "  kql: (")
	if err != nil || len(diags) == 0 || diags[0].Severity != datasource.SeverityError || diags[0].Start < 6 {
		t.Errorf("broken kql = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, "tags: $v")
	if err != nil {
		t.Fatal(err)
	}
	for _, diag := range diags {
		if diag.Severity != datasource.SeverityWarning {
			t.Errorf("variable diag = %+v", diag)
		}
	}
	diags, err = d.Lint(ctx, "${broken")
	if err != nil || len(diags) != 1 || diags[0].Severity != datasource.SeverityError || strings.HasPrefix(diags[0].Message, "invalid query") {
		t.Errorf("macro = %+v %v", diags, err)
	}

	f.mu.Lock()
	f.validate = func(body map[string]any) reply {
		if strings.Contains(jsonOf(t, body), "bad") {
			return reply{200, `{"valid":false,"explanations":[{"error":"org.apache.lucene.queryparser.classic.ParseException: Cannot parse 'bad:('\nmore"}]}`}
		}
		if strings.Contains(jsonOf(t, body), "vague") {
			return reply{200, `{"valid":false}`}
		}
		return reply{200, `{"valid":true}`}
	}
	f.mu.Unlock()
	diags, err = d.Lint(ctx, "lucene: bad:(")
	want := []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: "org.apache.lucene.queryparser.classic.ParseException: Cannot parse 'bad:('", Start: 8, End: 13}}
	if err != nil || !reflect.DeepEqual(diags, want) {
		t.Errorf("lucene = %+v %v", diags, err)
	}
	var validated []call
	for _, c := range f.recorded() {
		if strings.HasSuffix(c.Path, "/_validate/query") {
			validated = append(validated, c)
		}
	}
	if len(validated) != 1 || !strings.Contains(validated[0].Query, "explain=true") || jsonOf(t, validated[0].Body) != `{"query":{"query_string":{"analyze_wildcard":true,"query":"bad:("}}}` {
		t.Errorf("validate calls = %+v", validated)
	}
	if diags, err := d.Lint(ctx, "lucene: good"); err != nil || len(diags) != 0 {
		t.Errorf("good lucene = %+v %v", diags, err)
	}
	if diags, err := d.Lint(ctx, "lucene:"); err != nil || len(diags) != 0 {
		t.Errorf("empty lucene = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, `{"query":{"match":{"a":"vague"}}}`)
	if err != nil || len(diags) != 1 || diags[0].Message != "the query is not valid" || diags[0].Start != 0 || diags[0].End != 33 {
		t.Errorf("dsl = %+v %v", diags, err)
	}
	if diags, err := d.Lint(ctx, `{"size":1}`); err != nil || len(diags) != 0 {
		t.Errorf("no clause = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, `{"highlight":{},"query":{"script":{}}}`)
	if err != nil || len(diags) != 2 || diags[0].Message != `unsupported key "highlight" in the query body` || diags[0].Start != 1 || diags[0].End != 12 || !strings.HasPrefix(diags[1].Message, "scripts are not allowed") {
		t.Errorf("dsl problems = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, `{"query":`)
	if err != nil || len(diags) != 1 || diags[0].Start != 8 || diags[0].End != 9 {
		t.Errorf("dsl syntax = %+v %v", diags, err)
	}
	diags, err = d.Lint(ctx, `{"query":}`)
	if err != nil || len(diags) != 1 || !strings.HasPrefix(diags[0].Message, "query body is not valid JSON") {
		t.Errorf("dsl bad value = %+v %v", diags, err)
	}

	f.mu.Lock()
	f.validate = func(map[string]any) reply { return reply{200, `[`} }
	f.mu.Unlock()
	if _, err := d.Lint(ctx, "lucene: x"); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
	f.mu.Lock()
	f.validate = func(map[string]any) reply { return reply{403, `{}`} }
	f.mu.Unlock()
	if _, err := d.Lint(ctx, `{"query":{"match_all":{}}}`); !errors.Is(err, datasource.ErrAuthFailed) {
		t.Errorf("denied = %v", err)
	}
	g := newFake(t)
	g.fieldCaps = []string{`[`}
	if _, err := open(t, g).Lint(ctx, "a: b"); !unreadable(err) {
		t.Errorf("no mapping = %v", err)
	}
	long := newFake(t)
	long.validate = func(map[string]any) reply {
		return reply{200, `{"valid":false,"explanations":[{"error":"` + strings.Repeat("é", 150) + `"}]}`}
	}
	diags, err = open(t, long, func(o *elasticsearch.Options) { o.QueryLanguage = elasticsearch.QueryLanguageLucene }).Lint(ctx, "x")
	if err != nil || len(diags) != 1 || len(diags[0].Message) != 200 {
		t.Errorf("long = %+v %v", diags, err)
	}
}
