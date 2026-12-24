package tempo_test

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/tempo"
	"github.com/observebase/observebase/pkg/telemetry"
)

const (
	tagsPath     = "/api/v2/search/tags"
	servicesPath = "/api/v2/search/tag/resource.service.name/values"
	namesPath    = "/api/v2/search/tag/name/values"
	tagsJSON     = `{"scopes":[{"name":"intrinsic","tags":["status","name"]},{"name":"resource","tags":["service.name"]},{"name":"span","tags":["http.method","http.method"]}]}`
)

func tagValues(values ...string) string {
	parts := make([]string, len(values))
	for i, v := range values {
		parts[i] = `{"type":"string","value":` + strconv.Quote(v) + `}`
	}
	return `{"tagValues":[` + strings.Join(parts, ",") + `]}`
}

func TestDiscoverListsScopedTagsAndTheirValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(tagsPath, 200, tagsJSON)
	f.answer(servicesPath, 200, tagValues("frontend", "checkout", "cart"))
	d := open(t, f)
	ctx := datasource.WithNow(t.Context(), t0.Add(time.Hour))
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Metric: checkoutFilter})
	if err != nil || !reflect.DeepEqual(cat.Labels, []string{"name", "resource.service.name", "span.http.method", "status"}) {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	want := url.Values{"q": {checkoutFilter}, "start": {"1793962800"}, "end": {"1793966400"}}
	if params := f.last(t, tagsPath).Params; !reflect.DeepEqual(params, want) {
		t.Errorf("params = %v", params)
	}
	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: tempo.ServiceTag, Search: "C", Limit: 1, Range: datasource.TimeRange{From: t0, To: t0.Add(90 * time.Second)}})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"cart"}) {
		t.Errorf("values = %+v, %v", cat, err)
	}
	if params := f.last(t, servicesPath).Params; params.Get("end") != "1793962890" || params.Has("q") {
		t.Errorf("values params = %v", params)
	}
	for name, req := range map[string]datasource.DiscoverRequest{
		"kind":  {Kind: datasource.DiscoverMetrics},
		"tag":   {Kind: datasource.DiscoverLabelValues, Label: "span.http method"},
		"range": {Kind: datasource.DiscoverLabels, Range: datasource.TimeRange{From: t0}},
	} {
		if _, err := d.Discover(ctx, req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.answer(tagsPath, 200, `{"scopes":{}}`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabels}); !unreadable(err) {
		t.Errorf("unreadable tags = %v", err)
	}
	f.answer(servicesPath, 503, `down`)
	if _, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: tempo.ServiceTag}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("values down = %v", err)
	}
	if _, err := d.VariableValues(ctx, datasource.Query{Text: "x"}, r1); !hasPrefix(err, "invalid query: query variables are not supported by tempo") {
		t.Errorf("variables = %v", err)
	}
}

func TestDiscoverTablesSamplesEachServicesSpanNames(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(tagsPath, 200, tagsJSON)
	f.answer(servicesPath, 200, tagValues("payments", "checkout", `odd"one`, "checkout"))
	f.on(namesPath, func(params url.Values) reply {
		switch params.Get("q") {
		case `{ resource.service.name = "checkout" }`:
			return reply{200, tagValues("POST /checkout", "charge", "charge")}
		case `{ resource.service.name = "odd\"one" }`:
			return reply{500, `boom`}
		}
		return reply{200, tagValues("authorize")}
	})
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Range: r1})
	if err != nil || cat.Sample == nil {
		t.Fatalf("catalog = %+v, %v", cat, err)
	}
	services := column(t, *cat.Sample, "service")
	names := column(t, *cat.Sample, "span_name")
	if !reflect.DeepEqual(services, []any{"checkout", "checkout", `odd"one`, "payments"}) || !reflect.DeepEqual(names, []any{"POST /checkout", "charge", nil, "authorize"}) {
		t.Errorf("sample = %v %v", services, names)
	}
	if !reflect.DeepEqual(cat.Notes, []string{"span names were not read for 1 of 3 services: Tempo returned an error or did not answer in time"}) || cat.Truncated {
		t.Errorf("notes = %v, truncated %v", cat.Notes, cat.Truncated)
	}
	if !reflect.DeepEqual(cat.Labels, []string{"name", "resource.service.name", "span.http.method", "status"}) {
		t.Errorf("labels = %v", cat.Labels)
	}

	var many, ops []string
	for i := range 31 {
		many = append(many, "s"+strconv.Itoa(100+i))
	}
	for i := range 51 {
		ops = append(ops, "op"+strconv.Itoa(100+i))
	}
	f.answer(servicesPath, 200, tagValues(many...))
	f.answer(namesPath, 200, tagValues(ops...))
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Range: r1})
	if err != nil || !cat.Truncated || len(column(t, *cat.Sample, "service")) != 30*50 {
		t.Errorf("capped = %+v, %v", cat.Truncated, err)
	}
	f.answer(servicesPath, 503, `down`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Range: r1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("services down = %v", err)
	}
	f.answer(tagsPath, 503, `down`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverTables, Range: r1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("tags down = %v", err)
	}
}

func TestServicesAreTheServiceNameTagValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(servicesPath, 200, tagValues("payments", "checkout", "cart"))
	d := open(t, f)
	got, err := d.Services(t.Context(), datasource.ServiceRequest{Limit: 2})
	want := datasource.ServiceList{Signal: telemetry.Traces, Field: "resource.service.name", Values: []string{"cart", "checkout"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("services = %+v, %v", got, err)
	}
	if params := f.last(t, servicesPath).Params; len(params) != 0 {
		t.Errorf("an unbounded request sent %v", params)
	}
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1}); err != nil || f.last(t, servicesPath).Params.Get("start") != "1793962800" {
		t.Errorf("bounded = %v, %v", f.last(t, servicesPath).Params, err)
	}
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Metrics}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("metrics = %v", err)
	}
	f.answer(servicesPath, 503, `down`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestLintChecksBracketsStringsAndASpanset(t *testing.T) {
	t.Parallel()
	d := open(t, newFake(t))
	for name, tc := range map[string]struct {
		query string
		want  []datasource.Diagnostic
	}{
		"fine":       {`{ .a = "}" } | count() > 2`, []datasource.Diagnostic{}},
		"escaped":    {`{ .a = "x\"}" && .b = ` + "`}`" + ` }`, []datasource.Diagnostic{}},
		"trace id":   {traceA, []datasource.Diagnostic{}},
		"variable":   {`{ .a = "$v" }`, []datasource.Diagnostic{}},
		"extra":      {`{ .a = 1 }}`, []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: `unexpected "}"`, Start: 10, End: 11}}},
		"crossed":    {`{ (.a = 1 }`, []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: `unexpected "}"`, Start: 10, End: 11}}},
		"unclosed":   {`{ .a = [1`, []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: `unclosed "["`, Start: 7, End: 8}}},
		"no spanset": {`.a = 1`, []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: `a Tempo query needs a trace id or a TraceQL query such as {resource.service.name="checkout"}`, Start: 0, End: 6}}},
		"backtick":   {"{ .a = `x }", []datasource.Diagnostic{{Severity: datasource.SeverityError, Message: "unterminated raw string at offset 7"}}},
		"in a var":   {`$query`, []datasource.Diagnostic{{Severity: datasource.SeverityWarning, Message: `could not lint around a variable: a Tempo query needs a trace id or a TraceQL query such as {resource.service.name="checkout"}`, Start: 0, End: 6}}},
	} {
		got, err := d.Lint(t.Context(), tc.query)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: diagnostics = %+v, %v", name, got, err)
		}
	}
	got, err := d.Lint(t.Context(), `{ .a = "x }`)
	if err != nil || len(got) != 1 || got[0].Severity != datasource.SeverityError {
		t.Errorf("unterminated = %+v, %v", got, err)
	}
}
