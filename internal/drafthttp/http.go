package drafthttp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/studio"
)

const (
	maxBodyBytes      = 16 << 10
	maxAgentBodyBytes = tools.MaxPreviousBytes + 16<<10
)

type Jobs interface {
	QueueQuery(ctx context.Context, in tools.DraftInput) (drafts.Job, error)
	QueueAgent(ctx context.Context, in tools.AgentDraftInput) (drafts.Job, error)
	Read(ctx context.Context, id string) (drafts.Job, error)
	Cancel(ctx context.Context, id string) error
}

type Drafter interface {
	EditAgentDraft(ctx context.Context, runID string, edit tools.AgentDraftEdit) (tools.AgentDraft, error)
	StartAgentChange(ctx context.Context, agentID string) (tools.AgentDraftResult, error)
}

type Handler struct {
	jobs    Jobs
	drafter Drafter
	logger  *slog.Logger
}

func NewHandler(j Jobs, d Drafter, logger *slog.Logger) *Handler {
	return &Handler{jobs: j, drafter: d, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.POST("/datasources/:uid/draft-query", auth.RoleViewer, auth.Read, h.draft)
	api.GET("/drafts/:id", auth.RoleViewer, auth.Read, h.read)
	api.DELETE("/drafts/:id", auth.RoleViewer, auth.Read, h.cancel)
	api.POST("/custom-agents/draft", auth.RoleEditor, auth.Write, h.draftAgent)
	api.PATCH("/custom-agents/drafts/:id", auth.RoleEditor, auth.Write, h.editAgentDraft)
	api.POST("/custom-agents/:id/draft-change", auth.RoleEditor, auth.Write, h.startAgentChange)
}

type draftRequest struct {
	Question string `json:"question"`
	From     string `json:"from"`
	To       string `json:"to"`
	Signal   string `json:"signal"`
}

var statusByCode = map[string]int{
	"invalid_request":   http.StatusBadRequest,
	"not_found":         http.StatusNotFound,
	"too_many_requests": http.StatusTooManyRequests,
	"agent_unavailable": http.StatusServiceUnavailable,
	"model_unpriced":    http.StatusBadRequest,
}

func (h *Handler) draft(c *gin.Context) {
	var body draftRequest
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	uid := c.Param("uid")
	job, err := h.jobs.QueueQuery(c.Request.Context(), tools.DraftInput{DatasourceUID: uid, Question: body.Question, Signal: body.Signal, From: body.From, To: body.To})
	if err != nil {
		h.fail(c, uid, err)
		return
	}
	c.JSON(http.StatusAccepted, job)
}

func (h *Handler) read(c *gin.Context) {
	job, err := h.jobs.Read(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.fail(c, "", err)
		return
	}
	c.JSON(http.StatusOK, job)
}

func (h *Handler) cancel(c *gin.Context) {
	if err := h.jobs.Cancel(c.Request.Context(), c.Param("id")); err != nil {
		h.fail(c, "", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) draftAgent(c *gin.Context) {
	var body tools.AgentDraftInput
	if !httpapi.DecodeBody(c, &body, maxAgentBodyBytes) {
		return
	}
	job, err := h.jobs.QueueAgent(c.Request.Context(), body)
	if err != nil {
		h.failAgent(c, err)
		return
	}
	c.JSON(http.StatusAccepted, job)
}

func (h *Handler) editAgentDraft(c *gin.Context) {
	var edit tools.AgentDraftEdit
	if !httpapi.DecodeBody(c, &edit, maxAgentBodyBytes) {
		return
	}
	draft, err := h.drafter.EditAgentDraft(c.Request.Context(), c.Param("id"), edit)
	if err != nil {
		h.failAgent(c, err)
		return
	}
	c.JSON(http.StatusOK, draft)
}

func (h *Handler) startAgentChange(c *gin.Context) {
	result, err := h.drafter.StartAgentChange(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.failAgent(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) failAgent(c *gin.Context, err error) {
	if clientgone.Handle(c, h.logger, "draft agent", err) {
		return
	}
	var cannot *tools.CannotDraft
	var invalid *studio.InvalidInputError
	var refusal *lifecycle.Refusal
	switch {
	case errors.As(err, &cannot):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, tools.CodeCannotDraft, cannot.Reason)
		return
	case errors.Is(err, studio.ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", studio.ErrNotFound.Error())
		return
	case errors.Is(err, studio.ErrDraftNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", studio.ErrDraftNotFound.Error())
		return
	case errors.As(err, &refusal):
		lifecycle.AbortRefusal(c, refusal)
		return
	case errors.Is(err, folders.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
		return
	case errors.As(err, &invalid) && slices.Contains([]string{studio.CodeVersionConflict, studio.CodeDraftChanged}, invalid.Code):
		httpapi.AbortError(c, http.StatusConflict, invalid.Code, invalid.Message)
		return
	case errors.As(err, &invalid):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, invalid.Code, invalid.Message)
		return
	}
	h.fail(c, "custom-agents", err)
}

func (h *Handler) fail(c *gin.Context, uid string, err error) {
	if clientgone.Handle(c, h.logger, "draft", err) {
		return
	}
	if errors.Is(err, drafts.ErrNotFound) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", drafts.ErrNotFound.Error())
		return
	}
	code, message, _ := tools.DraftFailure(err)
	status, known := statusByCode[code]
	if !known {
		h.logger.ErrorContext(c.Request.Context(), "draft failed", logattrs.Failure("internal", err, slog.String("datasource_uid", uid))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	httpapi.AbortError(c, status, code, message)
}
