package revisions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	defaultObservebaseLimit = 20
	maxObservebaseLimit     = 100
	maxQueryRunes           = 200
)

var listableStates = []State{StateQueued, StateRunning, StateCanceling, StateInputRequired, StateSucceeded, StateFailed, StateCanceled}

var (
	errWindowPair      = errors.New("from and to go together")
	errWindowTime      = errors.New("from and to must be relative times like now-1h or epoch milliseconds")
	errWindowOrder     = errors.New("from must be before to")
	errWindowTooLong   = errors.New("the time range is too long")
	errWindowAfterAsOf = errors.New("to must not be after as_of")
)

type ObservebaseOptions struct {
	DashboardURL       func(ctx context.Context, dashboardID, title string) string
	ObservationURL     func(ctx context.Context, observationID string) string
	Finding            func(ctx context.Context, by auth.Principal, requestID pgtype.UUID) (json.RawMessage, bool, error)
	SaveAnswer         AnswerSaver
	ProposeAnswer      AnswerProposer
	LiveText           func(ctx context.Context, runID pgtype.UUID) (string, bool, error)
	ShareTitle         TitleSharer
	ObservationVisible func(ctx context.Context, by auth.Principal, id pgtype.UUID) (bool, error)
}

type ObservebaseHandler struct {
	service *Service
	opts    ObservebaseOptions
	runs    *RunDesk
}

func NewObservebaseHandler(service *Service, opts ObservebaseOptions) *ObservebaseHandler {
	return &ObservebaseHandler{service: service, opts: opts, runs: NewRunDesk(service, opts)}
}

type patchObservebaseRequest struct {
	Title  json.RawMessage `json:"title"`
	Pinned *bool           `json:"pinned"`
}

type agentInfoJSON struct {
	Available bool     `json:"available"`
	Provider  *string  `json:"provider"`
	Model     *string  `json:"model"`
	Models    []string `json:"models"`
	Effort    *string  `json:"effort"`

	DailyMaxCostUSD *float64 `json:"daily_max_cost_usd"`
	TodayCostUSD    *float64 `json:"today_cost_usd"`
}

type agentRequestJSON struct {
	ID             string             `json:"id"`
	Kind           string             `json:"kind"`
	Intent         Intent             `json:"intent"`
	Investigation  bool               `json:"investigation"`
	Trigger        string             `json:"trigger"`
	Title          string             `json:"title"`
	Prompt         string             `json:"prompt"`
	DashboardID    *string            `json:"dashboard_id"`
	BaseVersion    *int               `json:"base_version"`
	PanelID        *string            `json:"panel_id"`
	CommentID      *string            `json:"comment_id"`
	Status         Status             `json:"status"`
	State          State              `json:"state"`
	ResultKind     ResultKind         `json:"result_kind"`
	Attempts       int                `json:"attempts"`
	Attempt        int                `json:"attempt"`
	ResultVersion  *int               `json:"result_version"`
	URL            *string            `json:"url"`
	Error          *string            `json:"error"`
	FailureCode    *string            `json:"failure_code"`
	Model          *string            `json:"model"`
	Effort         *string            `json:"effort"`
	Steps          []Step             `json:"steps"`
	LiveText       *string            `json:"live_text"`
	StepsTruncated bool               `json:"steps_truncated,omitempty"`
	Usage          *Usage             `json:"usage"`
	Build          *buildProgressJSON `json:"build"`
	BuildSavedAt   *string            `json:"build_saved_at"`
	BuildState     BuildState         `json:"build_state"`
	Reply          replyJSON          `json:"reply"`
	RequestedBy    authorJSON         `json:"requested_by"`
	AssignedTo     *assigneeJSON      `json:"assigned_to"`
	Origin         *string            `json:"origin"`
	OriginClient   *string            `json:"origin_client"`
	CreatedAt      string             `json:"created_at"`
	StartedAt      *string            `json:"started_at"`
	FinishedAt     *string            `json:"finished_at"`

	QueuePosition       *int        `json:"queue_position"`
	WaitsUntil          *string     `json:"waits_until"`
	CancelRequestedAt   *string     `json:"cancel_requested_at"`
	ConcludeRequestedAt *string     `json:"conclude_requested_at"`
	DailySpendLimitUSD  *float64    `json:"daily_spend_limit_usd,omitempty"`
	CanceledBy          *authorJSON `json:"canceled_by"`
	CanCancel           bool        `json:"can_cancel"`
	ReadOnly            bool        `json:"read_only"`
	Redacted            bool        `json:"redacted"`
	AllowedActions      []string    `json:"allowed_actions"`
	ContinuesID         *string     `json:"continues_id"`
	ContinueNote        *string     `json:"continue_note"`
	ExtraCalls          int         `json:"extra_calls"`
	ContinuedBy         *string     `json:"continued_by"`
	RetriedBy           *string     `json:"retried_by"`
	ProposalID          *string     `json:"proposal_id"`
	Draft               *draftJSON  `json:"draft"`

	PinnedAt      *string           `json:"pinned_at"`
	ArchivedAt    *string           `json:"archived_at"`
	From          *string           `json:"from"`
	To            *string           `json:"to"`
	AsOf          *string           `json:"as_of"`
	Scope         *scopeJSON        `json:"scope"`
	Context       []contextJSON     `json:"context"`
	RerunOf       *string           `json:"rerun_of"`
	ObservationID *string           `json:"observation_id"`
	SubjectID     *string           `json:"subject_observation_id"`
	ChatID        *string           `json:"chat_id"`
	MessageID     *string           `json:"message_id"`
	ThreadID      *string           `json:"thread_id"`
	SharedChat    *sharedChatJSON   `json:"shared_chat"`
	DeletedAgent  *deletedAgentJSON `json:"deleted_agent"`
	Anchor        *anchor.Anchor    `json:"anchor"`
	BlockID       *string           `json:"block_id"`
	Finding       json.RawMessage   `json:"finding"`
	Results       []json.RawMessage `json:"results,omitempty"`

	Settled          *string `json:"settled"`
	CheckFailures    int     `json:"check_failures"`
	CheckFailuresMax int     `json:"check_failures_max"`

	ObservationRename SharedTitle      `json:"observation_rename,omitempty"`
	Replayed          bool             `json:"replayed,omitempty"`
	ContextDropped    int              `json:"context_dropped,omitempty"`
	Versions          []runVersionJSON `json:"versions,omitempty"`
}

type assigneeJSON struct {
	Kind AssigneeKind `json:"kind"`
	ID   string       `json:"id"`
	Name *string      `json:"name"`
}

type requestSummaryJSON struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	Intent         Intent     `json:"intent"`
	Investigation  bool       `json:"investigation"`
	Trigger        string     `json:"trigger"`
	Title          string     `json:"title"`
	PinnedAt       *string    `json:"pinned_at"`
	Prompt         string     `json:"prompt"`
	Status         Status     `json:"status"`
	State          State      `json:"state"`
	ResultKind     ResultKind `json:"result_kind"`
	DashboardID    *string    `json:"dashboard_id"`
	DashboardTitle *string    `json:"dashboard_title"`
	PanelID        *string    `json:"panel_id"`
	BaseVersion    *int       `json:"base_version"`
	CommentID      *string    `json:"comment_id"`
	ResultVersion  *int       `json:"result_version"`
	URL            *string    `json:"url"`
	Error          *string    `json:"error"`
	Origin         *string    `json:"origin"`
	OriginClient   *string    `json:"origin_client"`
	CreatedAt      string     `json:"created_at"`
	StartedAt      *string    `json:"started_at"`
	FinishedAt     *string    `json:"finished_at"`
	WaitsUntil     *string    `json:"waits_until"`
	RequestedBy    authorJSON `json:"requested_by"`

	FailureCode  *string            `json:"failure_code"`
	Build        *buildProgressJSON `json:"build"`
	BuildSavedAt *string            `json:"build_saved_at"`
	BuildState   BuildState         `json:"build_state"`
	ContinuesID  *string            `json:"continues_id"`
	ContinuedBy  *string            `json:"continued_by"`
	RetriedBy    *string            `json:"retried_by"`
	ProposalID   *string            `json:"proposal_id"`
	Draft        *draftJSON         `json:"draft"`
	ContinueNote *string            `json:"continue_note"`

	ProposalState         *string `json:"proposal_state"`
	ProposalMergedVersion *int    `json:"proposal_merged_version"`
	ProposalWithdrawn     bool    `json:"proposal_withdrawn"`

	ObservationID    *string  `json:"observation_id"`
	ObservationTitle *string  `json:"observation_title"`
	ChatID           *string  `json:"chat_id"`
	AllowedActions   []string `json:"allowed_actions"`

	Anchor  *anchor.Anchor `json:"anchor"`
	BlockID *string        `json:"block_id"`
}

type requestCountJSON struct {
	Total int64  `json:"total"`
	Users *int64 `json:"users"`
}

type requestListJSON struct {
	Requests   []requestSummaryJSON `json:"requests"`
	NextCursor *string              `json:"next_cursor"`
	Summary    *requestCountJSON    `json:"summary"`
}

type agentRequestEnvelopeJSON struct {
	Request agentRequestJSON `json:"request"`
}

func (h *ObservebaseHandler) Register(api auth.Routes) {
	api.GET("/agent", auth.RoleViewer, auth.Read, h.getAgent)
	api.GET("/models", auth.RoleViewer, auth.Read, h.getModels)
	api.POST("/runs", auth.RoleViewer, auth.Write, h.createObservebase)
	api.GET("/runs", auth.RoleViewer, auth.Read, h.listObservebase)
	api.GET("/runs/:id", auth.RoleViewer, auth.Read, h.getObservebase)
	api.PATCH("/runs/:id", auth.RoleViewer, auth.Write, h.patchObservebase)
	api.POST("/runs/:id/archive", auth.RoleViewer, auth.Write, h.archiveObservebase)
	api.POST("/runs/:id/unarchive", auth.RoleViewer, auth.Write, h.unarchiveObservebase)
	api.GET("/runs/:id/build", auth.RoleViewer, auth.Read, h.getBuild)
	api.POST("/runs/:id/build/save", auth.RoleViewer, auth.Write, h.saveBuild)
	api.DELETE("/runs/:id/build", auth.RoleViewer, auth.Write, h.discardDraft)
	api.POST("/runs/:id/observation", auth.RoleViewer, auth.Write, h.saveAnswer)
	api.POST("/runs/:id/proposal", auth.RoleViewer, auth.Write, h.proposeAnswer)
	api.POST("/runs/:id/cancel", auth.RoleViewer, auth.Write, h.cancelObservebase)
	api.POST("/runs/:id/conclude", auth.RoleViewer, auth.Write, h.concludeObservebase)
	api.POST("/runs/:id/continue", auth.RoleViewer, auth.Write, h.continueObservebase)
	api.POST("/runs/:id/resume", auth.RoleViewer, auth.Write, h.resumeObservebase)
	api.POST("/runs/:id/retry", auth.RoleViewer, auth.Write, h.retryObservebase)
	api.POST("/runs/:id/rerun", auth.RoleViewer, auth.Write, h.rerunObservebase)
	api.GET("/chats", auth.RoleViewer, auth.Read, h.listChats)
	api.POST("/chats", auth.RoleViewer, auth.Write, h.openChat)
	api.GET("/chats/:id", auth.RoleViewer, auth.Read, h.getChat)
	api.PUT("/chats/:id/state", auth.RoleViewer, auth.Write, h.setChatState)
	api.PUT("/chats/:id/scope", auth.RoleViewer, auth.Write, h.setChatScope)
	api.PUT("/chats/:id/queued-turn", auth.RoleViewer, auth.Write, h.queueChatTurn)
	api.DELETE("/chats/:id/queued-turn", auth.RoleViewer, auth.Write, h.removeQueuedChatTurn)
	api.POST("/chats/:id/archive", auth.RoleViewer, auth.Write, h.archiveChat)
}

func (h *ObservebaseHandler) getAgent(c *gin.Context) {
	info := agentInfoJSON{Available: h.service.BuiltIn(c.Request.Context()), Models: []string{}}
	if info.Available {
		models, err := h.service.CatalogueFor(c.Request.Context())
		if err != nil {
			h.service.fail(c, "read the model catalogue", err)
			return
		}
		info.Models = models.Models()
		if chosen, ok := models.Default(); ok {
			provider := chosen.ProviderName()
			info.Provider, info.Model, info.Effort = &provider, &chosen.Model, chosen.DefaultEffort
		}
	}
	if caller := httpapi.Caller(c); caller.Role.AtLeast(auth.RoleAdmin) {
		spent, err := h.service.SpentToday(c.Request.Context())
		if err != nil {
			h.service.fail(c, "read today's agent spend", err)
			return
		}
		info.TodayCostUSD = &spent
		limit, ok, err := h.service.DailySpendLimit(c.Request.Context())
		if err != nil {
			h.service.fail(c, "read the daily agent spend limit", err)
			return
		}
		if ok {
			info.DailyMaxCostUSD = &limit
		}
	}
	c.JSON(http.StatusOK, info)
}

func (h *ObservebaseHandler) getModels(c *gin.Context) {
	models, err := h.service.CatalogueFor(c.Request.Context())
	if err != nil {
		h.service.fail(c, "read the model catalogue", err)
		return
	}
	c.JSON(http.StatusOK, models.View())
}

func (h *ObservebaseHandler) createObservebase(c *gin.Context) {
	var body struct {
		StartRequest
		Agent *AgentPick `json:"agent"`
	}
	if !httpapi.DecodeBody(c, &body, maxRequestBytes) {
		return
	}
	req := body.StartRequest
	ctx := c.Request.Context()
	var chosen *ChosenAgent
	if body.Agent != nil {
		var agent ChosenAgent
		var err error
		if ctx, agent, err = h.service.chooseResponder(ctx, httpapi.Caller(c), *body.Agent); err != nil {
			if reply, refused := refusalReplyFor(err); refused {
				httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
				return
			}
			h.service.fail(c, "choose the agent of an agent request", err, principalAttrs(c)...)
			return
		}
		chosen, req.Assignee = &agent, agent.Assignee
	}
	started, err := h.service.Start(ctx, httpapi.Caller(c), req)
	var invalid *StartError
	if errors.As(err, &invalid) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", invalid)
		return
	}
	if err != nil {
		h.service.fail(c, "enqueue agent request", err, principalAttrs(c)...)
		return
	}
	view, err := h.runs.renderStarted(c.Request.Context(), started, httpapi.Caller(c))
	if err != nil {
		h.service.fail(c, "render agent request", err, slog.String("agent_request_id", started.ID.String()))
		return
	}
	status := http.StatusAccepted
	if started.Replayed {
		status = http.StatusOK
	}
	c.Header("Location", "/api/v1/runs/"+started.ID.String())
	c.JSON(status, newStartedJSON(view, started, chosen))
}

func investigateWindow(from, to *string, now time.Time, asOf bool) (*time.Time, *time.Time, error) {
	if from == nil && to == nil {
		return nil, nil, nil
	}
	if from == nil || to == nil {
		return nil, nil, errWindowPair
	}
	start, err := spec.ResolveTime(*from, now, false, spec.TimeOptions{})
	if err != nil {
		return nil, nil, errWindowTime
	}
	end, err := spec.ResolveTime(*to, now, true, spec.TimeOptions{})
	if err != nil {
		return nil, nil, errWindowTime
	}
	switch {
	case !start.Before(end):
		return nil, nil, errWindowOrder
	case end.Sub(start) > queryproxy.MaxRange:
		return nil, nil, errWindowTooLong
	case asOf && end.After(now):
		return nil, nil, errWindowAfterAsOf
	}
	start, end = start.UTC(), end.UTC()
	return &start, &end, nil
}

func (h *ObservebaseHandler) listObservebase(c *gin.Context) {
	limit, ok := httpapi.LimitParam(c, defaultObservebaseLimit, maxObservebaseLimit)
	if !ok {
		return
	}
	filter, ok := listFilter(c)
	if !ok {
		return
	}
	body, err := h.runs.listBody(c.Request.Context(), httpapi.Caller(c), filter, limit, c.Query("cursor"))
	if err != nil {
		h.service.fail(c, "list agent requests", err, principalAttrs(c)...)
		return
	}
	c.JSON(http.StatusOK, body)
}

func scopeAndStates(c *gin.Context, filter *ListFilter) bool {
	if raw, present := c.GetQuery("scope"); present {
		switch ListScope(raw) {
		case ScopeMine, ScopeAll:
			filter.Scope = ListScope(raw)
		default:
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "scope must be mine or all")
			return false
		}
	}
	for _, raw := range c.QueryArray("state") {
		state := State(raw)
		if !slices.Contains(listableStates, state) {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "state must be queued, running, canceling, input_required, succeeded, failed or canceled")
			return false
		}
		filter.States = append(filter.States, state)
	}
	return true
}

func boolQuery(c *gin.Context, name string, into *bool) bool {
	raw, present := c.GetQuery(name)
	if !present {
		return true
	}
	if raw != "true" && raw != "false" {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", name+" must be true or false")
		return false
	}
	*into = raw == "true"
	return true
}

func listFilter(c *gin.Context) (ListFilter, bool) {
	filter := ListFilter{Scope: ScopeMine}
	if !scopeAndStates(c, &filter) {
		return filter, false
	}
	if raw, present := c.GetQuery("q"); present {
		q, err := CheckQuery(raw)
		if err != nil {
			httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
			return filter, false
		}
		filter.Query = q
	}
	if raw, present := c.GetQuery("pinned"); present {
		switch raw {
		case "true", "false":
			pinned := raw == "true"
			filter.Pinned = &pinned
		default:
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "pinned must be true or false")
			return filter, false
		}
	}
	if raw, present := c.GetQuery("dashboard_id"); present {
		id, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "dashboard_id must be a UUID")
			return filter, false
		}
		filter.DashboardID = id
	}
	if raw, present := c.GetQuery("observation_id"); present {
		id, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "observation_id must be a UUID")
			return filter, false
		}
		filter.ObservationID = id
	}
	if !boolQuery(c, "anchored", &filter.Anchored) || !boolQuery(c, "archived", &filter.Archived) {
		return filter, false
	}
	if raw, present := c.GetQuery("chat_id"); present {
		id, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "chat_id must be a UUID")
			return filter, false
		}
		filter.ChatID = id
	}
	return filter, true
}

func requestTitle(title pgtype.Text, prompt string) string {
	if title.Valid {
		return title.String
	}
	return DefaultTitle(prompt)
}

func optionalUUID(id pgtype.UUID) *string {
	if !id.Valid {
		return nil
	}
	s := id.String()
	return &s
}

func optionalInt(n pgtype.Int4) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int32)
	return &v
}

func optionalText(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func (h *ObservebaseHandler) getObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	row, readOnly, err := h.service.ReadObservebase(ctx, id, caller)
	if err != nil {
		h.service.fail(c, "get agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	view, err := h.runs.renderRead(ctx, row, caller, readOnly)
	if err == nil && (readOnly || isRequester(row, caller)) {
		view.Versions, err = h.service.runVersions(ctx, row)
	}
	if err != nil {
		h.service.fail(c, "render agent request", err, slog.String("agent_request_id", row.ID.String()))
		return
	}
	c.JSON(http.StatusOK, agentRequestEnvelopeJSON{Request: view})
}

type rerunRequest struct {
	From     *string         `json:"from"`
	To       *string         `json:"to"`
	TimeZone *string         `json:"time_zone"`
	AsOf     json.RawMessage `json:"as_of"`
	Model    *string         `json:"model"`
	Effort   *string         `json:"effort"`
}

func (h *ObservebaseHandler) rerunObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req rerunRequest
	if !httpapi.DecodeBody(c, &req, maxRequestBytes) {
		return
	}
	p := RerunParams{From: req.From, To: req.To, TimeZone: req.TimeZone, ClearAsOf: bytes.Equal(req.AsOf, []byte("null")), Model: req.Model, Effort: req.Effort}
	if len(req.AsOf) > 0 && !p.ClearAsOf {
		var at string
		if json.Unmarshal(req.AsOf, &at) != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "as_of must be a string or null")
			return
		}
		p.AsOf = &at
	}
	row, err := h.service.Rerun(c.Request.Context(), id, httpapi.Caller(c), p)
	var refused *StartError
	if errors.As(err, &refused) {
		httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
		return
	}
	if err != nil {
		h.failBuild(c, "rerun agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.Header("Location", "/api/v1/runs/"+row.ID.String())
	h.replyRequest(c, http.StatusAccepted, row, false)
}

func (h *ObservebaseHandler) patchObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req patchObservebaseRequest
	if !httpapi.DecodeBody(c, &req, maxRequestBytes) {
		return
	}
	if req.Title == nil && req.Pinned == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "send title or pinned")
		return
	}
	var title *string
	clearTitle := bytes.Equal(req.Title, []byte("null"))
	if req.Title != nil && !clearTitle {
		var raw string
		if json.Unmarshal(req.Title, &raw) != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "title must be a string or null")
			return
		}
		cleaned, err := CheckTitle(raw)
		if err != nil {
			httpapi.AbortText(c, http.StatusBadRequest, "invalid_request", err)
			return
		}
		title = &cleaned
	}
	ctx, caller := c.Request.Context(), httpapi.Caller(c)
	out, err := h.runs.update(ctx, id, caller, title, clearTitle, req.Pinned)
	if err != nil {
		h.failBuild(c, "update agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.JSON(http.StatusOK, agentRequestEnvelopeJSON{Request: out})
}

func (h *ObservebaseHandler) archiveObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.service.Archive(c.Request.Context(), id, httpapi.Caller(c)); err != nil {
		h.failBuild(c, "archive agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *ObservebaseHandler) unarchiveObservebase(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.service.Unarchive(c.Request.Context(), id, httpapi.Caller(c)); err != nil {
		h.failBuild(c, "unarchive agent request", err, slog.String("agent_request_id", id.String()))
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) decodeUsage(ctx context.Context, requestID string, raw []byte) *Usage {
	if len(raw) == 0 {
		return nil
	}
	var usage Usage
	if err := json.Unmarshal(raw, &usage); err != nil {
		s.logger.ErrorContext(ctx, "decode agent request usage", logattrs.Failure("agent_request_usage_decode_failed", err, slog.String("agent_request_id", requestID))...)
		return nil
	}
	return &usage
}
