package signals

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
)

func servicesScenario() (*Service, *fakeRunner) {
	runner := &fakeRunner{
		lists: map[string]queryproxy.Services{
			"prom/metrics": {Datasource: "prom", Signal: "metrics", Field: "service_name", Services: []string{"frontend", "checkout", ""}},
			"ch/logs":      {Datasource: "ch", Signal: "logs", Field: "ServiceName", Services: []string{"checkout"}, Truncated: true},
			"ch/traces":    {Datasource: "ch", Signal: "traces", Field: "ServiceName", Services: []string{"checkout", "cart", "checkout"}},
			"tempo/traces": {Datasource: "tempo", Signal: "traces", Field: "resource.service.name", Services: []string{"cart"}},
			"x/logs":       {Datasource: "x", Signal: "logs", Field: "app", Services: []string{"frontend"}},
		},
		failures: map[string]error{"loki/logs": datasource.ErrInvalidQuery},
	}
	all := visible{
		instance("prom", listedDS{&fakeDS{kind: "prometheus"}}),
		instance("ch", listedDS{&fakeDS{kind: "clickhouse"}}),
		instance("loki", listedDS{&fakeDS{kind: "loki"}}),
		instance("tempo", listedDS{&fakeDS{kind: "tempo"}}),
		instance("es", &fakeDS{kind: "elasticsearch"}),
		instance("x", signalDS{listedDS: listedDS{&fakeDS{kind: "custom"}}, signals: []string{"logs"}}),
	}
	return New(Deps{Datasources: all, Runner: runner}), runner
}

func TestServicesMergesEveryListingByNameWidestFirst(t *testing.T) {
	t.Parallel()
	s, runner := servicesScenario()
	got, err := s.Services(context.Background(), ServicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	want := ServicesAnswer{
		Window: time.Hour,
		Services: []ServiceEntry{
			{Name: "checkout", Sources: []ServiceSource{{"ch", "logs"}, {"ch", "traces"}, {"prom", "metrics"}}, Signals: []string{"metrics", "traces", "logs"}},
			{Name: "frontend", Sources: []ServiceSource{{"prom", "metrics"}, {"x", "logs"}}, Signals: []string{"metrics", "logs"}},
			{Name: "cart", Sources: []ServiceSource{{"ch", "traces"}, {"tempo", "traces"}}, Signals: []string{"traces"}},
		},
		Truncated: true,
		Read: []SourceRead{
			{"prom", "prometheus", "metrics", "service_name", false},
			{"ch", "clickhouse", "logs", "ServiceName", true},
			{"ch", "clickhouse", "traces", "ServiceName", false},
			{"tempo", "tempo", "traces", "resource.service.name", false},
			{"x", "custom", "logs", "app", false},
		},
		Unavailable: []Unavailable{{Datasource: "loki", Signal: "logs", Code: CodeRefused, Message: "The datasource refused the read"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Services =\n%+v\nwant\n%+v", got, want)
	}
	for _, w := range runner.windows {
		if w != time.Hour {
			t.Errorf("a listing was asked for %v", w)
		}
	}

	traces, err := s.Services(context.Background(), ServicesRequest{Window: "6h", Signal: "traces"})
	if err != nil || traces.Window != 6*time.Hour || len(traces.Read) != 2 || traces.Truncated || len(traces.Unavailable) != 0 {
		t.Errorf("traces only = %+v, %v", traces, err)
	}

	lists := []queryproxy.Services{{Datasource: "a", Signal: "logs", Services: []string{"y", "x"}}}
	if cut, truncated := MergeServices(lists, 1); !truncated || len(cut) != 1 || cut[0].Name != "x" {
		t.Errorf("MergeServices = %+v, %v", cut, truncated)
	}
	for _, req := range []ServicesRequest{{Window: "7h"}, {Window: "30s"}, {Window: "soon"}, {Signal: "events"}} {
		if _, err := s.Services(context.Background(), req); !errors.Is(err, ErrInvalid) {
			t.Errorf("Services(%+v) = %v", req, err)
		}
	}
}
