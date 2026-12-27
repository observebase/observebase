package revisions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

var ErrObservationFull = errors.New("the observation is full; remove a block first")

type ProposedAnswer struct {
	ObservationID string
	BlockID       string
	State         string
	Replayed      bool
}

type AnswerProposer func(ctx context.Context, by auth.Principal, runID, agentID pgtype.UUID) (ProposedAnswer, error)

type proposedAnswerJSON struct {
	ObservationID string `json:"observation_id"`
	BlockID       string `json:"block_id"`
	State         string `json:"state"`
	Replayed      bool   `json:"replayed"`
}

func ProposedTo(ctx context.Context, q *dbsqlc.Queries, access *folders.Access, by auth.Principal, runIDs []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	blocks, err := q.ProposedRunBlocks(ctx, runIDs)
	if err != nil {
		return nil, fmt.Errorf("read the proposed answers: %w", err)
	}
	if len(blocks) == 0 {
		return nil, nil
	}
	levels, err := access.Levels(ctx, by)
	if errors.Is(err, folders.ErrForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	open := map[pgtype.UUID]bool{}
	for _, block := range blocks {
		abilities := levels.Of(block.FolderID)
		if abilities.Edit || (block.Kept && abilities.View) {
			open[block.RunID] = true
		}
	}
	return open, nil
}

func answeringAgent(row Run) pgtype.UUID {
	if row.Input.AgentID.Valid {
		return row.Input.AgentID
	}
	return row.AgentID
}

func (h *ObservebaseHandler) proposeAnswer(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	row, err := h.service.answeredRow(ctx, id, caller)
	if err == nil && !isRequester(row, caller) {
		err = ErrNotRequester
	}
	var proposed ProposedAnswer
	if err == nil {
		proposed, err = h.opts.ProposeAnswer(ctx, caller, row.ID, answeringAgent(row))
	}
	switch {
	case errors.Is(err, ErrNoAnswer):
		httpapi.AbortError(c, http.StatusConflict, "no_answer", ErrNoAnswer.Error())
		return
	case errors.Is(err, ErrObservationFull):
		httpapi.AbortError(c, http.StatusConflict, "observation_full", ErrObservationFull.Error())
		return
	case err != nil:
		h.failBuild(c, "propose agent request answer to an observation", err, slog.String("agent_request_id", id.String()))
		return
	}
	status := http.StatusCreated
	if proposed.Replayed {
		status = http.StatusOK
	}
	c.JSON(status, proposedAnswerJSON(proposed))
}
