package trash

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/observations"
)

const defaultLimit = 50

type Handler struct {
	service *Service
	logger  *slog.Logger
}

func NewHandler(service *Service, logger *slog.Logger) *Handler {
	return &Handler{service: service, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.GET("/trash", auth.RoleViewer, auth.Read, h.list)
	api.DELETE("/trash/:kind/:id", auth.RoleViewer, auth.Write, h.purge)
}

type folderJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	General  bool   `json:"general"`
	Personal bool   `json:"personal"`
}

type itemJSON struct {
	Kind          Kind       `json:"kind"`
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Folder        folderJSON `json:"folder"`
	ObservationID *string    `json:"observation_id"`
	Revision      *int       `json:"revision"`
	DeletedAt     string     `json:"deleted_at"`
	DeletedBy     actor.JSON `json:"deleted_by"`
	PurgeAt       string     `json:"purge_at"`
}

type listJSON struct {
	Items []itemJSON `json:"items"`
	httpapi.Page
}

func itemOf(i Item) itemJSON {
	out := itemJSON{
		Kind: i.Kind, ID: i.ID.String(), Title: i.Title,
		Folder:    folderJSON{ID: i.Folder.ID.String(), Title: i.Folder.Title, General: i.Folder.General, Personal: i.Folder.Personal},
		DeletedAt: httpapi.FormatTime(i.DeletedAt), DeletedBy: i.DeletedBy.JSON(), PurgeAt: httpapi.FormatTime(i.PurgeAt),
	}
	if i.Kind == KindRCA {
		observation, revision := i.ObservationID.String(), i.Revision
		out.ObservationID, out.Revision = &observation, &revision
	}
	return out
}

func (h *Handler) list(c *gin.Context) {
	page, ok := httpapi.PageParams(c, defaultLimit)
	if !ok {
		return
	}
	var kind Kind
	if raw := c.Query("kind"); raw != "" {
		if kind, ok = ParseKind(raw); !ok {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "kind must be dashboard, observation or rca")
			return
		}
	}
	listed, err := h.service.List(c.Request.Context(), httpapi.Caller(c), kind, page)
	if err != nil {
		h.fail(c, "list the trash", err)
		return
	}
	body := listJSON{Items: make([]itemJSON, len(listed.Items)), Page: httpapi.NewPage(listed.NextCursor, listed.Total)}
	for i, item := range listed.Items {
		body.Items[i] = itemOf(item)
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) purge(c *gin.Context) {
	kind, ok := ParseKind(c.Param("kind"))
	if !ok {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "trash item not found")
		return
	}
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.service.Purge(c.Request.Context(), httpapi.Caller(c), kind, id); err != nil {
		h.fail(c, "delete a trash item for good", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	switch {
	case errors.Is(err, ErrInvalidCursor):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, dashboards.ErrNotFound), errors.Is(err, observations.ErrNotFound), errors.Is(err, observations.ErrRevisionNotFound), errors.Is(err, folders.ErrNoAccess), errors.Is(err, folders.ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "trash item not found")
	case errors.Is(err, folders.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err)...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
