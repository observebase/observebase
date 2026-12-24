package revisions

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

var ErrNoAnswer = errors.New("the request has no answer to save")

type SavedAnswer struct {
	ObservationID string
	Outcome       string
}

const (
	AnswerCreated   = "created"
	AnswerUnchanged = "unchanged"
)

type AnswerSaver func(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (SavedAnswer, error)

type savedAnswerJSON struct {
	ObservationID string `json:"observation_id"`
	URL           string `json:"url"`
	Replayed      bool   `json:"replayed"`
	Outcome       string `json:"outcome"`
}

func (s *Service) answeredRow(ctx context.Context, id pgtype.UUID, by auth.Principal) (Run, error) {
	row, _, err := s.pageOf(ctx, by, id).resolve(id)
	if err == nil && !isRequester(row, by) && !by.Superuser() {
		return Run{}, ErrRequestNotFound
	}
	return row, err
}

func (h *ObservebaseHandler) saveAnswer(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	idAttr := slog.String("agent_request_id", id.String())
	row, err := h.service.answeredRow(ctx, id, caller)
	var saved SavedAnswer
	if err == nil {
		saved, err = h.opts.SaveAnswer(ctx, caller, row.ID)
	}
	if errors.Is(err, ErrNoAnswer) {
		httpapi.AbortError(c, http.StatusConflict, "no_answer", ErrNoAnswer.Error())
		return
	}
	if err != nil {
		h.failBuild(c, "save agent request answer as observation", err, idAttr)
		return
	}
	status := http.StatusOK
	if saved.Outcome == AnswerCreated {
		status = http.StatusCreated
	}
	c.JSON(status, savedAnswerJSON{ObservationID: saved.ObservationID, URL: h.opts.ObservationURL(c.Request.Context(), saved.ObservationID), Replayed: saved.Outcome == AnswerUnchanged, Outcome: saved.Outcome})
}
