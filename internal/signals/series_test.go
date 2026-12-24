package signals

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

func seriesService(ds *fakeDS) *Service {
	return New(Deps{Datasources: visible{instance("prom", ds)}, Runner: &fakeRunner{}, Now: func() time.Time { return scenarioNow }})
}

func seriesAnswer(duration string) func(text string) ([]datasource.Frame, error) {
	return func(text string) ([]datasource.Frame, error) {
		if strings.HasPrefix(text, "group by (__name__)") {
			names := []datasource.Frame{{Name: "traces_span_metrics_calls_total"}}
			if duration != "" {
				names = append(names, datasource.Frame{Name: duration})
			}
			return names, nil
		}
		return []datasource.Frame{
			series(labels(serviceLabel, "checkout"), at(11, 58), 2.5, at(11, 59), 3.5, at(12, 0), "not a number"),
			series(labels(serviceLabel, "payment"), at(12, 0), 1.0),
			{Labels: labels(serviceLabel, "empty")},
			series(labels("other", "x"), at(12, 0), 9.0),
		}, nil
	}
}

func TestSeriesReadsOneServerBuiltQueryPerSignalUnderTheReadLimits(t *testing.T) {
	cases := []struct {
		signal string
		want   []string
		absent []string
	}{
		{SignalErrorRate, []string{"topk(200,", "100 *", errorSpans, " or (0 * "}, nil},
		{SignalRequestRate, []string{"topk(200,", "(rate("}, []string{"* 60"}},
		{SignalP95, []string{"histogram_quantile(0.95", "traces_span_metrics_duration_seconds_bucket", "* 1000)"}, nil},
	}
	for _, c := range cases {
		t.Run(c.signal, func(t *testing.T) {
			ds := &fakeDS{kind: "prometheus", answer: seriesAnswer("traces_span_metrics_duration_seconds_bucket")}
			got, err := seriesService(ds).Series(t.Context(), SeriesRequest{
				DatasourceUID: "prom", Signal: c.signal, From: at(11, 0), To: at(12, 0), Step: time.Minute,
			})
			if err != nil {
				t.Fatal(err)
			}
			if ds.sent() != 2 {
				t.Errorf("queries sent = %d, want the metric probe and one series read", ds.sent())
			}
			read := ds.queries[1]
			for _, part := range c.want {
				if !strings.Contains(read, part) {
					t.Errorf("query %q lacks %q", read, part)
				}
			}
			for _, part := range c.absent {
				if strings.Contains(read, part) {
					t.Errorf("query %q holds %q", read, part)
				}
			}
			if len(got.ByService["checkout"]) != 2 || got.ByService["checkout"][1].Value != 3.5 {
				t.Errorf("checkout points = %v, want the two numeric ones", got.ByService["checkout"])
			}
			if len(got.ByService["payment"]) != 1 || len(got.ByService["empty"]) != 0 {
				t.Errorf("services = %v", got.ByService)
			}
		})
	}
}

func TestALongSeriesRatesOverItsWholeStep(t *testing.T) {
	ds := &fakeDS{kind: "prometheus", answer: seriesAnswer("")}
	svc := seriesService(ds)
	req := SeriesRequest{DatasourceUID: "prom", Signal: SignalRequestRate, Service: "checkout", From: at(11, 0), To: at(12, 0), Step: time.Minute}
	if _, err := svc.Series(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ds.queries[1], "[300s]") {
		t.Errorf("a one minute step read %q, want a 5 minute rate", ds.queries[1])
	}
	req.From, req.Step = req.To.Add(-30*24*time.Hour), 21*time.Minute
	if _, err := svc.Series(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if last := ds.queries[len(ds.queries)-1]; !strings.Contains(last, "[1260s]") {
		t.Errorf("a 21 minute step read %q, want the rate over the whole step", last)
	}
}

func TestSeriesFiltersOneServiceInTheQueryAndRefusesAnyOtherName(t *testing.T) {
	ds := &fakeDS{kind: "prometheus", answer: seriesAnswer("")}
	svc := seriesService(ds)
	req := SeriesRequest{DatasourceUID: "prom", Signal: SignalRequestRate, Service: "checkout", From: at(11, 0), To: at(12, 0), Step: time.Minute}
	if _, err := svc.Series(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ds.queries[1], `service_name="checkout"`) {
		t.Errorf("query = %q, want the service matcher", ds.queries[1])
	}
	req.Service = `x"} or vector(1) #`
	if _, err := svc.Series(t.Context(), req); !errors.Is(err, ErrInvalid) {
		t.Errorf("a service name with a quote answered %v, want ErrInvalid", err)
	}
	if ds.sent() != 2 {
		t.Errorf("a refused name still sent a query: %d sent", ds.sent())
	}
}

func TestSeriesRefusesWhatItCannotRead(t *testing.T) {
	good := SeriesRequest{DatasourceUID: "prom", Signal: SignalErrorRate, From: at(11, 0), To: at(12, 0), Step: time.Minute}
	cases := []struct {
		name  string
		ds    *fakeDS
		edit  func(*SeriesRequest)
		check func(error) bool
	}{
		{"another datasource type", &fakeDS{kind: "loki"}, nil, UnsupportedDatasource},
		{"an unknown datasource", &fakeDS{kind: "prometheus"}, func(r *SeriesRequest) { r.DatasourceUID = "gone" }, NotReadable},
		{"no span metrics", &fakeDS{kind: "prometheus", answer: func(string) ([]datasource.Frame, error) { return nil, nil }}, nil, func(err error) bool { return errors.Is(err, ErrNoData) }},
		{"no duration histogram", &fakeDS{kind: "prometheus", answer: seriesAnswer("")}, func(r *SeriesRequest) { r.Signal = SignalP95 }, func(err error) bool { return errors.Is(err, ErrUnsupportedSignal) }},
		{"an unknown signal", &fakeDS{kind: "prometheus"}, func(r *SeriesRequest) { r.Signal = "cpu" }, func(err error) bool { return errors.Is(err, ErrInvalid) }},
		{"a step under a minute", &fakeDS{kind: "prometheus"}, func(r *SeriesRequest) { r.Step = time.Second }, func(err error) bool { return errors.Is(err, ErrInvalid) }},
		{"too many points", &fakeDS{kind: "prometheus"}, func(r *SeriesRequest) { r.From = r.To.Add(-30 * 24 * time.Hour) }, func(err error) bool { return errors.Is(err, ErrInvalid) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := good
			if c.edit != nil {
				c.edit(&req)
			}
			if _, err := seriesService(c.ds).Series(t.Context(), req); err == nil || !c.check(err) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestCheckSeriesNamesTheSignalAndTheDatasource(t *testing.T) {
	svc := seriesService(&fakeDS{kind: "prometheus"})
	if err := svc.CheckSeries(t.Context(), "prom", SignalErrorRate); err != nil {
		t.Errorf("a Prometheus datasource was refused: %v", err)
	}
	if err := svc.CheckSeries(t.Context(), "prom", "cpu"); !errors.Is(err, ErrInvalid) {
		t.Errorf("an unknown signal answered %v", err)
	}
	if err := svc.CheckSeries(t.Context(), "gone", SignalErrorRate); !NotReadable(err) {
		t.Errorf("an unknown datasource answered %v", err)
	}
	if got := UnavailableMessage(datasource.ErrTimeout); got == "" {
		t.Error("a timeout has no fixed message")
	}
}
