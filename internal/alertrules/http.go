package alertrules

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const maxBodyBytes = 64 << 10

type seriesJSON struct {
	Labels map[string]string `json:"labels"`
	State  string            `json:"state"`
	Since  string            `json:"since"`
	Value  float64           `json:"value"`
}

type creatorJSON struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ruleJSON struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Kind            string          `json:"kind"`
	Source          json.RawMessage `json:"source"`
	Comparison      string          `json:"comparison"`
	Threshold       float64         `json:"threshold"`
	HoldSeconds     int             `json:"hold_seconds"`
	IntervalSeconds int             `json:"interval_seconds"`
	Severity        *string         `json:"severity"`
	State           string          `json:"state"`
	Status          string          `json:"status"`
	Problem         *string         `json:"problem"`
	Series          []seriesJSON    `json:"series"`
	CheckedAt       *string         `json:"checked_at"`
	CreatedBy       creatorJSON     `json:"created_by"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
}

type listJSON struct {
	AlertRules []ruleJSON `json:"alert_rules"`
}

type changeJSON struct {
	Name            *string         `json:"name"`
	Source          json.RawMessage `json:"source"`
	Comparison      *string         `json:"comparison"`
	Threshold       *float64        `json:"threshold"`
	HoldSeconds     *int            `json:"hold_seconds"`
	IntervalSeconds *int            `json:"interval_seconds"`
	Severity        *string         `json:"severity"`
	State           *string         `json:"state"`
}

func (b changeJSON) input(kind string) Input {
	return Input{
		Name: b.Name, Kind: kind, Source: b.Source, Comparison: b.Comparison, Threshold: b.Threshold,
		HoldSeconds: b.HoldSeconds, IntervalSeconds: b.IntervalSeconds, Severity: b.Severity, State: b.State,
	}
}

type Handler struct {
	rules  *Service
	logger *slog.Logger
}

func NewHandler(rules *Service, logger *slog.Logger) *Handler {
	return &Handler{rules: rules, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/alert-rules")
	g.GET("", auth.RoleViewer, auth.Read, h.list)
	g.POST("", auth.RoleEditor, auth.Write, h.create)
	g.GET("/:id", auth.RoleViewer, auth.Read, h.get)
	g.PATCH("/:id", auth.RoleEditor, auth.Write, h.update)
	g.DELETE("/:id", auth.RoleEditor, auth.Write, h.remove)
}

func jsonOf(r Rule) ruleJSON {
	out := ruleJSON{
		ID: r.ID, Name: r.Name, Kind: r.Kind, Source: r.Source, Comparison: r.Condition.Comparison, Threshold: r.Condition.Threshold,
		HoldSeconds: int(r.Condition.Hold / time.Second), IntervalSeconds: int(r.Interval / time.Second),
		Severity: httpapi.OptionalString(r.Severity), State: r.State, Status: r.Status, Problem: httpapi.OptionalString(r.Problem),
		Series: make([]seriesJSON, len(r.Series)), CheckedAt: httpapi.FormatOptionalTime(r.CheckedAt), CreatedBy: creatorJSON(r.CreatedBy),
		CreatedAt: httpapi.FormatTime(r.CreatedAt), UpdatedAt: httpapi.FormatTime(r.UpdatedAt),
	}
	for i, s := range r.Series {
		out.Series[i] = seriesJSON{Labels: s.Labels, State: s.State, Since: httpapi.FormatTime(s.Since), Value: s.Value}
	}
	return out
}

func (h *Handler) list(c *gin.Context) {
	rules, err := h.rules.List(c.Request.Context())
	if err != nil {
		h.fail(c, "list alert rules", err)
		return
	}
	body := listJSON{AlertRules: make([]ruleJSON, len(rules))}
	for i, r := range rules {
		body.AlertRules[i] = jsonOf(r)
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	rule, err := h.rules.Get(c.Request.Context(), id)
	h.answer(c, "get alert rule", http.StatusOK, rule, err)
}

func (h *Handler) create(c *gin.Context) {
	var body struct {
		Kind string `json:"kind"`
		changeJSON
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	rule, err := h.rules.Create(c.Request.Context(), httpapi.Caller(c), body.input(body.Kind))
	h.answer(c, "create alert rule", http.StatusCreated, rule, err)
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var body changeJSON
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	rule, err := h.rules.Update(c.Request.Context(), id, body.input(""))
	h.answer(c, "update alert rule", http.StatusOK, rule, err)
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.rules.Delete(c.Request.Context(), id); err != nil {
		h.fail(c, "delete alert rule", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) answer(c *gin.Context, action string, status int, rule Rule, err error) {
	if err != nil {
		h.fail(c, action, err)
		return
	}
	c.JSON(status, jsonOf(rule))
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	var refused *InvalidInputError
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
	case errors.Is(err, ErrUnchanged):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.As(err, &refused):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "invalid_alert_rule", refused.Message)
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
