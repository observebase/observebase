package revisions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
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
	maxRequestBytes = 64 << 10
	defaultLimit    = 50
	maxLimit        = 200
)

type authorJSON struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type revisionJSON struct {
	ID             string     `json:"id"`
	DashboardID    string     `json:"dashboard_id"`
	Intent         Intent     `json:"intent"`
	Investigation  bool       `json:"investigation"`
	CommentID      *string    `json:"comment_id"`
	PanelID        *string    `json:"panel_id"`
	Prompt         string     `json:"prompt"`
	BaseVersion    *int       `json:"base_version"`
	Status         Status     `json:"status"`
	State          State      `json:"state"`
	ResultKind     ResultKind `json:"result_kind"`
	Attempts       int        `json:"attempts"`
	AllowedActions []string   `json:"allowed_actions"`
	ResultVersion  *int       `json:"result_version"`
	Error          *string    `json:"error"`
	RequestedBy    authorJSON `json:"requested_by"`
	Origin         *string    `json:"origin"`
	OriginClient   *string    `json:"origin_client"`
	CreatedAt      string     `json:"created_at"`
	StartedAt      *string    `json:"started_at"`
	FinishedAt     *string    `json:"finished_at"`

	FailureCode  *string            `json:"failure_code"`
	Build        *buildProgressJSON `json:"build"`
	BuildSavedAt *string            `json:"build_saved_at"`
	BuildState   BuildState         `json:"build_state"`
	ContinuesID  *string            `json:"continues_id"`
	ContinuedBy  *string            `json:"continued_by"`
	RetriedBy    *string            `json:"retried_by"`
	ProposalID   *string            `json:"proposal_id"`
	ContinueNote *string            `json:"continue_note"`
	Redacted     bool               `json:"redacted"`
}

type envelopeJSON struct {
	Revision revisionJSON `json:"revision"`
}

type listJSON struct {
	Revisions  []revisionJSON `json:"revisions"`
	NextCursor *string        `json:"next_cursor"`
}

func (s *Service) Register(api auth.Routes) {
	g := api.Group("/dashboards/:id/revisions")
	g.GET("", auth.RoleViewer, auth.Read, s.access.RequireDashboard(folders.NeedView), s.listRevisions)
	g.GET("/:revision_id", auth.RoleViewer, auth.Read, s.access.RequireDashboard(folders.NeedView), s.getRevision)
	api.POST("/dashboards/:id/suggestions", auth.RoleViewer, auth.Write, s.access.RequireDashboard(folders.NeedEdit), s.createSuggestion)
	api.GET("/dashboards/:id/suggestions/:suggestion_id", auth.RoleViewer, auth.Read, s.access.RequireDashboard(folders.NeedView), s.getSuggestion)
}

func (s *Service) listRevisions(c *gin.Context) {
	dashboardID, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, defaultLimit, maxLimit)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := s.db.Queries().GetDashboardLatestVersion(ctx, dashboardID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			httpapi.AbortError(c, http.StatusNotFound, "not_found", "dashboard not found")
			return
		}
		s.fail(c, "read latest dashboard version", err, dashboardAttr(dashboardID))
		return
	}
	items, next, err := s.List(ctx, httpapi.Caller(c), dashboardID, limit, c.Query("cursor"))
	if err != nil {
		s.fail(c, "list revisions", err, dashboardAttr(dashboardID))
		return
	}
	views, err := s.revisionViews(ctx, dashboardID, items, httpapi.Caller(c))
	if err != nil {
		s.fail(c, "list revision views", err, dashboardAttr(dashboardID))
		return
	}
	body := listJSON{Revisions: views}
	if next != "" {
		body.NextCursor = &next
	}
	c.JSON(http.StatusOK, body)
}

func (s *Service) getRevision(c *gin.Context) {
	dashboardID, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	id, ok := httpapi.UUIDParam(c, "revision_id")
	if !ok {
		return
	}
	rev, err := s.Get(c.Request.Context(), httpapi.Caller(c), dashboardID, id)
	if err != nil {
		s.fail(c, "get revision", err, dashboardAttr(dashboardID), slog.String("agent_request_id", id.String()))
		return
	}
	views, err := s.revisionViews(c.Request.Context(), dashboardID, []Revision{rev}, httpapi.Caller(c))
	if err != nil {
		s.fail(c, "get revision views", err, dashboardAttr(dashboardID), slog.String("agent_request_id", id.String()))
		return
	}
	c.JSON(http.StatusOK, envelopeJSON{Revision: views[0]})
}

func (s *Service) revisionViews(ctx context.Context, dashboardID pgtype.UUID, revs []Revision, caller auth.Principal) ([]revisionJSON, error) {
	ids := make([]pgtype.UUID, len(revs))
	for i, rev := range revs {
		id, err := db.ParseUUID(rev.ID)
		if err != nil {
			return nil, fmt.Errorf("revision id: %w", err)
		}
		ids[i] = id
	}
	states, err := s.buildStates(ctx, ids)
	if err != nil {
		return nil, err
	}
	starts := s.newStartChecks(caller)
	views := make([]revisionJSON, len(revs))
	for i, rev := range revs {
		state := states[ids[i]]
		mayStart, err := starts.may(ctx, rev.State, rev.Source, RunTarget{Intent: IntentApply, DashboardID: dashboardID})
		if err != nil {
			return nil, fmt.Errorf("check who may start a revision again: %w", err)
		}
		mayEdit, err := starts.mayEdit(ctx, rev.State, dashboardID)
		if err != nil {
			return nil, fmt.Errorf("check who may keep a revision's build: %w", err)
		}
		view := s.viewFor(ctx, rev.audience, caller)
		facts := newFacts(rev.State, rev.Source, dashboardID, rev.BuildSavedAt != nil, state, standingOf(rev.RequestedBy, caller, true), mayStart && view == viewFull, mayEdit, false)
		views[i] = newRevisionJSON(rev, state, allowedActions(facts), caller)
		if view != viewFull {
			views[i].redact()
		}
	}
	return views, nil
}

func (s *Service) fail(c *gin.Context, action string, err error, idAttrs ...any) {
	ctx := c.Request.Context()
	if clientgone.Handle(c, s.logger, action, err) {
		return
	}
	reply, known := refusalReplyFor(err)
	if !known {
		reply, known = failureReplyFor(err)
	}
	switch {
	case known && errors.Is(err, ErrForbidden):
		c.AbortWithStatusJSON(reply.Status, forbidden.BodyOf(err))
	case known:
		httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
	default:
		s.logger.ErrorContext(ctx, action, logattrs.Failure("internal", err, append(idAttrs, principalAttrs(c)...)...)...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}

var missingForFail = []error{ErrNotFound, ErrDashboardNotFound, ErrObservationNotFound, ErrDashboardVersionNotFound, ErrChatNotFound, ErrChatSubjectNotFound, ErrRequestNotFound, ErrFindingNotFound, ErrNoQueuedTurn}

func failureReplyFor(err error) (Reply, bool) {
	switch {
	case slices.ContainsFunc(missingForFail, func(target error) bool { return errors.Is(err, target) }):
		return Reply{Status: http.StatusNotFound, Code: "not_found", Message: err.Error()}, true
	case errors.Is(err, folders.ErrProvisioned):
		return Reply{Status: http.StatusConflict, Code: folders.CodeProvisioned, Message: err.Error()}, true
	case errors.Is(err, ErrNoActiveTurn), errors.Is(err, ErrQueuedTurnStarting), errors.Is(err, ErrChatReadOnly), errors.Is(err, ErrChatStateNeedsUser):
		return chatReplyFor(err), true
	case errors.Is(err, ErrForbidden):
		return Reply{Status: http.StatusForbidden, Code: forbidden.Code, Message: forbidden.RoleMessage}, true
	case errors.Is(err, ErrUnknownPanel):
		return Reply{Status: http.StatusUnprocessableEntity, Code: "unknown_panel", Message: err.Error()}, true
	case errors.Is(err, ErrClientIDReused):
		return Reply{Status: http.StatusUnprocessableEntity, Code: "client_id_reused", Message: err.Error()}, true
	case errors.Is(err, ErrTooManyRevisions):
		return Reply{Status: http.StatusTooManyRequests, Code: "too_many_revisions", Message: err.Error()}, true
	case errors.Is(err, ErrFindingApplied):
		return Reply{Status: http.StatusConflict, Code: CodeAlreadyApplied, Message: err.Error()}, true
	case errors.Is(err, folders.ErrRestrictedAnswer):
		return Reply{Status: http.StatusConflict, Code: folders.CodeRestrictedAnswer, Message: err.Error()}, true
	case errors.Is(err, ErrTooManyRequests):
		return Reply{Status: http.StatusTooManyRequests, Code: "too_many_requests", Message: err.Error()}, true
	case errors.Is(err, ErrAgentBusy):
		return Reply{Status: http.StatusTooManyRequests, Code: "agent_busy", Message: err.Error()}, true
	case errors.Is(err, ErrUnavailable):
		return Reply{Status: http.StatusServiceUnavailable, Code: "agent_unavailable", Message: err.Error()}, true
	case errors.Is(err, ErrModelNotAllowed), errors.Is(err, ErrEffortNotAllowed), errors.Is(err, ErrModelUnpriced):
		code, _ := ChoiceCode(err)
		return Reply{Status: http.StatusBadRequest, Code: code, Message: err.Error()}, true
	case errors.Is(err, ErrInvalidCursor), errors.Is(err, ErrAnchoredNeedsMine):
		return Reply{Status: http.StatusBadRequest, Code: "invalid_request", Message: err.Error()}, true
	}
	return Reply{}, false
}

func chatReplyFor(err error) Reply {
	switch {
	case errors.Is(err, ErrNoActiveTurn):
		return Reply{Status: http.StatusConflict, Code: CodeNoActiveTurn, Message: err.Error()}
	case errors.Is(err, ErrQueuedTurnStarting):
		return Reply{Status: http.StatusConflict, Code: CodeQueuedTurnStarting, Message: err.Error()}
	case errors.Is(err, ErrChatStateNeedsUser):
		return Reply{Status: http.StatusForbidden, Code: CodeUserSessionRequired, Message: err.Error()}
	}
	return Reply{Status: http.StatusForbidden, Code: CodeChatReadOnly, Message: err.Error()}
}

func StartReplyFor(err error) Reply {
	var invalid *StartError
	if errors.As(err, &invalid) {
		return Reply{Status: http.StatusBadRequest, Code: "invalid_request", Message: invalid.Error()}
	}
	if reply, refused := refusalReplyFor(err); refused {
		return reply
	}
	if reply, known := failureReplyFor(err); known {
		return reply
	}
	return Reply{Status: http.StatusInternalServerError, Code: "internal", Message: "internal error"}
}

func principalAttrs(c *gin.Context) []any {
	principal := httpapi.Caller(c)
	return []any{slog.String("principal_kind", string(principal.Kind)), slog.String("principal_id", principal.ID)}
}

func dashboardAttr(id pgtype.UUID) any {
	return slog.String("dashboard_id", id.String())
}

func newRevisionJSON(r Revision, state buildState, allowed []Action, caller auth.Principal) revisionJSON {
	out := revisionJSON{
		ID:             r.ID,
		DashboardID:    r.DashboardID,
		Intent:         r.Intent,
		Investigation:  r.Investigation,
		CommentID:      httpapi.OptionalString(r.CommentID),
		PanelID:        httpapi.OptionalString(r.PanelID),
		Prompt:         r.Prompt,
		BaseVersion:    r.BaseVersion,
		Status:         r.State.Status(),
		State:          r.State,
		ResultKind:     r.ResultKind,
		Attempts:       r.Attempts,
		AllowedActions: actionStrings(allowed),
		ResultVersion:  r.ResultVersion,
		Error:          httpapi.OptionalString(r.Error),
		RequestedBy:    authorJSON{Kind: string(r.RequestedBy.Kind), ID: r.RequestedBy.ID, Name: r.RequestedBy.Name, Email: r.RequestedBy.Email},
		Origin:         httpapi.OptionalString(r.Origin),
		OriginClient:   httpapi.OptionalString(r.OriginClient),
		CreatedAt:      httpapi.FormatTime(r.CreatedAt),
		StartedAt:      httpapi.FormatOptionalTime(r.StartedAt),
		FinishedAt:     httpapi.FormatOptionalTime(r.FinishedAt),

		FailureCode:  httpapi.OptionalString(r.FailureCode),
		Build:        state.progressFor(r.RequestedBy, caller),
		BuildSavedAt: httpapi.FormatOptionalTime(r.BuildSavedAt),
		BuildState:   state.derived(),
		ContinuesID:  httpapi.OptionalString(r.ContinuesID),
		ContinuedBy:  state.continuedBy,
		RetriedBy:    state.retriedBy,
		ProposalID:   state.proposalID,
		ContinueNote: httpapi.OptionalString(r.ContinueNote),
	}
	return out
}

func (out *revisionJSON) redact() {
	out.Redacted = true
	out.Prompt, out.ContinueNote, out.Error = "", nil, nil
}
