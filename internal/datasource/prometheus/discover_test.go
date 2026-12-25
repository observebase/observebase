package prometheus_test

import (
	"errors"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/telemetry"
)

const metadataJSON = `{
	"http_requests_total":[{"type":"counter","help":"Requests served.","unit":""}],
	"http_request_duration_seconds":[{"type":"histogram","help":"Request latency.","unit":"seconds"}],
	"empty_metadata":[]
}`

func TestDiscoverListsMetricsWithTheirMetadata(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/label/__name__/values", 200, `{"status":"success","data":`+strs("http_requests_total", "queue_depth", "empty_metadata", "other", "http_requests_total")+`}`)
	f.on("/api/v1/metadata", func(form url.Values) reply {
		switch form.Get("metric") {
		case "":
			return ok(metadataJSON)
		case "queue_depth":
			return ok(`{"queue_depth":[{"type":"gauge","help":"Items waiting.","unit":""}]}`)
		}
		return ok(`{}`)
	})
	d := open(t, f)
	ctx := datasource.WithNow(t.Context(), t0.Add(time.Hour))
	cat, err := d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics, Metric: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	want := []datasource.Metric{
		{Name: "empty_metadata"},
		{Name: "http_requests_total", Type: "counter", Help: "Requests served."},
		{Name: "other"},
		{Name: "queue_depth", Type: "gauge", Help: "Items waiting."},
	}
	if !reflect.DeepEqual(cat.Metrics, want) || cat.Truncated {
		t.Errorf("metrics = %+v", cat)
	}
	form := f.last(t, "/api/v1/label/__name__/values").Form
	if form.Get("start") != t0Seconds || form.Get("end") != "1793966400.000" || form.Has("match[]") {
		t.Errorf("names form = %v", form)
	}
	var bulk, targeted int
	for _, c := range f.recorded() {
		if c.Path != "/api/v1/metadata" {
			continue
		}
		if c.Form.Get("limit") == "2000" {
			bulk++
		} else {
			targeted++
		}
	}
	if bulk != 1 || targeted != 3 {
		t.Errorf("metadata calls: %d bulk, %d targeted", bulk, targeted)
	}

	cat, err = d.Discover(ctx, datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics, Search: "HTTP", Limit: 1})
	if err != nil || len(cat.Metrics) != 1 || cat.Metrics[0].Name != "http_requests_total" || cat.Truncated {
		t.Errorf("search = %+v, %v", cat, err)
	}
}

func TestDiscoverReadsMetricsWhenMetadataIsMissing(t *testing.T) {
	t.Parallel()
	for name, metadata := range map[string]reply{
		"failing":    {500, `oops`},
		"unreadable": ok(`[]`),
	} {
		f := newFake(t)
		f.answer("/api/v1/label/__name__/values", 200, `{"status":"success","data":`+strs("b", "a")+`}`)
		f.answer("/api/v1/metadata", metadata.status, metadata.body)
		d := open(t, f)
		cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics, Limit: 1})
		if err != nil || !reflect.DeepEqual(cat.Metrics, []datasource.Metric{{Name: "a"}}) || !cat.Truncated {
			t.Errorf("%s: %+v, %v", name, cat, err)
		}
	}
	f := newFake(t)
	f.answer("/api/v1/label/__name__/values", 503, `{"status":"error","errorType":"unavailable","error":"down"}`)
	f.answer("/api/v1/metadata", 200, `{"status":"success","data":{}}`)
	d := open(t, f)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverMetrics}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("names down = %v", err)
	}
}

func TestDiscoverListsLabelsAndValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/labels", 200, `{"status":"success","data":`+strs("__name__", "job", "instance", "env")+`}`)
	f.answer("/api/v1/label/job/values", 200, `{"status":"success","data":`+strs("web", "api", "worker")+`}`)
	d := open(t, f)
	r := datasource.TimeRange{From: t0, To: t0.Add(time.Minute)}
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabels, Metric: "up", Range: r})
	if err != nil || !reflect.DeepEqual(cat.Labels, []string{"env", "instance", "job"}) {
		t.Errorf("labels = %+v, %v", cat, err)
	}
	form := f.last(t, "/api/v1/labels").Form
	if form.Get("match[]") != `{__name__="up"}` || form.Get("start") != t0Seconds || form.Get("end") != "1793962860.000" {
		t.Errorf("labels form = %v", form)
	}
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "job", Search: "w", Limit: 1})
	if err != nil || !reflect.DeepEqual(cat.Values, []string{"web"}) || !cat.Truncated {
		t.Errorf("values = %+v, %v", cat, err)
	}
	f.answer("/api/v1/labels", 200, `{"status":"success","data":{}}`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabels}); !unreadable(err) {
		t.Errorf("unreadable labels = %v", err)
	}
	f.answer("/api/v1/label/job/values", 500, `{"status":"error","error":"broken"}`)
	if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverLabelValues, Label: "job"}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("values down = %v", err)
	}
}

func TestDiscoverRefusesAnUnknownKindOrLabelBeforeAsking(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	for name, req := range map[string]datasource.DiscoverRequest{
		"kind":   {Kind: datasource.DiscoverKind("tables")},
		"label":  {Kind: datasource.DiscoverLabelValues, Label: "bad-label"},
		"scope":  {Kind: datasource.DiscoverInventory, Scope: "{job="},
		"blank":  {Kind: datasource.DiscoverLabelValues},
		"quoted": {Kind: datasource.DiscoverLabelValues, Label: `"job"`},
	} {
		if _, err := d.Discover(t.Context(), req); !errors.Is(err, datasource.ErrInvalidQuery) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
}

func TestDiscoverInventoryGroupsSeriesIntoFamilies(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/metadata", 200, `{"status":"success","data":`+metadataJSON+`}`)
	f.answer("/api/v1/series", 200, `{"status":"success","data":[
		{"__name__":"http_request_duration_seconds_bucket","job":"web","le":"0.1"},
		{"__name__":"http_request_duration_seconds_bucket","job":"web","le":"+Inf"},
		{"__name__":"http_request_duration_seconds_count","job":"web"},
		{"__name__":"http_requests_total","job":"web","code":"200"},
		{"__name__":"queue_depth","queue":"emails"},
		{"__name__":"queue_","x":"y"},
		{"__name__":"up","job":"web"},
		{"__name__":"go_goroutines","job":"web"},
		{"job":"nameless"}
	]}`)
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverInventory})
	if err != nil {
		t.Fatal(err)
	}
	want := []datasource.Family{
		{Name: "http_request_duration_seconds", Type: "histogram", Help: "Request latency.", Unit: "seconds", Labels: []string{"job", "le"}, Series: 3},
		{Name: "http_requests_total", Type: "counter", Help: "Requests served.", Labels: []string{"code", "job"}, Series: 1},
		{Name: "queue_", Labels: []string{"x"}, Series: 1},
		{Name: "queue_depth", Labels: []string{"queue"}, Series: 1},
	}
	if !reflect.DeepEqual(cat.Families, want) || cat.FamiliesTotal != 4 || cat.RuntimeFamilies != 2 || cat.Truncated {
		t.Errorf("inventory = %+v", cat)
	}
	form := f.last(t, "/api/v1/series").Form
	if form.Get("match[]") != `{__name__=~".+"}` || form.Get("limit") != strconv.Itoa(datasource.MaxDiscoverLimit*50+1) {
		t.Errorf("series form = %v", form)
	}

	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: `{__name__=~"up|go_.*"}`})
	if err != nil || cat.RuntimeFamilies != 0 || cat.FamiliesTotal != 6 {
		t.Errorf("a scope naming metrics keeps runtime families: %+v, %v", cat, err)
	}
	cat, err = d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverInventory, Scope: ` {job="web"} `})
	if err != nil || cat.RuntimeFamilies != 2 || f.last(t, "/api/v1/series").Form.Get("match[]") != `{job="web"}` {
		t.Errorf("a label scope = %+v, %v", cat, err)
	}
}

func TestDiscoverInventoryIsTruncatedAtItsCaps(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString(`{"status":"success","data":[`)
	total := datasource.MaxDiscoverLimit*50 + 1
	for i := range total {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"__name__":"m` + strconv.Itoa(i%(datasource.MaxDiscoverLimit+1)) + `"}`)
	}
	b.WriteString(`]}`)
	f := newFake(t)
	f.answer("/api/v1/series", 200, b.String())
	d := open(t, f)
	cat, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverInventory})
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Families) != datasource.MaxDiscoverLimit || cat.FamiliesTotal != datasource.MaxDiscoverLimit+1 || !cat.Truncated {
		t.Errorf("families %d of %d, truncated %v", len(cat.Families), cat.FamiliesTotal, cat.Truncated)
	}

	for name, rep := range map[string]reply{
		"unreadable": ok(`{}`),
		"down":       {503, `{"status":"error","error":"down"}`},
	} {
		f := newFake(t)
		f.answer("/api/v1/series", rep.status, rep.body)
		d := open(t, f)
		if _, err := d.Discover(t.Context(), datasource.DiscoverRequest{Kind: datasource.DiscoverInventory}); !errors.Is(err, datasource.ErrUnavailable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestVariableValuesReadLabelValues(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		text  string
		vars  []datasource.Variable
		label string
		match string
	}{
		"label only":    {text: "label_values(job)", label: "job"},
		"selector":      {text: ` label_values(up{env="a,b",zone=~"x|y"}, instance) `, label: "instance", match: `up{env="a,b",zone=~"x|y"}`},
		"variable":      {text: `label_values(up{env="$env"}, job)`, vars: []datasource.Variable{{Name: "env", Values: []string{"prod"}}}, label: "job", match: `up{env="prod"}`},
		"escaped quote": {text: `label_values(up{env="a\",b"}, job)`, label: "job", match: `up{env="a\",b"}`},
		"multiline":     {text: "label_values(\n  up,\n  job\n)", label: "job", match: "up"},
	} {
		f := newFake(t)
		f.answer("/api/v1/label/"+tc.label+"/values", 200, `{"status":"success","data":`+strs("b", "a", "b")+`}`)
		d := open(t, f)
		got, err := d.VariableValues(t.Context(), datasource.Query{Text: tc.text, Variables: tc.vars}, r1)
		if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
			t.Errorf("%s: values = %v, %v", name, got, err)
			continue
		}
		form := f.last(t, "/api/v1/label/"+tc.label+"/values").Form
		if form.Get("match[]") != tc.match || form.Get("start") != t0Seconds {
			t.Errorf("%s: form = %v", name, form)
		}
	}
}

func TestVariableValuesRefuseOtherQueries(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	for name, tc := range map[string]struct {
		text string
		r    datasource.TimeRange
		want string
	}{
		"query":    {"query_result(up)", r1, "invalid query: unsupported variable query; use label_values(...)"},
		"label":    {"label_values(up, 1job)", r1, "invalid query: label must match [A-Za-z_][A-Za-z0-9_]*"},
		"selector": {"label_values(up{env=}, job)", r1, "invalid query: "},
		"range":    {"label_values(job)", datasource.TimeRange{}, "invalid query: time range requires from and to"},
		"macro":    {"label_values(${, job)", r1, ""},
	} {
		if _, err := d.VariableValues(t.Context(), datasource.Query{Text: tc.text}, tc.r); !errors.Is(err, datasource.ErrInvalidQuery) || !hasPrefix(err, tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
}

func TestVariableValuesStopAtTheValueLimit(t *testing.T) {
	t.Parallel()
	many := make([]string, 10_001)
	for i := range many {
		many[i] = "v" + strconv.Itoa(i)
	}
	f := newFake(t)
	f.answer("/api/v1/label/job/values", 200, `{"status":"success","data":`+strs(many...)+`}`)
	d := open(t, f)
	_, err := d.VariableValues(t.Context(), datasource.Query{Text: "label_values(job)"}, r1)
	if !errors.Is(err, datasource.ErrLimitExceeded) || err.Error() != "query limit exceeded: variable returned 10001 values, max 10000" {
		t.Errorf("err = %v", err)
	}
	f.answer("/api/v1/label/job/values", 503, `{"status":"error","error":"down"}`)
	if _, err := d.VariableValues(t.Context(), datasource.Query{Text: "label_values(job)"}, r1); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}

func TestServicesComeFromTheFirstServiceLabelWithValues(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/labels", 200, `{"status":"success","data":`+strs("__name__", "service", "job")+`}`)
	f.answer("/api/v1/label/service/values", 200, `{"status":"success","data":[]}`)
	f.answer("/api/v1/label/job/values", 200, `{"status":"success","data":`+strs("web", "api", "cart")+`}`)
	d := open(t, f)
	got, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1, Limit: 2})
	want := datasource.ServiceList{Signal: telemetry.Metrics, Field: "job", Values: []string{"api", "cart"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("services = %+v, %v", got, err)
	}
	if form := f.last(t, "/api/v1/labels").Form; form.Get("start") != t0Seconds || form.Get("end") != "1793966400.000" {
		t.Errorf("labels form = %v", form)
	}
	if f.count("/api/v1/label/service_name/values")+f.count("/api/v1/label/app/values") != 0 {
		t.Errorf("labels the store does not have were read: %+v", f.recorded())
	}

	f.answer("/api/v1/labels", 200, `{"status":"success","data":`+strs("instance")+`}`)
	got, err = d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Metrics, Range: r1})
	if err != nil || !reflect.DeepEqual(got, datasource.ServiceList{Signal: telemetry.Metrics}) {
		t.Errorf("none = %+v, %v", got, err)
	}
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Signal: telemetry.Logs, Range: r1}); !errors.Is(err, datasource.ErrInvalidQuery) {
		t.Errorf("logs = %v", err)
	}
	f.answer("/api/v1/labels", 200, `{"status":"success","data":`+strs("app")+`}`)
	f.answer("/api/v1/label/app/values", 503, `{"status":"error","error":"down"}`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("values down = %v", err)
	}
	f.answer("/api/v1/labels", 503, `{"status":"error","error":"down"}`)
	if _, err := d.Services(t.Context(), datasource.ServiceRequest{Range: r1}); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("labels down = %v", err)
	}
}

func TestDependenciesComeFromServiceGraphMetrics(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer("/api/v1/query", 200, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"client":"web","server":"checkout"},"value":[1793966400,"12.4"]}]}}`)
	d := open(t, f)
	got, err := d.Dependencies(t.Context(), r1)
	if want := []datasource.ServiceDependency{{Parent: "web", Child: "checkout", Calls: 12}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("dependencies = %+v, %v", got, err)
	}
	if query := f.last(t, "/api/v1/query").Form.Get("query"); !strings.Contains(query, "[3600000ms]") {
		t.Errorf("query = %s", query)
	}
	f.answer("/api/v1/query", 503, `{"status":"error","error":"down"}`)
	if _, err := d.Dependencies(t.Context(), r1); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
}
