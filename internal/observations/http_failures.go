package observations

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/pkg/spec"
)

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) || abortKnown(c, err) {
		return
	}
	if status, code, message := queryproxy.Classify(err); queryFailure(status) {
		if status == http.StatusTooManyRequests {
			c.Header("Retry-After", "1")
		}
		httpapi.AbortError(c, status, code, message)
		return
	}
	principal := httpapi.Caller(c)
	attrs := []any{slog.String("principal_kind", string(principal.Kind)), slog.String("principal_id", principal.ID)}
	if id, parseErr := db.ParseUUID(c.Param("id")); parseErr == nil {
		attrs = append(attrs, slog.String("id", id.String()))
	}
	h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, attrs...)...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}

type knownFailure struct {
	err     error
	status  int
	code    string
	message string
}

var knownFailures = []knownFailure{
	{ErrNoDashboard, http.StatusConflict, "observation_has_no_dashboard", ErrNoDashboard.Error()},
	{ErrDashboardNotFound, http.StatusNotFound, "not_found", ErrDashboardNotFound.Error()},
	{ErrNoPanels, http.StatusConflict, "observation_has_no_panels", ErrNoPanels.Error()},
	{ErrRunInProgress, http.StatusConflict, "run_in_progress", ErrRunInProgress.Error()},
	{ErrNotFound, http.StatusNotFound, "not_found", ErrNotFound.Error()},
	{ErrVersionNotFound, http.StatusNotFound, "not_found", ErrVersionNotFound.Error()},
	{ErrHistoryChanged, http.StatusConflict, codeVersionConflict, ErrHistoryChanged.Error()},
	{ErrSuggestionOutOfDate, http.StatusConflict, codeVersionConflict, ErrSuggestionOutOfDate.Error()},
	{ErrFolderNotFound, http.StatusNotFound, "not_found", ErrFolderNotFound.Error()},
	{ErrInvalidCursor, http.StatusBadRequest, "invalid_request", "cursor is not valid"},
	{ErrCursorOrder, http.StatusBadRequest, "invalid_request", ErrCursorOrder.Error()},
	{ErrNothingToUpdate, http.StatusBadRequest, "invalid_request", ErrNothingToUpdate.Error()},
	{folders.ErrForbidden, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage},
	{folders.ErrNoAccess, http.StatusNotFound, "not_found", ErrNotFound.Error()},
}

func abortKnown(c *gin.Context, err error) bool {
	for _, known := range knownFailures {
		if errors.Is(err, known.err) {
			httpapi.AbortError(c, known.status, known.code, known.message)
			return true
		}
	}
	var invalid *InvalidInputError
	var conflict *ConflictError
	var refusal *lifecycle.Refusal
	var badSpec *dashboards.InvalidSpecError
	switch {
	case errors.Is(err, folders.ErrMoveIntoPersonal):
		folders.AbortPersonalFolder(c, moveIntoPersonalMessage)
	case folders.AbortRestricted(c, err):
	case errors.As(err, &badSpec):
		httpapi.AbortInvalidSpec(c, "spec is invalid", badSpec.Issues)
	case errors.As(err, &refusal):
		lifecycle.AbortRefusal(c, refusal)
	case errors.As(err, &conflict):
		c.AbortWithStatusJSON(http.StatusConflict, conflictJSON{Error: conflict.Error(), Code: codeVersionConflict, Current: BlockOf(conflict.Current)})
	case errors.As(err, &invalid):
		issues := invalid.Issues
		if issues == nil {
			issues = []spec.Issue{}
		}
		reason, _ := usertext.ReasonOf(invalid)
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, httpapi.InvalidSpecBody{Error: invalid.Message, Code: invalid.Code, Issues: issues, Reason: string(reason)})
	default:
		return false
	}
	return true
}

func queryFailure(status int) bool {
	switch status {
	case http.StatusUnprocessableEntity, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusGatewayTimeout:
		return true
	}
	return false
}
