package health

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/health/healthrule"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/scheduler"
)

const (
	maxBodyBytes       = 64 << 10
	maxRepairIDs       = 50
	defaultListLimit   = 50
	maxListLimit       = 100
	invalidRepairsBody = "send dashboard_ids with 1 to 50 dashboard UUIDs"
	invalidListIDsBody = "dashboard_id must be 1 to 50 dashboard UUIDs"
)

type Jobs interface {
	RunNow(ctx context.Context, name string, by *audit.By) error
}

type Handler struct {
	svc     *Service
	repairs *Repairs
	access  *folders.Access
	jobs    Jobs
	life    context.Context
	logger  *slog.Logger
	runs    sync.WaitGroup
}

func NewHandler(life context.Context, svc *Service, repairs *Repairs, jobs Jobs) *Handler {
	return &Handler{svc: svc, repairs: repairs, access: svc.access, jobs: jobs, life: life, logger: svc.logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/dashboard-health")
	g.GET("", auth.RoleViewer, auth.Read, h.list)
	g.POST("/repairs", auth.RoleEditor, auth.Write, h.repair)
	g.POST("/run", auth.RoleAdmin, auth.Write, h.run)
	api.POST("/dashboards/:id/views", auth.RoleViewer, auth.Write, h.access.RequireDashboard(folders.NeedView), h.view)
	api.GET("/dashboards/:id/views", auth.RoleViewer, auth.Read, h.access.RequireDashboard(folders.NeedView), h.views)
}

func (h *Handler) Wait() {
	h.runs.Wait()
}

type folderJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	General  bool   `json:"general"`
	Personal bool   `json:"personal"`
}

type problemJSON struct {
	Kind       Kind    `json:"kind"`
	PanelID    *string `json:"panel_id"`
	PanelTitle *string `json:"panel_title"`
	Variable   *string `json:"variable"`
	Code       *string `json:"code"`
	Message    *string `json:"message"`
}

type itemJSON struct {
	ID             string        `json:"id"`
	Title          string        `json:"title"`
	URL            string        `json:"url"`
	Folder         folderJSON    `json:"folder"`
	CanEdit        bool          `json:"can_edit"`
	State          string        `json:"state"`
	CheckedVersion *int          `json:"checked_version"`
	CheckedAt      *string       `json:"checked_at"`
	LastViewedAt   *string       `json:"last_viewed_at"`
	Skipped        *string       `json:"skipped"`
	Problems       []problemJSON `json:"problems"`
	Repair         *repairJSON   `json:"repair"`
}

type repairJSON struct {
	State     string  `json:"state"`
	Outcome   string  `json:"outcome"`
	RequestID string  `json:"request_id"`
	Version   *int    `json:"version"`
	Error     *string `json:"error"`
	UpdatedAt string  `json:"updated_at"`
}

type summaryJSON struct {
	Dashboards      int `json:"dashboards"`
	Failing         int `json:"failing"`
	QueryFailed     int `json:"query_failed"`
	VariableFailed  int `json:"variable_failed"`
	NoData          int `json:"no_data"`
	DuplicateTitles int `json:"duplicate_titles"`
	Unopened        int `json:"unopened"`
}

type jobJSON struct {
	LastStartedAt  *string `json:"last_started_at"`
	LastFinishedAt *string `json:"last_finished_at"`
	LastOutcome    *string `json:"last_outcome"`
	Running        bool    `json:"running"`
}

type listJSON struct {
	Dashboards []itemJSON   `json:"dashboards"`
	NextCursor *string      `json:"next_cursor"`
	Summary    *summaryJSON `json:"summary"`
	Job        jobJSON      `json:"job"`
}

type queuedJSON struct {
	DashboardID string `json:"dashboard_id"`
	RequestID   string `json:"request_id"`
}

type skippedJSON struct {
	DashboardID string `json:"dashboard_id"`
	Reason      string `json:"reason"`
}

type outcomeJSON struct {
	Queued  []queuedJSON  `json:"queued"`
	Skipped []skippedJSON `json:"skipped"`
}

func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := httpapi.FormatTime(*t)
	return &s
}

func newItemJSON(it Item) itemJSON {
	out := itemJSON{
		ID: it.ID, Title: it.Title, URL: it.URL,
		Folder:         folderJSON{ID: it.Folder.ID.String(), Title: it.Folder.Title, General: it.Folder.General, Personal: it.Folder.Personal},
		CanEdit:        it.CanEdit,
		State:          it.State,
		CheckedVersion: it.CheckedVersion,
		CheckedAt:      formatTime(it.CheckedAt),
		LastViewedAt:   formatTime(it.LastViewedAt),
		Skipped:        httpapi.OptionalString(it.Skipped),
		Problems:       make([]problemJSON, 0, len(it.Problems)),
	}
	if r := it.Repair; r != nil {
		out.Repair = &repairJSON{State: r.State, Outcome: r.Outcome, RequestID: r.RequestID, Version: r.Version, Error: r.Error, UpdatedAt: httpapi.FormatTime(r.UpdatedAt)}
	}
	for _, p := range it.Problems {
		out.Problems = append(out.Problems, problemJSON{
			Kind:       p.Kind,
			PanelID:    httpapi.OptionalString(p.PanelID),
			PanelTitle: httpapi.OptionalString(p.PanelTitle),
			Variable:   httpapi.OptionalString(p.Variable),
			Code:       httpapi.OptionalString(p.Code),
			Message:    httpapi.OptionalString(p.Message),
		})
	}
	return out
}

func (h *Handler) list(c *gin.Context) {
	limit, ok := httpapi.LimitParam(c, defaultListLimit, maxListLimit)
	if !ok {
		return
	}
	params := ListParams{Cursor: c.Query("cursor"), Limit: limit}
	if raw, present := c.GetQuery("folder_id"); present {
		folder, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "folder_id must be a UUID")
			return
		}
		params.FolderID = folder
	}
	if raw, present := c.GetQueryArray("dashboard_id"); present {
		ids, ok := dashboardIDs(raw)
		if !ok {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", invalidListIDsBody)
			return
		}
		params.DashboardIDs = distinctIDs(ids)
	}
	if raw, present := c.GetQuery("kind"); present {
		kind, valid := healthrule.ValidKind(raw)
		if !valid {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "kind must be no_data, query_failed, variable_failed, duplicate_title or unopened")
			return
		}
		params.Kind = kind
	}
	page, err := h.svc.List(c.Request.Context(), httpapi.Caller(c), params)
	if err != nil {
		h.fail(c, "list dashboard health", err)
		return
	}
	out := listJSON{
		Dashboards: make([]itemJSON, 0, len(page.Items)),
		NextCursor: httpapi.OptionalString(page.NextCursor),
		Job: jobJSON{
			LastStartedAt:  formatTime(page.Job.LastStartedAt),
			LastFinishedAt: formatTime(page.Job.LastFinishedAt),
			LastOutcome:    httpapi.OptionalString(page.Job.LastOutcome),
			Running:        page.Job.Running,
		},
	}
	if sum := page.Summary; sum != nil {
		out.Summary = (*summaryJSON)(sum)
	}
	for _, it := range page.Items {
		out.Dashboards = append(out.Dashboards, newItemJSON(it))
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) repair(c *gin.Context) {
	var body struct {
		DashboardIDs []string `json:"dashboard_ids"`
	}
	if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
		return
	}
	ids, ok := dashboardIDs(body.DashboardIDs)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", invalidRepairsBody)
		return
	}
	outcome, err := h.repairs.Repair(c.Request.Context(), httpapi.Caller(c), ids)
	if err != nil {
		h.fail(c, "request health repairs", err)
		return
	}
	out := outcomeJSON{Queued: make([]queuedJSON, 0, len(outcome.Queued)), Skipped: make([]skippedJSON, 0, len(outcome.Skipped))}
	for _, q := range outcome.Queued {
		out.Queued = append(out.Queued, queuedJSON(q))
	}
	for _, s := range outcome.Skipped {
		out.Skipped = append(out.Skipped, skippedJSON(s))
	}
	c.JSON(http.StatusAccepted, out)
}

func dashboardIDs(raw []string) ([]pgtype.UUID, bool) {
	if len(raw) < 1 || len(raw) > maxRepairIDs {
		return nil, false
	}
	ids := make([]pgtype.UUID, 0, len(raw))
	for _, r := range raw {
		id, err := db.ParseUUID(r)
		if err != nil {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func distinctIDs(ids []pgtype.UUID) []pgtype.UUID {
	seen := make(map[[16]byte]bool, len(ids))
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id.Bytes] {
			seen[id.Bytes] = true
			out = append(out, id)
		}
	}
	return out
}

func (h *Handler) run(c *gin.Context) {
	h.StartRun(c.Request.Context())
	c.Status(http.StatusAccepted)
}

func (h *Handler) StartRun(ctx context.Context) {
	var by *audit.By
	if scope, ok := audit.ScopeOf(ctx); ok {
		by = &audit.By{Actor: scope.Actor, Origin: scope.Origin}
	}
	h.runs.Add(1)
	go func() {
		defer h.runs.Done()
		err := h.jobs.RunNow(h.life, h.svc.job, by)
		switch {
		case err == nil, h.life.Err() != nil:
		case errors.Is(err, scheduler.ErrJobLeased):
			h.logger.InfoContext(h.life, "dashboard health run is already running")
			h.recordNotStarted(by, audit.OutcomeDenied, "already_running")
		default:
			h.logger.WarnContext(h.life, "start a dashboard health run", logattrs.Failure("health_run_failed", err)...)
			h.recordNotStarted(by, audit.OutcomeFailed, "start_failed")
		}
	}()
}

func (h *Handler) recordNotStarted(by *audit.By, outcome audit.Outcome, reason string) {
	err := audit.RecordNow(h.life, audit.Event{
		Action:  "job.run",
		Outcome: outcome,
		Reason:  reason,
		Target:  audit.Target{Kind: "job", ID: h.svc.job},
		By:      by,
		Data:    map[string]any{"trigger": "manual"},
	})
	if err != nil {
		h.logger.WarnContext(h.life, "record dashboard health run audit event", logattrs.Failure("audit_record_failed", err)...)
	}
}

func (h *Handler) view(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.svc.RecordView(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		if clientgone.Handle(c, h.logger, "record dashboard view", err) {
			return
		}
		h.logger.WarnContext(c.Request.Context(), "record dashboard view", logattrs.Failure("internal", err, slog.String("dashboard_id", id.String()))...)
	}
	c.Status(http.StatusNoContent)
}

type viewsJSON struct {
	ViewCount  int `json:"view_count"`
	WindowDays int `json:"window_days"`
}

func (h *Handler) views(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	views, err := h.svc.Views(c.Request.Context(), id)
	if err != nil {
		h.fail(c, "count dashboard views", err)
		return
	}
	c.JSON(http.StatusOK, viewsJSON{ViewCount: views.Count, WindowDays: views.WindowDays})
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	switch {
	case errors.Is(err, ErrInvalidCursor):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrFolderNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, revisions.ErrModelUnpriced):
		httpapi.AbortError(c, http.StatusBadRequest, revisions.CodeModelUnpriced, err.Error())
	case errors.Is(err, revisions.ErrUnavailable):
		httpapi.AbortError(c, http.StatusServiceUnavailable, "agent_unavailable", err.Error())
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
