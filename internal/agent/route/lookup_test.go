package route_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/route"
)

func TestAMessageIsALookupOnlyWhenItPlainlyAsksToSeeData(t *testing.T) {
	t.Parallel()
	all := []string{"prometheus", "loki", "tempo"}
	for _, tc := range []struct {
		text              string
		home, onDashboard bool
	}{
		{"error lines from checkout", true, true},
		{"Error logs of cart, last 15 minutes", true, true},
		{"show me the error lines from pod cart-7", true, true},
		{"find the slowest traces of checkout", true, true},
		{"list the error logs of cart", true, true},
		{"give me the logs around 10:42", true, true},
		{"show me the slowest requests to checkout", true, true},
		{"show the error logs of the cart service", true, true},
		{"show the cart error logs", true, false},
		{"only the error lines", true, false},
		{"show me p99 latency by service", true, false},
		{"show me lines instead of bars", true, false},
		{"show me latency on a log scale", true, false},
		{"which pods are slowest to start", true, false},
		{"show the max in the legend", true, false},

		{"only frontend and checkout", false, false},
		{"only the ones over 500 USD", false, false},
		{"checkout health by service, last hour", false, false},
		{"find checkout", false, false},
		{"why did errors rise at 10?", false, false},
		{"how do I find the slowest traces", false, false},
		{"how many log lines mention timeout", false, false},
		{"what do the logs from checkout mean", false, false},
		{"are there logs from checkout", false, false},
		{"what is the p99 latency of cart", false, false},
		{"explain the error logs of cart", false, false},
		{"find the cause of the errors", false, false},
		{"find out which deploy raised the error rate", false, false},
		{"build a dashboard from this", false, false},
		{"build me error logs of cart", false, false},
		{"create a view that lists the error logs", false, false},
		{"make the error lines red", false, false},
		{"add the error lines from checkout", false, false},
		{"change it to show me error logs", false, false},
		{"show me a dashboard of error rates", false, false},
		{"show me a chart of error rates", false, false},
		{"show me the error panel", false, false},
		{"show me the error rate as a table", false, false},
		{"list all metrics about requests", false, false},
		{"show me the observation about checkout errors", false, false},
		{"show me the error logs and tell me what to do", false, false},
		{"hello", false, false},
		{"", false, false},
		{"show me the error logs " + strings.Repeat("of cart ", 20), false, false},
	} {
		if got := route.IsLookup(route.Message{Text: tc.text, SourceTypes: all}); got != tc.home {
			t.Errorf("%q from Home is a lookup: %v, want %v", tc.text, got, tc.home)
		}
		if got := route.IsLookup(route.Message{Text: tc.text, SourceTypes: all, OnDashboard: true}); got != tc.onDashboard {
			t.Errorf("%q about a dashboard is a lookup: %v, want %v", tc.text, got, tc.onDashboard)
		}
	}
}

func TestLogsAndTracesAreLookedUpOnlyWhereASourceHoldsThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text  string
		types []string
		want  bool
	}{
		{"show me the cart logs", []string{"prometheus"}, false},
		{"show me the cart error logs", []string{"prometheus"}, false},
		{"show me the cart logs", []string{"clickhouse"}, true},
		{"find a trace of checkout", []string{"loki"}, false},
		{"find a trace of checkout", []string{"jaeger"}, true},
		{"show me p99 latency by service", []string{"prometheus"}, true},
		{"show me p99 latency by service", nil, false},
	} {
		if got := route.IsLookup(route.Message{Text: tc.text, SourceTypes: tc.types}); got != tc.want {
			t.Errorf("%q over %v is a lookup: %v, want %v", tc.text, tc.types, got, tc.want)
		}
	}
}
