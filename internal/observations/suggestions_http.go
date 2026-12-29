package observations

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

type SuggestionJSON struct {
	ID             string          `json:"id"`
	ObservationID  string          `json:"observation_id"`
	BlockID        string          `json:"block_id"`
	BlockKind      string          `json:"block_kind"`
	BaseVersion    int             `json:"base_version"`
	Action         string          `json:"action"`
	Body           json.RawMessage `json:"body"`
	AgentText      bool            `json:"agent_text"`
	State          string          `json:"state"`
	OutOfDate      bool            `json:"out_of_date"`
	ThreadID       *string         `json:"thread_id"`
	Author         actor.JSON      `json:"author"`
	CreatedAt      string          `json:"created_at"`
	DecidedBy      *actor.JSON     `json:"decided_by"`
	DecidedAt      *string         `json:"decided_at"`
	AllowedActions []string        `json:"allowed_actions"`
}

type suggestionEnvelopeJSON struct {
	Suggestion SuggestionJSON `json:"suggestion"`
}

type acceptedSuggestionJSON struct {
	Suggestion SuggestionJSON `json:"suggestion"`
	Block      *BlockJSON     `json:"block"`
}

type suggestionListJSON struct {
	Suggestions []SuggestionJSON `json:"suggestions"`
}

func SuggestionOf(s Suggestion) SuggestionJSON {
	body := SuggestionJSON{
		ID:             s.ID,
		ObservationID:  s.ObservationID,
		BlockID:        s.BlockID,
		BlockKind:      string(s.BlockKind),
		BaseVersion:    s.BaseVersion,
		Action:         string(s.Action),
		Body:           s.Body,
		AgentText:      s.AgentText,
		State:          string(s.State),
		OutOfDate:      s.OutOfDate,
		ThreadID:       httpapi.OptionalString(s.ThreadID),
		Author:         s.Author.JSON(),
		CreatedAt:      httpapi.FormatTime(s.CreatedAt),
		DecidedAt:      httpapi.FormatOptionalTime(s.DecidedAt),
		AllowedActions: make([]string, len(s.AllowedActions)),
	}
	for i, action := range s.AllowedActions {
		body.AllowedActions[i] = string(action)
	}
	if s.DecidedBy != nil {
		body.DecidedBy = new(s.DecidedBy.JSON())
	}
	return body
}

func (h *Handler) registerSuggestions(api auth.Routes) {
	api.GET("/observations/:id/suggestions", auth.RoleViewer, auth.Read, h.suggestions)
	api.POST("/blocks/:id/suggestions", auth.RoleViewer, auth.Write, h.suggestChange)
	api.POST("/suggestions/:id/accept", auth.RoleViewer, auth.Write, h.acceptSuggestion)
	api.POST("/suggestions/:id/reject", auth.RoleViewer, auth.Write, h.decideWith("reject a suggestion", h.service.RejectSuggestion))
	api.POST("/suggestions/:id/withdraw", auth.RoleViewer, auth.Write, h.decideWith("withdraw a suggestion", h.service.WithdrawSuggestion))
}

func (h *Handler) suggestions(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	listed, err := h.service.Suggestions(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "list suggestions", err)
		return
	}
	body := suggestionListJSON{Suggestions: make([]SuggestionJSON, len(listed))}
	for i, s := range listed {
		body.Suggestions[i] = SuggestionOf(s)
	}
	c.JSON(http.StatusOK, body)
}

type suggestChangeRequest struct {
	Version *int            `json:"version"`
	Action  string          `json:"action"`
	Body    json.RawMessage `json:"body"`
}

func (h *Handler) suggestChange(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req suggestChangeRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.Version == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "version is required")
		return
	}
	if string(req.Body) == "null" {
		req.Body = nil
	}
	if !h.panelRuns(c, req.Body, func(by auth.Principal) (*time.Time, *time.Time, error) {
		_, from, to, err := h.service.PanelDashboard(c.Request.Context(), by, id)
		return &from, &to, err
	}) {
		return
	}
	made, err := h.service.SuggestChange(c.Request.Context(), httpapi.Caller(c), id, ChangeSuggestion{Version: *req.Version, Action: SuggestedAction(req.Action), Body: req.Body})
	if err != nil {
		h.fail(c, "suggest a change", err)
		return
	}
	c.JSON(http.StatusCreated, suggestionEnvelopeJSON{Suggestion: SuggestionOf(made)})
}

func (h *Handler) decideWith(what string, decide func(context.Context, auth.Principal, pgtype.UUID) (Suggestion, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpapi.UUIDParam(c, "id")
		if !ok {
			return
		}
		decided, err := decide(c.Request.Context(), httpapi.Caller(c), id)
		if err != nil {
			h.fail(c, what, err)
			return
		}
		c.JSON(http.StatusOK, suggestionEnvelopeJSON{Suggestion: SuggestionOf(decided)})
	}
}

func (h *Handler) acceptSuggestion(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	accepted, err := h.service.AcceptSuggestion(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "accept a suggestion", err)
		return
	}
	body := acceptedSuggestionJSON{Suggestion: SuggestionOf(accepted.Suggestion)}
	if accepted.Block != nil {
		body.Block = new(BlockOf(*accepted.Block))
	}
	c.JSON(http.StatusOK, body)
}
