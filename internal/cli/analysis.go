package cli

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/spf13/cobra"
)

type windowMeasureRequest struct {
	Query string `json:"query"`
	Stat  string `json:"stat"`
	From  string `json:"from"`
	To    string `json:"to"`
	Step  string `json:"step,omitempty"`
	Where string `json:"where,omitempty"`
}

type aggregateMeasureRequest struct {
	Query       string   `json:"query"`
	Op          string   `json:"op"`
	Denominator string   `json:"denominator,omitempty"`
	Quantile    float64  `json:"quantile,omitempty"`
	Unwrap      string   `json:"unwrap,omitempty"`
	By          []string `json:"by,omitempty"`
	From        string   `json:"from"`
	To          string   `json:"to"`
}

type traceAnalysisRequest struct {
	Service     string  `json:"service,omitempty"`
	Route       string  `json:"route,omitempty"`
	Operation   string  `json:"operation,omitempty"`
	ThresholdMS float64 `json:"threshold_ms,omitempty"`
	ByRoute     bool    `json:"by_route,omitempty"`
	From        string  `json:"from"`
	To          string  `json:"to"`
}

type measuredRow struct {
	Labels      map[string]string `json:"labels"`
	Value       *float64          `json:"value"`
	Numerator   *float64          `json:"numerator"`
	Denominator *float64          `json:"denominator"`
	Undefined   bool              `json:"undefined"`
	NonFinite   string            `json:"non_finite"`
	At          string            `json:"at"`
}

type measuredBody struct {
	Query     string        `json:"query"`
	Truncated bool          `json:"truncated"`
	Values    []measuredRow `json:"values"`
	Note      string        `json:"note"`
}

type slowPathBody struct {
	Routes []struct {
		Route       string  `json:"route"`
		ThresholdMS float64 `json:"threshold_ms"`
		SlowTraces  int     `json:"slow_traces"`
		TopSelfTime []struct {
			Service    string  `json:"service"`
			Operation  string  `json:"operation"`
			SelfTimeMS float64 `json:"self_time_ms"`
			Share      float64 `json:"share"`
		} `json:"top_self_time"`
		Example struct {
			TraceID string `json:"trace_id"`
		} `json:"example"`
	} `json:"routes"`
	RoutesTruncated bool   `json:"routes_truncated"`
	Note            string `json:"note"`
}

type errorOriginsBody struct {
	Groups []struct {
		Route          string  `json:"route"`
		Service        string  `json:"service"`
		Operation      string  `json:"operation"`
		StatusMessage  string  `json:"status_message"`
		Traces         int     `json:"traces"`
		Share          float64 `json:"share"`
		ExampleTraceID string  `json:"example_trace_id"`
	} `json:"groups"`
	GroupsTruncated bool   `json:"groups_truncated"`
	Note            string `json:"note"`
}

func runAnalysis[T any](a *app, cmd *cobra.Command, uid, analysis string, request any, show func(*output, T)) error {
	if uid == "" {
		return usagef("%s needs --datasource <uid>; observebase doctor lists them", cmd.CommandPath())
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.post(cmd.Context(), "datasources/"+url.PathEscape(uid)+"/"+analysis, request)
	if err != nil {
		return err
	}
	out := a.output()
	return render(out, data, func(body T) error {
		show(out, body)
		return nil
	})
}

func (a *app) metricsMeasureCommand() *cobra.Command {
	var uid string
	var req windowMeasureRequest
	cmd := &cobra.Command{
		Use:     "measure <promql> --datasource <uid> --stat max|min|avg|last|first_time|last_time",
		Short:   "Measure one figure of a PromQL expression over a whole window",
		Long:    "measure computes the figure on the server from every sample or step of the window, not from the points of a chart.\nfirst_time and last_time say when the condition in --where first or last held.",
		Example: "  observebase metrics measure 'sum(queue_depth)' --datasource prom --stat max --from now-6h\n  observebase metrics measure 'sum(queue_depth)' --datasource prom --stat first_time --where '== 0'",
		Args:    exactArgs(1, "one PromQL expression"),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Query = args[0]
			return runAnalysis(a, cmd, uid, "measure-window", req, printMeasured)
		},
	}
	addAnalysisFlags(cmd, &uid, &req.From, &req.To, "now-1h")
	cmd.Flags().StringVar(&req.Stat, "stat", "max", "what to measure: max, min, avg, last, first_time or last_time")
	cmd.Flags().StringVar(&req.Step, "step", "", "how often the expression is evaluated, such as 15s or 5m")
	cmd.Flags().StringVar(&req.Where, "where", "", "with first_time or last_time, a comparison with a number, such as '== 0'")
	return cmd
}

func (a *app) metricsAggregateCommand() *cobra.Command {
	var uid string
	var req aggregateMeasureRequest
	cmd := &cobra.Command{
		Use:     "aggregate <query> --datasource <uid> --op total|ratio|quantile|max|min|avg",
		Short:   "Measure a total, ratio or quantile pooled over a whole window",
		Long:    "aggregate reads a Prometheus counter or histogram by its series selector, or the lines of a Loki log query, and the server adds the range function.\nmax, min and avg read --unwrap on Loki; on Prometheus use measure.",
		Example: "  observebase metrics aggregate 'http_requests_total{code=~\"5..\"}' --datasource prom --op ratio --denominator http_requests_total --by service\n  observebase metrics aggregate http_request_duration_seconds --datasource prom --op quantile --quantile 0.99\n  observebase metrics aggregate '{app=\"shop\"} | json' --datasource loki --op avg --unwrap duration_ms",
		Args:    exactArgs(1, "one series selector or log query"),
		RunE: func(cmd *cobra.Command, args []string) error {
			req.Query = args[0]
			return runAnalysis(a, cmd, uid, "measure-aggregate", req, printMeasured)
		},
	}
	addAnalysisFlags(cmd, &uid, &req.From, &req.To, "now-1h")
	cmd.Flags().StringVar(&req.Op, "op", "total", "what to measure: total, ratio, quantile, max, min or avg")
	cmd.Flags().StringVar(&req.Denominator, "denominator", "", "with ratio, the selector or log query to divide by")
	cmd.Flags().Float64Var(&req.Quantile, "quantile", 0, "with quantile, above 0 and at most 1, such as 0.99")
	cmd.Flags().StringVar(&req.Unwrap, "unwrap", "", "on Loki, the numeric field to measure, such as duration_ms or duration(field)")
	cmd.Flags().StringSliceVar(&req.By, "by", nil, "labels to group by, comma separated or repeated")
	return cmd
}

func (a *app) tracesSlowPathCommand() *cobra.Command {
	var uid string
	var threshold time.Duration
	var req traceAnalysisRequest
	cmd := &cobra.Command{
		Use:     "slow-path --datasource <uid>",
		Short:   "Find where slow traces spend their time, for each route",
		Long:    "slow-path prints the spans with the most self time in the slow traces of each route.\nA trace is slow over --threshold, or without one over twice its route's median.",
		Example: "  observebase traces slow-path --datasource tempo --service checkout --from now-6h\n  observebase traces slow-path --datasource tempo --route 'GET /cart' --threshold 500ms",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("threshold") && threshold <= 0 {
				return usagef("--threshold must be more than 0, such as 500ms")
			}
			req.ThresholdMS = float64(threshold) / float64(time.Millisecond)
			return runAnalysis(a, cmd, uid, "trace-slow-path", req, printSlowPath)
		},
	}
	addTraceAnalysisFlags(cmd, &uid, &req)
	cmd.Flags().DurationVar(&threshold, "threshold", 0, "a trace slower than this is slow, such as 500ms; twice its route's median when left out")
	return cmd
}

func (a *app) tracesErrorOriginsCommand() *cobra.Command {
	var uid string
	var req traceAnalysisRequest
	cmd := &cobra.Command{
		Use:     "error-origins --datasource <uid>",
		Short:   "Find the spans where failing traces start to fail",
		Long:    "error-origins counts each failing trace once, at its deepest erroring span with no error below it.",
		Example: "  observebase traces error-origins --datasource tempo --service checkout --from now-6h\n  observebase traces error-origins --datasource jaeger --service web --by-route",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runAnalysis(a, cmd, uid, "trace-error-origins", req, printErrorOrigins)
		},
	}
	addTraceAnalysisFlags(cmd, &uid, &req)
	cmd.Flags().BoolVar(&req.ByRoute, "by-route", false, "split the origins by route, the root span name")
	return cmd
}

func addAnalysisFlags(cmd *cobra.Command, uid, from, to *string, start string) {
	flags := cmd.Flags()
	flags.StringVar(uid, "datasource", "", "the datasource uid (observebase doctor lists them)")
	flags.StringVar(from, "from", start, "start of the window, such as now-6h or an RFC 3339 time")
	flags.StringVar(to, "to", "now", "end of the window")
}

func addTraceAnalysisFlags(cmd *cobra.Command, uid *string, req *traceAnalysisRequest) {
	addAnalysisFlags(cmd, uid, &req.From, &req.To, "now-1h")
	flags := cmd.Flags()
	flags.StringVar(&req.Service, "service", "", "only traces with a span from this service; required on Jaeger")
	flags.StringVar(&req.Route, "route", "", "only traces whose root span has this name, such as 'GET /cart'")
	flags.StringVar(&req.Operation, "operation", "", "only traces with a span of this name")
}

func (r measuredRow) value() string {
	switch {
	case r.Value != nil:
		return number(*r.Value)
	case r.Undefined:
		return "undefined"
	}
	return dash(r.NonFinite)
}

func printMeasured(out *output, body measuredBody) {
	out.notice("Query: %s", text(body.Query))
	if len(body.Values) == 0 {
		out.notice("No value")
	} else {
		dated := slices.ContainsFunc(body.Values, func(r measuredRow) bool { return r.At != "" })
		divided := slices.ContainsFunc(body.Values, func(r measuredRow) bool { return r.Numerator != nil })
		headers := []string{"SERIES", "VALUE"}
		if dated {
			headers = append(headers, "AT")
		}
		if divided {
			headers = append(headers, "NUMERATOR", "DENOMINATOR")
		}
		rows := make([][]string, 0, len(body.Values))
		for _, v := range body.Values {
			row := []string{dash(labelText(v.Labels, slices.Sorted(maps.Keys(v.Labels)))), v.value()}
			if dated {
				row = append(row, v.at())
			}
			if divided {
				row = append(row, optionalNumber(v.Numerator), optionalNumber(v.Denominator))
			}
			rows = append(rows, row)
		}
		out.table(headers, rows)
	}
	if body.Truncated {
		out.notice("More series matched than are shown; narrow the query or group by fewer labels")
	}
	analysisNote(out, body.Note)
}

func (r measuredRow) at() string {
	if r.At == "" {
		return "-"
	}
	return when(r.At)
}

func optionalNumber(n *float64) string {
	if n == nil {
		return "-"
	}
	return number(*n)
}

func milliseconds(ms float64) string {
	return formatSpanDuration(time.Duration(ms * float64(time.Millisecond)))
}

func printSlowPath(out *output, body slowPathBody) {
	if len(body.Routes) == 0 {
		out.notice("No slow traces in the window")
	} else {
		var rows [][]string
		for _, r := range body.Routes {
			for _, s := range r.TopSelfTime {
				rows = append(rows, []string{text(r.Route), strconv.Itoa(r.SlowTraces), milliseconds(r.ThresholdMS), text(s.Service), text(s.Operation), milliseconds(s.SelfTimeMS), sharePercent(s.Share), dash(r.Example.TraceID)})
			}
		}
		out.table([]string{"ROUTE", "SLOW TRACES", "SLOW OVER", "SERVICE", "SPAN", "SELF TIME", "SHARE", "EXAMPLE"}, rows)
	}
	if body.RoutesTruncated {
		out.notice("More routes have slow traces than are shown; name one with --route")
	}
	analysisNote(out, body.Note)
}

func printErrorOrigins(out *output, body errorOriginsBody) {
	if len(body.Groups) == 0 {
		out.notice("No failing traces in the window")
	} else {
		rows := make([][]string, 0, len(body.Groups))
		for _, g := range body.Groups {
			rows = append(rows, []string{dash(g.Route), text(g.Service), text(g.Operation), dash(g.StatusMessage), strconv.Itoa(g.Traces), sharePercent(g.Share), text(g.ExampleTraceID)})
		}
		out.table([]string{"ROUTE", "SERVICE", "SPAN", "MESSAGE", "TRACES", "SHARE", "EXAMPLE"}, rows)
	}
	if body.GroupsTruncated {
		out.notice("More origins exist than are shown; narrow them with --service, --route or --operation")
	}
	analysisNote(out, body.Note)
}

func analysisNote(out *output, note string) {
	if note != "" {
		out.notice("Note: %s", text(note))
	}
}
