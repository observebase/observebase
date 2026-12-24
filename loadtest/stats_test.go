package main

import (
	"reflect"
	"testing"
	"time"
)

func TestARecorderReportsNearestRankQuantilesAndClassifiesFailures(t *testing.T) {
	t.Parallel()
	r := newRecorder()
	if r.Quantile(0.5) != 0 || r.Max() != 0 {
		t.Fatalf("an empty recorder has a quantile")
	}
	for _, ms := range []int{50, 10, 40, 20, 30} {
		r.Observe(time.Duration(ms) * time.Millisecond)
	}
	for q, want := range map[float64]int{0: 10, 0.2: 10, 0.21: 20, 0.5: 30, 0.95: 50, 1: 50} {
		if got := r.Quantile(q); got != time.Duration(want)*time.Millisecond {
			t.Errorf("Quantile(%v) = %v, want %dms", q, got, want)
		}
	}
	r.Fail(0, "")
	r.Fail(503, "busy")
	r.Fail(500, "")
	r.Fail(429, "rate_limited")
	r.Fail(429, "rate_limited")
	r.Fail(404, "not_found")
	got := []int{r.Count(), r.Failures(), r.Total(), r.ServerErrors(), r.TooMany(), r.OtherClientErrors()}
	if want := []int{5, 6, 11, 3, 2, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("counts = %v, want %v", got, want)
	}
	if want := map[string]int{"busy": 1, "rate_limited": 2, "not_found": 1}; !reflect.DeepEqual(r.Codes(), want) {
		t.Errorf("codes = %v", r.Codes())
	}
	other := newRecorder()
	other.Observe(time.Second)
	other.Fail(404, "not_found")
	m := merge(r, other)
	if m.Count() != 6 || m.Max() != time.Second || m.Statuses()[404] != 2 || m.Codes()["not_found"] != 2 {
		t.Errorf("merge = %d %v %v %v", m.Count(), m.Max(), m.Statuses(), m.Codes())
	}
}

func TestTheErrorLogKeepsAFewDistinctMessagesPerToolAndCode(t *testing.T) {
	t.Parallel()
	l := newErrorLog()
	for _, msg := range []string{"a", "a", "", "b", "c", "d"} {
		l.Add("query_instant", "tool_error", msg)
	}
	l.Add("get_dashboard", "rpc_-32603", "boom")
	l.Add("get_dashboard", "http_500", "")
	want := []errorSample{
		{Tool: "get_dashboard", Code: "http_500", Count: 1},
		{Tool: "get_dashboard", Code: "rpc_-32603", Count: 1, Messages: []string{"boom"}},
		{Tool: "query_instant", Code: "tool_error", Count: 6, Messages: []string{"a", "b", "c"}},
	}
	if got := l.Samples(); !reflect.DeepEqual(got, want) {
		t.Errorf("Samples = %+v", got)
	}
}
