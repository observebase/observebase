package observations

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/timeline"
)

const (
	DefaultTimelineLimit = 50
	MaxTimelineLimit     = 200
)

type TimelineEntry struct {
	ID       string
	Kind     timeline.Kind
	At       time.Time
	Text     string
	Outcome  string
	Severity string
	Service  string
	AlertID  string
	RunID    string
	Actor    *actor.Actor
}

type TimelinePage struct {
	Entries []TimelineEntry
	Next    string
}

func (s *Service) Timeline(ctx context.Context, by auth.Principal, id pgtype.UUID, cursor string, limit int) (TimelinePage, error) {
	after, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return TimelinePage{}, ErrInvalidCursor
	}
	_, _, abilities, err := s.open(ctx, by, id)
	if err != nil {
		return TimelinePage{}, err
	}
	params := dbsqlc.ListObservationTimelineParams{ObservationID: id, CanEdit: abilities.Edit, ViewerKind: string(by.Kind), RowLimit: httpapi.Int32(limit + 1)}
	if err := params.ViewerID.Scan(by.ID); err != nil {
		return TimelinePage{}, fmt.Errorf("reader id: %w", err)
	}
	if after != nil {
		params.CursorTime, params.CursorID = pgtype.Timestamptz{Time: after.Time, Valid: true}, after.ID
	}
	q := s.store.db.Queries()
	rows, err := q.ListObservationTimeline(ctx, params)
	if err != nil {
		return TimelinePage{}, fmt.Errorf("read the timeline of an observation: %w", err)
	}
	var page TimelinePage
	if len(rows) > limit {
		rows = rows[:limit]
		page.Next = httpapi.EncodeTimeCursor(rows[limit-1].HappenedAt.Time, rows[limit-1].ID.String())
	}
	page.Entries = make([]TimelineEntry, len(rows))
	var actors []*actor.Actor
	for i, row := range rows {
		page.Entries[i] = timelineEntryOf(row)
		if who := page.Entries[i].Actor; who != nil {
			actors = append(actors, who)
		}
	}
	return page, actor.Resolve(ctx, q, s.access.Sight(by), actors...)
}

func timelineEntryOf(row dbsqlc.ListObservationTimelineRow) TimelineEntry {
	e := TimelineEntry{
		ID: row.ID.String(), Kind: timeline.Kind(row.Kind), At: row.HappenedAt.Time.UTC(), Text: activity.Excerpt(row.Text, timeline.MaxTextRunes),
		Outcome: row.Outcome, Severity: row.Severity, Service: row.Service, AlertID: row.AlertID.String(), RunID: row.RunID.String(),
	}
	if row.CreatedByKind.Valid && row.CreatedByName.Valid {
		who := actorOf(row.CreatedByKind.String, row.CreatedByID, row.CreatedByName.String, row.Origin, row.OriginClient, row.RunID)
		e.Actor = &who
	}
	return e
}

type TimelineEntryJSON struct {
	ID       string      `json:"id"`
	Kind     string      `json:"kind"`
	At       string      `json:"at"`
	Text     string      `json:"text"`
	Outcome  *string     `json:"outcome"`
	Severity *string     `json:"severity"`
	Service  *string     `json:"service"`
	AlertID  *string     `json:"alert_id"`
	RunID    *string     `json:"run_id"`
	Actor    *actor.JSON `json:"actor"`
}

type TimelineJSON struct {
	Entries    []TimelineEntryJSON `json:"entries"`
	NextCursor *string             `json:"next_cursor"`
}

func TimelineOf(page TimelinePage) TimelineJSON {
	body := TimelineJSON{Entries: make([]TimelineEntryJSON, len(page.Entries)), NextCursor: httpapi.OptionalString(page.Next)}
	for i, e := range page.Entries {
		body.Entries[i] = TimelineEntryJSON{
			ID: e.ID, Kind: string(e.Kind), At: httpapi.FormatTime(e.At), Text: e.Text, Outcome: httpapi.OptionalString(e.Outcome),
			Severity: httpapi.OptionalString(e.Severity), Service: httpapi.OptionalString(e.Service),
			AlertID: httpapi.OptionalString(e.AlertID), RunID: httpapi.OptionalString(e.RunID),
		}
		if e.Actor != nil {
			who := e.Actor.JSON()
			body.Entries[i].Actor = &who
		}
	}
	return body
}

func (h *Handler) timeline(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, DefaultTimelineLimit, MaxTimelineLimit)
	if !ok {
		return
	}
	page, err := h.service.Timeline(c.Request.Context(), httpapi.Caller(c), id, c.Query("cursor"), limit)
	if err != nil {
		h.fail(c, "read observation timeline", err)
		return
	}
	c.JSON(http.StatusOK, TimelineOf(page))
}

func timeString(t *time.Time) *string {
	if t == nil {
		return nil
	}
	return httpapi.OptionalString(httpapi.FormatTime(*t))
}
