package objects

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
)

var ParentParams = map[string]string{"panel": "dashboard_id", "block": "observation_id", "service": "datasource_uid"}

var optionalParent = map[string]bool{"service": true}

type RefJSON struct {
	Kind     string  `json:"kind"`
	ID       string  `json:"id"`
	ParentID *string `json:"parent_id"`
}

type StateJSON struct {
	Name           string   `json:"name"`
	AllowedActions []string `json:"allowed_actions"`
}

type CardJSON struct {
	RefJSON
	Title string     `json:"title"`
	Text  string     `json:"text"`
	Links []RefJSON  `json:"links"`
	State *StateJSON `json:"state"`
}

func refJSON(r Ref) RefJSON {
	return RefJSON{Kind: r.Kind, ID: r.ID, ParentID: httpapi.OptionalString(r.Parent)}
}

func JSONOf(c Card, state *lifecycle.View) CardJSON {
	out := CardJSON{RefJSON: refJSON(c.Ref), Title: c.Title, Text: c.Text, Links: make([]RefJSON, len(c.Links))}
	for i, l := range c.Links {
		out.Links[i] = refJSON(l)
	}
	if state != nil {
		out.State = &StateJSON{Name: state.State, AllowedActions: state.Actions}
		if out.State.AllowedActions == nil {
			out.State.AllowedActions = []string{}
		}
	}
	return out
}

type Request struct {
	Ref    Ref
	Budget int
}

func (r *Registry) Check(kind, id string, parents map[string]string, budget *int) (Request, error) {
	if _, err := r.kind(kind); err != nil {
		return Request{}, &InvalidError{Message: "kind must be one of " + strings.Join(r.Kinds(), ", ")}
	}
	if strings.TrimSpace(id) == "" {
		return Request{}, &InvalidError{Message: "id is required"}
	}
	req := Request{Ref: Ref{Kind: kind, ID: id}, Budget: DefaultBudget}
	for parentOf, param := range ParentParams {
		value := parents[param]
		if value == "" {
			continue
		}
		if parentOf != kind {
			return Request{}, &InvalidError{Message: param + " is only for a " + parentOf}
		}
		req.Ref.Parent = value
	}
	if want, ok := ParentParams[kind]; ok && req.Ref.Parent == "" && !optionalParent[kind] {
		return Request{}, &InvalidError{Message: "a " + kind + " needs its " + want}
	}
	if budget != nil {
		if *budget < MinBudget || *budget > MaxBudget {
			return Request{}, &InvalidError{Message: "budget must be between " + strconv.Itoa(MinBudget) + " and " + strconv.Itoa(MaxBudget)}
		}
		req.Budget = *budget
	}
	return req, nil
}

type InvalidError struct{ Message string }

func (e *InvalidError) Error() string { return e.Message }

type Handler struct {
	objects *Registry
	logger  *slog.Logger
}

func NewHandler(objects *Registry, logger *slog.Logger) *Handler {
	return &Handler{objects: objects, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.GET("/objects/:kind/card", auth.RoleViewer, auth.Read, h.card)
}

func (h *Handler) card(c *gin.Context) {
	var budget *int
	if raw, ok := c.GetQuery("budget"); ok {
		n, err := strconv.Atoi(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "budget must be a whole number")
			return
		}
		budget = &n
	}
	parents := map[string]string{}
	for _, param := range ParentParams {
		parents[param] = c.Query(param)
	}
	req, err := h.objects.Check(c.Param("kind"), c.Query("id"), parents, budget)
	var invalid *InvalidError
	if errors.As(err, &invalid) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", invalid.Message)
		return
	}
	ctx, by := c.Request.Context(), httpapi.Caller(c)
	card, err := h.objects.Card(ctx, by, req.Ref, req.Budget)
	var state lifecycle.View
	if err == nil {
		state, err = h.objects.State(ctx, by, req.Ref)
	}
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", strings.ReplaceAll(req.Ref.Kind, "_", " ")+" not found")
		return
	case err != nil:
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, JSONOf(card, &state))
}

func (h *Handler) fail(c *gin.Context, err error) {
	if clientgone.Handle(c, h.logger, "describe object", err) {
		return
	}
	h.logger.ErrorContext(c.Request.Context(), "describe object", logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}
