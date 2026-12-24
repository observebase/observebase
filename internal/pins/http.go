package pins

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const maxBodyBytes = 4 << 10

type targetJSON struct {
	Kind    string  `json:"kind"`
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Version *int32  `json:"version"`
	BlockID *string `json:"block_id"`
}

type userJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type pinJSON struct {
	ID         string     `json:"id"`
	RequestID  string     `json:"request_id"`
	EvidenceID string     `json:"evidence_id"`
	Target     targetJSON `json:"target"`
	PinnedBy   userJSON   `json:"pinned_by"`
	PinnedAt   string     `json:"pinned_at"`
}

type listJSON struct {
	Pins []pinJSON `json:"pins"`
}

type createBody struct {
	ThreadID      *string `json:"thread_id"`
	RequestID     string  `json:"request_id"`
	EvidenceID    string  `json:"evidence_id"`
	DashboardID   *string `json:"dashboard_id"`
	Version       *int32  `json:"version"`
	ObservationID *string `json:"observation_id"`
	BlockID       *string `json:"block_id"`
}

func (b createBody) input() (Input, bool) {
	in := Input{EvidenceID: b.EvidenceID}
	if b.Version != nil {
		in.Version = *b.Version
	}
	for _, f := range []struct {
		raw    *string
		target *pgtype.UUID
	}{{&b.RequestID, &in.RequestID}, {b.ThreadID, &in.ThreadID}, {b.DashboardID, &in.DashboardID}, {b.ObservationID, &in.ObservationID}, {b.BlockID, &in.BlockID}} {
		if f.raw == nil {
			continue
		}
		id, err := db.ParseUUID(*f.raw)
		if err != nil {
			return Input{}, false
		}
		*f.target = id
	}
	return in, true
}

func jsonOf(p Pin) pinJSON {
	t := targetJSON{Kind: p.Target.Kind, ID: p.Target.ID.String(), Title: p.Target.Title}
	if p.Target.Kind == KindDashboard {
		version := p.Target.Version
		t.Version = &version
	} else {
		block := p.Target.BlockID.String()
		t.BlockID = &block
	}
	return pinJSON{
		ID: p.ID, RequestID: p.RequestID, EvidenceID: p.EvidenceID, Target: t,
		PinnedBy: userJSON(p.PinnedBy), PinnedAt: httpapi.FormatTime(p.PinnedAt),
	}
}

type Handler struct {
	service *Service
	logger  *slog.Logger
}

func NewHandler(service *Service, logger *slog.Logger) *Handler {
	return &Handler{service: service, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	api.GET("/chats/:id/pins", auth.RoleViewer, auth.Read, auth.RequireUser, h.list)
	api.POST("/chats/:id/pins", auth.RoleViewer, auth.Write, auth.RequireUser, h.create)
}

func (h *Handler) list(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	thread, ok := threadParam(c)
	if !ok {
		return
	}
	pins, err := h.service.List(c.Request.Context(), httpapi.Caller(c), id, thread)
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "chat not found")
	case err != nil:
		h.fail(c, "list pins", err)
	default:
		body := listJSON{Pins: make([]pinJSON, 0, len(pins))}
		for _, p := range pins {
			body.Pins = append(body.Pins, jsonOf(p))
		}
		c.JSON(http.StatusOK, body)
	}
}

func threadParam(c *gin.Context) (pgtype.UUID, bool) {
	raw, present := c.GetQuery("thread_id")
	if !present {
		return pgtype.UUID{}, true
	}
	id, err := db.ParseUUID(raw)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "thread_id must be a UUID")
		return pgtype.UUID{}, false
	}
	return id, true
}

func (h *Handler) create(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var body createBody
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	in, ok := body.input()
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "request_id, thread_id, dashboard_id, observation_id and block_id must be UUIDs")
		return
	}
	pin, err := h.service.Pin(c.Request.Context(), httpapi.Caller(c), id, in)
	switch {
	case errors.Is(err, ErrInvalid):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrTargetNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "target_not_found", err.Error())
	case err != nil:
		h.fail(c, "pin evidence", err)
	default:
		c.JSON(http.StatusCreated, jsonOf(pin))
	}
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}
