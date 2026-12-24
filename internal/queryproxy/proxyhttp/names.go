package proxyhttp

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
)

const namesTimeout = 15 * time.Second

var (
	metricsParams = []string{"search", "limit"}
	labelsParams  = []string{"metric", "table", "search", "limit", "from", "to", "timezone"}
)

type metricsResponse struct {
	Datasource string              `json:"datasource"`
	Metrics    []datasource.Metric `json:"metrics"`
	Truncated  bool                `json:"truncated"`
}

type labelsResponse struct {
	Datasource string   `json:"datasource"`
	Labels     []string `json:"labels"`
	Truncated  bool     `json:"truncated"`
}

type labelValuesResponse struct {
	Datasource string   `json:"datasource"`
	Label      string   `json:"label"`
	Values     []string `json:"values"`
	Truncated  bool     `json:"truncated"`
}

func init() {
	registerRoutes(func(h *Handler, api auth.Routes) {
		api.GET("/datasources/:uid/metrics", auth.RoleViewer, auth.Read, h.metrics)
		api.GET("/datasources/:uid/labels", auth.RoleViewer, auth.Read, h.labels)
		api.GET("/datasources/:uid/labels/:name/values", auth.RoleViewer, auth.Read, h.labelValues)
	})
}

func (h *Handler) metrics(c *gin.Context) {
	names, ok := h.names(c, datasource.DiscoverMetrics, metricsParams, "")
	if !ok {
		return
	}
	c.JSON(http.StatusOK, metricsResponse{Datasource: names.Datasource, Metrics: names.Metrics, Truncated: names.Truncated})
}

func (h *Handler) labels(c *gin.Context) {
	names, ok := h.names(c, datasource.DiscoverLabels, labelsParams, "")
	if !ok {
		return
	}
	c.JSON(http.StatusOK, labelsResponse{Datasource: names.Datasource, Labels: names.Labels, Truncated: names.Truncated})
}

func (h *Handler) labelValues(c *gin.Context) {
	names, ok := h.names(c, datasource.DiscoverLabelValues, labelsParams, c.Param("name"))
	if !ok {
		return
	}
	c.JSON(http.StatusOK, labelValuesResponse{Datasource: names.Datasource, Label: names.Label, Values: names.Values, Truncated: names.Truncated})
}

func (h *Handler) names(c *gin.Context, kind datasource.DiscoverKind, allowed []string, label string) (queryproxy.Names, bool) {
	release, ok := h.acquire(c)
	if !ok {
		return queryproxy.Names{}, false
	}
	defer release()
	uid := c.Param("uid")
	if _, found := h.datasourceFor(c); !found {
		return queryproxy.Names{}, false
	}
	req, err := namesRequest(c.Request.URL.RawQuery, allowed)
	if err != nil {
		h.fail(c, err)
		return queryproxy.Names{}, false
	}
	req.Datasource, req.Kind, req.Label = uid, kind, label
	ctx, cancel := context.WithTimeout(c.Request.Context(), namesTimeout)
	defer cancel()
	names, err := h.runner.Names(ctx, req)
	switch {
	case err == nil:
		return names, true
	case errors.Is(err, queryproxy.ErrUnknownDatasource):
		abortError(c, http.StatusNotFound, string(queryproxy.CodeNotFound), "datasource not found")
	default:
		h.fail(c, err)
	}
	return queryproxy.Names{}, false
}

func namesRequest(rawQuery string, allowed []string) (req queryproxy.NamesRequest, err error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return req, invalidf("the query string is malformed")
	}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		if !slices.Contains(allowed, name) {
			return req, invalidf("unknown query parameter")
		}
		if len(query[name]) != 1 {
			return req, invalidf("%s must be given once", name)
		}
	}
	req.Search, req.Metric, req.Table = query.Get("search"), query.Get("metric"), query.Get("table")
	if query.Has("limit") {
		if req.Limit, err = namesLimit(query.Get("limit")); err != nil {
			return req, err
		}
	}
	if req.Range, err = namesRange(query.Get("from"), query.Get("to"), query.Get("timezone"), time.Now()); err != nil {
		return req, err
	}
	return req, nil
}

func namesLimit(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || strconv.Itoa(n) != value || n < 1 || n > queryproxy.MaxNamesLimit {
		return 0, invalidf("limit must be between 1 and %d", queryproxy.MaxNamesLimit)
	}
	return n, nil
}

func namesRange(from, to, timezone string, now time.Time) (datasource.TimeRange, error) {
	if from == "" && to == "" {
		return datasource.TimeRange{}, nil
	}
	if from == "" || to == "" {
		return datasource.TimeRange{}, invalidf("from and to must be given together")
	}
	q := url.Values{paramFrom: {from}, paramTo: {to}}
	if timezone != "" {
		q.Set(paramTimezone, timezone)
	}
	p, err := parseParams(q, false)
	if err != nil {
		return datasource.TimeRange{}, err
	}
	rng, _, err := p.timeRange(exploreDashboard("", "", queryproxy.KindInstant), now)
	return rng, err
}
