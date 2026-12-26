package approvals

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	enterprise "github.com/observebase/observebase/ee/workspaces"
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const maxBodyBytes = 64 << 10

type Handler struct {
	service *Service
	core    *workspaces.Service
}

func NewHandler(service *Service, core *workspaces.Service) *Handler {
	return &Handler{service: service, core: core}
}

func (h *Handler) Register(api extension.Routes) {
	api.GET("/action-approval-rules", extension.RoleAdmin, extension.Read, h.get)
	api.PUT("/action-approval-rules", extension.RoleAdmin, extension.BrowserOnly, extension.RequireUser, h.replace)
}

type rulesJSON struct {
	Revision  int64   `json:"revision"`
	Rules     []Rule  `json:"rules"`
	UpdatedBy *string `json:"updated_by"`
	UpdatedAt *string `json:"updated_at"`
}

func newRulesJSON(r Rules) rulesJSON {
	out := rulesJSON{Revision: r.Revision, Rules: append([]Rule{}, r.Rules...)}
	if r.Revision > 0 {
		at := httpapi.FormatTime(r.UpdatedAt)
		out.UpdatedBy, out.UpdatedAt = &r.UpdatedBy, &at
	}
	return out
}

func (h *Handler) get(c *gin.Context) {
	rules, err := h.service.Rules(c.Request.Context())
	if !h.answered(c, "read approval rules", err) {
		c.JSON(http.StatusOK, newRulesJSON(rules))
	}
}

func (h *Handler) replace(c *gin.Context) {
	var body struct {
		Revision int64  `json:"revision"`
		Rules    []Rule `json:"rules"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	if body.Rules == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "rules is required; send [] for none")
		return
	}
	after, err := h.service.Replace(c.Request.Context(), httpapi.Caller(c), body.Revision, body.Rules)
	if h.answered(c, "change approval rules", err) {
		return
	}
	c.JSON(http.StatusOK, newRulesJSON(after))
}

func (h *Handler) answered(c *gin.Context, action string, err error) bool {
	var invalid *InvalidError
	var refused *enterprise.NotAdmittedError
	switch {
	case errors.As(err, &invalid):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", invalid.Message)
	case errors.As(err, &refused):
		httpapi.AbortError(c, http.StatusConflict, refused.Code, refused.Message)
	case errors.Is(err, ErrChanged):
		httpapi.AbortError(c, http.StatusConflict, "rules_changed", err.Error())
	default:
		return h.core.Answered(c, action, err)
	}
	return true
}
