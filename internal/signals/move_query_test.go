package signals

import (
	"testing"
	"time"
)

func TestAMoveCarriesTheQueryOfTheSpanMetricsItWasReadFrom(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		present map[string]bool
		want    map[Measure]string
	}{
		{
			name:    "the connector's milliseconds histogram",
			present: map[string]bool{"traces_span_metrics_calls_total": true, "traces_span_metrics_duration_milliseconds_bucket": true},
			want: map[Measure]string{
				MeasureRequests: `sum(rate(traces_span_metrics_calls_total{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m]))`,
				MeasureErrors:   `sum(rate(traces_span_metrics_calls_total{service_name="checkout",span_kind="SPAN_KIND_SERVER",status_code="STATUS_CODE_ERROR"}[5m])) * 60`,
				MeasureLatency:  `histogram_quantile(0.95, sum by (le) (rate(traces_span_metrics_duration_milliseconds_bucket{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m])))`,
			},
		},
		{
			name:    "the connector's seconds histogram",
			present: map[string]bool{"traces_span_metrics_calls_total": true, "traces_span_metrics_duration_seconds_bucket": true},
			want: map[Measure]string{
				MeasureLatency: `histogram_quantile(0.95, sum by (le) (rate(traces_span_metrics_duration_seconds_bucket{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m]))) * 1000`,
			},
		},
		{
			name:    "the older processor's latency histogram",
			present: map[string]bool{"traces_spanmetrics_calls_total": true, "traces_spanmetrics_latency_bucket": true},
			want: map[Measure]string{
				MeasureRequests: `sum(rate(traces_spanmetrics_calls_total{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m]))`,
				MeasureLatency:  `histogram_quantile(0.95, sum by (le) (rate(traces_spanmetrics_latency_bucket{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m])))`,
			},
		},
		{
			name:    "the unprefixed names",
			present: map[string]bool{"calls_total": true, "duration_milliseconds_bucket": true},
			want: map[Measure]string{
				MeasureErrors:  `sum(rate(calls_total{service_name="checkout",span_kind="SPAN_KIND_SERVER",status_code="STATUS_CODE_ERROR"}[5m])) * 60`,
				MeasureLatency: `histogram_quantile(0.95, sum by (le) (rate(duration_milliseconds_bucket{service_name="checkout",span_kind="SPAN_KIND_SERVER"}[5m])))`,
			},
		},
		{
			name:    "calls without a histogram",
			present: map[string]bool{"calls_total": true},
			want:    map[Measure]string{MeasureLatency: ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			picked, ok := pickSpanMetrics(tt.present)
			if !ok {
				t.Fatalf("no family picked for %v", tt.present)
			}
			for measure, want := range tt.want {
				if got := picked.moveQuery("checkout", measure); got != want {
					t.Errorf("%s:\n got %s\nwant %s", measure, got, want)
				}
			}
		})
	}
}

func TestAServiceNameIsQuotedInTheMoveQuery(t *testing.T) {
	t.Parallel()
	picked, _ := pickSpanMetrics(map[string]bool{"calls_total": true})
	if got, want := picked.moveQuery(`a"b`, MeasureRequests), `sum(rate(calls_total{service_name="a\"b",span_kind="SPAN_KIND_SERVER"}[5m]))`; got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestRankSetsTheQueryOnlyOnMovesReadFromSpanMetrics(t *testing.T) {
	t.Parallel()
	services := []ServiceReading{{Service: "checkout", Current: Window{Calls: 7200, Errors: 120}, Previous: Window{Calls: 1800, Errors: 5}}}
	picked, _ := pickSpanMetrics(map[string]bool{"traces_span_metrics_calls_total": true})
	prom := Reading{Datasource: "prom", Mid: t0.Add(-time.Hour), To: t0, Services: services, spans: picked}
	other := Reading{Datasource: "ch", Mid: t0.Add(-time.Hour), To: t0, Services: []ServiceReading{{Service: "cart", Current: Window{Calls: 7200}, Previous: Window{Calls: 1800}}}}
	moves := Rank([]Reading{prom, other}, 10)
	if len(moves) == 0 {
		t.Fatal("no moves")
	}
	for _, m := range moves {
		switch m.Datasource {
		case "prom":
			if m.Query == "" {
				t.Errorf("%s %s has no query", m.Datasource, m.Measure)
			}
		case "ch":
			if m.Query != "" {
				t.Errorf("%s %s has query %q", m.Datasource, m.Measure, m.Query)
			}
		}
	}
}
