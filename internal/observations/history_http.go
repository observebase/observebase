package observations

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

type BlockVersionJSON struct {
	BlockID     string          `json:"block_id"`
	Version     int             `json:"version"`
	Kind        string          `json:"kind"`
	State       string          `json:"state"`
	Body        json.RawMessage `json:"body"`
	Position    int             `json:"position"`
	Width       string          `json:"width"`
	SnapshotID  *string         `json:"snapshot_id"`
	RunID       *string         `json:"run_id"`
	AgentText   bool            `json:"agent_text"`
	Removed     bool            `json:"removed"`
	Author      actor.JSON      `json:"author"`
	SuggestedBy *actor.JSON     `json:"suggested_by"`
	CreatedAt   string          `json:"created_at"`
}

type HistoryJSON struct {
	Versions   []BlockVersionJSON `json:"versions"`
	UpdatedAt  string             `json:"updated_at"`
	NextCursor *string            `json:"next_cursor"`
}

func HistoryOf(history History) HistoryJSON {
	body := HistoryJSON{
		Versions:   make([]BlockVersionJSON, len(history.Versions)),
		UpdatedAt:  httpapi.FormatTime(history.UpdatedAt),
		NextCursor: httpapi.OptionalString(history.Next),
	}
	for i, v := range history.Versions {
		body.Versions[i] = BlockVersionJSON{
			BlockID:    v.BlockID,
			Version:    v.Version,
			Kind:       string(v.Kind),
			State:      string(v.State),
			Body:       v.Body,
			Position:   v.Position,
			Width:      string(v.Width),
			SnapshotID: httpapi.OptionalString(v.SnapshotID),
			RunID:      httpapi.OptionalString(v.RunID),
			AgentText:  v.AgentText,
			Removed:    v.Removed,
			Author:     v.Author.JSON(),
			CreatedAt:  httpapi.FormatTime(v.CreatedAt),
		}
		if v.Suggested != nil {
			body.Versions[i].SuggestedBy = new(v.Suggested.JSON())
		}
	}
	return body
}

func (h *Handler) registerHistory(api auth.Routes) {
	api.GET("/observations/:id/history", auth.RoleViewer, auth.Read, h.history)
	api.POST("/observations/:id/history/restore", auth.RoleViewer, auth.Write, h.restorePage)
	api.POST("/blocks/:id/restore", auth.RoleViewer, auth.Write, h.restoreBlock)
}

func (h *Handler) history(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, DefaultHistoryLimit, MaxHistoryLimit)
	if !ok {
		return
	}
	history, err := h.service.History(c.Request.Context(), httpapi.Caller(c), id, c.Query("cursor"), limit)
	if err != nil {
		h.fail(c, "read observation history", err)
		return
	}
	c.JSON(http.StatusOK, HistoryOf(history))
}

type restorePageRequest struct {
	At        *time.Time `json:"at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

func (h *Handler) restorePage(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req restorePageRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.At == nil || req.UpdatedAt == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "at and updated_at are required")
		return
	}
	o, err := h.service.RestorePage(c.Request.Context(), httpapi.Caller(c), id, PageRestore{At: *req.At, UpdatedAt: *req.UpdatedAt})
	if err != nil {
		h.fail(c, "restore observation history", err)
		return
	}
	h.respond(c, http.StatusOK, o)
}

type restoreBlockRequest struct {
	Version   *int `json:"version"`
	ToVersion *int `json:"to_version"`
}

func (h *Handler) restoreBlock(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req restoreBlockRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.Version == nil || req.ToVersion == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "version and to_version are required")
		return
	}
	b, err := h.service.RestoreBlock(c.Request.Context(), httpapi.Caller(c), id, BlockRestore{Version: *req.Version, ToVersion: *req.ToVersion})
	if err != nil {
		h.fail(c, "restore observation block", err)
		return
	}
	c.JSON(http.StatusOK, blockEnvelopeJSON{Block: BlockOf(b)})
}
