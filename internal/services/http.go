package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	defaultLimit = 50
	maxBodyBytes = 64 << 10
)

type JSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Owner      *Owner  `json:"owner"`
	Links      []Link  `json:"links"`
	LastSeenAt *string `json:"last_seen_at"`
}

type sourceJSON struct {
	DatasourceUID string `json:"datasource_uid"`
	Signal        string `json:"signal"`
	FirstSeenAt   string `json:"first_seen_at"`
	LastSeenAt    string `json:"last_seen_at"`
}

type neighbourJSON struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Owner          *Owner   `json:"owner"`
	DatasourceUIDs []string `json:"datasource_uids"`
	FirstSeenAt    string   `json:"first_seen_at"`
	LastSeenAt     string   `json:"last_seen_at"`
}

type detailJSON struct {
	JSON
	Sources   []sourceJSON    `json:"sources"`
	Calls     []neighbourJSON `json:"calls"`
	CalledBy  []neighbourJSON `json:"called_by"`
	Truncated bool            `json:"truncated"`
}

type listJSON struct {
	Services []JSON `json:"services"`
	httpapi.Page
}

type dependencyJSON struct {
	CallerID       string   `json:"caller_id"`
	CalleeID       string   `json:"callee_id"`
	DatasourceUIDs []string `json:"datasource_uids"`
	FirstSeenAt    string   `json:"first_seen_at"`
	LastSeenAt     string   `json:"last_seen_at"`
}

type mapJSON struct {
	Services     []JSON           `json:"services"`
	Dependencies []dependencyJSON `json:"dependencies"`
	Truncated    bool             `json:"truncated"`
}

type ownersJSON struct {
	Owners []OwnerChoice `json:"owners"`
}

type changeRequest struct {
	Owner json.RawMessage `json:"owner"`
	Links *[]Link         `json:"links"`
}

type createRequest struct {
	Name string `json:"name"`
	changeRequest
}

type Handler struct {
	directory *Directory
	logger    *slog.Logger
}

func NewHandler(directory *Directory, logger *slog.Logger) *Handler {
	return &Handler{directory: directory, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/services")
	g.GET("", auth.RoleViewer, auth.Read, h.list)
	g.POST("", auth.RoleEditor, auth.Write, h.create)
	g.GET("/map", auth.RoleViewer, auth.Read, h.serviceMap)
	g.GET("/owners", auth.RoleEditor, auth.Read, h.owners)
	g.GET("/:id", auth.RoleViewer, auth.Read, h.get)
	g.PATCH("/:id", auth.RoleEditor, auth.Write, h.update)
	g.DELETE("/:id", auth.RoleEditor, auth.Write, h.remove)
}

func jsonOf(s Service) JSON {
	return JSON{
		ID: s.ID, Name: s.Name, Owner: s.Owner, Links: s.Links, LastSeenAt: httpapi.FormatOptionalTime(s.LastSeenAt()),
	}
}

func jsonOfAll(found []Service) []JSON {
	out := make([]JSON, len(found))
	for i, s := range found {
		out[i] = jsonOf(s)
	}
	return out
}

func detailOf(s Service, around Map) detailJSON {
	out := detailJSON{JSON: jsonOf(s), Sources: make([]sourceJSON, len(s.Sources)), Calls: []neighbourJSON{}, CalledBy: []neighbourJSON{}, Truncated: around.Truncated}
	for i, source := range s.Sources {
		out.Sources[i] = sourceJSON{DatasourceUID: source.DatasourceUID, Signal: source.Signal, FirstSeenAt: httpapi.FormatTime(source.FirstSeenAt), LastSeenAt: httpapi.FormatTime(source.LastSeenAt)}
	}
	calls, calledBy := around.Around(s.ID)
	for _, n := range calls {
		out.Calls = append(out.Calls, neighbourOf(n))
	}
	for _, n := range calledBy {
		out.CalledBy = append(out.CalledBy, neighbourOf(n))
	}
	return out
}

func neighbourOf(n Neighbour) neighbourJSON {
	return neighbourJSON{
		ID: n.Service.ID, Name: n.Service.Name, Owner: n.Service.Owner, DatasourceUIDs: n.Datasources,
		FirstSeenAt: httpapi.FormatTime(n.FirstSeenAt), LastSeenAt: httpapi.FormatTime(n.LastSeenAt),
	}
}

func (r changeRequest) change() (Change, error) {
	owner, err := OwnerIn(r.Owner)
	return Change{Links: r.Links, SetOwner: r.Owner != nil, Owner: owner}, err
}

func OwnerIn(body json.RawMessage) (*OwnerRef, error) {
	if body == nil || bytes.Equal(body, []byte("null")) {
		return nil, nil
	}
	var raw struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errOwnerMalformed
	}
	return parseOwner(raw.Kind, raw.ID)
}

func parseOwner(kind, rawID string) (*OwnerRef, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil || kind != string(OwnerUser) && kind != string(OwnerUserGroup) {
		return nil, errOwnerMalformed
	}
	return &OwnerRef{Kind: OwnerKind(kind), ID: id}, nil
}

func (h *Handler) list(c *gin.Context) {
	window, ok := httpapi.OffsetPageParams(c, defaultLimit)
	if !ok {
		return
	}
	filter := ListFilter{Search: strings.TrimSpace(c.Query("search"))}
	if raw, present := c.GetQuery("owner"); present {
		kind, id, _ := strings.Cut(raw, ":")
		owner, err := parseOwner(kind, id)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "owner must be user:<id> or user_group:<id>")
			return
		}
		filter.Owner = owner
	}
	found, total, err := h.directory.List(c.Request.Context(), filter, window)
	if err != nil {
		h.fail(c, "list services", err)
		return
	}
	c.JSON(http.StatusOK, listJSON{Services: jsonOfAll(found), Page: window.Page(total)})
}

func (h *Handler) serviceMap(c *gin.Context) {
	whole, err := h.directory.Map(c.Request.Context())
	if err != nil {
		h.fail(c, "read the service map", err)
		return
	}
	out := mapJSON{Services: jsonOfAll(whole.Services), Dependencies: make([]dependencyJSON, len(whole.Dependencies)), Truncated: whole.Truncated}
	for i, d := range whole.Dependencies {
		out.Dependencies[i] = dependencyJSON{CallerID: d.CallerID, CalleeID: d.CalleeID, DatasourceUIDs: d.Datasources, FirstSeenAt: httpapi.FormatTime(d.FirstSeenAt), LastSeenAt: httpapi.FormatTime(d.LastSeenAt)}
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) owners(c *gin.Context) {
	choices, err := h.directory.Owners(c.Request.Context(), httpapi.Caller(c), strings.TrimSpace(c.Query("search")))
	if err != nil {
		h.fail(c, "list service owners", err)
		return
	}
	c.JSON(http.StatusOK, ownersJSON{Owners: choices})
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	h.answer(c, http.StatusOK, id)
}

func (h *Handler) answer(c *gin.Context, status int, id pgtype.UUID) {
	found, around, err := h.directory.Get(c.Request.Context(), id)
	if err != nil {
		h.fail(c, "get service", err)
		return
	}
	c.JSON(status, detailOf(found, around))
}

func (h *Handler) create(c *gin.Context) {
	var req createRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	h.save(c, http.StatusCreated, req.changeRequest, func(ctx context.Context, change Change) (pgtype.UUID, error) {
		return h.directory.Create(ctx, httpapi.Caller(c), req.Name, change)
	})
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req changeRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	h.save(c, http.StatusOK, req, func(ctx context.Context, change Change) (pgtype.UUID, error) {
		return id, h.directory.Update(ctx, httpapi.Caller(c), id, change)
	})
}

func (h *Handler) save(c *gin.Context, status int, req changeRequest, write func(context.Context, Change) (pgtype.UUID, error)) {
	change, err := req.change()
	if err != nil {
		h.fail(c, "save service", err)
		return
	}
	id, err := write(c.Request.Context(), change)
	if err != nil {
		h.fail(c, "save service", err)
		return
	}
	h.answer(c, status, id)
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.directory.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.fail(c, "delete service", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	var bad *InvalidError
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
	case errors.Is(err, ErrExists):
		httpapi.AbortError(c, http.StatusConflict, "service_exists", ErrExists.Error())
	case errors.Is(err, ErrFull):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "too_many_services", ErrFull.Error())
	case errors.Is(err, ErrEmptyChange):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", ErrEmptyChange.Error())
	case errors.Is(err, ErrRoleTooLow):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
	case folders.AbortRestricted(c, err):
	case errors.As(err, &bad):
		httpapi.AbortText(c, http.StatusUnprocessableEntity, CodeInvalid, bad)
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
