package cli

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

const (
	maxTraceSpans      = 1000
	serverWalkSentence = "pass next as cursor for more"
)

var traceIDPattern = regexp.MustCompile(`^(?:[0-9a-fA-F]{16}|[0-9a-fA-F]{32})$`)

var spanColumns = []string{"TraceId", "SpanId", "ParentSpanId", "SpanName", "ServiceName", "StartTime", "Duration", "StatusCode"}

type tracesOptions struct {
	datasource string
	from       string
	to         string
	ask        string
	query      string
	dryRun     bool
	compare    []string
	baseline   []string
	limit      int
	sort       string
}

type span struct {
	TraceID  string
	ID       string
	ParentID string
	Name     string
	Service  string
	Start    time.Time
	Duration time.Duration
	Status   string
	Message  string
}

type treeRow struct {
	span  span
	depth int
}

func (a *app) tracesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "traces [<trace id>] --datasource <uid>",
		Short: "Print the spans of a trace from a Tempo, Jaeger or ClickHouse datasource",
		Long:  "traces finds a trace by its 16 or 32 hexadecimal character id and prints its spans as a tree.\nWith --ask the server turns a question into a trace search, and traces prints 100 matching traces, the newest unless --sort says otherwise.\nWith --query it runs your own search: SQL over otel_traces on ClickHouse, as the SQL view of the trace search does, printing the first 100 rows as a table; TraceQL on Tempo; key=value pairs on Jaeger, such as service=checkout error=true.\nOn Tempo and Jaeger --query prints the same 100-trace table as --ask, with no model involved.",
		Example: "  observebase traces 4bf92f3577b34da6a3ce929d0e0e4736 --datasource tempo\n" +
			"  observebase traces 4bf92f3577b34da6a3ce929d0e0e4736 --datasource clickhouse --from now-7d\n" +
			"  observebase traces --ask \"checkout requests slower than 2s with errors\" --datasource tempo\n" +
			"  observebase traces --ask \"checkout requests with errors\" --datasource clickhouse --sort -duration\n" +
			"  observebase traces --query 'service=checkout error=true' --datasource jaeger --sort -duration\n" +
			"  observebase traces --query '{ resource.service.name = \"checkout\" && status = error }' --datasource tempo\n" +
			"  observebase traces --query 'SELECT TraceId, ServiceName, Duration FROM otel_traces WHERE $__timeFilter(Timestamp) ORDER BY Duration DESC' --datasource clickhouse\n" +
			"  observebase traces --compare 4bf92f3577b34da6a3ce929d0e0e4736 --baseline 5c1d7a2e9f8b4a3d8e6f0b1c2d3e4f50 --datasource tempo",
		Args: cobra.ArbitraryArgs,
		RunE: a.runTraces,
	}
	cmd.AddCommand(a.tracesSlowPathCommand(), a.tracesErrorOriginsCommand())
	flags := cmd.Flags()
	flags.StringVar(&a.traces.datasource, "datasource", "", "the datasource uid (observebase doctor lists them)")
	flags.StringVar(&a.traces.from, "from", "now-24h", "start of the range to search, such as now-7d or an RFC 3339 time")
	flags.StringVar(&a.traces.to, "to", "now", "end of the range")
	flags.StringVar(&a.traces.ask, "ask", "", "a question the server turns into a trace search, instead of the trace id")
	flags.StringVar(&a.traces.query, "query", "", "a search to run instead of the trace id: SQL over otel_traces on ClickHouse, with the time range through a macro such as $__timeFilter(Timestamp); TraceQL on Tempo; key=value pairs on Jaeger, such as service=checkout error=true")
	flags.BoolVar(&a.traces.dryRun, "dry-run", false, "with --ask, print the search without running it")
	flags.StringVar(&a.traces.sort, "sort", "", "with --ask or --query on Tempo or Jaeger, order the traces by start, service, span, duration, spans or errors, a minus in front for descending, such as -duration; with --ask on ClickHouse it sorts everything that matches, otherwise only the 100 traces returned; SQL takes its own ORDER BY")
	flags.StringSliceVar(&a.traces.compare, "compare", nil, "the trace ids to explain, comma separated or repeated")
	flags.StringSliceVar(&a.traces.baseline, "baseline", nil, "with --compare, the trace ids to compare them with, comma separated or repeated")
	flags.IntVar(&a.traces.limit, "limit", defaultCompareLimit, "with --compare, the most differences to print, 1 to 100")
	return cmd
}

func (a *app) runTraces(cmd *cobra.Command, args []string) error {
	opts := a.traces
	if cmd.Flags().Changed("query") {
		return a.queryTraces(cmd, args)
	}
	if cmd.Flags().Changed("compare") {
		return a.compareTraces(cmd, args)
	}
	sort, err := tracesFlagsUsage(cmd, opts)
	if err != nil {
		return err
	}
	if err := askUsage(cmd.Name(), "a trace id", args, opts.ask, opts.dryRun); err != nil {
		return err
	}
	if len(args) > 1 {
		return usagef("%s takes one trace id", cmd.CommandPath())
	}
	if len(args) == 1 && !traceIDPattern.MatchString(args[0]) {
		return usagef("%q is not a trace id; a trace id is 16 or 32 hexadecimal characters", text(args[0]))
	}
	if opts.datasource == "" {
		return usagef("%s needs --datasource <uid>; observebase doctor lists them", cmd.CommandPath())
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	ds, err := datasourceFor(ctx, c, opts.datasource)
	if err != nil {
		return err
	}
	if err := tracesKindUsage(ds); err != nil {
		return err
	}
	kind := ds.Type
	if opts.ask != "" {
		return a.searchTraces(ctx, c, kind, sort)
	}
	return a.showTrace(ctx, c, kind, strings.ToLower(args[0]))
}

func tracesKindUsage(ds datasourceEntry) error {
	if !ds.TraceSearch {
		return usagef("traces reads Tempo, Jaeger or ClickHouse datasources; %s is %s", text(ds.UID), text(ds.Type))
	}
	return nil
}

func tracesFlagsUsage(cmd *cobra.Command, opts tracesOptions) (*traceSort, error) {
	if cmd.Flags().Changed("sort") && opts.ask == "" && opts.query == "" {
		return nil, usagef("--sort needs --ask or --query")
	}
	for _, name := range []string{"baseline", "limit"} {
		if cmd.Flags().Changed(name) {
			return nil, usagef("--%s needs --compare", name)
		}
	}
	return parseTraceSort(opts.sort)
}

func (a *app) showTrace(ctx context.Context, c *client, kind, id string) error {
	opts := a.traces
	data, body, err := explore(ctx, c, opts.datasource, exploreRequest{Query: traceQuery(kind, id), Kind: "range", From: opts.from, To: opts.to, Limit: maxTraceSpans})
	if err != nil {
		return err
	}
	notFound := fmt.Errorf("trace %s was not found between %s and %s", id, text(opts.from), text(opts.to))
	out := a.output()
	spans, err := spanRows(body.Frames)
	if a.json {
		out.body(data)
		if err == nil && len(spans) == 0 {
			return notFound
		}
		return nil
	}
	if err != nil {
		return err
	}
	if len(spans) == 0 {
		return notFound
	}
	printTrace(out, id, spanTree(spans))
	return nil
}

func (a *app) searchTraces(ctx context.Context, c *client, kind string, sort *traceSort) error {
	opts := a.traces
	out := a.output()
	answer, err := draftQuery(ctx, c, opts.datasource, signalTraces, opts.ask, opts.from, opts.to)
	if err != nil {
		return err
	}
	printDraft(out, answer)
	if opts.dryRun {
		return nil
	}
	request := exploreRequest{Query: traceSearchQuery(kind, answer), Kind: "instant", From: opts.from, To: opts.to, Limit: traceSearchLimit}
	var clientSort *traceSort
	if kind == "clickhouse" && answer.TraceFilters != nil {
		request.Limit, request.PageSize, request.Page = 0, traceSearchLimit, 1
		if sort != nil {
			request.Sort = sort.param()
		}
	} else {
		clientSort = sort
	}
	return a.printTraceSearch(ctx, c, request, clientSort)
}

func (a *app) printTraceSearch(ctx context.Context, c *client, request exploreRequest, clientSort *traceSort) error {
	opts := a.traces
	out := a.output()
	data, body, err := explore(ctx, c, opts.datasource, request)
	if err != nil {
		return err
	}
	if a.json {
		out.body(data)
		return nil
	}
	rows := traceSearchRows(body.Frames, clientSort)
	if len(rows) == 0 {
		out.notice("No traces between %s and %s", text(opts.from), text(opts.to))
	} else {
		out.table(traceSearchHeaders, rows)
	}
	if body.Meta.Note != "" {
		out.notice("Note: %s", strings.Replace(body.Meta.Note, serverWalkSentence, "narrow --from and --to or the question to see the rest", 1))
	}
	return nil
}

func traceSearchQuery(kind string, answer draftAnswer) string {
	if answer.TraceFilters == nil {
		return answer.Query
	}
	switch kind {
	case "tempo":
		return tempoTraceQL(*answer.TraceFilters)
	case "jaeger":
		return jaegerSearch(*answer.TraceFilters)
	}
	return clickhouseTraceSearch(*answer.TraceFilters)
}

func traceQuery(kind, id string) string {
	if kind == "tempo" || kind == "jaeger" {
		return id
	}
	return "SELECT TraceId, SpanId, ParentSpanId, SpanName, ServiceName, Timestamp AS StartTime, Duration, StatusCode, StatusMessage FROM otel_traces WHERE TraceId = '" + id + "' AND $__timeFilter(Timestamp) ORDER BY Timestamp LIMIT " + strconv.Itoa(maxTraceSpans)
}

func spanRows(frames []frame) ([]span, error) {
	var spans []span
	for _, f := range frames {
		if f.rows() == 0 {
			continue
		}
		columns := make([]int, len(spanColumns))
		for i, name := range spanColumns {
			if columns[i] = fieldIndex(f, name); columns[i] < 0 {
				return nil, fmt.Errorf("the datasource answered without a %s column; traces needs %s", name, strings.Join(spanColumns, ", "))
			}
		}
		message := fieldIndex(f, "StatusMessage")
		for row := range f.rows() {
			startMs, ok := f.numberAt(columns[5], row)
			if !ok {
				continue
			}
			spans = append(spans, span{
				TraceID:  f.stringAt(columns[0], row),
				ID:       f.stringAt(columns[1], row),
				ParentID: f.stringAt(columns[2], row),
				Name:     f.stringAt(columns[3], row),
				Service:  f.stringAt(columns[4], row),
				Start:    time.UnixMilli(int64(startMs)).UTC(),
				Duration: time.Duration(nanosAt(f, columns[6], row)),
				Status:   f.stringAt(columns[7], row),
				Message:  f.stringAt(message, row),
			})
		}
	}
	return spans, nil
}

func nanosAt(f frame, field, row int) float64 {
	if n, ok := f.numberAt(field, row); ok {
		return n
	}
	n, _ := strconv.ParseFloat(f.stringAt(field, row), 64)
	return n
}

func byStart(a, b span) int {
	return a.Start.Compare(b.Start)
}

func spanTree(spans []span) []treeRow {
	known := map[string]bool{}
	for _, s := range spans {
		known[s.ID] = true
	}
	children := map[string][]span{}
	var roots []span
	for _, s := range spans {
		if s.ParentID == "" || !known[s.ParentID] || s.ParentID == s.ID {
			roots = append(roots, s)
			continue
		}
		children[s.ParentID] = append(children[s.ParentID], s)
	}
	slices.SortStableFunc(roots, byStart)
	rows := make([]treeRow, 0, len(spans))
	visited := map[string]bool{}
	var walk func(s span, depth int)
	walk = func(s span, depth int) {
		if visited[s.ID] {
			return
		}
		visited[s.ID] = true
		rows = append(rows, treeRow{span: s, depth: depth})
		kids := children[s.ID]
		slices.SortStableFunc(kids, byStart)
		for _, kid := range kids {
			walk(kid, depth+1)
		}
	}
	for _, root := range roots {
		walk(root, 0)
	}
	return rows
}

func formatSpanDuration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return strconv.FormatInt(d.Microseconds(), 10) + "µs"
	case d < time.Second:
		return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 1, 64) + "ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + "s"
}

func spanStatus(code string) string {
	switch {
	case strings.Contains(strings.ToLower(code), "error"):
		return "error"
	case strings.EqualFold(code, "ok"):
		return "ok"
	}
	return "-"
}

func spanStatusText(s span) string {
	status := spanStatus(s.Status)
	if status == "error" && s.Message != "" {
		return status + ": " + text(s.Message)
	}
	return status
}

func printTrace(out *output, id string, rows []treeRow) {
	start, end := rows[0].span.Start, rows[0].span.Start
	for _, row := range rows {
		if row.span.Start.Before(start) {
			start = row.span.Start
		}
		if finish := row.span.Start.Add(row.span.Duration); finish.After(end) {
			end = finish
		}
	}
	root := rows[0].span
	out.line("Trace %s  %d %s  %s  %s %s", id, len(rows), plural(len(rows), "span", "spans"), formatSpanDuration(end.Sub(start)), text(root.Service), text(root.Name))
	table := make([][]string, 0, len(rows))
	for _, row := range rows {
		s := row.span
		table = append(table, []string{
			text(s.Service),
			strings.Repeat("  ", row.depth) + text(s.Name),
			"+" + formatSpanDuration(s.Start.Sub(start)),
			formatSpanDuration(s.Duration),
			spanStatusText(s),
		})
	}
	out.table([]string{"SERVICE", "SPAN", "START", "DURATION", "STATUS"}, table)
}
