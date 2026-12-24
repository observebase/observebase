package agentsview

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	minRunWaitHours   = 1
	maxRunWaitHours   = 168
	maxAgentBodyBytes = 1 << 10
)

var (
	ErrRunWaitRange       = fmt.Errorf("run_wait_hours must be from %d to %d", minRunWaitHours, maxRunWaitHours)
	ErrAgentNotChangeable = errors.New("no outside agent with this id is yours to change")
)

type RunWait struct {
	AgentID pgtype.UUID
	Hours   int
	OverMCP bool
}

func (h *Handler) SetRunWait(ctx context.Context, caller auth.Principal, wait RunWait) error {
	if wait.Hours < minRunWaitHours || wait.Hours > maxRunWaitHours {
		return ErrRunWaitRange
	}
	callerID, err := db.ParseUUID(caller.ID)
	if err != nil {
		return fmt.Errorf("read the caller id: %w", err)
	}
	return h.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		changed, err := q.SetAgentRunWait(ctx, dbsqlc.SetAgentRunWaitParams{
			ID: wait.AgentID, RunWaitHours: httpapi.Int32(wait.Hours), CallerID: callerID, CallerAdmin: caller.Role.AtLeast(auth.RoleAdmin), OverMcp: wait.OverMCP,
		})
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrAgentNotChangeable
		}
		return audit.Record(ctx, q, audit.Event{Action: "agent.update", Target: audit.Target{Kind: "agent", ID: wait.AgentID.String()}})
	})
}

type updateAgentRequest struct {
	RunWaitHours int `json:"run_wait_hours"`
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var body updateAgentRequest
	if !httpapi.DecodeBody(c, &body, maxAgentBodyBytes) {
		return
	}
	caller := httpapi.Caller(c)
	ctx := c.Request.Context()
	switch err := h.SetRunWait(ctx, caller, RunWait{AgentID: id, Hours: body.RunWaitHours}); {
	case errors.Is(err, ErrRunWaitRange):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrAgentNotChangeable):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case err != nil:
		h.logger.ErrorContext(ctx, "set how long runs wait for an agent", logattrs.Failure("internal", err, slog.String("actor_id", caller.ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	default:
		c.Status(http.StatusNoContent)
	}
}
