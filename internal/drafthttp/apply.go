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
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/studio"
)

type Applier interface {
	ApplyAgentDraft(ctx context.Context, agentID string, draft tools.AgentDraft) (studio.Agent, error)
	ApplyAgentDraftRun(ctx context.Context, agentID, runID string, baseVersion *int) (studio.Agent, error)
}

type ApplyHandler struct {
	applier Applier
	logger  *slog.Logger
}

func NewApplyHandler(a Applier, logger *slog.Logger) *ApplyHandler {
	return &ApplyHandler{applier: a, logger: logger}
}

func (h *ApplyHandler) Register(api auth.Routes) {
	api.POST("/custom-agents/:id/apply-draft", auth.RoleViewer, auth.BrowserOnly, h.apply)
}

type applyRequest struct {
	Draft       *tools.AgentDraft `json:"draft"`
	RunID       string            `json:"run_id"`
	BaseVersion *int              `json:"base_version"`
}

var conflictCodes = []string{studio.CodeVersionConflict, studio.CodeStopped, studio.CodeBudgetSpent}

func (h *ApplyHandler) apply(c *gin.Context) {
	var body applyRequest
	if !httpapi.DecodeBody(c, &body, maxAgentBodyBytes) {
		return
	}
	if (body.Draft == nil) == (body.RunID == "") {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "send either draft or run_id")
		return
	}
	if body.Draft != nil && body.BaseVersion != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "base_version goes with run_id; a draft carries its own change.base_version")
		return
	}
	var saved studio.Agent
	var err error
	if body.Draft != nil {
		saved, err = h.applier.ApplyAgentDraft(c.Request.Context(), c.Param("id"), *body.Draft)
	} else {
		saved, err = h.applier.ApplyAgentDraftRun(c.Request.Context(), c.Param("id"), body.RunID, body.BaseVersion)
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, studio.JSONOf(saved))
}

func (h *ApplyHandler) fail(c *gin.Context, err error) {
	if clientgone.Handle(c, h.logger, "apply agent draft", err) {
		return
	}
	var invalid *studio.InvalidInputError
	var refusal *lifecycle.Refusal
	var bad *tools.BadDraftError
	switch {
	case errors.Is(err, studio.ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", studio.ErrNotFound.Error())
	case errors.Is(err, studio.ErrDraftNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", studio.ErrDraftNotFound.Error())
	case errors.Is(err, studio.ErrTriggerNotFound):
		httpapi.AbortError(c, http.StatusConflict, studio.CodeVersionConflict, "a trigger the draft removes is gone; draft the change again")
	case errors.As(err, &bad):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", bad.Message)
	case errors.Is(err, studio.ErrNothingChanged):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "the draft changes nothing on this agent")
	case errors.As(err, &refusal):
		lifecycle.AbortRefusal(c, refusal)
	case errors.Is(err, folders.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
	case errors.As(err, &invalid) && slices.Contains(conflictCodes, invalid.Code):
		httpapi.AbortError(c, http.StatusConflict, invalid.Code, invalid.Message)
	case errors.As(err, &invalid):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, invalid.Code, invalid.Message)
	default:
		h.logger.ErrorContext(c.Request.Context(), "apply agent draft failed", logattrs.Failure("internal", err, slog.String("custom_agent_id", c.Param("id")))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
