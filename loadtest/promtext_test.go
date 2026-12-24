package main

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

const exposition = `# HELP observebase_http_request_duration_seconds x
# TYPE observebase_http_request_duration_seconds histogram
observebase_http_request_duration_seconds_bucket{route="/p",status="200",le="0.1"} 2
observebase_http_request_duration_seconds_bucket{route="/p",status="200",le="0.5"} 6
observebase_http_request_duration_seconds_bucket{route="/p",status="200",le="+Inf"} 8
observebase_http_request_duration_seconds_bucket{route="/p",status="500",le="+Inf"} 3
observebase_proxy_cache_total{result="hit"} 30
observebase_proxy_cache_total{result="miss"} 10
process_resident_memory_bytes 1e+06
weird{msg="a \"quoted\" \\ value\nnext", empty=""} -Inf 1700000000
broken{unterminated="x} 1
broken{novalue="x"}
broken{noquote=x} 1
nolabels NaN
justname
bad_value{a="b"} twelve
`

func TestTheExpositionParserReadsSamplesAndSkipsBrokenLines(t *testing.T) {
	t.Parallel()
	samples := parseExposition(strings.NewReader(exposition))
	if len(samples) != 9 {
		t.Fatalf("%d samples: %+v", len(samples), samples)
	}
	weird := samples[7]
	if weird.name != "weird" || !math.IsInf(weird.value, -1) || !reflect.DeepEqual(weird.labels, map[string]string{"msg": "a \"quoted\" \\ value\nnext", "empty": ""}) {
		t.Errorf("weird = %+v", weird)
	}
	if s := samples[8]; s.name != "nolabels" || !math.IsNaN(s.value) || len(s.labels) != 0 {
		t.Errorf("nolabels = %+v", s)
	}
	if got := sumOf(samples, "observebase_proxy_cache_total", nil); got != 40 {
		t.Errorf("sum = %v", got)
	}
	if got := sumOf(samples, "observebase_proxy_cache_total", map[string]string{"result": "hit"}); got != 30 {
		t.Errorf("hits = %v", got)
	}
	want := map[float64]float64{0.1: 2, 0.5: 6, math.Inf(1): 8}
	if got := buckets(samples, "observebase_http_request_duration_seconds", map[string]string{"status": "200"}); !reflect.DeepEqual(got, want) {
		t.Errorf("buckets = %v", got)
	}
	if _, ok := parseLine("x{le=\"1\"} "); ok {
		t.Errorf("a line without a value parsed")
	}
	if _, ok := parseLine("x} {"); ok {
		t.Errorf("a line with braces reversed parsed")
	}
}

func TestHistogramQuantileInterpolatesWithinABucket(t *testing.T) {
	t.Parallel()
	delta := map[float64]float64{0.1: 2, 0.5: 6, math.Inf(1): 8}
	cases := []struct {
		q     float64
		delta map[float64]float64
		want  float64
	}{
		{0.25, delta, 0.1},
		{0.5, delta, 0.1 + 0.4*(4-2)/(6-2)},
		{0.95, delta, 0.5},
		{0.1, map[float64]float64{1: 0, 2: 5}, 1 + 1*(0.5-0)/(5-0)},
		{0.5, map[float64]float64{1: 4, 2: 4}, 0.5},
		{0, map[float64]float64{1: 0, 2: 5}, 1},
		{1.5, map[float64]float64{1: 4, 2: 4}, 2},
		{1, map[float64]float64{1: 4, 2: 4}, 1},
	}
	for _, c := range cases {
		if got := histogramQuantile(c.q, c.delta); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("histogramQuantile(%v, %v) = %v, want %v", c.q, c.delta, got, c.want)
		}
	}
	for _, empty := range []map[float64]float64{{}, {1: 0}} {
		if got := histogramQuantile(0.5, empty); !math.IsNaN(got) {
			t.Errorf("empty = %v", got)
		}
	}
}

func TestDeltasSkipServersWithoutBothScrapes(t *testing.T) {
	t.Parallel()
	before := [][]sample{
		{{name: "c", value: 10}, {name: "h_bucket", labels: map[string]string{"le": "1"}, value: 1}, {name: "h_bucket", labels: map[string]string{"le": "x"}, value: 1}},
		nil,
		{{name: "c", value: 1}},
	}
	after := [][]sample{
		{{name: "c", value: 15}, {name: "h_bucket", labels: map[string]string{"le": "1"}, value: 4}},
		{{name: "c", value: 100}},
		{{name: "c", value: 3}},
		{{name: "c", value: 1000}},
	}
	if got := counterDelta(before, after, "c", nil); got != 7 {
		t.Errorf("counterDelta = %v", got)
	}
	if got := histogramDelta(before, after, "h", nil); !reflect.DeepEqual(got, map[float64]float64{1: 3}) {
		t.Errorf("histogramDelta = %v", got)
	}
	if got := memoryPerStream(before, after, 0); !math.IsNaN(got) {
		t.Errorf("memory with no streams = %v", got)
	}
}

func TestScrapingReadsMetricsAndTracksGaugeMaxima(t *testing.T) {
	t.Parallel()
	hit := make(chan struct{}, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("observebase_datasource_slots_in_use{datasource=\"prom\"} 5\n"))
		hit <- struct{}{}
	}))
	defer srv.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	defer down.Close()
	good := scraper{client: srv.Client(), baseURL: srv.URL}
	samples, err := good.scrape(context.Background())
	<-hit
	if err != nil || len(samples) != 1 || samples[0].value != 5 {
		t.Fatalf("scrape = %+v, %v", samples, err)
	}
	if _, err := (scraper{client: down.Client(), baseURL: down.URL}).scrape(context.Background()); err == nil || err.Error() != "scrape "+down.URL+": status 404" {
		t.Errorf("404 err = %v", err)
	}
	if _, err := (scraper{client: down.Client(), baseURL: "http://127.0.0.1:1"}).scrape(context.Background()); err == nil || !strings.HasPrefix(err.Error(), "scrape http://127.0.0.1:1: ") {
		t.Errorf("unreachable err = %v", err)
	}
	if _, err := (scraper{client: down.Client(), baseURL: "http://bad host"}).scrape(context.Background()); err == nil {
		t.Errorf("a bad URL scraped")
	}
	tracker, stop := trackGauges(context.Background(), []scraper{good, {client: down.Client(), baseURL: down.URL}},
		[]gaugeQuery{{key: "slots", name: "observebase_datasource_slots_in_use", labels: map[string]string{"datasource": "prom"}}}, time.Millisecond)
	<-hit
	<-hit
	stop()
	if got := tracker.get("slots#0"); got != 5 {
		t.Errorf("slots#0 = %v", got)
	}
	if got := tracker.get("slots#1"); got != 0 {
		t.Errorf("slots#1 = %v", got)
	}
	g := newGaugeMax()
	g.observe("k", 3)
	g.observe("k", 1)
	if g.get("k") != 3 {
		t.Errorf("gauge max = %v", g.get("k"))
	}
}
