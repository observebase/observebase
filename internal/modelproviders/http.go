package modelproviders

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/logattrs"
)

const maxBodyBytes = 64 << 10

type Handler struct {
	svc    *Service
	logger *slog.Logger
}

func NewHandler(svc *Service, logger *slog.Logger) *Handler {
	return &Handler{svc: svc, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/model-providers")
	g.GET("", auth.RoleAdmin, auth.Read, h.list)
	g.POST("", auth.RoleAdmin, auth.BrowserOnly, h.create)
	g.PATCH("/:id", auth.RoleAdmin, auth.BrowserOnly, h.update)
	g.DELETE("/:id", auth.RoleAdmin, auth.BrowserOnly, h.remove)
	g.POST("/refresh", auth.RoleAdmin, auth.Write, h.refresh)
	g.PUT("/:id/hidden-models", auth.RoleAdmin, auth.Write, h.hide)
	g.PUT("/default-model", auth.RoleAdmin, auth.Write, h.setDefaultModel)
}

type providerJSON struct {
	ID            string        `json:"id"`
	UID           string        `json:"uid"`
	Kind          string        `json:"kind"`
	Label         string        `json:"label"`
	BaseURL       *string       `json:"base_url"`
	KeySet        bool          `json:"key_set"`
	Models        []string      `json:"models"`
	DefaultEffort *string       `json:"default_effort"`
	Provisioned   bool          `json:"provisioned"`
	CreatedAt     string        `json:"created_at"`
	UpdatedAt     string        `json:"updated_at"`
	ModelList     modelListJSON `json:"model_list"`
}

type environmentJSON struct {
	Provider    string            `json:"provider"`
	Host        *string           `json:"host"`
	Models      []catalogue.Entry `json:"models"`
	TypedModels []string          `json:"typed_models"`
	ModelList   modelListJSON     `json:"model_list"`
}

type listedModelJSON struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Hidden bool   `json:"hidden"`
}

type listErrorJSON struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type modelListJSON struct {
	Models    []listedModelJSON `json:"models"`
	Hidden    []string          `json:"hidden"`
	FetchedAt *string           `json:"fetched_at"`
	Error     *listErrorJSON    `json:"error"`
}

func newModelListJSON(l ModelList) modelListJSON {
	out := modelListJSON{Models: make([]listedModelJSON, len(l.Models)), Hidden: slices.Clone(l.Hidden)}
	if out.Hidden == nil {
		out.Hidden = []string{}
	}
	for i, m := range l.Models {
		out.Models[i] = listedModelJSON{ID: m.ID, Label: m.Label, Hidden: slices.Contains(l.Hidden, m.ID)}
	}
	if !l.FetchedAt.IsZero() {
		at := httpapi.FormatTime(l.FetchedAt)
		out.FetchedAt = &at
	}
	if l.Failure != "" {
		out.Error = &listErrorJSON{Code: l.Failure, Message: l.FailureMessage()}
	}
	return out
}

func newProviderJSON(p Provider) providerJSON {
	return providerJSON{
		ID: p.ID, UID: p.UID, Kind: p.Kind, Label: p.Label, BaseURL: httpapi.OptionalString(p.BaseURL), KeySet: p.KeySet,
		Models: p.Models, DefaultEffort: httpapi.OptionalString(p.DefaultEffort), Provisioned: p.Provisioned,
		CreatedAt: httpapi.FormatTime(p.CreatedAt), UpdatedAt: httpapi.FormatTime(p.UpdatedAt), ModelList: newModelListJSON(p.List),
	}
}

func (h *Handler) listBody(c *gin.Context, action string) (gin.H, bool) {
	list, err := h.svc.List(c.Request.Context())
	if err != nil {
		h.fail(c, action, err)
		return nil, false
	}
	env, err := h.svc.Environment(c.Request.Context())
	if err != nil {
		h.fail(c, action, err)
		return nil, false
	}
	out := make([]providerJSON, len(list))
	for i, p := range list {
		out[i] = newProviderJSON(p)
	}
	chosen, err := h.svc.DefaultModel(c.Request.Context())
	if err != nil {
		h.fail(c, action, err)
		return nil, false
	}
	body := gin.H{"environment": nil, "providers": out, "default_model": chosen, "agent_runtime": h.svc.RuntimeStarted(), "secret_key_set": h.svc.SecretKeySet()}
	if env.Configured {
		body["environment"] = environmentJSON{Provider: env.Provider, Host: httpapi.OptionalString(env.Host), Models: env.Models, TypedModels: env.Typed, ModelList: newModelListJSON(env.List)}
	}
	return body, true
}

func (h *Handler) list(c *gin.Context) {
	if body, ok := h.listBody(c, "list model providers"); ok {
		c.JSON(http.StatusOK, body)
	}
}

func (h *Handler) refresh(c *gin.Context) {
	if err := h.svc.Refresh(c.Request.Context()); err != nil {
		h.fail(c, "refresh model lists", err)
		return
	}
	if body, ok := h.listBody(c, "refresh model lists"); ok {
		c.JSON(http.StatusOK, body)
	}
}

func (h *Handler) hide(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Models *[]string `json:"models"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	if body.Models == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "models is required")
		return
	}
	if err := h.svc.SetHidden(c.Request.Context(), id, *body.Models); err != nil {
		h.fail(c, "hide models", err)
		return
	}
	if out, ok := h.listBody(c, "hide models"); ok {
		c.JSON(http.StatusOK, out)
	}
}

func (h *Handler) setDefaultModel(c *gin.Context) {
	var body struct {
		Model json.RawMessage `json:"model"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	var chosen *string
	if body.Model == nil || json.Unmarshal(body.Model, &chosen) != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "model is required: a model id, or null for the automatic default")
		return
	}
	if err := h.svc.SetDefaultModel(c.Request.Context(), chosen); err != nil {
		h.fail(c, "set the default model", err)
		return
	}
	if out, ok := h.listBody(c, "set the default model"); ok {
		c.JSON(http.StatusOK, out)
	}
}

func (h *Handler) create(c *gin.Context) {
	var body struct {
		Kind          *string   `json:"kind"`
		Label         *string   `json:"label"`
		BaseURL       *string   `json:"base_url"`
		APIKey        *string   `json:"api_key"`
		Models        *[]string `json:"models"`
		DefaultEffort *string   `json:"default_effort"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	if body.Kind == nil || body.Label == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "kind and label are required")
		return
	}
	created, err := h.svc.Create(c.Request.Context(), httpapi.Caller(c), Input{
		Kind: *body.Kind, Label: *body.Label, BaseURL: deref(body.BaseURL), APIKey: deref(body.APIKey), Models: derefList(body.Models), DefaultEffort: deref(body.DefaultEffort),
	})
	if err != nil {
		h.fail(c, "add model provider", err)
		return
	}
	c.JSON(http.StatusCreated, newProviderJSON(created))
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var body struct {
		Label         *string   `json:"label"`
		BaseURL       *string   `json:"base_url"`
		APIKey        *string   `json:"api_key"`
		Models        *[]string `json:"models"`
		DefaultEffort *string   `json:"default_effort"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	if body.Label == nil && body.BaseURL == nil && body.APIKey == nil && body.Models == nil && body.DefaultEffort == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "send at least one field to change")
		return
	}
	updated, err := h.svc.Update(c.Request.Context(), httpapi.Caller(c), id, Patch{Label: body.Label, BaseURL: body.BaseURL, APIKey: body.APIKey, Models: body.Models, DefaultEffort: body.DefaultEffort})
	if err != nil {
		h.fail(c, "change model provider", err)
		return
	}
	c.JSON(http.StatusOK, newProviderJSON(updated))
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.fail(c, "remove model provider", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func derefList(l *[]string) []string {
	if l == nil {
		return nil
	}
	return *l
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	var invalid *InvalidError
	var inUse *InUseError
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	switch {
	case errors.As(err, &invalid):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, gin.H{"error": invalid.Error(), "code": "invalid_model_provider", "fields": invalid.Fields})
	case errors.Is(err, listing.ErrUnavailable):
		httpapi.AbortError(c, http.StatusServiceUnavailable, "agent_unavailable", listing.ErrUnavailable.Error())
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrNoSecretKey):
		httpapi.AbortError(c, http.StatusConflict, "secret_key_missing", err.Error())
	case errors.Is(err, ErrProvisioned):
		httpapi.AbortError(c, http.StatusConflict, "provisioned", err.Error())
	case errors.Is(err, ErrLabelTaken):
		httpapi.AbortError(c, http.StatusConflict, "label_taken", err.Error())
	case errors.As(err, &inUse):
		httpapi.AbortError(c, http.StatusConflict, "provider_in_use", inUse.Error())
	case errors.Is(err, ErrTooMany):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "too_many_model_providers", "at most 20 model providers can be added")
	case errors.Is(err, ErrAllowlistFull):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "too_many_domains", "at most 100 outbound domains can be allowed")
	case errors.Is(err, egress.ErrPrivateAddress):
		httpapi.AbortError(c, http.StatusForbidden, egress.CodePrivateAddress, err.Error())
	case errors.Is(err, ErrAddressRefused):
		httpapi.AbortError(c, http.StatusForbidden, "outbound_domain_not_allowed", err.Error())
	case errors.Is(err, egress.ErrNotAllowed):
		var hostErr *egress.HostError
		message := "the address is not on the outbound allowlist"
		if errors.As(err, &hostErr) {
			message = hostErr.Host + " is not on the outbound allowlist."
		}
		httpapi.AbortError(c, http.StatusForbidden, "outbound_domain_not_allowed", message)
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
