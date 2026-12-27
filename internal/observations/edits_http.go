package observations

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

const maxEditsBytes = 1 << 20

type editPageRequest struct {
	Changes []json.RawMessage   `json:"changes"`
	Layout  []layoutItemRequest `json:"layout"`
}

type addChangeRequest struct {
	Action   string          `json:"action"`
	TempID   string          `json:"temp_id"`
	Kind     string          `json:"kind"`
	Body     json.RawMessage `json:"body"`
	Width    string          `json:"width"`
	Height   *int            `json:"height"`
	Position *int            `json:"position"`
	After    string          `json:"after"`
}

type updateChangeRequest struct {
	Action  string          `json:"action"`
	ID      string          `json:"id"`
	Version *int            `json:"version"`
	Body    json.RawMessage `json:"body"`
}

type removeChangeRequest struct {
	Action  string `json:"action"`
	ID      string `json:"id"`
	Version *int   `json:"version"`
}

type EditedPageJSON struct {
	Blocks    []BlockJSON       `json:"blocks"`
	IDs       map[string]string `json:"ids"`
	UpdatedAt string            `json:"updated_at"`
}

type changeRefusalWriter struct {
	gin.ResponseWriter
	index int
}

func (w changeRefusalWriter) Write(refusal []byte) (int, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(refusal, &fields); err != nil {
		return 0, err
	}
	fields["change"] = json.RawMessage(strconv.Itoa(w.index))
	named, err := json.Marshal(fields)
	if err != nil {
		return 0, err
	}
	if _, err := w.ResponseWriter.Write(named); err != nil {
		return 0, err
	}
	return len(refusal), nil
}

func (h *Handler) editPage(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req editPageRequest
	if !httpapi.DecodeBody(c, &req, maxEditsBytes) {
		return
	}
	if len(req.Changes) > MaxPageChanges {
		h.fail(c, "edit observation page", errTooManyChanges)
		return
	}
	in := PageEdit{Changes: make([]PageChange, len(req.Changes)), Layout: make([]PageLayout, len(req.Layout))}
	for i, item := range req.Layout {
		in.Layout[i] = PageLayout{ID: item.ID, Width: item.width(), Height: item.Height}
	}
	plain := c.Writer
	for i, raw := range req.Changes {
		c.Writer = changeRefusalWriter{plain, i}
		if in.Changes[i], ok = h.pageChange(c, id, raw); !ok {
			return
		}
	}
	c.Writer = plain
	edited, err := h.service.EditPage(c.Request.Context(), httpapi.Caller(c), id, in)
	if err != nil {
		var refused *BlockError
		if errors.As(err, &refused) {
			c.Writer = changeRefusalWriter{plain, refused.Index}
		}
		h.fail(c, "edit observation page", err)
		return
	}
	body := EditedPageJSON{Blocks: make([]BlockJSON, len(edited.Blocks)), IDs: edited.IDs, UpdatedAt: httpapi.FormatTime(edited.UpdatedAt)}
	for i, b := range edited.Blocks {
		body.Blocks[i] = BlockOf(b)
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) pageChange(c *gin.Context, observationID pgtype.UUID, raw json.RawMessage) (PageChange, bool) {
	if len(raw) > maxBodyBytes {
		httpapi.AbortError(c, http.StatusRequestEntityTooLarge, "too_large", "the change is too large")
		return PageChange{}, false
	}
	var named struct {
		Action BlockAction `json:"action"`
	}
	if err := json.Unmarshal(raw, &named); err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "a change must be an object with an action")
		return PageChange{}, false
	}
	switch named.Action {
	case BlockAdd:
		return h.addChange(c, observationID, raw)
	case BlockUpdate:
		return h.updateChange(c, observationID, raw)
	case BlockRemove:
		var req removeChangeRequest
		if !decodeChange(c, raw, &req) {
			return PageChange{}, false
		}
		return existingBlockChange(c, BlockRemove, req.ID, req.Version)
	}
	httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "action must be add, update or remove")
	return PageChange{}, false
}

func decodeChange(c *gin.Context, raw json.RawMessage, into any) bool {
	if err := decodeStrict(raw, into); err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "the change has a field that its action does not take, or a value of the wrong type")
		return false
	}
	return true
}

func existingBlockChange(c *gin.Context, action BlockAction, rawID string, version *int) (PageChange, bool) {
	id, ok := optionalUUID(c, "id", &rawID)
	if !ok {
		return PageChange{}, false
	}
	if version == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "version is required")
		return PageChange{}, false
	}
	return PageChange{Action: action, BlockID: id, Update: BlockChange{Version: *version}}, true
}

func (h *Handler) addChange(c *gin.Context, observationID pgtype.UUID, raw json.RawMessage) (PageChange, bool) {
	var req addChangeRequest
	if !decodeChange(c, raw, &req) {
		return PageChange{}, false
	}
	if Kind(req.Kind) == KindPanel && !h.panelRuns(c, req.Body, func(by auth.Principal) (*time.Time, *time.Time, error) {
		o, err := h.service.Get(c.Request.Context(), by, observationID)
		return o.From, o.To, err
	}) {
		return PageChange{}, false
	}
	block := BlockInput{Kind: Kind(req.Kind), Body: req.Body, Width: Width(req.Width), Height: req.Height, Position: req.Position}
	return PageChange{Action: BlockAdd, TempID: req.TempID, Add: block, After: req.After}, true
}

func (h *Handler) updateChange(c *gin.Context, observationID pgtype.UUID, raw json.RawMessage) (PageChange, bool) {
	var req updateChangeRequest
	if !decodeChange(c, raw, &req) {
		return PageChange{}, false
	}
	change, ok := existingBlockChange(c, BlockUpdate, req.ID, req.Version)
	if !ok || !h.panelRuns(c, req.Body, func(by auth.Principal) (*time.Time, *time.Time, error) {
		return h.service.panelRange(c.Request.Context(), by, observationID, change.BlockID)
	}) {
		return PageChange{}, false
	}
	change.Update.Body = req.Body
	return change, true
}
