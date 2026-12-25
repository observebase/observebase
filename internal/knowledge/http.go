package knowledge

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxBodyBytes  = 64 << 10
	defaultLimit  = 50
	maxLimit      = 200
	MaxWordsRunes = 200
)

type summaryJSON struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	Title          string     `json:"title"`
	Services       []string   `json:"services"`
	Version        int        `json:"version"`
	Author         actor.JSON `json:"author"`
	ApprovedBy     *string    `json:"approved_by"`
	SourcePath     *string    `json:"source_path"`
	SourceGone     bool       `json:"source_gone"`
	CreatedAt      string     `json:"created_at"`
	UpdatedAt      string     `json:"updated_at"`
	AllowedActions []Action   `json:"allowed_actions"`
}

type entryJSON struct {
	summaryJSON
	Body string `json:"body"`
}

type listJSON struct {
	Knowledge  []summaryJSON `json:"knowledge"`
	NextCursor *string       `json:"next_cursor"`
	CanCreate  bool          `json:"can_create"`
	CanSuggest bool          `json:"can_suggest"`
}

type Handler struct {
	knowledge *Service
	logger    *slog.Logger
}

func NewHandler(knowledge *Service, logger *slog.Logger) *Handler {
	return &Handler{knowledge: knowledge, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/knowledge")
	g.GET("", auth.RoleViewer, auth.Read, h.list)
	g.POST("", auth.RoleViewer, auth.Write, h.create)
	g.GET("/:id", auth.RoleViewer, auth.Read, h.get)
	g.PATCH("/:id", auth.RoleViewer, auth.Write, h.update)
	g.DELETE("/:id", auth.RoleViewer, auth.Write, h.remove)
}

func jsonOf(s Summary) summaryJSON {
	return summaryJSON{
		ID: s.ID, Kind: s.Kind, Title: s.Title, Services: s.Services, Version: s.Version,
		Author: s.Author.JSON(), ApprovedBy: httpapi.OptionalString(s.ApprovedBy),
		SourcePath: httpapi.OptionalString(s.SourcePath), SourceGone: s.SourceGone, AllowedActions: s.AllowedActions,
		CreatedAt: httpapi.FormatTime(s.CreatedAt), UpdatedAt: httpapi.FormatTime(s.UpdatedAt),
	}
}

func (h *Handler) list(c *gin.Context) {
	q := ListQuery{Kind: c.Query("kind"), Service: c.Query("service"), Words: c.Query("q")}
	var ok bool
	if q.Limit, ok = httpapi.LimitParam(c, defaultLimit, maxLimit); !ok {
		return
	}
	if q.After, ok = httpapi.DecodeTimeCursor(c.Query("cursor")); !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor is not valid")
		return
	}
	if q.Kind != "" && !ValidKind(q.Kind) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "kind must be runbook or lesson")
		return
	}
	if utf8.RuneCountInString(q.Words) > MaxWordsRunes || utf8.RuneCountInString(q.Service) > MaxServiceRunes {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "q and service must be at most 200 characters")
		return
	}
	page, err := h.knowledge.List(c.Request.Context(), httpapi.Caller(c), q)
	if err != nil {
		h.fail(c, "list knowledge", err)
		return
	}
	body := listJSON{Knowledge: make([]summaryJSON, 0, len(page.Entries)), CanCreate: page.CanCreate, CanSuggest: page.CanSuggest}
	for _, s := range page.Entries {
		body.Knowledge = append(body.Knowledge, jsonOf(s))
	}
	if page.Next != nil {
		next := httpapi.EncodeTimeCursor(page.Next.Time, page.Next.ID.String())
		body.NextCursor = &next
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	entry, err := h.knowledge.Get(c.Request.Context(), httpapi.Caller(c), id)
	h.answer(c, http.StatusOK, "read knowledge", entry, err)
}

func (h *Handler) create(c *gin.Context) {
	var in Input
	if !httpapi.DecodeBody(c, &in, maxBodyBytes) {
		return
	}
	entry, err := h.knowledge.Create(c.Request.Context(), httpapi.Caller(c), in)
	if err == nil {
		h.log(c.Request.Context(), "added knowledge", httpapi.Caller(c), entry.ID)
		c.Header("Location", "/api/v1/knowledge/"+entry.ID)
	}
	h.answer(c, http.StatusCreated, "add knowledge", entry, err)
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Version int `json:"version"`
		Fields
	}
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.Version < 1 {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "version is required and must be the version you read")
		return
	}
	entry, err := h.knowledge.Update(c.Request.Context(), httpapi.Caller(c), id, req.Version, req.Fields)
	if err == nil {
		h.log(c.Request.Context(), "changed knowledge", httpapi.Caller(c), entry.ID)
	}
	h.answer(c, http.StatusOK, "change knowledge", entry, err)
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.knowledge.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.fail(c, "delete knowledge", err)
		return
	}
	h.log(c.Request.Context(), "deleted knowledge", httpapi.Caller(c), id.String())
	c.Status(http.StatusNoContent)
}

func (h *Handler) answer(c *gin.Context, status int, action string, entry Entry, err error) {
	if err != nil {
		h.fail(c, action, err)
		return
	}
	c.JSON(status, entryJSON{summaryJSON: jsonOf(entry.Summary), Body: entry.Body})
}

func (h *Handler) log(ctx context.Context, message string, by auth.Principal, id string) {
	h.logger.InfoContext(ctx, message, slog.String("actor_id", by.ID), slog.String("knowledge_id", id))
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if Abort(c, err) || clientgone.Handle(c, h.logger, action, err) {
		return
	}
	h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}

type changedJSON struct {
	Error   string `json:"error"`
	Code    string `json:"code"`
	Version int    `json:"version"`
}

func Abort(c *gin.Context, err error) bool {
	var invalid *InvalidError
	var changed *ChangedError
	switch {
	case errors.As(err, &invalid):
		httpapi.AbortText(c, http.StatusUnprocessableEntity, "invalid_knowledge", invalid)
	case errors.As(err, &changed):
		c.AbortWithStatusJSON(http.StatusConflict, changedJSON{Error: changed.Error(), Code: "knowledge_changed", Version: changed.Version})
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrProvisioned):
		httpapi.AbortError(c, http.StatusConflict, folders.CodeProvisioned, err.Error())
	case errors.Is(err, ErrPersonOnly):
		httpapi.AbortError(c, http.StatusForbidden, "user_session_required", err.Error())
	case errors.Is(err, ErrForbidden):
		httpapi.AbortError(c, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage)
	default:
		return false
	}
	return true
}
