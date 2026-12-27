package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/pkg/spec"
)

var (
	ErrBuildNotFound   = errors.New("build not found")
	ErrNoBuild         = fmt.Errorf("%w", ErrBuildNotFound)
	ErrBuildEmpty      = errors.New("the build has no panels")
	ErrBuildNotSavable = errors.New("the request is no longer a failed request with an unsaved build")
	ErrBuildRunning    = errors.New("the agent may still change the build")
	ErrNotADraft       = errors.New("the run holds no unsaved draft")
)

type BuildConflictError struct {
	Latest    int
	Conflicts []spec.Conflict
}

func (e *BuildConflictError) Error() string {
	return fmt.Sprintf("dashboard has a newer version %d", e.Latest)
}

type BuildView struct {
	RequestID     string
	DashboardID   string
	BaseVersion   int
	Saves         int
	Panels        int
	PlannedPanels int
	Spec          json.RawMessage
	UpdatedAt     string
}

type SavedBuild struct {
	DashboardID string
	Version     int
	ProposalID  string
	Replayed    bool
}

type Builds interface {
	ViewBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (BuildView, error)
	SaveStoppedBuild(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (SavedBuild, error)
	SaveDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (SavedBuild, error)
	DiscardDraft(ctx context.Context, by auth.Principal, requestID pgtype.UUID) error
}

type buildProgressJSON struct {
	Saves         int     `json:"saves"`
	Panels        int     `json:"panels"`
	PlannedPanels int     `json:"planned_panels"`
	Title         *string `json:"title"`
	UpdatedAt     string  `json:"updated_at"`

	State     BuildState `json:"state"`
	ExpiresAt *string    `json:"expires_at"`
}

type buildJSON struct {
	RequestID     string          `json:"request_id"`
	DashboardID   *string         `json:"dashboard_id"`
	BaseVersion   *int            `json:"base_version"`
	Saves         int             `json:"saves"`
	Panels        int             `json:"panels"`
	PlannedPanels int             `json:"planned_panels"`
	Spec          json.RawMessage `json:"spec"`
	UpdatedAt     string          `json:"updated_at"`
}

type buildEnvelopeJSON struct {
	Build buildJSON `json:"build"`
}

type savedBuildJSON struct {
	DashboardID string `json:"dashboard_id"`
	Version     int    `json:"version"`
	URL         string `json:"url"`
	Replayed    bool   `json:"replayed"`
}

type proposedDraftJSON struct {
	DashboardID string `json:"dashboard_id"`
	ProposalID  string `json:"proposal_id"`
	URL         string `json:"url"`
	Replayed    bool   `json:"replayed"`
}

type versionConflictJSON struct {
	Error         string          `json:"error"`
	Code          string          `json:"code"`
	LatestVersion int             `json:"latest_version"`
	Conflicts     []spec.Conflict `json:"conflicts,omitempty"`
}

type Reply struct {
	Status    int
	Code      string
	Message   string
	Latest    int
	Conflicts []spec.Conflict
}

func newBuildJSON(v BuildView) buildJSON {
	out := buildJSON{
		RequestID:     v.RequestID,
		Saves:         v.Saves,
		Panels:        v.Panels,
		PlannedPanels: v.PlannedPanels,
		Spec:          v.Spec,
		UpdatedAt:     v.UpdatedAt,
	}
	if v.DashboardID != "" {
		out.DashboardID = &v.DashboardID
		out.BaseVersion = &v.BaseVersion
	}
	return out
}

func ReplyFor(err error) (Reply, bool) {
	if reply, refused := refusalReplyFor(err); refused {
		return reply, true
	}
	var conflict *BuildConflictError
	switch {
	case errors.As(err, &conflict):
		return Reply{Status: http.StatusConflict, Code: "version_conflict", Message: "dashboard has a newer version", Latest: conflict.Latest, Conflicts: conflict.Conflicts}, true
	case errors.Is(err, ErrBuildNotFound), errors.Is(err, ErrRequestNotFound), errors.Is(err, ErrDashboardNotFound), errors.Is(err, ErrChatNotFound), errors.Is(err, ErrChatSubjectNotFound), errors.Is(err, ErrFindingNotFound), errors.Is(err, folders.ErrNotFound):
		return Reply{Status: http.StatusNotFound, Code: "not_found", Message: err.Error()}, true
	case errors.Is(err, ErrBuildRunning):
		return Reply{Status: http.StatusConflict, Code: "build_running", Message: ErrBuildRunning.Error()}, true
	case errors.Is(err, ErrBuildEmpty):
		return Reply{Status: http.StatusConflict, Code: "build_empty", Message: ErrBuildEmpty.Error()}, true
	case errors.Is(err, ErrBuildNotSavable):
		return Reply{Status: http.StatusConflict, Code: "build_not_savable", Message: ErrBuildNotSavable.Error()}, true
	case errors.Is(err, ErrNotADraft):
		return Reply{Status: http.StatusConflict, Code: "not_a_draft", Message: ErrNotADraft.Error()}, true
	case errors.Is(err, ErrClientIDReused):
		return Reply{Status: http.StatusUnprocessableEntity, Code: "client_id_reused", Message: ErrClientIDReused.Error()}, true
	case errors.Is(err, ErrNotContinuable):
		return Reply{Status: http.StatusConflict, Code: CodeNotContinuable, Message: ErrNotContinuable.Error()}, true
	case errors.Is(err, ErrFindingApplied):
		return Reply{Status: http.StatusConflict, Code: CodeAlreadyApplied, Message: ErrFindingApplied.Error()}, true
	case errors.Is(err, ErrAssigneeUnavailable):
		return Reply{Status: http.StatusConflict, Code: "assignee_unavailable", Message: ErrAssigneeUnavailable.Error()}, true
	case errors.Is(err, ErrRequestFinished):
		return Reply{Status: http.StatusConflict, Code: CodeRequestFinished, Message: ErrRequestFinished.Error()}, true
	case errors.Is(err, ErrChatReadOnly), errors.Is(err, ErrChatStateNeedsUser):
		return chatReplyFor(err), true
	}
	return accessReplyFor(err)
}

func accessReplyFor(err error) (Reply, bool) {
	var invalid *InvalidQuestionError
	switch {
	case errors.As(err, &invalid):
		return Reply{Status: http.StatusBadRequest, Code: "invalid_request", Message: err.Error()}, true
	case errors.Is(err, ErrQuestionSettled):
		return Reply{Status: http.StatusConflict, Code: "question_settled", Message: ErrQuestionSettled.Error()}, true
	case errors.Is(err, ErrNotAskedOfYou):
		return Reply{Status: http.StatusForbidden, Code: "forbidden", Message: ErrNotAskedOfYou.Error()}, true
	case errors.Is(err, ErrNotRequester), errors.Is(err, ErrPrivateRun):
		return Reply{Status: http.StatusForbidden, Code: "forbidden", Message: err.Error()}, true
	case errors.Is(err, folders.ErrNoAccess):
		return Reply{Status: http.StatusNotFound, Code: "not_found", Message: ErrDashboardNotFound.Error()}, true
	case errors.Is(err, folders.ErrForbidden), errors.Is(err, ErrForbidden):
		return Reply{Status: http.StatusForbidden, Code: forbidden.Code, Message: forbidden.RoleMessage}, true
	}
	return Reply{}, false
}

func (h *ObservebaseHandler) failBuild(c *gin.Context, action string, err error, idAttrs ...any) {
	var refusal *lifecycle.Refusal
	if errors.As(err, &refusal) {
		lifecycle.AbortRefusal(c, refusal)
		return
	}
	if reply, ok := ReplyFor(err); ok {
		if reply.Latest > 0 {
			c.AbortWithStatusJSON(reply.Status, versionConflictJSON{Error: reply.Message, Code: reply.Code, LatestVersion: reply.Latest, Conflicts: reply.Conflicts})
			return
		}
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
		return
	}
	h.service.fail(c, action, err, idAttrs...)
}

func isRequester(row Run, by auth.Principal) bool {
	return sameActor(requesterOf(row), by)
}

func sameActor(a, b auth.Principal) bool {
	return a.Kind == b.Kind && a.ID == b.ID
}

func (h *ObservebaseHandler) getBuild(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	idAttr := slog.String("agent_request_id", id.String())
	row, _, err := h.service.ReadObservebase(ctx, id, caller)
	if err != nil {
		h.failBuild(c, "get agent request build", err, idAttr)
		return
	}
	view, err := h.service.builds.ViewBuild(ctx, caller, row.ID)
	if err != nil {
		h.service.recordRefusedBuildRead(ctx, row.ID, err)
		h.failBuild(c, "get agent request build", err, idAttr)
		return
	}
	c.JSON(http.StatusOK, buildEnvelopeJSON{Build: newBuildJSON(view)})
}

func (h *ObservebaseHandler) saveBuild(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	idAttr := slog.String("agent_request_id", id.String())
	row, err := h.service.controlledRow(ctx, id, caller, ActionKeepBuild)
	switch {
	case errors.Is(err, ErrNotRequester):
		err = ErrRequestNotFound
	case err == nil && !State(row.State).Terminal():
		err = ErrBuildRunning
	}
	if err != nil {
		h.failBuildSave(c, row, err, idAttr)
		return
	}
	drafted, err := h.service.draftRun(ctx, row)
	if err != nil {
		h.failBuildSave(c, row, err, idAttr)
		return
	}
	if drafted {
		h.saveDraft(c, row, idAttr)
		return
	}
	saved, err := h.service.builds.SaveStoppedBuild(ctx, caller, row.ID)
	if err != nil {
		h.failBuildSave(c, row, err, idAttr)
		return
	}
	status := http.StatusCreated
	if saved.Replayed {
		status = http.StatusOK
	}
	body := savedBuildJSON{DashboardID: saved.DashboardID, Version: saved.Version, Replayed: saved.Replayed}
	if h.opts.DashboardURL != nil {
		body.URL = h.opts.DashboardURL(c.Request.Context(), saved.DashboardID, "")
	}
	c.JSON(status, body)
}

func (s *Service) draftRun(ctx context.Context, row Run) (bool, error) {
	states, err := s.buildStates(ctx, []pgtype.UUID{row.ID})
	if err != nil {
		return false, err
	}
	return states[row.ID].draft != nil, nil
}

func (h *ObservebaseHandler) saveDraft(c *gin.Context, row Run, idAttr any) {
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	if !isRequester(row, caller) {
		h.failBuild(c, "save agent request draft", ErrRequestNotFound, idAttr)
		return
	}
	saved, err := h.service.builds.SaveDraft(ctx, caller, row.ID)
	if err != nil {
		h.failBuild(c, "save agent request draft", err, idAttr)
		return
	}
	url := ""
	if h.opts.DashboardURL != nil {
		url = h.opts.DashboardURL(ctx, saved.DashboardID, "")
	}
	if saved.ProposalID != "" {
		status := http.StatusAccepted
		if saved.Replayed {
			status = http.StatusOK
		}
		c.JSON(status, proposedDraftJSON{DashboardID: saved.DashboardID, ProposalID: saved.ProposalID, URL: url, Replayed: saved.Replayed})
		return
	}
	status := http.StatusCreated
	if saved.Replayed {
		status = http.StatusOK
	}
	c.JSON(status, savedBuildJSON{DashboardID: saved.DashboardID, Version: saved.Version, URL: url, Replayed: saved.Replayed})
}

func (h *ObservebaseHandler) discardDraft(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	idAttr := slog.String("agent_request_id", id.String())
	row, err := h.service.requesterRow(ctx, id, caller)
	switch {
	case errors.Is(err, ErrNotRequester):
		err = ErrRequestNotFound
	case err == nil && !State(row.State).Terminal():
		err = ErrBuildRunning
	}
	if err == nil {
		err = h.service.builds.DiscardDraft(ctx, caller, row.ID)
	}
	if err != nil {
		h.failBuild(c, "discard agent request draft", err, idAttr)
		return
	}
	h.replyRequest(c, http.StatusOK, row, false)
}

type continueRequest struct {
	Note       *string `json:"note"`
	ExtraCalls *int    `json:"extra_calls"`
}

func (r continueRequest) extraCalls() (int, error) {
	if r.ExtraCalls == nil {
		return 0, nil
	}
	if *r.ExtraCalls < 1 || *r.ExtraCalls > MaxExtraCalls {
		return 0, fmt.Errorf("extra_calls must be from 1 to %d", MaxExtraCalls)
	}
	return *r.ExtraCalls, nil
}

func (h *ObservebaseHandler) replyRequest(c *gin.Context, status int, row Run, readOnly bool) {
	view, err := h.runs.render(c.Request.Context(), row, httpapi.Caller(c), readOnly)
	if err != nil {
		h.service.fail(c, "render agent request", err, slog.String("agent_request_id", row.ID.String()))
		return
	}
	c.JSON(status, agentRequestEnvelopeJSON{Request: view})
}

func (h *ObservebaseHandler) cancelObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	row, err := h.service.Cancel(c.Request.Context(), id, httpapi.Caller(c))
	if err != nil {
		h.failBuild(c, "cancel agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	h.replyRequest(c, http.StatusOK, row, false)
}

func (h *ObservebaseHandler) concludeObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	row, err := h.service.Conclude(c.Request.Context(), id, httpapi.Caller(c))
	if err != nil {
		h.failBuild(c, "ask agent request to conclude", err, slog.String("agent_request_id", id.String()))
		return
	}
	if row.ID != id {
		c.Header("Location", "/api/v1/runs/"+row.ID.String())
		h.replyRequest(c, http.StatusCreated, row, false)
		return
	}
	h.replyRequest(c, http.StatusOK, row, false)
}

func (h *ObservebaseHandler) retryObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	row, err := h.service.Retry(c.Request.Context(), id, httpapi.Caller(c))
	if err != nil {
		h.failBuild(c, "retry agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.Header("Location", "/api/v1/runs/"+row.ID.String())
	h.replyRequest(c, http.StatusAccepted, row, false)
}

func (h *ObservebaseHandler) continueObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req continueRequest
	if !httpapi.DecodeOptionalBody(c, &req, maxRequestBytes) {
		return
	}
	note, err := CheckContinueNote(req.Note)
	if err != nil {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
		return
	}
	extra, err := req.extraCalls()
	if err != nil {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
		return
	}
	row, err := h.service.ContinueWith(c.Request.Context(), id, httpapi.Caller(c), note, extra)
	if errors.Is(err, ErrExtraCallsNotInvestigation) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
		return
	}
	if err != nil {
		h.failBuild(c, "continue agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.Header("Location", "/api/v1/runs/"+row.ID.String())
	h.replyRequest(c, http.StatusCreated, row, false)
}

func (h *ObservebaseHandler) resumeObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req resumeRequest
	if !httpapi.DecodeOptionalBody(c, &req, maxRequestBytes) {
		return
	}
	note, err := CheckContinueNote(req.Note)
	if err != nil {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
		return
	}
	row, err := h.service.Resume(c.Request.Context(), id, httpapi.Caller(c), note)
	if err != nil {
		h.failBuild(c, "resume agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.Header("Location", "/api/v1/runs/"+row.ID.String())
	h.replyRequest(c, http.StatusCreated, row, false)
}

type resumeRequest struct {
	Note *string `json:"note"`
}
