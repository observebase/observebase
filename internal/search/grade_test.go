package search

import (
	"reflect"
	"slices"
	"testing"
)

func TestNewAskKeepsContentWordsAndMetricShapedTokens(t *testing.T) {
	t.Parallel()
	got := NewAsk(AskInput{
		Text:        "Please create a Node Exporter dashboard for node_cpu_seconds_total and up, p99",
		MetricNames: []string{"http_requests_total_bucket", " "},
		Selectors:   []string{`{service_name="checkout", env="prod"}`},
		Services:    []string{"cart"},
	})
	want := Ask{
		Words:     []string{"node", "exporter", "up", "p99"},
		Metrics:   []string{"http_requests_total", "node_cpu_seconds_total"},
		Services:  []string{"cart", "checkout"},
		Selectors: []string{"service_name=checkout", "env=prod"},
	}
	want.Words = []string{"node", "exporter", "p99"}
	if !reflect.DeepEqual(got.Words, want.Words) || !slices.Equal(got.Services, want.Services) || !slices.Equal(got.Selectors, want.Selectors) {
		t.Errorf("ask = %+v\nwant  %+v", got, want)
	}
	if !slices.Equal(got.Metrics, []string{"http_requests_total", "node_cpu_seconds_total"}) {
		t.Errorf("metrics = %v", got.Metrics)
	}
	if got.Empty() {
		t.Error("an ask with words is not empty")
	}
}

func TestNewAskCapsWordsAndSplitsOddTokens(t *testing.T) {
	t.Parallel()
	long := NewAsk(AskInput{Text: "aa bb cc dd ee ff gg hh ii jj kk ll mm nn"})
	if len(long.Words) != MaxAskWords {
		t.Errorf("words = %v", long.Words)
	}
	odd := NewAsk(AskInput{Text: "a x_y ab:cd Größe"})
	if !slices.Equal(odd.Words, []string{"ab", "cd", "größe"}) {
		t.Errorf("words = %v", odd.Words)
	}
	if !NewAsk(AskInput{Text: "create a dashboard"}).Empty() {
		t.Error("a request of stop words is empty")
	}
}

func TestGradeSameRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		ask  Ask
		c    Candidate
		want Grade
	}{
		{
			"the node exporter example",
			Ask{Words: []string{"node", "exporter"}},
			Candidate{Kind: KindDashboard, DataPanels: 40, TitleWords: []string{"node", "exporter"}, BodyWords: []string{"node", "exporter"}},
			GradeSame,
		},
		{
			"three or more metrics and 60 percent of them",
			Ask{Metrics: []string{"a_x", "b_x", "c_x", "d_x", "e_x"}},
			Candidate{Kind: KindDashboard, DataPanels: 1, MatchedMetrics: []string{"a_x", "b_x", "c_x"}},
			GradeSame,
		},
		{
			"three metrics and 40 percent is only related",
			Ask{Metrics: []string{"a_x", "b_x", "c_x", "d_x", "e_x"}},
			Candidate{Kind: KindDashboard, DataPanels: 1, MatchedMetrics: []string{"a_x", "b_x"}},
			GradeRelated,
		},
		{
			"one metric all matched with half the title",
			Ask{Words: []string{"load", "host"}, Metrics: []string{"node_load1"}},
			Candidate{Kind: KindDashboard, DataPanels: 1, TitleWords: []string{"load"}, BodyWords: []string{"load"}, MatchedMetrics: []string{"node_load1"}},
			GradeSame,
		},
		{
			"one metric all matched with every service",
			Ask{Services: []string{"cart"}, Metrics: []string{"node_load1"}},
			Candidate{Kind: KindDashboard, DataPanels: 1, MatchedServices: []string{"cart"}, MatchedMetrics: []string{"node_load1"}},
			GradeSame,
		},
		{
			"one metric all matched alone",
			Ask{Words: []string{"load", "host"}, Metrics: []string{"node_load1"}},
			Candidate{Kind: KindDashboard, DataPanels: 1, MatchedMetrics: []string{"node_load1"}},
			GradeRelated,
		},
		{
			"every title word on a dashboard with four data panels",
			Ask{Words: []string{"checkout", "latency"}},
			Candidate{Kind: KindDashboard, DataPanels: 4, TitleWords: []string{"checkout", "latency"}, BodyWords: []string{"checkout", "latency"}},
			GradeSame,
		},
		{
			"every title word on a small dashboard",
			Ask{Words: []string{"checkout", "latency"}},
			Candidate{Kind: KindDashboard, DataPanels: 3, TitleWords: []string{"checkout", "latency"}, BodyWords: []string{"checkout", "latency"}},
			GradeRelated,
		},
		{
			"one title word with the metric prefix",
			Ask{Words: []string{"node"}},
			Candidate{Kind: KindDashboard, DataPanels: 2, TitleWords: []string{"node"}, MetricTotal: 10, MetricPrefixes: []string{"node"}, PrefixCounts: []int{9}},
			GradeSame,
		},
		{
			"one title word with the service",
			Ask{Words: []string{"checkout"}, Services: []string{"checkout"}},
			Candidate{Kind: KindDashboard, DataPanels: 2, TitleWords: []string{"checkout"}, MatchedServices: []string{"checkout"}},
			GradeSame,
		},
		{
			"the service and half the title",
			Ask{Words: []string{"checkout", "errors"}, Services: []string{"checkout"}},
			Candidate{Kind: KindDashboard, DataPanels: 2, TitleWords: []string{"errors"}, MatchedServices: []string{"checkout"}},
			GradeSame,
		},
		{
			"a dashboard with no data panel is never the same",
			Ask{Words: []string{"checkout", "latency"}},
			Candidate{Kind: KindDashboard, DataPanels: 0, TitleWords: []string{"checkout", "latency"}, BodyWords: []string{"checkout", "latency"}},
			GradeRelated,
		},
		{
			"datasource types that never meet cap the grade",
			Ask{Words: []string{"checkout", "latency"}, Types: []string{"prometheus"}},
			Candidate{Kind: KindDashboard, DataPanels: 9, TitleWords: []string{"checkout", "latency"}, Types: []string{"clickhouse"}},
			GradeRelated,
		},
		{
			"datasource types that meet do not",
			Ask{Words: []string{"checkout", "latency"}, Types: []string{"prometheus", "loki"}},
			Candidate{Kind: KindDashboard, DataPanels: 9, TitleWords: []string{"checkout", "latency"}, Types: []string{"loki"}},
			GradeSame,
		},
		{
			"an observation with data panels can be the same",
			Ask{Words: []string{"checkout", "latency"}},
			Candidate{Kind: KindObservation, DataPanels: 9, TitleWords: []string{"checkout", "latency"}},
			GradeSame,
		},
		{
			"an observation with no data panel is never the same",
			Ask{Words: []string{"checkout", "latency"}},
			Candidate{Kind: KindObservation, DataPanels: 0, TitleWords: []string{"checkout", "latency"}},
			GradeRelated,
		},
	}
	for _, c := range cases {
		if got := c.ask.Grade(c.c).Grade; got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestGradeRelatedRulesAndDrops(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		ask  Ask
		c    Candidate
		want Grade
	}{
		{"a quarter of the metrics", Ask{Metrics: []string{"a_x", "b_x", "c_x", "d_x"}}, Candidate{Kind: KindDashboard, MatchedMetrics: []string{"a_x"}}, GradeRelated},
		{"two metrics", Ask{Metrics: []string{"a_x", "b_x", "c_x", "d_x", "e_x", "f_x", "g_x", "h_x", "i_x"}}, Candidate{Kind: KindDashboard, MatchedMetrics: []string{"a_x", "b_x"}}, GradeRelated},
		{"half the title", Ask{Words: []string{"a1", "b1"}}, Candidate{Kind: KindDashboard, TitleWords: []string{"a1"}}, GradeRelated},
		{"two thirds of the body", Ask{Words: []string{"a1", "b1", "c1"}}, Candidate{Kind: KindDashboard, BodyWords: []string{"a1", "b1"}}, GradeRelated},
		{"two thirds of one word is not enough", Ask{Words: []string{"a1"}}, Candidate{Kind: KindDashboard, BodyWords: []string{"a1"}, TitleWords: nil}, GradeNone},
		{"a metric prefix", Ask{Words: []string{"node", "z1"}}, Candidate{Kind: KindDashboard, MetricTotal: 4, MetricPrefixes: []string{"node"}, PrefixCounts: []int{3, 0}}, GradeRelated},
		{"a prefix the dashboard does not use", Ask{Words: []string{"node", "z1"}}, Candidate{Kind: KindDashboard, MetricTotal: 4, MetricPrefixes: []string{"other"}, PrefixCounts: []int{3, 0}}, GradeNone},
		{"a thin prefix", Ask{Words: []string{"node"}}, Candidate{Kind: KindDashboard, MetricTotal: 10, MetricPrefixes: []string{"node"}, PrefixCounts: []int{4}}, GradeNone},
		{"a service", Ask{Services: []string{"a", "b"}}, Candidate{Kind: KindDashboard, MatchedServices: []string{"a"}}, GradeRelated},
		{"a selector", Ask{Selectors: []string{"env=prod"}}, Candidate{Kind: KindDashboard, MatchedSelectors: []string{"env=prod"}}, GradeRelated},
		{"nothing in common", Ask{Words: []string{"a1"}, Metrics: []string{"a_x"}}, Candidate{Kind: KindDashboard}, GradeNone},
	}
	for _, c := range cases {
		got := c.ask.Grade(c.c)
		if got.Grade != c.want {
			t.Errorf("%s: %s, want %s", c.name, got.Grade, c.want)
		}
		if (got.Grade == GradeNone) != (len(got.Why) == 0 && got.Score == 0) {
			t.Errorf("%s: score %v and reasons %v do not follow the grade", c.name, got.Score, got.Why)
		}
	}
}

func TestGradeNamesItsReasonsAndScoresThem(t *testing.T) {
	t.Parallel()
	ask := Ask{Words: []string{"node", "exporter"}, Metrics: []string{"node_cpu"}, Services: []string{"api"}, Selectors: []string{"env=prod"}, DatasourceUIDs: []string{"prom", "logs"}}
	c := Candidate{
		Kind: KindDashboard, DataPanels: 5,
		TitleWords: []string{"node"}, BodyWords: []string{"node", "exporter"},
		MatchedMetrics: []string{"node_cpu"}, MatchedServices: []string{"api"}, MatchedSelectors: []string{"env=prod"},
		MetricTotal: 3, MetricPrefixes: []string{"node"}, PrefixCounts: []int{2, 0},
		DatasourceUIDs: []string{"prom"},
	}
	got := ask.Grade(c)
	var signals []string
	for _, w := range got.Why {
		signals = append(signals, w.Signal)
	}
	if want := []string{"title", "text", "metrics", "metric_prefix", "service", "selector", "datasource"}; !slices.Equal(signals, want) {
		t.Errorf("signals = %v", signals)
	}
	if prefix := got.Why[3]; prefix.Prefix != "node" || prefix.Share != 0.67 {
		t.Errorf("prefix reason = %+v", prefix)
	}
	if want := 3*1.0 + 2*0.5 + 1.0 + 1 + 0.5*1.0 + 0.5*(2.0/3); got.Score < want-1e-9 || got.Score > want+1e-9 {
		t.Errorf("score = %v, want %v", got.Score, want)
	}
	if got.Grade != GradeSame {
		t.Errorf("grade = %s", got.Grade)
	}
}
