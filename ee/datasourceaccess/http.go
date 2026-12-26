package datasourceaccess

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	licensed "github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const maxBodyBytes = 16 << 10

type Handler struct {
	service *Service
	core    *workspaces.Service
}

func NewHandler(service *Service, core *workspaces.Service) *Handler {
	return &Handler{service: service, core: core}
}

func (h *Handler) Register(api extension.Routes) {
	api.GET("/datasources/:uid/user-groups", extension.RoleAdmin, extension.Read, h.get)
	api.PUT("/datasources/:uid/user-groups", extension.RoleAdmin, extension.BrowserOnly, extension.RequireUser, h.set)
}

type groupJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type groupsJSON struct {
	UserGroups []groupJSON `json:"user_groups"`
}

type setRequest struct {
	UserGroupIDs []string `json:"user_group_ids"`
}

func (h *Handler) get(c *gin.Context) {
	groups, err := h.service.Groups(c.Request.Context(), c.Param("uid"))
	h.answer(c, "read the user groups of a datasource", groups, err)
}

func (h *Handler) set(c *gin.Context) {
	var req setRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.UserGroupIDs == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "user_group_ids is required; an empty list leaves the datasource to Admins")
		return
	}
	ids := make([]uuid.UUID, len(req.UserGroupIDs))
	for i, raw := range req.UserGroupIDs {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "user_group_ids must hold ids of user groups")
			return
		}
		ids[i] = id
	}
	groups, err := h.service.SetGroups(c.Request.Context(), c.Param("uid"), ids)
	h.answer(c, "choose the user groups of a datasource", groups, err)
}

func (h *Handler) answer(c *gin.Context, action string, groups []Group, err error) {
	var refused *licensed.NotAdmittedError
	switch {
	case errors.As(err, &refused):
		httpapi.AbortError(c, http.StatusConflict, refused.Code, refused.Message)
	case errors.Is(err, ErrTooMany):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrNotRestricted):
		httpapi.AbortError(c, http.StatusConflict, "datasource_not_restricted", err.Error())
	case errors.Is(err, ErrUnknownGroup):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "unknown_user_group", err.Error())
	case h.core.Answered(c, action, err):
	default:
		out := groupsJSON{UserGroups: make([]groupJSON, len(groups))}
		for i, g := range groups {
			out.UserGroups[i] = groupJSON{ID: g.ID.String(), Name: g.Name}
		}
		c.JSON(http.StatusOK, out)
	}
}
