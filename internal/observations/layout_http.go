package observations

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/httpapi"
)

type layoutItemRequest struct {
	ID     string       `json:"id"`
	Width  *string      `json:"width"`
	Height HeightChange `json:"height"`
}

func (r layoutItemRequest) width() *Width {
	if r.Width == nil {
		return nil
	}
	width := Width(*r.Width)
	return &width
}

type layoutRequest struct {
	Blocks []layoutItemRequest `json:"blocks"`
}

type layoutJSON struct {
	Blocks []BlockJSON `json:"blocks"`
}

func (h *Handler) arrange(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req layoutRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	items := make([]BlockLayout, len(req.Blocks))
	for i, item := range req.Blocks {
		blockID, ok := optionalUUID(c, "blocks.id", &item.ID)
		if !ok {
			return
		}
		items[i] = BlockLayout{ID: blockID, Width: item.width(), Height: item.Height}
	}
	blocks, err := h.service.Arrange(c.Request.Context(), httpapi.Caller(c), id, items, pgtype.UUID{})
	if err != nil {
		h.fail(c, "arrange observation blocks", err)
		return
	}
	body := layoutJSON{Blocks: make([]BlockJSON, len(blocks))}
	for i, b := range blocks {
		body.Blocks[i] = BlockOf(b)
	}
	c.JSON(http.StatusOK, body)
}
