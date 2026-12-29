package studio

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	defaultLimit = 20
	maxBodyBytes = 256 << 10
)

type ownerJSON struct {
	Kind auth.PrincipalKind `json:"kind"`
	ID   string             `json:"id"`
	Name string             `json:"name"`
}

type userJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type tellJSON struct {
	Users []userJSON `json:"users"`
	Teams []userJSON `json:"teams"`
}

type runJSON struct {
	ID          string          `json:"id"`
	State       revisions.State `json:"state"`
	CreatedAt   string          `json:"created_at"`
	FinishedAt  *string         `json:"finished_at"`
	FailureCode *string         `json:"failure_code"`
}

type AgentJSON struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Owner          ownerJSON `json:"owner"`
	State          State     `json:"state"`
	StateReason    *string   `json:"state_reason"`
	StateChangedAt string    `json:"state_changed_at"`
	AllowedActions []Action  `json:"allowed_actions"`
	MayAsk         *bool     `json:"may_ask"`
	CreatedAt      string    `json:"created_at"`
	UpdatedAt      string    `json:"updated_at"`
	Protocol       string    `json:"protocol"`
	DeletedAt      *string   `json:"deleted_at,omitempty"`
	*AgentDetailJSON
}

type AgentDetailJSON struct {
	Instructions   string     `json:"instructions"`
	DatasourceUIDs []string   `json:"datasource_uids"`
	FolderIDs      []string   `json:"folder_ids"`
	Tools          []string   `json:"tools"`
	Tell           tellJSON   `json:"tell"`
	Model          *string    `json:"model"`
	Effort         *string    `json:"effort"`
	Activation     string     `json:"activation"`
	CostCapUSD     float64    `json:"cost_cap_usd"`
	MonthlyCapUSD  float64    `json:"monthly_cap_usd"`
	SpentUSD       float64    `json:"spent_this_month_usd"`
	ObservationID  *string    `json:"observation_id"`
	ChatID         *string    `json:"chat_id"`
	Version        int        `json:"version"`
	Runs           *[]runJSON `json:"runs"`
	A2A            *a2aJSON   `json:"a2a"`
}

type a2aJSON struct {
	CardURL       string     `json:"card_url"`
	Binding       string     `json:"binding"`
	EndpointURL   string     `json:"endpoint_url"`
	Skills        []A2ASkill `json:"skills"`
	AuthKind      *string    `json:"auth_kind"`
	SecretSet     bool       `json:"secret_set"`
	Role          string     `json:"role"`
	WriteMode     string     `json:"write_mode"`
	AllowPrivate  bool       `json:"allow_private"`
	CardFetchedAt string     `json:"card_fetched_at"`
}

func a2aJSONOf(a *A2A) *a2aJSON {
	if a == nil {
		return nil
	}
	return &a2aJSON{
		CardURL: a.CardURL, Binding: a.Binding, EndpointURL: a.EndpointURL, Skills: nonNil(a.Skills),
		AuthKind: httpapi.OptionalString(a.AuthKind), SecretSet: a.SecretSet, Role: a.Role, WriteMode: a.WriteMode,
		AllowPrivate: a.AllowPrivate, CardFetchedAt: httpapi.FormatTime(a.CardFetchedAt),
	}
}

type listJSON struct {
	CustomAgents []AgentJSON `json:"custom_agents"`
	httpapi.Page
}

type startedJSON struct {
	RunID    string          `json:"run_id"`
	State    revisions.State `json:"state"`
	ChatID   string          `json:"chat_id"`
	ThreadID string          `json:"thread_id"`
}

type toolJSON struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type toolsJSON struct {
	Tools []toolJSON `json:"tools"`
}

func usersJSON(in []User) []userJSON {
	out := make([]userJSON, len(in))
	for i, p := range in {
		out[i] = userJSON(p)
	}
	return out
}

func JSONOf(a Agent) AgentJSON {
	out := AgentJSON{
		ID:             a.ID,
		Name:           a.Name,
		Owner:          ownerJSON{Kind: a.Owner.Kind, ID: a.Owner.ID, Name: a.Owner.Name},
		State:          a.State,
		StateReason:    httpapi.OptionalString(a.StateReason),
		StateChangedAt: httpapi.FormatTime(a.StateChangedAt),
		AllowedActions: nonNil(a.AllowedActions),
		MayAsk:         a.MayAsk,
		CreatedAt:      httpapi.FormatTime(a.CreatedAt),
		UpdatedAt:      httpapi.FormatTime(a.UpdatedAt),
		Protocol:       a.Protocol,
	}
	if a.DeletedAt != nil {
		deleted := httpapi.FormatTime(*a.DeletedAt)
		out.DeletedAt = &deleted
	}
	if !a.Summary {
		out.AgentDetailJSON = detailJSONOf(a)
	}
	return out
}

func detailJSONOf(a Agent) *AgentDetailJSON {
	out := &AgentDetailJSON{
		Instructions:   a.Instructions,
		DatasourceUIDs: nonNil(a.DatasourceUIDs),
		FolderIDs:      nonNil(a.FolderIDs),
		Tools:          nonNil(a.Tools),
		Tell:           tellJSON{Users: usersJSON(a.Tell.Users), Teams: usersJSON(a.Tell.Teams)},
		Model:          a.Model,
		Effort:         a.Effort,
		Activation:     a.Activation,
		CostCapUSD:     a.CostCapUSD,
		MonthlyCapUSD:  a.MonthlyCapUSD,
		SpentUSD:       a.SpentUSD,
		ObservationID:  httpapi.OptionalString(a.ObservationID),
		ChatID:         httpapi.OptionalString(a.ChatID),
		Version:        a.Version,
		A2A:            a2aJSONOf(a.A2A),
	}
	if a.Runs != nil {
		runs := make([]runJSON, len(a.Runs))
		for i, r := range a.Runs {
			runs[i] = runJSON{ID: r.ID, State: r.State, CreatedAt: httpapi.FormatTime(r.CreatedAt), FinishedAt: httpapi.FormatOptionalTime(r.FinishedAt), FailureCode: httpapi.OptionalString(r.FailureCode)}
		}
		out.Runs = &runs
	}
	return out
}

func nonNil[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

type createRequest struct {
	Name           string           `json:"name"`
	Instructions   string           `json:"instructions"`
	DatasourceUIDs []string         `json:"datasource_uids"`
	FolderIDs      []string         `json:"folder_ids"`
	Tools          []string         `json:"tools"`
	TellUserIDs    []string         `json:"tell_user_ids"`
	TellTeamIDs    []string         `json:"tell_team_ids"`
	Model          *string          `json:"model"`
	Effort         *string          `json:"effort"`
	CostCapUSD     *float64         `json:"cost_cap_usd"`
	MonthlyCapUSD  *float64         `json:"monthly_cap_usd"`
	Triggers       []TriggerRequest `json:"triggers"`
	BuildNew       bool             `json:"build_new"`
	Protocol       string           `json:"protocol"`
	DraftRunID     string           `json:"draft_run_id"`
	a2aFields

	ObservationFolderID *string `json:"observation_folder_id"`
}

func (h *Handler) fromDraft(c *gin.Context, req createRequest) (createRequest, bool) {
	if req.DraftRunID == "" {
		return req, true
	}
	if !reflect.DeepEqual(req, createRequest{DraftRunID: req.DraftRunID, ObservationFolderID: req.ObservationFolderID}) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "draft_run_id is sent with nothing but observation_folder_id, the agent is created from the stored draft")
		return req, false
	}
	runID, err := db.ParseUUID(req.DraftRunID)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "draft_run_id must be a UUID")
		return req, false
	}
	stored, err := h.service.ReadDraft(c.Request.Context(), httpapi.Caller(c), runID)
	if err != nil {
		h.failDraft(c, "read a draft to create an agent", err)
		return req, false
	}
	if stored.AgentID != "" {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "this draft changes a custom agent, apply it with apply-draft")
		return req, false
	}
	var body struct {
		Agent createRequest `json:"agent"`
	}
	if err := json.Unmarshal(stored.Body, &body); err != nil {
		h.fail(c, "decode a stored draft", err)
		return req, false
	}
	body.Agent.ObservationFolderID = req.ObservationFolderID
	return body.Agent, true
}

func (h *Handler) failDraft(c *gin.Context, action string, err error) {
	if errors.Is(err, ErrDraftNotFound) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrDraftNotFound.Error())
		return
	}
	h.fail(c, action, err)
}

type a2aFields struct {
	CardURL      *string `json:"card_url"`
	AuthKind     *string `json:"auth_kind"`
	Secret       *string `json:"secret"`
	ClientID     *string `json:"client_id"`
	Role         *string `json:"role"`
	WriteMode    *string `json:"write_mode"`
	AllowPrivate *bool   `json:"allow_private"`
}

func (f a2aFields) given() bool {
	return f.CardURL != nil || f.AuthKind != nil || f.Secret != nil || f.ClientID != nil || f.Role != nil || f.WriteMode != nil || f.AllowPrivate != nil
}

func deref[T any](v *T) T {
	var zero T
	if v == nil {
		return zero
	}
	return *v
}

func (r createRequest) a2aInput(c *gin.Context) (*A2AInput, bool) {
	switch r.Protocol {
	case ProtocolA2A:
		if r.CardURL == nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "protocol a2a needs a card_url")
			return nil, false
		}
		f := r.a2aFields
		return &A2AInput{
			CardURL: *f.CardURL, AuthKind: deref(f.AuthKind), Secret: f.Secret, ClientID: f.ClientID,
			Role: deref(f.Role), WriteMode: deref(f.WriteMode), AllowPrivate: deref(f.AllowPrivate),
		}, true
	case "", ProtocolMCP:
		if r.given() {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "card_url, auth_kind, secret, client_id, role, write_mode and allow_private need protocol a2a")
			return nil, false
		}
		return nil, true
	}
	httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "protocol must be mcp or a2a")
	return nil, false
}

type updateRequest struct {
	Name           *string   `json:"name"`
	Instructions   *string   `json:"instructions"`
	DatasourceUIDs *[]string `json:"datasource_uids"`
	FolderIDs      *[]string `json:"folder_ids"`
	Tools          *[]string `json:"tools"`
	TellUserIDs    *[]string `json:"tell_user_ids"`
	TellTeamIDs    *[]string `json:"tell_team_ids"`
	Model          *string   `json:"model"`
	Effort         *string   `json:"effort"`
	CostCapUSD     *float64  `json:"cost_cap_usd"`
	MonthlyCapUSD  *float64  `json:"monthly_cap_usd"`
	RefreshCard    bool      `json:"refresh_card"`
	a2aFields
}

func (r updateRequest) a2aPatch() *A2APatch {
	if !r.given() && !r.RefreshCard {
		return nil
	}
	f := r.a2aFields
	return &A2APatch{
		CardURL: f.CardURL, AuthKind: f.AuthKind, Secret: f.Secret, ClientID: f.ClientID,
		Role: f.Role, WriteMode: f.WriteMode, AllowPrivate: f.AllowPrivate, RefreshCard: r.RefreshCard,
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
	api.GET("/custom-agents", auth.RoleViewer, auth.Read, h.list)
	api.POST("/custom-agents", auth.RoleEditor, auth.BrowserOnly, h.create)
	api.POST("/custom-agents/pause-all", auth.RoleAdmin, auth.Write, h.pauseAll)
	api.POST("/custom-agents/resume-all", auth.RoleAdmin, auth.BrowserOnly, h.resumeAll)
	api.POST("/custom-agents/a2a-card", auth.RoleAdmin, auth.BrowserOnly, h.previewA2ACard)
	api.GET("/custom-agent-tools", auth.RoleViewer, auth.Read, h.catalogue)
	api.GET("/custom-agents/:id", auth.RoleViewer, auth.Read, h.get)
	api.PATCH("/custom-agents/:id", auth.RoleViewer, auth.BrowserOnly, h.update)
	api.DELETE("/custom-agents/:id", auth.RoleViewer, auth.BrowserOnly, h.remove)
	api.POST("/custom-agents/:id/pause", auth.RoleViewer, auth.Write, h.pause)
	api.POST("/custom-agents/:id/resume", auth.RoleViewer, auth.BrowserOnly, h.resume)
	api.POST("/custom-agents/:id/run", auth.RoleViewer, auth.Write, h.run)
	api.GET("/custom-agents/:id/versions", auth.RoleViewer, auth.Read, h.versions)
	api.GET("/custom-agents/:id/versions/:version", auth.RoleViewer, auth.Read, h.version)
	api.POST("/custom-agents/:id/versions/:version/revert", auth.RoleViewer, auth.BrowserOnly, h.revert)
	h.registerTriggers(api)
}

func uuids(c *gin.Context, field string, raw []string) ([]pgtype.UUID, bool) {
	out := make([]pgtype.UUID, len(raw))
	for i, s := range raw {
		id, err := db.ParseUUID(s)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", field+" must hold UUIDs")
			return nil, false
		}
		out[i] = id
	}
	return out, true
}

func optionalUUIDs(c *gin.Context, field string, raw *[]string) (*[]pgtype.UUID, bool) {
	if raw == nil {
		return nil, true
	}
	ids, ok := uuids(c, field, *raw)
	return &ids, ok
}

func (h *Handler) list(c *gin.Context) {
	page, ok := httpapi.PageParams(c, defaultLimit)
	if !ok {
		return
	}
	filter := ListFilter{State: State(c.Query("state"))}
	listing, err := h.service.List(c.Request.Context(), httpapi.Caller(c), filter, page)
	if err != nil {
		h.fail(c, "list custom agents", err)
		return
	}
	body := listJSON{CustomAgents: make([]AgentJSON, len(listing.Agents)), Page: httpapi.NewPage(listing.NextCursor, listing.Total)}
	for i, a := range listing.Agents {
		body.CustomAgents[i] = JSONOf(a)
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) catalogue(c *gin.Context) {
	var agent *pgtype.UUID
	if raw := c.Query("agent_id"); raw != "" {
		id, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "agent_id must be a UUID")
			return
		}
		agent = &id
	}
	found, err := h.service.Catalogue(c.Request.Context(), httpapi.Caller(c), agent)
	if err != nil {
		h.fail(c, "list tools for a custom agent", err)
		return
	}
	body := toolsJSON{Tools: make([]toolJSON, len(found))}
	for i, t := range found {
		body.Tools[i] = toolJSON(t)
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) create(c *gin.Context) {
	var sent createRequest
	if !httpapi.DecodeBody(c, &sent, maxBodyBytes) {
		return
	}
	req, ok := h.fromDraft(c, sent)
	if !ok {
		return
	}
	folderIDs, ok := uuids(c, "folder_ids", req.FolderIDs)
	if !ok {
		return
	}
	tellUsers, ok := uuids(c, "tell_user_ids", req.TellUserIDs)
	if !ok {
		return
	}
	tellTeams, ok := uuids(c, "tell_team_ids", req.TellTeamIDs)
	if !ok {
		return
	}
	var observationFolder pgtype.UUID
	if req.ObservationFolderID != nil {
		var err error
		if observationFolder, err = db.ParseUUID(*req.ObservationFolderID); err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "observation_folder_id must be a UUID")
			return
		}
	}
	a2aIn, ok := req.a2aInput(c)
	if !ok {
		return
	}
	triggers := make([]TriggerInput, len(req.Triggers))
	for i, t := range req.Triggers {
		triggers[i] = t.Input()
	}
	saved, err := h.service.Create(c.Request.Context(), httpapi.Caller(c), Input{
		Name: req.Name, Instructions: req.Instructions, DatasourceUIDs: req.DatasourceUIDs, FolderIDs: folderIDs,
		Tools: req.Tools, TellUserIDs: tellUsers, TellTeamIDs: tellTeams, Model: req.Model, Effort: req.Effort, CostCapUSD: req.CostCapUSD, MonthlyCapUSD: req.MonthlyCapUSD,
		Triggers: triggers, BuildNew: req.BuildNew, A2A: a2aIn, ObservationFolderID: observationFolder,
	})
	if err != nil {
		h.fail(c, "create custom agent", err)
		return
	}
	c.Header("Location", "/api/v1/custom-agents/"+saved.ID)
	c.JSON(http.StatusCreated, JSONOf(saved))
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	saved, err := h.service.Get(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "read custom agent", err)
		return
	}
	c.JSON(http.StatusOK, JSONOf(saved))
}

func (h *Handler) update(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	folderIDs, ok := optionalUUIDs(c, "folder_ids", req.FolderIDs)
	if !ok {
		return
	}
	tellUsers, ok := optionalUUIDs(c, "tell_user_ids", req.TellUserIDs)
	if !ok {
		return
	}
	tellTeams, ok := optionalUUIDs(c, "tell_team_ids", req.TellTeamIDs)
	if !ok {
		return
	}
	saved, err := h.service.Update(c.Request.Context(), httpapi.Caller(c), id, Patch{
		Name: req.Name, Instructions: req.Instructions, DatasourceUIDs: req.DatasourceUIDs, FolderIDs: folderIDs,
		Tools: req.Tools, TellUserIDs: tellUsers, TellTeamIDs: tellTeams, Model: req.Model, Effort: req.Effort, CostCapUSD: req.CostCapUSD, MonthlyCapUSD: req.MonthlyCapUSD,
		A2A: req.a2aPatch(),
	})
	if err != nil {
		h.fail(c, "update custom agent", err)
		return
	}
	c.JSON(http.StatusOK, JSONOf(saved))
}

type movedJSON struct {
	Changed int `json:"changed"`
}

func (h *Handler) pauseAll(c *gin.Context) {
	h.moveAll(c, "pause all custom agents", h.service.PauseAll)
}

func (h *Handler) resumeAll(c *gin.Context) {
	h.moveAll(c, "resume all custom agents", h.service.ResumeAll)
}

func (h *Handler) moveAll(c *gin.Context, action string, do func(context.Context, auth.Principal) (int, error)) {
	changed, err := do(c.Request.Context(), httpapi.Caller(c))
	if err != nil {
		h.fail(c, action, err)
		return
	}
	c.JSON(http.StatusOK, movedJSON{Changed: changed})
}

func (h *Handler) pause(c *gin.Context) { h.move(c, "pause custom agent", h.service.Pause) }

func (h *Handler) resume(c *gin.Context) { h.move(c, "resume custom agent", h.service.Resume) }

func (h *Handler) move(c *gin.Context, action string, do func(context.Context, auth.Principal, pgtype.UUID) (Agent, error)) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	saved, err := do(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, action, err)
		return
	}
	c.JSON(http.StatusOK, JSONOf(saved))
}

func (h *Handler) remove(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.service.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		h.fail(c, "delete custom agent", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) run(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	started, err := h.service.RunNow(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "run custom agent", err)
		return
	}
	c.Header("Location", "/api/v1/runs/"+started.RunID)
	c.JSON(http.StatusAccepted, startedJSON(started))
}

var conflictCodes = []string{CodeStopped, CodeBudgetSpent, ReasonBuiltinAgentOff, ReasonOwnerBelowEditor, CodeVersionConflict}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	var invalid *InvalidInputError
	var refusal *lifecycle.Refusal
	switch {
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
	case errors.Is(err, ErrTriggerNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrTriggerNotFound.Error())
	case errors.Is(err, ErrVersionNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrVersionNotFound.Error())
	case errors.Is(err, ErrVersionIsCurrent):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", ErrVersionIsCurrent.Error())
	case errors.Is(err, ErrInvalidCursor):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor or state is not valid")
	case errors.Is(err, ErrNothingChanged):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", ErrNothingChanged.Error())
	case errors.As(err, &refusal):
		lifecycle.AbortRefusal(c, refusal)
	case errors.Is(err, folders.ErrForbidden), errors.Is(err, revisions.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
	case errors.As(err, &invalid) && slices.Contains(conflictCodes, invalid.Code):
		httpapi.AbortText(c, http.StatusConflict, invalid.Code, invalid)
	case errors.As(err, &invalid):
		httpapi.AbortText(c, http.StatusUnprocessableEntity, invalid.Code, invalid)
	default:
		reply := revisions.StartReplyFor(err)
		if reply.Status != http.StatusInternalServerError {
			httpapi.AbortError(c, reply.Status, reply.Code, reply.Message)
			return
		}
		principal := httpapi.Caller(c)
		attrs := []any{slog.String("principal_kind", string(principal.Kind)), slog.String("principal_id", principal.ID)}
		if id, parseErr := db.ParseUUID(c.Param("id")); parseErr == nil {
			attrs = append(attrs, slog.String("custom_agent_id", id.String()))
		}
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, attrs...)...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}

type a2aCardJSON struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Binding     string     `json:"binding"`
	EndpointURL string     `json:"endpoint_url"`
	Streaming   bool       `json:"streaming"`
	Skills      []A2ASkill `json:"skills"`
}

type previewA2ACardRequest struct {
	CardURL      string `json:"card_url"`
	AllowPrivate bool   `json:"allow_private"`
}

func (h *Handler) previewA2ACard(c *gin.Context) {
	var req previewA2ACardRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.CardURL == "" {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "card_url is required")
		return
	}
	card, err := h.service.PreviewA2ACard(c.Request.Context(), httpapi.Caller(c), req.CardURL, req.AllowPrivate)
	if err != nil {
		h.fail(c, "preview an A2A agent card", err)
		return
	}
	c.JSON(http.StatusOK, a2aCardJSON{
		Name: card.Name, Description: card.Description, Binding: card.Binding, EndpointURL: card.EndpointURL,
		Streaming: card.Streaming, Skills: nonNil(card.Skills),
	})
}
