package agentsview

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	kindBuiltin        = "builtin"
	kindMCP            = "mcp"
	kindServiceAccount = "service_account"

	defaultRunLimit = 20
	maxRunLimit     = 50
	maxTitleRunes   = 120
)

const actionRunList audit.Action = "run.list"

var errAssigneeNotFound = errors.New("agent not found")

type linkJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type requesterJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type runJSON struct {
	ID            string        `json:"id"`
	Intent        string        `json:"intent"`
	Investigation bool          `json:"investigation"`
	Title         string        `json:"title"`
	State         string        `json:"state"`
	ResultKind    string        `json:"result_kind"`
	FailureCode   *string       `json:"failure_code"`
	CreatedAt     string        `json:"created_at"`
	StartedAt     *string       `json:"started_at"`
	FinishedAt    *string       `json:"finished_at"`
	CostUSD       *float64      `json:"cost_usd"`
	RequestedBy   requesterJSON `json:"requested_by"`
	Openable      bool          `json:"openable"`
	Dashboard     *linkJSON     `json:"dashboard"`
	Observation   *linkJSON     `json:"observation"`
}

type runPageJSON struct {
	Scope      string    `json:"scope"`
	Items      []runJSON `json:"items"`
	NextCursor *string   `json:"next_cursor"`
}

type runQuery struct {
	kind   string
	id     pgtype.UUID
	limit  int
	cursor *httpapi.TimeCursor
}

func (h *Handler) runs(c *gin.Context) {
	query, ok := parseRunQuery(c)
	if !ok {
		return
	}
	caller := httpapi.Caller(c)
	ctx := c.Request.Context()
	body, err := h.runPage(ctx, caller, query)
	switch {
	case errors.Is(err, errAssigneeNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "agent not found")
		return
	case err != nil:
		if clientgone.Handle(c, h.logger, "list agent runs", err) {
			return
		}
		h.logger.ErrorContext(ctx, "list agent runs", logattrs.Failure("internal", err, slog.String("actor_id", caller.ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	c.JSON(http.StatusOK, body)
}

func parseRunQuery(c *gin.Context) (runQuery, bool) {
	var q runQuery
	q.kind = c.Query("kind")
	rawID, hasID := c.GetQuery("id")
	switch q.kind {
	case kindBuiltin:
		if hasID {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "id is not allowed for the built-in agent")
			return q, false
		}
	case kindMCP, kindServiceAccount:
		id, err := db.ParseUUID(rawID)
		if !hasID || err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "id must be a uuid")
			return q, false
		}
		q.id = id
	default:
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "kind must be builtin, mcp or service_account")
		return q, false
	}
	limit, ok := httpapi.LimitParam(c, defaultRunLimit, maxRunLimit)
	if !ok {
		return q, false
	}
	q.limit = limit
	cursor, ok := httpapi.DecodeTimeCursor(c.Query("cursor"))
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor is not valid")
		return q, false
	}
	q.cursor = cursor
	return q, true
}

func (h *Handler) runPage(ctx context.Context, caller auth.Principal, query runQuery) (runPageJSON, error) {
	callerID, err := db.ParseUUID(caller.ID)
	if err != nil {
		return runPageJSON{}, fmt.Errorf("caller id: %w", err)
	}
	requestedBy, scope, err := h.runScope(ctx, caller, callerID, query)
	if err != nil {
		return runPageJSON{}, err
	}
	levels, err := folders.NewAccess(h.db).Levels(ctx, caller)
	if err != nil {
		return runPageJSON{}, fmt.Errorf("folder access: %w", err)
	}
	params := dbsqlc.ListAgentRunsParams{
		Folders:      levels.Visible(),
		AssignedKind: query.kind,
		AssignedID:   query.id,
		RequestedBy:  requestedBy,
		RowLimit:     httpapi.Int32(query.limit + 1),
	}
	if query.cursor != nil {
		params.CursorCreatedAt = pgtype.Timestamptz{Time: query.cursor.Time, Valid: true}
		params.CursorID = query.cursor.ID
	}
	rows, err := h.db.Queries().ListAgentRuns(ctx, params)
	if err != nil {
		return runPageJSON{}, fmt.Errorf("list agent runs: %w", err)
	}
	h.recordList(ctx, query, scope)
	page := runPageJSON{Scope: scope, Items: make([]runJSON, 0, min(len(rows), query.limit))}
	if len(rows) > query.limit {
		rows = rows[:query.limit]
		last := rows[len(rows)-1]
		next := httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
		page.NextCursor = &next
	}
	for _, row := range rows {
		page.Items = append(page.Items, newRunJSON(row, callerID))
	}
	return page, nil
}

func (h *Handler) runScope(ctx context.Context, caller auth.Principal, callerID pgtype.UUID, query runQuery) (pgtype.UUID, string, error) {
	q := h.db.Queries()
	switch query.kind {
	case kindMCP:
		owned, err := q.GrantOwnedBy(ctx, dbsqlc.GrantOwnedByParams{ID: query.id, UserID: callerID})
		if err != nil {
			return pgtype.UUID{}, "", fmt.Errorf("check grant owner: %w", err)
		}
		if !owned {
			return pgtype.UUID{}, "", errAssigneeNotFound
		}
		return pgtype.UUID{}, scopeYou, nil
	case kindServiceAccount:
		exists, err := q.ServiceAccountExists(ctx, query.id)
		if err != nil {
			return pgtype.UUID{}, "", fmt.Errorf("check service account: %w", err)
		}
		if !exists {
			return pgtype.UUID{}, "", errAssigneeNotFound
		}
	}
	if caller.Superuser() {
		return pgtype.UUID{}, scopeWorkspace, nil
	}
	return callerID, scopeYou, nil
}

func newRunJSON(row dbsqlc.ListAgentRunsRow, callerID pgtype.UUID) runJSON {
	out := runJSON{
		ID:            row.ID.String(),
		Intent:        row.Intent,
		Investigation: row.Investigation,
		State:         row.State,
		ResultKind:    string(revisions.ReportedResultKind(row.ResultKind, row.ObservationID)),
		FailureCode:   optionalText(row.FailureCode),
		CreatedAt:     httpapi.FormatTime(row.CreatedAt.Time),
		StartedAt:     optionalTime(row.StartedAt),
		FinishedAt:    optionalTime(row.FinishedAt),
		RequestedBy:   requesterJSON{Kind: row.RequestedByKind, Name: row.RequestedByName},
		Openable:      row.RequestedByKind == "user" && row.RequestedByID == callerID,
	}
	out.Title = runTitle(row.Title.String, row.Prompt, out.Intent)
	if row.Priced {
		out.CostUSD = &row.CostUsd
	}
	if row.VisibleDashboardID.Valid {
		out.Dashboard = &linkJSON{ID: row.VisibleDashboardID.String(), Title: row.DashboardTitle.String}
	}
	marker := revisions.CommitMarker{State: revisions.State(row.State), Kind: row.CommittedKind, Version: row.CommittedVersion, DashboardID: row.CommittedDashboardID}
	if pending, ok := revisions.PendingResultOf(marker); ok {
		out.ResultKind = string(pending.ResultKind(row.ObservationID))
		out.Intent = string(pending.Intent(revisions.Intent(row.Intent)))
		if out.Dashboard == nil && pending.DashboardID.Valid && row.VisibleCommittedDashboardID.Valid {
			out.Dashboard = &linkJSON{ID: row.VisibleCommittedDashboardID.String(), Title: row.CommittedDashboardTitle.String}
		}
	}
	if row.VisibleObservationID.Valid {
		out.Observation = &linkJSON{ID: row.VisibleObservationID.String(), Title: row.ObservationTitle.String}
	}
	return out
}

func runTitle(title, prompt, intent string) string {
	if title != "" {
		return title
	}
	first, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	first = strings.TrimSpace(first)
	if first == "" {
		return intent
	}
	if runes := []rune(first); len(runes) > maxTitleRunes {
		return string(runes[:maxTitleRunes])
	}
	return first
}

func optionalText(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func optionalTime(t pgtype.Timestamptz) *string {
	if !t.Valid {
		return nil
	}
	s := httpapi.FormatTime(t.Time)
	return &s
}

func (h *Handler) recordList(ctx context.Context, query runQuery, scope string) {
	e := audit.Event{Action: actionRunList, Data: map[string]any{"scope": scope}}
	if query.kind != kindBuiltin {
		e.Target = audit.Target{Kind: query.kind, ID: query.id.String()}
	}
	if h.reads.SeenRecently(ctx, string(e.Action)+":agent:"+query.kind+":"+e.Target.ID+":"+scope, time.Now()) {
		audit.Skip(ctx)
		return
	}
	if err := audit.RecordNow(ctx, e); err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		h.logger.WarnContext(ctx, "read not recorded", logattrs.Failure("audit_record_failed", err, slog.String("action", string(e.Action)))...)
	}
}
