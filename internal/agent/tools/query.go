package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	lintTimeout        = 5 * time.Second
	maxQueryBytes      = 64 << 10
	maxQueryDays       = 31
	maxVariables       = 20
	defaultFrom        = "now-1h"
	defaultTo          = "now"
	minDataPoints      = 10
	maxDataPoints      = 1000
	maxTimeExprBytes   = 64
	maxSeriesOut       = 20
	defaultScrapeStep  = 15 * time.Second
	maxTableColumns    = 30
	maxTableRows       = 10
	maxSummaryCell     = 200
	seriesBudget       = 7 << 10
	tableColumnsBudget = 3 << 10
	tableRowsBudget    = 4 << 10
	logRowsBudget      = 6 << 10
	pagedRowsBudget    = 64 << 10
	logLabelsColumn    = "labels"
	adhocPanelID       = "adhoc"
	defaultDashTitle   = "Untitled dashboard"
	maxDashTitleChars  = 200
)

const (
	propPageSize = `"page_size":{"type":"integer","minimum":50,"maximum":500,"description":"Rows per page, 50 to 500; turns paging on. Prefer it to from and to windows. Use 50 for log lines."}`
	propPage     = `"page":{"type":"integer","minimum":1,"description":"Page to read, from 1; on Loki and Tempo pass cursor instead of a page above 1."}`
	propCursor   = `"cursor":{"type":"string","maxLength":2048,"description":"The next value of an earlier page."}`
	propSort     = `"sort":{"type":"string","maxLength":65,"description":"ClickHouse: order all rows by this result column, - for descending, e.g. -Duration; resend it with each cursor."}`

	propAsWritten = `"as_written":{"type":"boolean","description":"ClickHouse with page_size: rows as the SQL wrote them (its ORDER BY, LIMIT, columns), as for trace spans; unset gives log lines newest first."}`

	schemaQueryInstant = `{"type":"object","properties":{` + propDatasource + `,` + propQuery + `,` + propFrom + `,` + propTo + `,` + propVariables + `,` + propDashTitle + `,` + propPageSize + `,` + propPage + `,` + propCursor + `,` + propSort + `,` + propAsWritten + `},"required":["datasource","query"],"additionalProperties":false}`
)

var queryFormats = []string{"timeseries", "table", "heatmap", "logs"}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func init() { registerEntries((*Registry).queryEntries) }

func (r *Registry) queryEntries() []entry {
	return []entry{
		{Tool{Name: nameLintQuery, Description: descLintQuery, InputSchema: json.RawMessage(schemaLintQuery), ReadOnly: true, MinRole: auth.RoleViewer}, r.lintQuery},
		{Tool{Name: nameQueryRange, Description: descQueryRange, InputSchema: json.RawMessage(schemaQueryRange), ReadOnly: true, MinRole: auth.RoleViewer}, r.queryRange},
		{Tool{Name: nameQueryInstant, Description: descQueryInstant, InputSchema: json.RawMessage(schemaQueryInstant), ReadOnly: true, MinRole: auth.RoleViewer}, r.queryInstant},
	}
}

type lintOut struct {
	OK          bool                    `json:"ok"`
	Diagnostics []datasource.Diagnostic `json:"diagnostics"`
	Truncated   bool                    `json:"truncated,omitempty"`
}

func (r *Registry) lintQuery(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		Datasource string `json:"datasource"`
		Query      string `json:"query"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	inst, res, ok := r.instance(ctx, in.Datasource)
	if !ok {
		return res, nil
	}
	if res, ok := checkQueryText(in.Query); !ok {
		return res, nil
	}
	diagnostics, res, ok, err := r.lint(ctx, inst, in.Query)
	if err != nil || !ok {
		return res, err
	}
	errs, warnings := 0, 0
	for _, d := range diagnostics {
		if d.Severity == datasource.SeverityError {
			errs++
		} else {
			warnings++
		}
	}
	items, truncated := fit(append([]datasource.Diagnostic{}, diagnostics...), listBudget)
	step := "Checked a query on " + inst.UID + ": " + plural(errs, "error", "errors")
	if warnings > 0 {
		step += ", " + plural(warnings, "warning", "warnings")
	}
	return success(step, lintOut{OK: errs == 0, Diagnostics: items, Truncated: truncated}), nil
}

func (r *Registry) lint(ctx context.Context, inst datasource.Instance, query string) ([]datasource.Diagnostic, Result, bool, error) {
	lintCtx, cancel := context.WithTimeout(ctx, lintTimeout)
	defer cancel()
	diagnostics, err := inst.Datasource.Lint(lintCtx, query)
	if err != nil {
		if err := ctx.Err(); err != nil {
			return nil, Result{}, false, err
		}
		res, err := datasourceFailure("Could not lint a query on "+inst.UID, err)
		return nil, res, false, err
	}
	if lintCtx.Err() != nil && len(diagnostics) == 0 {
		if err := ctx.Err(); err != nil {
			return nil, Result{}, false, err
		}
		return nil, toolError(string(queryproxy.CodeQueryTimeout), "the lint check timed out"), false, nil
	}
	return diagnostics, Result{}, true, nil
}

func checkQueryText(text string) (Result, bool) {
	switch {
	case text == "":
		return invalid("query is required"), false
	case len(text) > maxQueryBytes:
		return invalid("query must be at most %d bytes", maxQueryBytes), false
	}
	return Result{}, true
}

type instantInput struct {
	Datasource string              `json:"datasource"`
	Query      string              `json:"query"`
	From       string              `json:"from"`
	To         string              `json:"to"`
	Variables  map[string][]string `json:"variables"`

	DashboardTitle string `json:"dashboard_title"`

	PageSize *int   `json:"page_size"`
	Page     *int   `json:"page"`
	Cursor   string `json:"cursor"`
	Sort     string `json:"sort"`

	AsWritten bool `json:"as_written"`
}

type rangeInput struct {
	instantInput
	MaxDataPoints *int   `json:"max_data_points"`
	Format        string `json:"format"`
}

func (r *Registry) queryRange(ctx context.Context, input json.RawMessage) (Result, error) {
	var in rangeInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	points, res, ok := boundedInt(in.MaxDataPoints, queryproxy.AgentMaxDataPoints, minDataPoints, maxDataPoints, "max_data_points")
	if !ok {
		return res, nil
	}
	if in.Format != "" && !slices.Contains(queryFormats, in.Format) {
		return invalid("format must be one of %s", strings.Join(queryFormats, ", ")), nil
	}
	return r.runAdhoc(ctx, spec.Timeseries, in.instantInput, in.Format, points)
}

func (r *Registry) queryInstant(ctx context.Context, input json.RawMessage) (Result, error) {
	var in instantInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	if in.PageSize != nil {
		return r.runPage(ctx, in)
	}
	if in.Page != nil || in.Cursor != "" {
		return invalid("%s", queryproxy.PageNeedsSize), nil
	}
	if in.Sort != "" {
		return invalid("%s", queryproxy.SortNeedsSize), nil
	}
	if in.AsWritten {
		return invalid("%s", queryproxy.AsWrittenNeedsSize), nil
	}
	return r.runAdhoc(ctx, spec.Table, in, "", 0)
}

func (r *Registry) runPage(ctx context.Context, in instantInput) (Result, error) {
	inst, res, ok := r.instance(ctx, in.Datasource)
	if !ok {
		return res, nil
	}
	if res, ok := checkQueryText(in.Query); !ok {
		return res, nil
	}
	size, res, ok := boundedInt(in.PageSize, 0, datasource.MinPageSize, datasource.MaxPageSize, "page_size")
	if !ok {
		return res, nil
	}
	page, res, ok := boundedInt(in.Page, 1, 1, math.MaxInt32, "page")
	if !ok {
		return res, nil
	}
	if res, ok := checkLength("cursor", in.Cursor, datasource.MaxCursorBytes); !ok {
		return res, nil
	}
	rng, res, ok := resolveRunRange(ctx, in.From, in.To)
	if !ok {
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryproxy.DraftLimits.Timeout+queryproxy.DraftGrace)
	defer cancel()
	principal, _ := auth.FromContext(ctx)
	out, err := r.deps.Runner.RunPage(ctx, inst, queryproxy.PageParams{
		UID:      inst.UID,
		Query:    datasource.Query{Text: in.Query, Limits: queryproxy.DraftLimits, User: queryproxy.UserFor(principal)},
		Range:    rng,
		Page:     page,
		PageSize: size,
		Cursor:   in.Cursor,
		Sort:     in.Sort,

		AsWritten: in.AsWritten,
	})
	if err != nil {
		return datasourceFailure("Ran a query on "+inst.UID, err)
	}
	summary := summarizePage(queryproxy.Result{
		Queries: []queryproxy.QueryResult{{Ref: "A", Kind: queryproxy.KindInstant, Frames: out.Frames}},
		Kind:    queryproxy.KindInstant,
		Range:   out.Range,
	}, size)
	summary.Page = pageOutOf(out)
	summary.Note = queryproxy.LimitNote(summary.MoreRows, summary.Partial, summary.Page != nil && summary.Page.HasNext, false)
	if summary.Empty && page == 1 && emptyDiagnosable(inst) {
		summary.Note = explainedNote(r.explainEmpty(ctx, inst, in.Query, rng), summary.Note)
	}
	return summary.ranOn(inst, in.Query), nil
}

func pageOutOf(out queryproxy.PageResult) *pageOut {
	p := &pageOut{Page: out.Info.Page, PageSize: out.Info.PageSize, TotalRelation: string(out.Info.TotalRelation), HasNext: out.Info.HasNext, Next: out.Next}
	if out.Info.TotalRelation != datasource.TotalUnknown {
		total := out.Info.Total
		p.Total = &total
	}
	return p
}

func (r *Registry) runAdhoc(ctx context.Context, panelType spec.PanelType, in instantInput, format string, dataPoints int) (Result, error) {
	inst, res, ok := r.instance(ctx, in.Datasource)
	if !ok {
		return res, nil
	}
	if res, ok := checkQueryText(in.Query); !ok {
		return res, nil
	}
	rng, res, ok := resolveRunRange(ctx, in.From, in.To)
	if !ok {
		return res, nil
	}
	dash, selections, res, ok := adhocDashboard(inst, panelType, in, format)
	if !ok {
		return res, nil
	}
	ctx, cancel := context.WithTimeout(ctx, queryproxy.DraftLimits.Timeout+queryproxy.DraftGrace)
	defer cancel()
	principal, _ := auth.FromContext(ctx)
	out, err := r.deps.Runner.RunPanel(ctx, queryproxy.Request{
		Dashboard:     dash,
		PanelID:       adhocPanelID,
		Range:         rng,
		Selections:    selections,
		MaxDataPoints: dataPoints,
		Limits:        queryproxy.DraftLimits,
		Explore:       true,
		User:          queryproxy.UserFor(principal),
	})
	if err != nil {
		return datasourceFailure("Ran a query on "+inst.UID, err)
	}
	summary := summarize(out)
	summary.noteSampling(inst.Datasource)
	if _, pages := inst.Datasource.(datasource.PageSource); pages && panelType == spec.Table {
		summary.canPage = true
		summary.Note = queryproxy.LimitNote(summary.MoreRows, summary.Partial, false, true)
	}
	if summary.Empty && emptyDiagnosable(inst) {
		summary.Note = explainedNote(r.explainEmpty(ctx, inst, executedText(summary, in.Query), rng), summary.Note)
	}
	return summary.ranOn(inst, in.Query), nil
}

func resolveRunRange(ctx context.Context, from, to string) (datasource.TimeRange, Result, bool) {
	rng, res, ok := resolveRange("", from, to, Now(ctx))
	if ok {
		noteRange(ctx, rng)
	}
	return rng, res, ok
}

func resolveRange(at, from, to string, now time.Time) (datasource.TimeRange, Result, bool) {
	if from == "" {
		from = defaultFrom
	}
	if to == "" {
		to = defaultTo
	}
	for field, value := range map[string]string{"from": from, "to": to} {
		if len(value) > maxTimeExprBytes {
			return datasource.TimeRange{}, invalid("%s%s must be at most %d bytes", at, field, maxTimeExprBytes), false
		}
	}
	start, err := spec.ResolveTime(from, now, false, spec.TimeOptions{})
	if err != nil {
		return datasource.TimeRange{}, invalid("%sfrom: %s", at, err), false
	}
	end, err := spec.ResolveTime(to, now, true, spec.TimeOptions{})
	if err != nil {
		return datasource.TimeRange{}, invalid("%sto: %s", at, err), false
	}
	switch {
	case !start.Before(end):
		return datasource.TimeRange{}, invalid("%sfrom must be before %sto", at, at), false
	case end.Sub(start) > maxQueryDays*24*time.Hour:
		return datasource.TimeRange{}, invalid("%s must be at most %d days", rangeName(at), maxQueryDays), false
	}
	return datasource.TimeRange{From: start, To: end}, Result{}, true
}

func rangeName(at string) string {
	if at == "" {
		return "the time range"
	}
	return "the time range of " + strings.TrimSuffix(at, ".")
}

func adhocDashboard(inst datasource.Instance, panelType spec.PanelType, in instantInput, format string) (*spec.Dashboard, map[string]queryproxy.Selection, Result, bool) {
	if len(in.Variables) > maxVariables {
		return nil, nil, invalid("at most %d variables are allowed", maxVariables), false
	}
	if utf8.RuneCountInString(in.DashboardTitle) > maxDashTitleChars {
		return nil, nil, invalid("dashboard_title must be at most %d characters", maxDashTitleChars), false
	}
	names := slices.Sorted(maps.Keys(in.Variables))
	variables := make([]spec.Variable, 0, len(names))
	selections := make(map[string]queryproxy.Selection, len(names))
	for _, name := range names {
		if !variableName.MatchString(name) {
			return nil, nil, invalid("variable names must match %s", variableName), false
		}
		values := in.Variables[name]
		variables = append(variables, spec.Variable{Name: name, Type: spec.CustomVariable, Options: spec.PlainOptions(values...), Multi: true})
		selections[name] = queryproxy.Selection{Values: slices.Clone(values)}
	}
	dash := &spec.Dashboard{
		SpecVersion: spec.Version,
		Title:       cmp.Or(in.DashboardTitle, defaultDashTitle),
		Time:        spec.TimeRange{From: "now-1h", To: "now"},
		Variables:   variables,
		Panels: []spec.Panel{{
			ID:         adhocPanelID,
			Type:       panelType,
			Title:      adhocPanelID,
			Datasource: inst.UID,
			Queries:    []spec.Query{{Query: in.Query, Format: format}},
		}},
	}
	return dash, selections, Result{}, true
}

type seriesOut struct {
	Name          string            `json:"name"`
	Labels        map[string]string `json:"labels,omitempty"`
	Points        int               `json:"points"`
	NonNull       int               `json:"non_null"`
	Min           *float64          `json:"min,omitempty"`
	Max           *float64          `json:"max,omitempty"`
	Last          *float64          `json:"last,omitempty"`
	LastNonFinite string            `json:"last_non_finite,omitempty"`
	NonFinite     *nonFiniteOut     `json:"non_finite,omitempty"`
}

type nonFiniteOut struct {
	NaN    int `json:"nan,omitempty"`
	Inf    int `json:"inf,omitempty"`
	NegInf int `json:"neg_inf,omitempty"`
}

func (c *nonFiniteOut) add(n float64) *nonFiniteOut {
	if c == nil {
		c = &nonFiniteOut{}
	}
	switch {
	case math.IsNaN(n):
		c.NaN++
	case n > 0:
		c.Inf++
	default:
		c.NegInf++
	}
	return c
}

func finite(n float64) bool {
	return !math.IsNaN(n) && !math.IsInf(n, 0)
}

func nonFiniteText(n float64) string {
	switch {
	case math.IsNaN(n):
		return "NaN"
	case n > 0:
		return "+Inf"
	}
	return "-Inf"
}

type columnOut struct {
	Name string               `json:"name"`
	Type datasource.FieldType `json:"type"`
}

type tableOut struct {
	Columns   []columnOut `json:"columns"`
	Rows      [][]any     `json:"rows"`
	TotalRows int         `json:"total_rows"`
}

type pageOut struct {
	Page          int    `json:"page"`
	PageSize      int    `json:"page_size"`
	Total         *int64 `json:"total,omitempty"`
	TotalRelation string `json:"total_relation"`
	HasNext       bool   `json:"has_next"`
	Next          string `json:"next,omitempty"`
}

func (p pageOut) describe() string {
	out := " (page " + strconv.Itoa(p.Page)
	switch {
	case p.Total == nil:
		out += ", total unknown"
	case p.TotalRelation == string(datasource.TotalAtLeast):
		out += " of at least " + withCommas(*p.Total) + " rows"
	default:
		out += " of " + withCommas(*p.Total) + " rows"
	}
	if p.HasNext {
		out += "; " + queryproxy.PageWalkSentence
	}
	return out + ")"
}

func withCommas(n int64) string {
	digits := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

type querySummary struct {
	Kind      queryproxy.Kind `json:"kind"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	StepMS    int64           `json:"step_ms,omitempty"`
	Empty     bool            `json:"empty"`
	Frames    int             `json:"frames"`
	Truncated bool            `json:"truncated"`
	MoreRows  bool            `json:"more_rows,omitempty"`
	Partial   bool            `json:"partial,omitempty"`
	Warning   string          `json:"warning,omitempty"`
	Hint      string          `json:"hint,omitempty"`
	Note      string          `json:"note,omitempty"`
	Executed  []executedQuery `json:"executed,omitempty"`
	Series    []seriesOut     `json:"series,omitempty"`
	Table     *tableOut       `json:"table,omitempty"`
	Page      *pageOut        `json:"page,omitempty"`
	canPage   bool
}

type executedQuery struct {
	Ref  string `json:"ref"`
	Text string `json:"text"`
}

func executedOf(queries []queryproxy.QueryResult) []executedQuery {
	var out []executedQuery
	for _, q := range queries {
		if q.Executed != "" {
			out = append(out, executedQuery{Ref: q.Ref, Text: q.Executed})
		}
	}
	return out
}

func (s querySummary) ranOn(inst datasource.Instance, text string) Result {
	res := success("Ran a query on "+inst.UID+": "+s.describe(), s)
	res.Query = s.stepQuery(inst, text)
	return res
}

func (s querySummary) stepQuery(inst datasource.Instance, text string) *revisions.StepQuery {
	q := &revisions.StepQuery{DatasourceUID: inst.UID, DatasourceName: inst.Name, Text: text, Series: len(s.Series), Empty: s.Empty}
	for _, series := range s.Series {
		q.Points += series.Points
	}
	if s.Table != nil {
		q.Rows = s.Table.TotalRows
	}
	return q
}

func (s querySummary) describe() string {
	return s.describeData() + s.describeLimits()
}

func (s querySummary) describeData() string {
	if s.Hint == "" {
		return s.describeShape()
	}
	return s.describeShape() + " (" + s.Hint + ")"
}

func (s querySummary) describeShape() string {
	switch {
	case s.Empty:
		return "no data"
	case len(s.Series) > 0 && s.Table != nil:
		return plural(len(s.Series), "series", "series") + ", " + plural(s.Table.TotalRows, "row", "rows")
	case len(s.Series) > 0:
		return plural(len(s.Series), "series", "series")
	case s.Table != nil:
		return plural(s.Table.TotalRows, "row", "rows")
	}
	return "no data"
}

func (s querySummary) moreRowsNote() string {
	if s.canPage {
		return queryproxy.MoreRowsNote
	}
	return queryproxy.NarrowNote
}

func (s querySummary) describeLimits() string {
	var out string
	if s.MoreRows {
		out += " (" + s.moreRowsNote() + ")"
	}
	if s.Partial {
		out += " (" + queryproxy.PartialNote + warnedSuffix(s.Warning) + ")"
	}
	if s.Page != nil {
		out += s.Page.describe()
	}
	return out
}

func warnedSuffix(warning string) string {
	if warning == "" {
		return ""
	}
	return "; the datasource warned: " + warning
}

func summarize(res queryproxy.Result) querySummary {
	return summarizePage(res, 0)
}

type tableLimits struct{ rows, plainBytes, logBytes int }

func limitsFor(pageRows int) tableLimits {
	if pageRows > 0 {
		return tableLimits{rows: pageRows, plainBytes: pagedRowsBudget, logBytes: pagedRowsBudget}
	}
	return tableLimits{rows: maxTableRows, plainBytes: tableRowsBudget, logBytes: logRowsBudget}
}

func summarizePage(res queryproxy.Result, pageRows int) querySummary {
	limits := limitsFor(pageRows)
	frames := res.Frames()
	meta := datasource.MergeMeta(frames)
	s := querySummary{
		Kind:     res.Kind,
		From:     res.Range.From.UTC().Format(time.RFC3339),
		To:       res.Range.To.UTC().Format(time.RFC3339),
		StepMS:   effectiveStep(res).Milliseconds(),
		Empty:    framesEmpty(frames),
		Frames:   len(frames),
		MoreRows: meta.Truncated,
		Partial:  meta.Partial,
		Warning:  meta.Warning,
		Hint:     meta.Hint,
		Note:     queryproxy.LimitNote(meta.Truncated, meta.Partial, false, false),
		Executed: executedOf(res.Queries),
	}
	if s.Empty {
		return s
	}
	var series []seriesOut
	var streams, plain []datasource.Frame
	logsFirst := false
	for _, f := range frames {
		switch {
		case isSeriesFrame(f):
			series = append(series, frameSeries(f)...)
		case isLogStream(f):
			logsFirst = logsFirst || len(plain) == 0 && len(streams) == 0
			streams = append(streams, f)
		default:
			plain = append(plain, f)
		}
	}
	switch {
	case logsFirst:
		s.Table = frameTable(mergeLogStreams(streams), &s.Truncated, limits.rows, limits.logBytes)
		s.Truncated = s.Truncated || len(plain) > 0
	case len(plain) > 0:
		s.Table = frameTable(plain[0], &s.Truncated, limits.rows, limits.plainBytes)
		s.Truncated = s.Truncated || len(streams) > 0
	}
	if len(series) > maxSeriesOut {
		series, s.Truncated = series[:maxSeriesOut], true
	}
	var cut bool
	if s.Series, cut = fit(series, seriesBudget); cut {
		s.Truncated = true
	}
	return s
}

func effectiveStep(res queryproxy.Result) time.Duration {
	var step time.Duration
	for _, q := range res.Queries {
		step = max(step, q.Step)
	}
	if step == 0 {
		return res.Step
	}
	return step
}

func joinNotes(notes ...string) string {
	kept := make([]string, 0, len(notes))
	for _, n := range notes {
		if n = strings.TrimRight(n, ". "); n != "" {
			kept = append(kept, n)
		}
	}
	return strings.Join(kept, ". ")
}

func (s *querySummary) noteSampling(ds datasource.Datasource) {
	if s.Kind != queryproxy.KindRange || len(s.Series) == 0 || ds.Type() != string(spec.Prometheus) {
		return
	}
	scrape := defaultScrapeStep
	if src, ok := ds.(datasource.MinStepSource); ok && src.MinStep() > 0 {
		scrape = src.MinStep()
	}
	step := time.Duration(s.StepMS) * time.Millisecond
	if step <= scrape {
		return
	}
	s.Note = joinNotes(s.Note, "min, max and last are of points sampled every "+step.String()+", so an extreme between samples is not shown; for an exact peak or low over the window, run max_over_time or min_over_time over the window as a query_instant")
}

func isLogStream(f datasource.Frame) bool {
	return len(f.Labels) > 0 && slices.ContainsFunc(f.Fields, func(field datasource.Field) bool { return field.Name == datasource.TimeNsFieldName })
}

func lineKeys(f datasource.Frame) []int64 {
	timeValues := []any(nil)
	for _, field := range f.Fields {
		if field.Type == datasource.FieldTime {
			timeValues = field.Values
			break
		}
	}
	keys := make([]int64, f.Rows())
	known := make([]bool, len(keys))
	for row := range keys {
		if ns, ok := datasource.TimeNsOf(f, row); ok {
			keys[row], known[row] = ns, true
		} else if row < len(timeValues) {
			if at, ok := timeValues[row].(time.Time); ok {
				keys[row], known[row] = at.UnixNano(), true
			}
		}
	}
	previous, have := int64(0), false
	for row := range keys {
		switch {
		case known[row]:
			previous, have = keys[row], true
		case have:
			keys[row], known[row] = previous, true
		}
	}
	following := int64(math.MinInt64)
	for row := len(keys) - 1; row >= 0; row-- {
		if known[row] {
			following = keys[row]
		} else {
			keys[row] = following
		}
	}
	return keys
}

func mergeLogStreams(streams []datasource.Frame) datasource.Frame {
	type line struct {
		ns     int64
		frame  int
		row    int
		labels string
	}
	var names []string
	types := map[string]datasource.FieldType{}
	var lines []line
	withLabels := false
	for i, f := range streams {
		for _, field := range f.Fields {
			if _, seen := types[field.Name]; !seen {
				names = append(names, field.Name)
				types[field.Name] = field.Type
			}
		}
		labels := labelsText(f.Labels)
		withLabels = withLabels || labels != ""
		for row, ns := range lineKeys(f) {
			lines = append(lines, line{ns: ns, frame: i, row: row, labels: labels})
		}
	}
	slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(b.ns, a.ns) })
	merged := make([]datasource.Field, len(names), len(names)+1)
	for i, name := range names {
		merged[i] = datasource.Field{Name: name, Type: types[name], Values: make([]any, len(lines))}
	}
	labelValues := make([]any, len(lines))
	for i, l := range lines {
		for j, name := range names {
			for _, field := range streams[l.frame].Fields {
				if field.Name == name && l.row < len(field.Values) {
					merged[j].Values[i] = field.Values[l.row]
				}
			}
		}
		labelValues[i] = l.labels
	}
	if withLabels {
		merged = append(merged, datasource.Field{Name: logLabelsColumn, Type: datasource.FieldString, Values: labelValues})
	}
	return datasource.Frame{Fields: merged}
}

func labelsText(labels map[string]string) string {
	parts := make([]string, 0, len(labels))
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		parts = append(parts, k+"="+labels[k])
	}
	return strings.Join(parts, ",")
}

func framesEmpty(frames []datasource.Frame) bool {
	for _, f := range frames {
		for _, field := range f.Fields {
			if field.Type == datasource.FieldTime {
				continue
			}
			if slices.ContainsFunc(field.Values, func(v any) bool { return v != nil }) {
				return false
			}
		}
	}
	return true
}

func isSeriesFrame(f datasource.Frame) bool {
	return f.IsSeries()
}

func frameSeries(f datasource.Frame) []seriesOut {
	var out []seriesOut
	for _, field := range f.Fields[1:] {
		if field.Type != datasource.FieldNumber {
			continue
		}
		out = append(out, fieldSeries(f.Labels, field))
	}
	return out
}

func fieldSeries(labels map[string]string, field datasource.Field) seriesOut {
	s := seriesOut{Name: clip(field.Name, maxStepNameBytes), Labels: clippedLabels(labels), Points: len(field.Values)}
	for _, v := range field.Values {
		n, ok := datasource.Float(v)
		if !ok {
			continue
		}
		s.NonNull++
		if !finite(n) {
			s.Last, s.LastNonFinite, s.NonFinite = nil, nonFiniteText(n), s.NonFinite.add(n)
			continue
		}
		s.Last, s.LastNonFinite = &n, ""
		if s.Min == nil || n < *s.Min {
			s.Min = &n
		}
		if s.Max == nil || n > *s.Max {
			s.Max = &n
		}
	}
	return s
}

func clippedLabels(labels map[string]string) map[string]string {
	if len(labels) == 0 {
		return nil
	}
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		out[clip(k, maxStepNameBytes)] = clip(v, maxSummaryCell)
	}
	return out
}

func frameTable(f datasource.Frame, truncated *bool, maxRows, budget int) *tableOut {
	fields := f.Fields
	if len(fields) > maxTableColumns {
		fields, *truncated = fields[:maxTableColumns], true
	}
	columns := make([]columnOut, len(fields))
	for i, field := range fields {
		columns[i] = columnOut{Name: clip(field.Name, maxStepNameBytes), Type: field.Type}
	}
	var cut bool
	if columns, cut = fit(columns, tableColumnsBudget); cut {
		*truncated = true
		fields = fields[:len(columns)]
	}
	total := f.Rows()
	rows := make([][]any, 0, min(total, maxRows))
	for i := range min(total, maxRows) {
		row := make([]any, len(fields))
		for j, field := range fields {
			if i < len(field.Values) {
				row[j] = cellValue(field.Values[i], maxSummaryCell)
			}
		}
		rows = append(rows, row)
	}
	if total > maxRows {
		*truncated = true
	}
	if rows, cut = fit(rows, budget); cut {
		*truncated = true
	}
	return &tableOut{Columns: columns, Rows: rows, TotalRows: total}
}
