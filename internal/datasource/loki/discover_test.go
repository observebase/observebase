package loki_test

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/telemetry"
)

const appValuesPath = "/loki/api/v1/label/app/values"

func TestDiscoverListsLabelsAndTheirValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(labelsPath, 200, strs("level", "app", "env"))
	f.answer(appValuesPath, 200, strs("shop", "cart", "checkout"))
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics})
	if err != nil || !reflect.DeepEqual(cat, &datasource.Catalog{}) || len(f.recorded()) != 0 {
		t.Errorf("metrics = %+v, %v", cat, err)
	}
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Metric: `{app="shop"}`, Range: r1, Search: "e"})
	if err != nil || !reflect.DeepEqual(cat.Labels, []string{"env", "level"}) {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	if params := f.last(t, labelsPath).Params; params.Get("query") != `{app="shop"}` || params.Get("start") != "2026-11-06T11:00:00Z" {
		t.Errorf("labels params = %v", params)
	}
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "app", Limit: 2})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"cart", "checkout"}) {
		t.Errorf("values = %+v, %v", cat, err)
	}
	if params := f.last(t, appValuesPath).Params; len(params) != 0 {
		t.Errorf("values params = %v", params)
	}
	for name, req := range map[string]datasource.DiscoverRequest{
		"kind":  {Kind: datasource.DiscoverTables},
		"label": {Kind: datasource.DiscoverLabelValues, Label: "service.name"},
	} {
		if _, err := d.Discover(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(labelsPath, 200, ok(`{}`))
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabels}); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
	f.answer(labelsPath, 200, `{"status":"success"}`)
	if cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabels}); err != nil || len(cat.Labels) != 0 {
		t.Errorf("no data = %+v, %v", cat, err)
	}
	f.answer(appValuesPath, 503, `down`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "app"}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestDiscoverFallsBackToDetectedFieldValues(t *testing.T) {
	t.Parallel()
	const fieldPath = "/loki/api/v1/detected_field/trace_id/values"
	f := newFake(t)
	f.answer("/loki/api/v1/label/trace_id/values", 200, `{"status":"success"}`)
	f.answer(labelsPath, 200, strs("__stream_shard__", "job", "app"))
	f.answer(fieldPath, 200, `{"values":["b","a"]}`)
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "trace_id"})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"a", "b"}) {
		t.Errorf("values = %+v, %v", cat, err)
	}
	if q := f.last(t, fieldPath).Params.Get("query"); q != `{job=~".+"}` {
		t.Errorf("query = %q", q)
	}
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "trace_id", Metric: `{app="shop"}`}); err != nil {
		t.Fatal(err)
	}
	if q := f.last(t, fieldPath).Params.Get("query"); q != `{app="shop"}` {
		t.Errorf("query with a metric = %q", q)
	}

	for name, tc := range map[string]struct {
		labels, field reply
		kind          error
	}{
		"no labels":    {reply{200, strs("__name__")}, reply{200, `{"values":["x"]}`}, nil},
		"not enabled":  {reply{200, strs("app")}, reply{404, `not found`}, nil},
		"field down":   {reply{200, strs("app")}, reply{500, `boom`}, datasource.ErrUnavailable},
		"field broken": {reply{200, strs("app")}, reply{200, `{"values":{}}`}, errUnreadable},
		"labels down":  {reply{503, `down`}, reply{200, `{"values":[]}`}, datasource.ErrUnavailable},
	} {
		g := newFake(t)
		g.answer("/loki/api/v1/label/trace_id/values", 200, ok(`[]`))
		g.answer(labelsPath, tc.labels.status, tc.labels.body)
		g.answer(fieldPath, tc.field.status, tc.field.body)
		cat, err := open(t, g).Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "trace_id"})
		if tc.kind != nil {
			if !isKind(err, tc.kind) {
				t.Errorf("%s: err = %v", name, err)
			}
			continue
		}
		if err != nil || len(cat.Values) != 0 {
			t.Errorf("%s: %+v, %v", name, cat, err)
		}
	}
}

func TestDiscoverSamplesTheNewestLines(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(labelsPath, 200, strs("__stream_shard__", "service_name", "app"))
	f.answer(rangePath, 200, streams(
		streamJSON(`{"service_name":"shop","level":"warn"}`, entry{t0.Add(-time.Second), "slow"}, entry{t0.Add(-3 * time.Second), "old"}),
		streamJSON(`{"app":"cart"}`, entry{t0.Add(-2 * time.Second), "added"}),
	))
	d := open(t, f)
	ctx := datasource.WithNow(t.Context(), t0)
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Limit: 2})
	if err != nil || cat.Sample == nil {
		t.Fatalf("sample = %+v, %v", cat, err)
	}
	params := f.last(t, rangePath).Params
	if params.Get("query") != `{service_name=~".+"}` || params.Get("limit") != "2" || params.Get("start") != "2026-11-06T10:45:00Z" || params.Get("end") != "2026-11-06T11:00:00Z" {
		t.Errorf("params = %v", params)
	}
	var names []string
	for _, field := range cat.Sample.Fields {
		names = append(names, field.Name)
	}
	if !reflect.DeepEqual(names, []string{"Time", "Body", "level", "app", "level", "service_name"}) {
		t.Errorf("columns = %v", names)
	}
	if !reflect.DeepEqual(column(t, *cat.Sample, "Body"), []any{"slow", "added"}) || !reflect.DeepEqual(column(t, *cat.Sample, "app"), []any{nil, "cart"}) {
		t.Errorf("sample = %+v", cat.Sample.Fields)
	}

	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Table: ` {app="cart"} `, Limit: 50}); err != nil {
		t.Fatal(err)
	}
	if params := f.last(t, rangePath).Params; params.Get("query") != `{app="cart"}` || params.Get("limit") != "20" {
		t.Errorf("table params = %v", params)
	}
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows}); err != nil || f.last(t, rangePath).Params.Get("limit") != "5" {
		t.Errorf("default limit = %v", err)
	}
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Table: "logs"}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("a table name = %v", err)
	}
	f.answer(labelsPath, 200, strs("__stream_shard__"))
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows})
	if err != nil || !reflect.DeepEqual(cat.Sample, &datasource.Frame{}) {
		t.Errorf("nothing to sample = %+v, %v", cat, err)
	}
	f.answer(labelsPath, 503, `down`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("labels down = %v", err)
	}
	f.answer(rangePath, 503, `down`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverSampleRows, Table: "{a=\"b\"}"}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("lines down = %v", err)
	}
}

func TestDiscoverInventoryCountsStreamsPerLabel(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/loki/api/v1/series", 200, ok(`[{"app":"shop","level":"error","__stream_shard__":"1"},{"app":"cart"}]`))
	d := open(t, f)
	ctx := datasource.WithNow(t.Context(), t0)
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: ` {app=~".+"}`})
	want := &datasource.Catalog{Families: []datasource.Family{{Name: "app", Type: "label", Series: 2}, {Name: "level", Type: "label", Series: 1}}, FamiliesTotal: 2}
	if err != nil || !reflect.DeepEqual(cat, want) {
		t.Errorf("inventory = %+v, %v", cat, err)
	}
	if params := f.last(t, "/loki/api/v1/series").Params; params.Get("match[]") != `{app=~".+"}` || params.Get("start") != "2026-11-06T10:00:00Z" {
		t.Errorf("params = %v", params)
	}
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: "app"}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("bad scope = %v", err)
	}
	f.answer("/loki/api/v1/series", 200, ok(`{}`))
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: "{}"}); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
	f.answer("/loki/api/v1/series", 503, `down`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: "{}"}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestVariableValuesReadLabelValues(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		text  string
		vars  []datasource.Variable
		query string
	}{
		"label":    {text: "label_values(app)"},
		"selector": {text: ` label_values({env="a,b"}, app) `, query: `{env="a,b"}`},
		"raw":      {text: "label_values({env=`a,b`, x=\"\\\"\"}, app)", query: "{env=`a,b`, x=\"\\\"\"}"},
		"variable": {text: `label_values({env="$env"}, app)`, vars: []datasource.Variable{{Name: "env", Values: []string{"prod"}}}, query: `{env="prod"}`},
	} {
		f := newFake(t)
		f.answer(appValuesPath, 200, strs("b", "a", "b"))
		got, err := open(t, f).VariableValues(t.Context(), datasource.Query{Text: tc.text, Variables: tc.vars}, r1)
		if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Errorf("%s: %v, %v", name, got, err)
			continue
		}
		params := f.last(t, appValuesPath).Params
		if params.Get("query") != tc.query || params.Get("start") != "2026-11-06T11:00:00Z" {
			t.Errorf("%s: params = %v", name, params)
		}
	}
	f := newFake(t)
	d := open(t, f)
	for name, tc := range map[string]struct {
		text string
		r    datasource.TimeRange
		want string
	}{
		"other":    {"query_result(x)", r1, "invalid query: unsupported variable query; use label_values(label) or label_values({selector}, label)"},
		"label":    {"label_values({a=\"b\"}, 9x)", r1, "invalid query: label must match"},
		"no range": {"label_values(app)", datasource.TimeRange{}, "invalid query: time range requires from and to"},
		"macro":    {"label_values(${)", r1, "invalid query: "},
	} {
		if _, err := d.VariableValues(t.Context(), datasource.Query{Text: tc.text}, tc.r); !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	many := make([]string, 10_001)
	for i := range many {
		many[i] = "v" + strconv.Itoa(i)
	}
	f.answer(appValuesPath, 200, strs(many...))
	if _, err := d.VariableValues(t.Context(), datasource.Query{Text: "label_values(app)"}, r1); !hasPrefix(err, "query limit exceeded: variable returned 10001 values, max 10000") {
		t.Errorf("many = %v", err)
	}
	f.answer(appValuesPath, 503, `down`)
	if _, err := d.VariableValues(t.Context(), datasource.Query{Text: "label_values(app)"}, r1); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestServicesComeFromTheFirstServiceLabelWithValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/loki/api/v1/label/service_name/values", 200, strs("shop", "cart", "ads"))
	d := open(t, f)
	got, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 2})
	if err != nil || !reflect.DeepEqual(got, datasource.ServiceList{Signal: telemetry.Logs, Field: "service_name", Values: []string{"ads", "cart"}}) {
		t.Errorf("services = %+v, %v", got, err)
	}

	f.answer("/loki/api/v1/label/service_name/values", 200, ok(`[]`))
	f.answer(labelsPath, 200, strs("app", "job"))
	f.answer("/loki/api/v1/label/app/values", 200, ok(`[]`))
	f.answer("/loki/api/v1/label/job/values", 200, strs("shop/api"))
	got, err = d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 10})
	if err != nil || !reflect.DeepEqual(got, datasource.ServiceList{Signal: telemetry.Logs, Field: "job", Values: []string{"shop/api"}}) {
		t.Errorf("job = %+v, %v", got, err)
	}
	if len(f.all("/loki/api/v1/label/service/values")) != 0 {
		t.Error("a label the store does not have was read")
	}
	f.answer("/loki/api/v1/label/job/values", 200, ok(`[]`))
	got, err = d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 10})
	if err != nil || !reflect.DeepEqual(got, datasource.ServiceList{Signal: telemetry.Logs, Field: "service_name", Values: []string{}}) {
		t.Errorf("none = %+v, %v", got, err)
	}
	f.answer("/loki/api/v1/label/app/values", 503, `down`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 10}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("app down = %v", err)
	}
	f.answer(labelsPath, 503, `down`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 10}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("labels down = %v", err)
	}
	f.answer("/loki/api/v1/label/service_name/values", 503, `down`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 10}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("service_name down = %v", err)
	}
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Traces}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("traces = %v", err)
	}
}
