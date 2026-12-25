package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/services"
)

const (
	CodeInvalidFollowUp  = "invalid_follow_up"
	CodeTooManyFollowUps = "too_many_follow_ups"

	maxFollowUps          = 50
	maxFollowUpBody int64 = 16 << 10
)

var (
	ErrFollowUpNotFound = errors.New("follow-up not found")
	errTooManyFollowUps = invalid(CodeTooManyFollowUps, fmt.Sprintf("an observation holds at most %d follow-ups", maxFollowUps))
)

type FollowUp struct {
	ID        string
	Title     string
	Owner     *services.Owner
	DoneAt    *time.Time
	CreatedAt time.Time
}

type FollowUpChange struct {
	Title    *string
	SetOwner bool
	Owner    *services.OwnerRef
	Done     *bool
}

func (s *Service) FollowUps(ctx context.Context, by auth.Principal, id pgtype.UUID) ([]FollowUp, error) {
	if _, _, _, err := s.open(ctx, by, id); err != nil {
		return nil, err
	}
	return followUpsOf(ctx, s.store.db.Queries(), id)
}

func followUpsOf(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) ([]FollowUp, error) {
	rows, err := q.ListFollowUps(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list follow-ups: %w", err)
	}
	out := make([]FollowUp, len(rows))
	for i, r := range rows {
		out[i] = FollowUp{
			ID: r.ID.String(), Title: r.Title, DoneAt: timePtr(r.DoneAt), CreatedAt: r.CreatedAt.Time.UTC(),
			Owner: services.OwnerOf(r.OwnerUserID, r.OwnerUserName, r.OwnerTeamID, r.OwnerTeamName),
		}
	}
	return out, nil
}

func (s *Service) AddFollowUp(ctx context.Context, by auth.Principal, id pgtype.UUID, title string, owner *services.OwnerRef) error {
	title, err := validateTitle(title)
	if err != nil {
		return err
	}
	return s.writeFollowUp(ctx, by, id, "added", owner, func(q *dbsqlc.Queries) (pgtype.UUID, error) {
		held, err := q.CountFollowUps(ctx, id)
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("count follow-ups: %w", err)
		}
		if held >= maxFollowUps {
			return pgtype.UUID{}, errTooManyFollowUps
		}
		params := dbsqlc.AddFollowUpParams{ObservationID: id, Title: title}
		params.OwnerUserID, params.OwnerTeamID = owner.Columns()
		return q.AddFollowUp(ctx, params)
	})
}

func (s *Service) ChangeFollowUp(ctx context.Context, by auth.Principal, id, followUp pgtype.UUID, in FollowUpChange) error {
	params := dbsqlc.ChangeFollowUpParams{ID: followUp, ObservationID: id, SetOwner: in.SetOwner}
	params.OwnerUserID, params.OwnerTeamID = in.Owner.Columns()
	if in.Title != nil {
		title, err := validateTitle(*in.Title)
		if err != nil {
			return err
		}
		params.Title = pgtype.Text{String: title, Valid: true}
	}
	change := "updated"
	if in.Done != nil {
		params.Done = pgtype.Bool{Bool: *in.Done, Valid: true}
		change = "reopened"
		if *in.Done {
			change = "done"
		}
	}
	if in.Title == nil && in.Done == nil && !in.SetOwner {
		return ErrNothingToUpdate
	}
	return s.writeFollowUp(ctx, by, id, change, in.Owner, func(q *dbsqlc.Queries) (pgtype.UUID, error) {
		return foundFollowUp(followUp)(q.ChangeFollowUp(ctx, params))
	})
}

func (s *Service) DeleteFollowUp(ctx context.Context, by auth.Principal, id, followUp pgtype.UUID) error {
	return s.writeFollowUp(ctx, by, id, "deleted", nil, func(q *dbsqlc.Queries) (pgtype.UUID, error) {
		return foundFollowUp(followUp)(q.DeleteFollowUp(ctx, dbsqlc.DeleteFollowUpParams{ID: followUp, ObservationID: id}))
	})
}

func foundFollowUp(id pgtype.UUID) func(rows int64, err error) (pgtype.UUID, error) {
	return func(rows int64, err error) (pgtype.UUID, error) {
		if err == nil && rows == 0 {
			err = ErrFollowUpNotFound
		}
		return id, err
	}
}

type followUpEvent struct {
	Title      string `json:"title"`
	FollowUpID string `json:"follow_up_id"`
	Change     string `json:"change"`
}

func (s *Service) writeFollowUp(ctx context.Context, by auth.Principal, id pgtype.UUID, change string, owner *services.OwnerRef, write func(q *dbsqlc.Queries) (pgtype.UUID, error)) error {
	return services.OwnerFailure(s.writeContent(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		if err := permit(Machine, State(row.State), ActionUpdate, can(abilities, false)); err != nil {
			return err
		}
		if err := owner.Check(ctx, q); err != nil {
			return err
		}
		followUp, err := write(q)
		if err != nil {
			return err
		}
		if err := q.TouchObservation(ctx, id); err != nil {
			return fmt.Errorf("touch observation: %w", err)
		}
		return appendEvent(ctx, q, activity.TypeObservationFollowUp, who, id, followUpEvent{Title: row.Title, FollowUpID: followUp.String(), Change: change})
	}))
}

type followUpJSON struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Owner     *services.Owner `json:"owner"`
	DoneAt    *string         `json:"done_at"`
	CreatedAt string          `json:"created_at"`
}

type followUpListJSON struct {
	FollowUps []followUpJSON `json:"follow_ups"`
}

type addFollowUpRequest struct {
	Title string          `json:"title"`
	Owner json.RawMessage `json:"owner"`
}

type changeFollowUpRequest struct {
	Title *string         `json:"title"`
	Owner json.RawMessage `json:"owner"`
	Done  *bool           `json:"done"`
}

func (h *RCAHandler) registerFollowUps(api auth.Routes) {
	api.GET("/observations/:id/follow-ups", auth.RoleViewer, auth.Read, func(c *gin.Context) {
		h.answerFollowUps(c, http.StatusOK, func(pgtype.UUID) error { return nil })
	})
	api.POST("/observations/:id/follow-ups", auth.RoleViewer, auth.Write, h.addFollowUp)
	api.PATCH("/observations/:id/follow-ups/:follow_up_id", auth.RoleViewer, auth.Write, h.changeFollowUp)
	api.DELETE("/observations/:id/follow-ups/:follow_up_id", auth.RoleViewer, auth.Write, h.deleteFollowUp)
}

func (h *RCAHandler) answerFollowUps(c *gin.Context, status int, write func(id pgtype.UUID) error) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	err := write(id)
	var found []FollowUp
	if err == nil && status != http.StatusNoContent {
		found, err = h.service.FollowUps(c.Request.Context(), httpapi.Caller(c), id)
	}
	var refused *services.InvalidError
	switch {
	case errors.As(err, &refused):
		h.fail(c, "write a follow-up", invalid(CodeInvalidFollowUp, refused.Error()))
	case errors.Is(err, ErrFollowUpNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrFollowUpNotFound.Error())
	case err != nil:
		h.fail(c, "read or write the follow-ups", err)
	case status == http.StatusNoContent:
		c.Status(status)
	default:
		out := followUpListJSON{FollowUps: make([]followUpJSON, len(found))}
		for i, f := range found {
			out.FollowUps[i] = followUpJSON{ID: f.ID, Title: f.Title, Owner: f.Owner, DoneAt: timeString(f.DoneAt), CreatedAt: httpapi.FormatTime(f.CreatedAt)}
		}
		c.JSON(status, out)
	}
}

func (h *RCAHandler) addFollowUp(c *gin.Context) {
	var req addFollowUpRequest
	if !httpapi.DecodeBody(c, &req, maxFollowUpBody) {
		return
	}
	h.answerFollowUps(c, http.StatusCreated, func(id pgtype.UUID) error {
		owner, err := services.OwnerIn(req.Owner)
		if err != nil {
			return err
		}
		return h.service.AddFollowUp(c.Request.Context(), httpapi.Caller(c), id, req.Title, owner)
	})
}

func (h *RCAHandler) changeFollowUp(c *gin.Context) {
	followUp, ok := httpapi.UUIDParam(c, "follow_up_id")
	if !ok {
		return
	}
	var req changeFollowUpRequest
	if !httpapi.DecodeBody(c, &req, maxFollowUpBody) {
		return
	}
	h.answerFollowUps(c, http.StatusOK, func(id pgtype.UUID) error {
		owner, err := services.OwnerIn(req.Owner)
		if err != nil {
			return err
		}
		change := FollowUpChange{Title: req.Title, SetOwner: req.Owner != nil, Owner: owner, Done: req.Done}
		return h.service.ChangeFollowUp(c.Request.Context(), httpapi.Caller(c), id, followUp, change)
	})
}

func (h *RCAHandler) deleteFollowUp(c *gin.Context) {
	followUp, ok := httpapi.UUIDParam(c, "follow_up_id")
	if !ok {
		return
	}
	h.answerFollowUps(c, http.StatusNoContent, func(id pgtype.UUID) error {
		return h.service.DeleteFollowUp(c.Request.Context(), httpapi.Caller(c), id, followUp)
	})
}
