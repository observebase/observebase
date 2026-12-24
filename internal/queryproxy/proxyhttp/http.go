package proxyhttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxInFlightPerPrincipal = 8
	maxVersion              = 1<<31 - 1
	lintTimeout             = 5 * time.Second
	maxLintQueryBytes       = 64 << 10
	maxLintBodyBytes        = 512 << 10
)

var (
	errInternal = errors.New("internal error")
	errTooLarge = errors.New("response too large")
)

type SpecSource interface {
	VersionSpec(ctx context.Context, id pgtype.UUID, version int) (*spec.Dashboard, error)
}

type BuildSpecs interface {
	ViewBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (dashboards.Build, error)
}

type Access interface {
	Dashboard(ctx context.Context, p auth.Principal, id pgtype.UUID) (folders.DashboardAccess, error)
	RequireDashboard(n folders.Need) gin.HandlerFunc
}

type Handler struct {
	runner   *queryproxy.Runner
	specs    SpecSource
	builds   BuildSpecs
	access   Access
	registry *datasource.Registry
	logger   *slog.Logger
	caches   *caches
	slots    *slots

	lintTimeout time.Duration
}

func NewHandler(runner *queryproxy.Runner, specs SpecSource, builds BuildSpecs, access Access, registry *datasource.Registry, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Handler{
		runner:   runner,
		specs:    specs,
		builds:   builds,
		access:   access,
		registry: registry,
		logger:   logger,
		caches:   newCaches(logger),
		slots:    &slots{held: map[string]int{}},

		lintTimeout: lintTimeout,
	}
}

func init() {
	registerRoutes(func(h *Handler, api auth.Routes) {
		api.GET("/dashboards/:id/versions/:version/panels/:panel_id/data", auth.RoleViewer, auth.Read, h.access.RequireDashboard(folders.NeedView), h.data)
		api.GET("/dashboards/:id/versions/:version/variables/:name/values", auth.RoleViewer, auth.Read, h.access.RequireDashboard(folders.NeedView), h.values)
		api.POST("/datasources/:uid/lint", auth.RoleViewer, auth.Read, h.lint)
	})
}

var routeRegistrars []func(h *Handler, api auth.Routes)

func registerRoutes(f func(h *Handler, api auth.Routes)) {
	routeRegistrars = append(routeRegistrars, f)
}

func (h *Handler) Register(api auth.Routes) {
	for _, f := range routeRegistrars {
		f(h, api)
	}
}

type dataMeta struct {
	Kind           queryproxy.Kind `json:"kind"`
	From           string          `json:"from"`
	To             string          `json:"to"`
	StepMS         int64           `json:"step_ms"`
	Queries        []queryMeta     `json:"queries"`
	Cached         bool            `json:"cached"`
	ExecutedAt     string          `json:"executed_at"`
	SourcePanel    string          `json:"source_panel,omitempty"`
	Truncated      bool            `json:"truncated"`
	Partial        bool            `json:"partial"`
	SeriesShown    int             `json:"series_shown,omitempty"`
	SeriesTotal    int             `json:"series_total,omitempty"`
	Warning        string          `json:"warning,omitempty"`
	Hint           string          `json:"hint,omitempty"`
	Unapplied      []string        `json:"unapplied_filters,omitempty"`
	Note           string          `json:"note,omitempty"`
	Rows           int             `json:"rows"`
	RowsTotal      int             `json:"rows_total,omitempty"`
	Oldest         string          `json:"oldest,omitempty"`
	Newest         string          `json:"newest,omitempty"`
	JobsDone       int64           `json:"jobs_done,omitempty"`
	JobsTotal      int64           `json:"jobs_total,omitempty"`
	InspectedBytes int64           `json:"inspected_bytes,omitempty"`
	ElapsedMS      int64           `json:"elapsed_ms,omitempty"`
	Bytes          int64           `json:"bytes,omitempty"`
	Page           *pageMeta       `json:"page,omitempty"`
}

type pageMeta struct {
	Page          int    `json:"page"`
	PageSize      int    `json:"page_size"`
	Total         *int64 `json:"total,omitempty"`
	TotalRelation string `json:"total_relation"`
	HasNext       bool   `json:"has_next"`
	HasPrev       bool   `json:"has_prev"`
	Next          string `json:"next,omitempty"`
	Prev          string `json:"prev,omitempty"`
	Window        int    `json:"window,omitempty"`
	Plain         bool   `json:"plain,omitempty"`
}

type resultMeta struct {
	page           *pageMeta
	truncated      bool
	partial        bool
	warning        string
	seriesShown    int
	seriesTotal    int
	hint           string
	unapplied      []string
	rows           int
	rowsTotal      int
	oldest         time.Time
	newest         time.Time
	jobsDone       int64
	jobsTotal      int64
	inspectedBytes int64
	bytes          int64
	elapsed        time.Duration
}

func resultMetaOf(kind queryproxy.Kind, frames []datasource.Frame) resultMeta {
	merged := datasource.MergeMeta(frames)
	m := resultMeta{
		truncated:      merged.Truncated,
		partial:        merged.Partial,
		warning:        merged.Warning,
		hint:           merged.Hint,
		unapplied:      merged.UnappliedFilters,
		rowsTotal:      merged.RowsTotal,
		jobsDone:       merged.JobsDone,
		jobsTotal:      merged.JobsTotal,
		inspectedBytes: merged.InspectedBytes,
		bytes:          merged.Bytes,
	}
	for _, f := range frames {
		if kind == queryproxy.KindInstant || !f.IsSeries() {
			m.rows += f.Rows()
		}
		i := slices.IndexFunc(f.Fields, func(field datasource.Field) bool { return field.Type == datasource.FieldTime })
		if i < 0 {
			continue
		}
		for _, v := range f.Fields[i].Values {
			at, ok := v.(time.Time)
			if !ok {
				continue
			}
			if m.oldest.IsZero() || at.Before(m.oldest) {
				m.oldest = at
			}
			if m.newest.IsZero() || at.After(m.newest) {
				m.newest = at
			}
		}
	}
	return m
}

func (m resultMeta) capped() bool { return m.seriesTotal > m.seriesShown }

func (m resultMeta) note(canPage bool) string {
	note := queryproxy.LimitNote(m.truncated, m.partial, m.page != nil && m.page.HasNext, canPage)
	if !m.capped() {
		return note
	}
	return strings.Join(slices.DeleteFunc([]string{note, queryproxy.SeriesCapNote(m.seriesShown, m.seriesTotal)}, func(n string) bool { return n == "" }), ". ")
}

func (m resultMeta) took(elapsed time.Duration) resultMeta {
	m.elapsed = elapsed
	return m
}

func formatEdge(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

type valuesResponse struct {
	Values    []string `json:"values"`
	Texts     []string `json:"texts,omitempty"`
	Truncated bool     `json:"truncated"`
	Cached    bool     `json:"cached"`
}

func (e valuesEntry) response(cached bool) valuesResponse {
	return valuesResponse{Values: e.values, Texts: e.texts, Truncated: e.truncated, Cached: cached}
}

type lintRequest struct {
	Query *string `json:"query"`
}

type lintResponse struct {
	Diagnostics []datasource.Diagnostic `json:"diagnostics"`
}

func readingStored(c *gin.Context, f folders.Folder) context.Context {
	c.Request = c.Request.WithContext(folders.ReadingIn(c.Request.Context(), f))
	return c.Request.Context()
}

func (h *Handler) data(c *gin.Context) {
	ctx := readingStored(c, folders.DashboardFrom(c).Folder)
	query, ok := h.readQuery(c)
	if !ok {
		return
	}
	release, ok := h.acquire(c)
	if !ok {
		return
	}
	defer release()
	id, version, err := address(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	p, err := parseParams(query, true)
	if err != nil {
		h.fail(c, err)
		return
	}
	v, err := h.dashboard(ctx, id, version)
	if err == nil && !h.readable(ctx, v) {
		err = fmt.Errorf("%w: %q", queryproxy.ErrPanelNotFound, c.Param("panel_id"))
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.serveData(c, p, v, c.Param("panel_id"), &cachedVersion{id: id, version: version})
}

type cachedVersion struct {
	id      pgtype.UUID
	version int
}

func (h *Handler) serveData(c *gin.Context, p params, v loadedVersion, panelID string, cached *cachedVersion) {
	ctx := c.Request.Context()
	if cached == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, queryproxy.DraftLimits.Timeout+queryproxy.DraftGrace)
		defer cancel()
	}
	d := v.dashboard
	found, ok := d.FindDataPanel(panelID)
	if !ok {
		h.fail(c, fmt.Errorf("%w: %q", queryproxy.ErrPanelNotFound, panelID))
		return
	}
	sourcePanel, hidden := "", false
	if source, reuses := d.SourceOf(panelID); reuses {
		hidden = found.Panel.Queries[0].Hide
		found, panelID, sourcePanel = source, source.Panel.ID, source.Panel.ID
	}
	write := func(e dataEntry, cached bool, executedAt time.Time) {
		if p.hideQueryText {
			e = withoutExecuted(e)
		}
		writeData(c, e, cached, executedAt, sourcePanel)
	}
	now := time.Now()
	al, err := p.panelWindow(d, found.Panel, now)
	if err != nil {
		h.fail(c, err)
		return
	}
	kind := queryproxy.PanelKind(found.Panel)
	user, scope := cacheScope(ctx, v)
	selections, err := h.runner.Defaults(ctx, d, al.rng, p.selections, user)
	if err != nil {
		h.fail(c, err)
		return
	}
	if hidden {
		write(noQueriesEntry(kind, al, now), false, now)
		return
	}
	if cached == nil {
		req := dataRequest(d, panelID, al, selections, user)
		req.Limits = queryproxy.DraftLimits
		entry, err := h.render(ctx, req)
		if err != nil {
			h.fail(c, err)
			return
		}
		write(entry, false, entry.executedAt)
		return
	}
	if err := h.runner.CheckPanelAccess(ctx, d, panelID, selections); err != nil {
		h.fail(c, err)
		return
	}
	key := dataKey(h.registry.Generation(ctx), cached.id, cached.version, panelID, kind, al, selections, scope)
	entry, at, hit := h.caches.data.Get(key)
	h.runner.RecordCacheLookup(hit)
	if hit {
		write(entry, true, at)
		return
	}
	entry, err = h.caches.dataFlights.Do(ctx, string(key[:]), func(ctx context.Context) (dataEntry, error) {
		return h.execute(ctx, key, d, panelID, al, selections, user)
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	write(entry, false, entry.executedAt)
}

func dataRequest(d *spec.Dashboard, panelID string, al alignment, selections map[string]queryproxy.Selection, user datasource.QueryUser) queryproxy.Request {
	return queryproxy.Request{
		Dashboard:     d,
		PanelID:       panelID,
		Range:         al.rng,
		Selections:    selections,
		MaxDataPoints: al.maxDataPoints,
		Exemplars:     true,
		User:          user,
		Zone:          al.zone,
	}
}

func noQueriesEntry(kind queryproxy.Kind, al alignment, now time.Time) dataEntry {
	entry := dataEntry{frames: json.RawMessage("[]"), queries: []queryMeta{}, kind: kind, from: al.rng.From, to: al.rng.To, executedAt: now}
	if kind == queryproxy.KindRange {
		entry.step = queryproxy.StepFor(al.rng, al.maxDataPoints)
	}
	return entry
}

func (h *Handler) execute(ctx context.Context, key cacheKey, d *spec.Dashboard, panelID string, al alignment, selections map[string]queryproxy.Selection, user datasource.QueryUser) (result dataEntry, err error) {
	defer func() {
		if p := recover(); p != nil {
			h.logPanic(ctx, panelID, p)
			result, err = dataEntry{}, errInternal
		}
	}()
	if cached, stored, ok := h.caches.data.Get(key); ok {
		cached.executedAt = stored
		return cached, nil
	}
	entry, err := h.render(ctx, dataRequest(d, panelID, al, selections, user))
	if err != nil {
		return dataEntry{}, err
	}
	if entry.cost() <= resultMaxEntry {
		entry.executedAt = h.caches.data.Put(key, entry, entry.cost())
	}
	return entry, nil
}

func (h *Handler) render(ctx context.Context, req queryproxy.Request) (dataEntry, error) {
	entry, _, err := h.renderRun(ctx, req)
	return entry, err
}

func (h *Handler) renderRun(ctx context.Context, req queryproxy.Request) (entry dataEntry, res queryproxy.Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			h.logPanic(ctx, req.PanelID, p)
			entry, res, err = dataEntry{}, queryproxy.Result{}, errInternal
		}
	}()
	found, _ := req.Dashboard.FindDataPanel(req.PanelID)
	n := len(found.Panel.Queries)
	parts, exemplarParts := make([][]byte, n), make([][]byte, n)
	admitted, shown := make([]queryproxy.QueryResult, n), make([]int, n)
	var (
		mu          sync.Mutex
		total       int
		seriesTotal int
	)
	capsSeries := queryproxy.CapsSeries(found.Panel.Type)
	req.Admit = func(index int, q queryproxy.QueryResult) error {
		var kept, all int
		if capsSeries {
			q.Frames, kept, all = queryproxy.CapSeries(q.Frames, queryproxy.MaxPanelSeries)
		}
		part, err := queryproxy.MarshalFrames([]queryproxy.QueryResult{q})
		if err != nil {
			h.logger.ErrorContext(ctx, "convert panel frames", append([]any{slog.String("panel_id", req.PanelID)}, failureAttrs(err)...)...)
			return errInternal
		}
		var exemplars []byte
		if q.ExemplarStatus != "" {
			if exemplars, err = marshalExemplars(q); err != nil {
				h.logger.ErrorContext(ctx, "convert panel exemplars", append([]any{slog.String("panel_id", req.PanelID)}, failureAttrs(err)...)...)
				return errInternal
			}
		}
		mu.Lock()
		defer mu.Unlock()
		parts[index], exemplarParts[index] = part, exemplars
		admitted[index], shown[index], seriesTotal = q, kept, seriesTotal+all
		if total += len(part) + len(exemplars); total > maxResponseBytes {
			return &queryproxy.AbortError{Err: errTooLarge}
		}
		return nil
	}
	started := time.Now()
	res, err = h.runner.RunPanel(ctx, req)
	if err != nil {
		return dataEntry{}, queryproxy.Result{}, err
	}
	elapsed := time.Since(started)
	seriesShown := 0
	for i, share := range queryproxy.ShareSeries(shown, queryproxy.MaxPanelSeries) {
		seriesShown += share
		if share == shown[i] {
			continue
		}
		q := admitted[i]
		q.Frames, _, _ = queryproxy.CapSeries(q.Frames, share)
		if parts[i], err = queryproxy.MarshalFrames([]queryproxy.QueryResult{q}); err != nil {
			h.logger.ErrorContext(ctx, "convert panel frames", append([]any{slog.String("panel_id", req.PanelID)}, failureAttrs(err)...)...)
			return dataEntry{}, queryproxy.Result{}, errInternal
		}
	}
	queries := make([]queryMeta, len(res.Queries))
	asked := false
	for i, q := range res.Queries {
		queries[i] = queryMeta{Ref: q.Ref, Kind: q.Kind, StepMS: q.Step.Milliseconds(), Exemplars: q.ExemplarStatus, Executed: q.Executed}
		asked = asked || q.ExemplarStatus != ""
	}
	var exemplars json.RawMessage
	if asked {
		exemplars = joinFrames(exemplarParts)
	}
	meta := resultMetaOf(res.Kind, res.Frames()).took(elapsed)
	if seriesTotal > seriesShown {
		meta.seriesShown, meta.seriesTotal = seriesShown, seriesTotal
	}
	return dataEntry{frames: joinFrames(parts), exemplars: exemplars, queries: queries, kind: res.Kind, from: res.Range.From, to: res.Range.To, step: res.Step, meta: meta, executedAt: time.Now()}, res, nil
}

func (h *Handler) logPanic(ctx context.Context, panelID string, p any) {
	h.logger.ErrorContext(ctx, "query proxy panicked",
		slog.String("panel_id", panelID),
		slog.String("panic_type", fmt.Sprintf("%T", p)))
}

func cacheScope(ctx context.Context, v loadedVersion) (user datasource.QueryUser, scope string) {
	principal, _ := auth.FromContext(ctx)
	user = queryproxy.UserFor(principal)
	if v.usesUser {
		scope = principalScope(principal.Kind, user)
	}
	if datasource.ReadsRestricted(ctx) {
		scope += restrictedScope
	}
	return user, scope
}

func withoutExecuted(e dataEntry) dataEntry {
	queries := make([]queryMeta, len(e.queries))
	for i, q := range e.queries {
		q.Executed = ""
		queries[i] = q
	}
	e.queries = queries
	return e
}

func writeData(c *gin.Context, e dataEntry, cached bool, executedAt time.Time, sourcePanel string) {
	body, err := e.body(cached, executedAt, sourcePanel)
	if err != nil {
		_ = c.AbortWithError(http.StatusInternalServerError, err)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", body)
}

func (e dataEntry) body(cached bool, executedAt time.Time, sourcePanel string) ([]byte, error) {
	meta, err := json.Marshal(e.wireMeta(cached, executedAt, sourcePanel))
	if err != nil {
		return nil, err
	}
	const frames, exemplars, metadata, end = `{"frames":`, `,"exemplars":`, `,"meta":`, `}`
	body := make([]byte, 0, len(frames)+len(e.frames)+len(exemplars)+len(e.exemplars)+len(metadata)+len(meta)+len(end))
	body = append(append(body, frames...), e.frames...)
	if len(e.exemplars) > 0 {
		body = append(append(body, exemplars...), e.exemplars...)
	}
	body = append(append(body, metadata...), meta...)
	return append(body, end...), nil
}

func (e dataEntry) wireMeta(cached bool, executedAt time.Time, sourcePanel string) dataMeta {
	return dataMeta{
		Kind:           e.kind,
		From:           formatTime(e.from),
		To:             formatTime(e.to),
		StepMS:         e.step.Milliseconds(),
		Queries:        e.queries,
		Cached:         cached,
		ExecutedAt:     formatTime(executedAt),
		SourcePanel:    sourcePanel,
		Truncated:      e.meta.truncated,
		Partial:        e.meta.partial || e.meta.capped(),
		SeriesShown:    e.meta.seriesShown,
		SeriesTotal:    e.meta.seriesTotal,
		Warning:        e.meta.warning,
		Hint:           e.meta.hint,
		Unapplied:      e.meta.unapplied,
		Note:           e.meta.note(e.canPage),
		Rows:           e.meta.rows,
		RowsTotal:      e.meta.rowsTotal,
		Oldest:         formatEdge(e.meta.oldest),
		Newest:         formatEdge(e.meta.newest),
		JobsDone:       e.meta.jobsDone,
		JobsTotal:      e.meta.jobsTotal,
		InspectedBytes: e.meta.inspectedBytes,
		ElapsedMS:      e.meta.elapsed.Milliseconds(),
		Bytes:          e.meta.bytes,
		Page:           e.meta.page,
	}
}

func (h *Handler) values(c *gin.Context) {
	ctx := readingStored(c, folders.DashboardFrom(c).Folder)
	query, ok := h.readQuery(c)
	if !ok {
		return
	}
	release, ok := h.acquire(c)
	if !ok {
		return
	}
	defer release()
	id, version, err := address(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	p, err := parseParams(query, false)
	if err != nil {
		h.fail(c, err)
		return
	}
	v, err := h.dashboard(ctx, id, version)
	if err == nil && !h.readable(ctx, v) {
		err = dashboards.ErrNotFound
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	h.serveValues(c, p, v, c.Param("name"), &cachedVersion{id: id, version: version})
}

func (h *Handler) serveValues(c *gin.Context, p params, v loadedVersion, name string, cached *cachedVersion) {
	ctx := c.Request.Context()
	if cached == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, queryproxy.DraftLimits.Timeout+queryproxy.DraftGrace)
		defer cancel()
	}
	d := v.dashboard
	rng, _, err := p.timeRange(d, time.Now())
	if err != nil {
		h.fail(c, err)
		return
	}
	entry, hit, err := h.variableOptions(ctx, v, cached, name, valuesRange(rng), p.selections)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, entry.response(hit))
}

func valuesRange(rng datasource.TimeRange) datasource.TimeRange {
	return align(rng, queryproxy.KindRange, defaultMaxDataPoints, time.UTC).rng
}

func (h *Handler) variableOptions(ctx context.Context, v loadedVersion, cached *cachedVersion, name string, rng datasource.TimeRange, selections map[string]queryproxy.Selection) (entry valuesEntry, hit bool, err error) {
	d := v.dashboard
	user, scope := cacheScope(ctx, v)
	if cached == nil {
		options, truncated, err := h.runner.VariableValues(ctx, d, name, rng, selections, user)
		return newValuesEntry(options, truncated), false, err
	}
	if err := h.runner.CheckVariableAccess(ctx, d, name, selections); err != nil {
		return valuesEntry{}, false, err
	}
	key := valuesKey(h.registry.Generation(ctx), cached.id, cached.version, name, rng.From, rng.To, selections, scope)
	if entry, _, ok := h.caches.values.Get(key); ok {
		return entry, true, nil
	}
	options, truncated, err := h.runner.VariableValues(ctx, d, name, rng, selections, user)
	if err != nil {
		return valuesEntry{}, false, err
	}
	entry = newValuesEntry(options, truncated)
	if i := slices.IndexFunc(d.Variables, func(v spec.Variable) bool { return v.Name == name }); i >= 0 && d.Variables[i].Type == spec.QueryVariable {
		if entry.cost() <= valuesMaxEntry {
			h.caches.values.Put(key, entry, entry.cost())
		}
	}
	return entry, false, nil
}

func (h *Handler) lint(c *gin.Context) {
	release, ok := h.acquire(c)
	if !ok {
		return
	}
	defer release()
	inst, ok := h.datasourceFor(c)
	if !ok {
		return
	}
	var req lintRequest
	if !httpapi.DecodeBody(c, &req, maxLintBodyBytes) {
		return
	}
	if status, code, msg := req.validate(); status != 0 {
		abortError(c, status, code, msg)
		return
	}
	releaseUpstream, ok := h.acquireUpstream(c, inst.UID)
	if !ok {
		return
	}
	defer releaseUpstream()
	ctx, cancel := context.WithTimeout(c.Request.Context(), h.lintTimeout)
	defer cancel()
	diagnostics, err := h.safeLint(ctx, inst, *req.Query)
	if err != nil {
		h.fail(c, err)
		return
	}
	if err := c.Request.Context().Err(); err != nil {
		h.fail(c, err)
		return
	}
	if diagnostics == nil {
		diagnostics = []datasource.Diagnostic{}
	}
	c.JSON(http.StatusOK, lintResponse{Diagnostics: diagnostics})
}

func (h *Handler) datasourceFor(c *gin.Context) (datasource.Instance, bool) {
	inst, err := h.registry.For(c.Request.Context(), c.Param("uid"))
	if err != nil {
		abortError(c, http.StatusNotFound, string(queryproxy.CodeNotFound), "datasource not found")
		return datasource.Instance{}, false
	}
	return inst, true
}

func (h *Handler) acquireUpstream(c *gin.Context, datasourceUID string) (release func(), ok bool) {
	release, err := h.runner.AcquireUpstreamBounded(c.Request.Context(), datasourceUID)
	if err != nil {
		h.fail(c, err)
		return nil, false
	}
	return release, true
}

func (h *Handler) safeLint(ctx context.Context, inst datasource.Instance, text string) (diagnostics []datasource.Diagnostic, err error) {
	defer func() {
		if p := recover(); p != nil {
			h.logger.ErrorContext(ctx, "datasource lint panicked",
				slog.String("datasource", inst.UID),
				slog.String("panic_type", fmt.Sprintf("%T", p)))
			diagnostics, err = nil, errInternal
		}
	}()
	return inst.Datasource.Lint(ctx, text)
}

func (r lintRequest) validate() (status int, code, message string) {
	switch {
	case r.Query != nil && len(*r.Query) > maxLintQueryBytes:
		return http.StatusBadRequest, string(queryproxy.CodeQueryTooLong), "query must be at most 64 KiB"
	case r.Query == nil || len(*r.Query) == 0:
		return http.StatusBadRequest, string(queryproxy.CodeInvalidRequest), "query must be from 1 byte to 64 KiB"
	}
	return 0, "", ""
}

func (h *Handler) dashboard(ctx context.Context, id pgtype.UUID, version int) (loadedVersion, error) {
	key := specKey{id: id, version: version}
	if v, _, ok := h.caches.specs.Get(key); ok {
		return v, nil
	}
	d, err := h.specs.VersionSpec(ctx, id, version)
	switch {
	case err == nil:
		v := h.loaded(d)
		h.caches.specs.Put(key, v, 1)
		return v, nil
	case errors.Is(err, dashboards.ErrNotFound), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return loadedVersion{}, err
	default:
		h.logger.ErrorContext(ctx, "load dashboard version", failureAttrs(err)...)
		return loadedVersion{}, errInternal
	}
}

func (h *Handler) loaded(d *spec.Dashboard) loadedVersion {
	return loadedVersion{dashboard: d, usesUser: queryproxy.DashboardUsesUser(d)}
}

func (h *Handler) readable(ctx context.Context, v loadedVersion) bool {
	return datasource.ReadsRestricted(ctx) || !h.runner.UsesRestricted(ctx, v.dashboard)
}

func failureAttrs(err error) []any {
	_, code, _ := queryproxy.Classify(err)
	return append([]any{slog.String("error_code", code)}, logattrs.Safe(err)...)
}

func (h *Handler) fail(c *gin.Context, err error) {
	if clientgone.Handle(c, h.logger, "query proxy", err) {
		return
	}
	if errors.Is(err, dashboards.ErrNotFound) {
		abortFailure(c, http.StatusNotFound, string(queryproxy.CodeNotFound), err.Error())
		return
	}
	if errors.Is(err, errTooLarge) {
		abortFailure(c, http.StatusUnprocessableEntity, string(queryproxy.CodeLimitExceeded), errTooLarge.Error())
		return
	}
	status, code, message := queryproxy.Classify(err)
	if status == 0 {
		h.logger.ErrorContext(c.Request.Context(), "query proxy: canceled while the client is still connected", failureAttrs(err)...)
		status, code, message = queryproxy.Classify(errInternal)
	}
	var qe *queryproxy.QueryError
	if errors.As(err, &qe) {
		abortJSON(c, status, gin.H{"error": failureMessage(c, code, message), "code": code, "ref": qe.Ref})
		return
	}
	abortFailure(c, status, code, message)
}

func abortFailure(c *gin.Context, status int, code, message string) {
	abortError(c, status, code, failureMessage(c, code, message))
}

func failureMessage(c *gin.Context, code, message string) string {
	if c.GetBool(publicFailuresKey) {
		return publicFailureMessage(code)
	}
	return message
}

func (h *Handler) tooLarge(c *gin.Context, size int) bool {
	if size <= maxResponseBytes {
		return false
	}
	h.fail(c, errTooLarge)
	return true
}

func (h *Handler) readQuery(c *gin.Context) (url.Values, bool) {
	query, err := parseQuery(c.Request.URL.RawQuery)
	switch {
	case err == nil:
		return query, true
	case errors.Is(err, errQueryNotInSpec):
		forbidQuery(c)
	default:
		h.fail(c, err)
	}
	return nil, false
}

func (h *Handler) acquire(c *gin.Context) (release func(), ok bool) {
	principal, _ := auth.FromContext(c.Request.Context())
	return h.acquireKey(c, principal.ID)
}

func (h *Handler) acquireKey(c *gin.Context, key string) (release func(), ok bool) {
	release, ok = h.slots.acquire(key)
	if !ok {
		tooManyRequests(c)
	}
	return release, ok
}

func (h *Handler) AcquireQuery(principalID string) (release func(), ok bool) {
	return h.slots.acquire(principalID)
}

func tooManyRequests(c *gin.Context) {
	abortError(c, http.StatusTooManyRequests, "too_many_requests", "too many in-flight query requests")
}

func forbidQuery(c *gin.Context) {
	abortError(c, http.StatusForbidden, "query_not_in_spec", "the query proxy only runs saved panel queries")
}

func abortError(c *gin.Context, status int, code, message string) {
	abortJSON(c, status, gin.H{"error": message, "code": code})
}

func abortJSON(c *gin.Context, status int, body any) {
	if status == http.StatusTooManyRequests {
		c.Header("Retry-After", "1")
	}
	c.AbortWithStatusJSON(status, body)
}

func address(c *gin.Context) (id pgtype.UUID, version int, err error) {
	id, ok := parseID(c.Param("id"))
	if !ok {
		return id, 0, invalidf("id must be a UUID")
	}
	n, convErr := strconv.Atoi(c.Param("version"))
	if convErr != nil || !validVersion(n) || strconv.Itoa(n) != c.Param("version") {
		return id, 0, invalidf("version must be a positive 32-bit integer")
	}
	return id, n, nil
}

func parseID(raw string) (id pgtype.UUID, ok bool) {
	id, err := db.ParseUUID(raw)
	return id, err == nil
}

func validVersion(n int) bool {
	return n >= 1 && n <= maxVersion
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

type slots struct {
	mu   sync.Mutex
	held map[string]int
}

func (s *slots) acquire(principalID string) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held[principalID] >= maxInFlightPerPrincipal {
		return nil, false
	}
	s.held[principalID]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.held[principalID]--; s.held[principalID] <= 0 {
				delete(s.held, principalID)
			}
		})
	}, true
}
