package datasourceadmin

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	scopeManaged        = "managed"
	scopeMine           = "mine"
	maxAccessBodyBytes  = 4 << 10
	CodeAlreadyReadable = "already_readable"
	CodeRequestOpen     = "request_open"
	CodeRequestDecided  = "request_decided"
	CodeInvalidReason   = "invalid_reason"
)

type accessRequesterJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type accessRequestJSON struct {
	ID            string              `json:"id"`
	DatasourceUID string              `json:"datasource_uid"`
	RequestedBy   accessRequesterJSON `json:"requested_by"`
	Reason        string              `json:"reason"`
	CreatedAt     string              `json:"created_at"`
	State         AccessState         `json:"state"`
}

type accessListJSON struct {
	Items []accessRequestJSON `json:"items"`
}

func accessJSONOf(r AccessRequest) accessRequestJSON {
	return accessRequestJSON{
		ID: r.ID, DatasourceUID: r.DatasourceUID, RequestedBy: accessRequesterJSON{ID: r.RequesterID, Name: r.RequesterName},
		Reason: r.Reason, CreatedAt: httpapi.FormatTime(r.CreatedAt), State: r.State,
	}
}

func (h *Handler) requestAccess(c *gin.Context) {
	var body struct {
		Reason string `json:"reason"`
	}
	if !httpapi.DecodeBody(c, &body, maxAccessBodyBytes) {
		return
	}
	request, err := h.svc.RequestAccess(c.Request.Context(), httpapi.Caller(c), c.Param("uid"), body.Reason)
	if err != nil {
		h.failAccess(c, "request datasource access", err)
		return
	}
	c.JSON(http.StatusCreated, accessJSONOf(request))
}

func (h *Handler) listAccess(c *gin.Context) {
	list := h.svc.AccessRequests
	switch c.DefaultQuery("scope", scopeManaged) {
	case scopeManaged:
	case scopeMine:
		list = h.svc.OwnAccessRequests
	default:
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "scope must be managed or mine")
		return
	}
	items, err := list(c.Request.Context(), httpapi.Caller(c), c.Param("uid"))
	if err != nil {
		h.failAccess(c, "list datasource access requests", err)
		return
	}
	out := accessListJSON{Items: make([]accessRequestJSON, 0, len(items))}
	for _, r := range items {
		out.Items = append(out.Items, accessJSONOf(r))
	}
	c.JSON(http.StatusOK, out)
}

type decision func(context.Context, auth.Principal, pgtype.UUID) (AccessRequest, error)

func (h *Handler) grantAccess(c *gin.Context) {
	h.decideAccess(c, "grant datasource access", h.svc.GrantAccess)
}

func (h *Handler) declineAccess(c *gin.Context) {
	h.decideAccess(c, "decline datasource access", h.svc.DeclineAccess)
}

func (h *Handler) decideAccess(c *gin.Context, action string, decide decision) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	request, err := decide(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.failAccess(c, action, err)
		return
	}
	c.JSON(http.StatusOK, accessJSONOf(request))
}

func (h *Handler) cancelAccess(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.CancelAccess(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.failAccess(c, "cancel datasource access request", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) failAccess(c *gin.Context, action string, err error) {
	var open *AccessOpenError
	var decided *AccessDecidedError
	switch {
	case errors.Is(err, ErrInvalidReason):
		httpapi.AbortError(c, http.StatusBadRequest, CodeInvalidReason, err.Error())
	case errors.Is(err, ErrAdminsList):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsRole(string(auth.RoleAdmin)))
	case errors.Is(err, ErrNotAUser):
		httpapi.AbortError(c, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, ErrAlreadyReadable):
		httpapi.AbortError(c, http.StatusConflict, CodeAlreadyReadable, err.Error())
	case errors.As(err, &open):
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": open.Error(), "code": CodeRequestOpen, "requested_at": httpapi.FormatTime(open.RequestedAt)})
	case errors.As(err, &decided):
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": decided.Error(), "code": CodeRequestDecided, "state": decided.State})
	default:
		h.fail(c, action, err)
	}
}
