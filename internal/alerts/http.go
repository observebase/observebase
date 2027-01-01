package alerts

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxBodyBytes   = 4 << 20
	maxFilterBytes = 800

	DefaultLimit = 50
	MaxLimit     = 200
)

type SourceJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type JSON struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Summary     string            `json:"summary"`
	State       string            `json:"state"`
	Severity    *string           `json:"severity"`
	Service     *string           `json:"service"`
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	URL         *string           `json:"url"`
	Source      SourceJSON        `json:"source"`
	StartedAt   string            `json:"started_at"`
	EndedAt     *string           `json:"ended_at"`
	ReceivedAt  string            `json:"received_at"`
	Count       int               `json:"count"`
	Recovery    *recoveryJSON     `json:"recovery"`
}

type verdictJSON struct {
	Verdict       string `json:"verdict"`
	Reason        string `json:"reason"`
	RunID         string `json:"run_id"`
	ObservationID string `json:"observation_id"`
	AgentName     string `json:"agent_name"`
	CreatedAt     string `json:"created_at"`
}

type verdictsJSON struct {
	Verdicts []verdictJSON `json:"verdicts"`
}

type listJSON struct {
	Alerts []JSON `json:"alerts"`
	httpapi.Page
}

type receivedJSON struct {
	Opened    int `json:"opened"`
	Resolved  int `json:"resolved"`
	Unchanged int `json:"unchanged"`
	Ignored   int `json:"ignored"`
}

type Handler struct {
	alerts *Service
	logger *slog.Logger
}

func NewHandler(alerts *Service, logger *slog.Logger) *Handler {
	return &Handler{alerts: alerts, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/alerts")
	g.GET("", auth.RoleViewer, auth.Read, h.list)
	g.GET("/:id", auth.RoleViewer, auth.Read, h.get)
	g.GET("/:id/verdicts", auth.RoleViewer, auth.Read, h.verdicts)
	g.POST("", auth.RoleCommenter, auth.Write, h.receive)
}

func JSONOf(a Alert) JSON {
	return JSON{
		ID: a.ID, Title: a.Title, Summary: a.Summary, State: a.State,
		Severity: httpapi.OptionalString(a.Severity), Service: httpapi.OptionalString(a.Service),
		Labels: a.Labels, Annotations: a.Annotations, URL: httpapi.OptionalString(a.URL),
		Source:    SourceJSON(a.Source),
		StartedAt: httpapi.FormatTime(a.StartedAt), EndedAt: httpapi.FormatOptionalTime(a.EndedAt), ReceivedAt: httpapi.FormatTime(a.ReceivedAt),
		Count: a.Count, Recovery: a.Recovery.json(),
	}
}

func (h *Handler) receive(c *gin.Context) {
	var body struct {
		Alerts []Incoming `json:"alerts"`
	}
	err := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, maxBodyBytes)).Decode(&body)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		httpapi.AbortError(c, http.StatusRequestEntityTooLarge, "too_large", "request body is too large")
		return
	case err != nil:
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "request body must be the JSON that Alertmanager sends to a webhook")
		return
	}
	caller, ctx := httpapi.Caller(c), c.Request.Context()
	got, err := h.alerts.Receive(ctx, caller, body.Alerts)
	switch {
	case errors.Is(err, ErrNoAlerts):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "invalid_alerts", err.Error())
		return
	case err != nil:
		h.fail(c, "receive alerts", err)
		return
	}
	h.logger.InfoContext(ctx, "received alerts", slog.String("actor_id", caller.ID), slog.Int("opened", got.Opened), slog.Int("resolved", got.Resolved), slog.Int("unchanged", got.Unchanged), slog.Int("ignored", got.Ignored))
	c.JSON(http.StatusOK, receivedJSON(got))
}

func (h *Handler) get(c *gin.Context) {
	if _, a, ok := h.open(c); ok {
		c.JSON(http.StatusOK, JSONOf(a))
	}
}

func (h *Handler) open(c *gin.Context) (pgtype.UUID, Alert, bool) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return id, Alert{}, false
	}
	a, err := h.alerts.Get(c.Request.Context(), id)
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
		return id, Alert{}, false
	case err != nil:
		h.fail(c, "get alert", err)
		return id, Alert{}, false
	}
	return id, a, true
}

func (h *Handler) verdicts(c *gin.Context) {
	id, _, ok := h.open(c)
	if !ok {
		return
	}
	given, err := h.alerts.Verdicts(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "list the verdicts on an alert", err)
		return
	}
	body := verdictsJSON{Verdicts: make([]verdictJSON, len(given))}
	for i, v := range given {
		body.Verdicts[i] = verdictJSON{Verdict: v.Action, Reason: v.Reason, RunID: v.RunID, ObservationID: v.ObservationID, AgentName: v.AgentName, CreatedAt: httpapi.FormatTime(v.At)}
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) list(c *gin.Context) {
	paging, ok := httpapi.PageParams(c, DefaultLimit)
	if !ok {
		return
	}
	after, ok := httpapi.DecodeTimeCursor(paging.Cursor)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor is not valid")
		return
	}
	q := Query{State: c.Query("state"), Severity: strings.ToLower(c.Query("severity")), Service: c.Query("service"), After: after, Offset: paging.Offset, Limit: paging.Limit}
	if problem := q.Problem(); problem != "" {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", problem)
		return
	}
	page, err := h.alerts.List(c.Request.Context(), q)
	if err != nil {
		h.fail(c, "list alerts", err)
		return
	}
	total, err := h.alerts.Count(c.Request.Context(), q)
	if err != nil {
		h.fail(c, "count alerts", err)
		return
	}
	next := ""
	if page.Next != nil {
		next = httpapi.EncodeTimeCursor(page.Next.Time, page.Next.ID.String())
	}
	body := listJSON{Alerts: make([]JSON, len(page.Alerts)), Page: httpapi.NewPage(next, total)}
	for i, a := range page.Alerts {
		body.Alerts[i] = JSONOf(a)
	}
	c.JSON(http.StatusOK, body)
}

func (q Query) Problem() string {
	switch {
	case q.State != "" && !slices.Contains(States, q.State):
		return "state must be firing or resolved"
	case len(q.Severity) > maxFilterBytes || len(q.Service) > maxFilterBytes:
		return "severity and service must be at most 800 bytes"
	case strings.ContainsRune(q.Severity+q.Service, 0):
		return "severity and service must not contain NUL"
	}
	return ""
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}
