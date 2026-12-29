package studio

import (
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/signals"
)

type eventFilterJSON struct {
	Types         []string `json:"types"`
	DashboardID   *string  `json:"dashboard_id"`
	FolderID      *string  `json:"folder_id"`
	ObservationID *string  `json:"observation_id"`
	AlertRuleID   *string  `json:"alert_rule_id"`
}

type ruleJSON struct {
	DatasourceUID   string  `json:"datasource_uid"`
	Signal          string  `json:"signal"`
	Service         string  `json:"service"`
	Comparison      string  `json:"comparison"`
	Threshold       float64 `json:"threshold"`
	HoldSeconds     int     `json:"hold_seconds"`
	IntervalSeconds int     `json:"interval_seconds"`
}

type scheduleJSON struct {
	Cron            string `json:"cron,omitempty"`
	TimeZone        string `json:"time_zone,omitempty"`
	IntervalSeconds int    `json:"interval_seconds,omitempty"`
}

type ruleStatusJSON struct {
	State     string   `json:"state"`
	Since     *string  `json:"since"`
	Value     *float64 `json:"value"`
	CheckedAt *string  `json:"checked_at"`
}

type FiringJSON struct {
	ID          string  `json:"id"`
	TriggerID   string  `json:"trigger_id"`
	TriggerKind string  `json:"trigger_kind"`
	FiredAt     string  `json:"fired_at"`
	ResolvedAt  *string `json:"resolved_at"`
	Outcome     string  `json:"outcome"`
	Reason      *string `json:"reason"`
	ReasonText  *string `json:"reason_text"`
	Summary     string  `json:"summary"`
	RunID       *string `json:"run_id"`
	ThreadID    *string `json:"thread_id"`
	Hop         int     `json:"hop"`
}

type TriggerJSON struct {
	ID        string        `json:"id"`
	AgentID   string        `json:"agent_id"`
	Kind      string        `json:"kind"`
	Schedule  *scheduleJSON `json:"schedule"`
	NextDueAt *string       `json:"next_due_at"`
	*TriggerDetailJSON
}

type TriggerDetailJSON struct {
	State           string           `json:"state"`
	CooldownSeconds int              `json:"cooldown_seconds"`
	Event           *eventFilterJSON `json:"event"`
	Rule            *ruleJSON        `json:"rule"`
	RuleStatus      *ruleStatusJSON  `json:"rule_status"`
	LastWokeAt      *string          `json:"last_woke_at"`
	LastFiring      *FiringJSON      `json:"last_firing"`
	CreatedAt       string           `json:"created_at"`
	UpdatedAt       string           `json:"updated_at"`
}

type triggersJSON struct {
	Triggers []TriggerJSON `json:"triggers"`
}

type wakesJSON struct {
	Wakes      []FiringJSON `json:"wakes"`
	NextCursor *string      `json:"next_cursor"`
}

type pointJSON struct {
	At    string  `json:"at"`
	Value float64 `json:"value"`
}

type BacktestJSON struct {
	Kind          string      `json:"kind"`
	From          string      `json:"from"`
	To            string      `json:"to"`
	Matching      int         `json:"matching"`
	WouldWake     int         `json:"would_wake"`
	Truncated     bool        `json:"truncated"`
	NoData        bool        `json:"no_data"`
	Series        []pointJSON `json:"series"`
	Threshold     *float64    `json:"threshold"`
	EstimatedUSD  *float64    `json:"estimated_spend_usd"`
	UpperBoundUSD *float64    `json:"upper_bound_spend_usd"`
}

type TriggerRequest struct {
	Kind            string           `json:"kind"`
	Event           *eventFilterJSON `json:"event,omitempty"`
	Rule            *ruleJSON        `json:"rule,omitempty"`
	Schedule        *scheduleJSON    `json:"schedule,omitempty"`
	CooldownSeconds *int             `json:"cooldown_seconds,omitempty"`
	State           *string          `json:"state,omitempty"`
}

type TriggerPatchRequest struct {
	Event           *eventFilterJSON `json:"event"`
	Rule            *ruleJSON        `json:"rule"`
	Schedule        *scheduleJSON    `json:"schedule"`
	CooldownSeconds *int             `json:"cooldown_seconds"`
	State           *string          `json:"state"`
}

func valueOf(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (e *eventFilterJSON) filter() *EventFilter {
	if e == nil {
		return nil
	}
	return &EventFilter{Types: e.Types, DashboardID: valueOf(e.DashboardID), FolderID: valueOf(e.FolderID), ObservationID: valueOf(e.ObservationID), AlertRuleID: valueOf(e.AlertRuleID)}
}

func eventFilterOf(f EventFilter) *eventFilterJSON {
	return &eventFilterJSON{
		Types: nonNil(f.Types), DashboardID: httpapi.OptionalString(f.DashboardID), FolderID: httpapi.OptionalString(f.FolderID),
		ObservationID: httpapi.OptionalString(f.ObservationID), AlertRuleID: httpapi.OptionalString(f.AlertRuleID),
	}
}

func (r *ruleJSON) filter() *RuleFilter {
	if r == nil {
		return nil
	}
	f := RuleFilter(*r)
	return &f
}

func (s *scheduleJSON) filter() *ScheduleFilter {
	if s == nil {
		return nil
	}
	f := ScheduleFilter(*s)
	return &f
}

func (r TriggerRequest) Input() TriggerInput {
	return TriggerInput{Kind: r.Kind, Event: r.Event.filter(), Rule: r.Rule.filter(), Schedule: r.Schedule.filter(), CooldownSeconds: r.CooldownSeconds, State: r.State}
}

func (r TriggerRequest) HasInterval() bool {
	return r.Kind == KindSchedule && r.Schedule != nil && !r.Schedule.filter().onClock()
}

func (r TriggerRequest) SameSchedule(other TriggerRequest) bool {
	return r.Schedule != nil && other.Schedule != nil && r.Schedule.filter().normal() == other.Schedule.filter().normal()
}

func (r TriggerPatchRequest) Patch() TriggerPatch {
	return TriggerPatch{Event: r.Event.filter(), Rule: r.Rule.filter(), Schedule: r.Schedule.filter(), CooldownSeconds: r.CooldownSeconds, State: r.State}
}

func FiringJSONOf(f Firing) FiringJSON {
	out := FiringJSON{
		ID: f.ID, TriggerID: f.TriggerID, TriggerKind: f.TriggerKind, FiredAt: httpapi.FormatTime(f.FiredAt),
		ResolvedAt: httpapi.FormatOptionalTime(f.ResolvedAt), Outcome: f.Outcome, Summary: f.Summary,
		RunID: httpapi.OptionalString(f.RunID), ThreadID: httpapi.OptionalString(f.ThreadID), Hop: f.Hop,
	}
	if f.Reason != "" {
		text := ReasonText(f.Reason)
		out.Reason, out.ReasonText = &f.Reason, &text
	}
	return out
}

func TriggerJSONOf(t Trigger) TriggerJSON {
	out := TriggerJSON{ID: t.ID, AgentID: t.AgentID, Kind: t.Kind, NextDueAt: httpapi.FormatOptionalTime(t.NextDueAt)}
	if s := t.Schedule; s != nil {
		schedule := scheduleJSON(*s)
		out.Schedule = &schedule
	}
	if !t.Summary {
		out.TriggerDetailJSON = triggerDetailJSONOf(t)
	}
	return out
}

func triggerDetailJSONOf(t Trigger) *TriggerDetailJSON {
	out := &TriggerDetailJSON{
		State: t.State, CooldownSeconds: t.CooldownSeconds, LastWokeAt: httpapi.FormatOptionalTime(t.LastWokeAt),
		CreatedAt: httpapi.FormatTime(t.CreatedAt), UpdatedAt: httpapi.FormatTime(t.UpdatedAt),
	}
	if e := t.Event; e != nil {
		out.Event = eventFilterOf(*e)
	}
	if r := t.Rule; r != nil {
		rule := ruleJSON(*r)
		out.Rule = &rule
	}
	if rs := t.RuleStatus; rs != nil {
		out.RuleStatus = &ruleStatusJSON{State: rs.State, Since: httpapi.FormatOptionalTime(rs.Since), Value: rs.Value, CheckedAt: httpapi.FormatOptionalTime(rs.CheckedAt)}
	}
	if t.Last != nil {
		last := FiringJSONOf(*t.Last)
		out.LastFiring = &last
	}
	return out
}

func BacktestJSONOf(b Backtest) BacktestJSON {
	out := BacktestJSON{
		Kind: b.Kind, From: httpapi.FormatTime(b.From), To: httpapi.FormatTime(b.To), Matching: b.Matching, WouldWake: b.WouldWake,
		Truncated: b.Truncated, NoData: b.NoData, Series: pointsJSON(b.Series), Threshold: b.Threshold, EstimatedUSD: b.EstimatedUSD, UpperBoundUSD: b.UpperBoundUSD,
	}
	return out
}

func pointsJSON(points []signals.Point) []pointJSON {
	out := make([]pointJSON, len(points))
	for i, p := range points {
		out[i] = pointJSON{At: httpapi.FormatTime(p.At), Value: p.Value}
	}
	return out
}

func (h *Handler) registerTriggers(api auth.Routes) {
	api.GET("/custom-agents/:id/triggers", auth.RoleViewer, auth.Read, h.listTriggers)
	api.POST("/custom-agents/:id/triggers", auth.RoleViewer, auth.BrowserOnly, h.createTrigger)
	api.POST("/custom-agents/:id/triggers/backtest", auth.RoleViewer, auth.Read, h.backtest)
	api.POST("/custom-agents/backtest", auth.RoleEditor, auth.Read, h.backtestDraft)
	api.PATCH("/custom-agents/:id/triggers/:trigger_id", auth.RoleViewer, auth.BrowserOnly, h.updateTrigger)
	api.DELETE("/custom-agents/:id/triggers/:trigger_id", auth.RoleViewer, auth.BrowserOnly, h.removeTrigger)
	api.GET("/custom-agents/:id/wakes", auth.RoleViewer, auth.Read, h.wakes)
	api.GET("/custom-agents/:id/threads", auth.RoleViewer, auth.Read, h.runThreads)
}

func (h *Handler) listTriggers(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	found, err := h.service.ListTriggers(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		h.fail(c, "list triggers of a custom agent", err)
		return
	}
	body := triggersJSON{Triggers: make([]TriggerJSON, len(found))}
	for i, t := range found {
		body.Triggers[i] = TriggerJSONOf(t)
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) createTrigger(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req TriggerRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	created, err := h.service.CreateTrigger(c.Request.Context(), httpapi.Caller(c), id, req.Input())
	if err != nil {
		h.fail(c, "create trigger of a custom agent", err)
		return
	}
	c.Header("Location", "/api/v1/custom-agents/"+id.String()+"/triggers")
	c.JSON(http.StatusCreated, TriggerJSONOf(created))
}

func (h *Handler) backtest(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	window, ok := windowParam(c)
	if !ok {
		return
	}
	var req TriggerRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	result, err := h.service.Backtest(c.Request.Context(), httpapi.Caller(c), id, req.Input(), window)
	if err != nil {
		h.fail(c, "backtest trigger of a custom agent", err)
		return
	}
	c.JSON(http.StatusOK, BacktestJSONOf(result))
}

type DraftBacktestRequest struct {
	Trigger        TriggerRequest `json:"trigger"`
	DatasourceUIDs []string       `json:"datasource_uids"`
	CostCapUSD     *float64       `json:"cost_cap_usd"`
}

func (r DraftBacktestRequest) Input() DraftBacktestInput {
	return DraftBacktestInput{Trigger: r.Trigger.Input(), DatasourceUIDs: r.DatasourceUIDs, CostCapUSD: r.CostCapUSD}
}

func windowParam(c *gin.Context) (time.Duration, bool) {
	raw, present := c.GetQuery("window_seconds")
	if !present {
		return 0, true
	}
	window, ok := BacktestWindowOf(raw)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", WindowProblem)
		return 0, false
	}
	return window, true
}

func (h *Handler) backtestDraft(c *gin.Context) {
	window, ok := windowParam(c)
	if !ok {
		return
	}
	var req DraftBacktestRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	in := req.Input()
	in.Window = window
	result, err := h.service.BacktestDraft(c.Request.Context(), httpapi.Caller(c), in)
	if err != nil {
		h.fail(c, "backtest trigger of a draft custom agent", err)
		return
	}
	c.JSON(http.StatusOK, BacktestJSONOf(result))
}

func (h *Handler) updateTrigger(c *gin.Context) {
	id, trigger, ok := triggerParams(c)
	if !ok {
		return
	}
	var req TriggerPatchRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	updated, err := h.service.UpdateTrigger(c.Request.Context(), httpapi.Caller(c), id, trigger, req.Patch())
	if err != nil {
		h.fail(c, "update trigger of a custom agent", err)
		return
	}
	c.JSON(http.StatusOK, TriggerJSONOf(updated))
}

func (h *Handler) removeTrigger(c *gin.Context) {
	id, trigger, ok := triggerParams(c)
	if !ok {
		return
	}
	if err := h.service.DeleteTrigger(c.Request.Context(), httpapi.Caller(c), id, trigger); err != nil {
		h.fail(c, "delete trigger of a custom agent", err)
		return
	}
	c.Status(http.StatusNoContent)
}

const maxWakesLimit = 100

func (h *Handler) wakes(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, defaultLimit, maxWakesLimit)
	if !ok {
		return
	}
	var trigger *pgtype.UUID
	if raw := c.Query("trigger_id"); raw != "" {
		parsed, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "trigger_id must be a UUID")
			return
		}
		trigger = &parsed
	}
	found, next, err := h.service.Wakes(c.Request.Context(), httpapi.Caller(c), id, trigger, c.Query("cursor"), limit)
	if err != nil {
		h.fail(c, "list wakes of a custom agent", err)
		return
	}
	body := wakesJSON{Wakes: make([]FiringJSON, len(found))}
	for i, f := range found {
		body.Wakes[i] = FiringJSONOf(f)
	}
	if next != "" {
		body.NextCursor = &next
	}
	c.JSON(http.StatusOK, body)
}

func triggerParams(c *gin.Context) (agent, trigger pgtype.UUID, ok bool) {
	if agent, ok = httpapi.UUIDParam(c, "id"); !ok {
		return agent, trigger, false
	}
	trigger, ok = httpapi.UUIDParam(c, "trigger_id")
	return agent, trigger, ok
}

type runThreadJSON struct {
	Kind        string             `json:"kind"`
	ThreadID    *string            `json:"thread_id"`
	FiringID    *string            `json:"firing_id"`
	RootKind    string             `json:"root_kind"`
	At          string             `json:"at"`
	Text        string             `json:"text"`
	By          *string            `json:"by"`
	TriggerID   *string            `json:"trigger_id"`
	TriggerKind *string            `json:"trigger_kind"`
	Reason      *string            `json:"reason"`
	ReasonText  *string            `json:"reason_text"`
	Run         *threadRunJSON     `json:"run"`
	Finding     *threadFindingJSON `json:"finding"`
	Replies     int                `json:"replies"`
	Question    *string            `json:"question"`
}

type threadRunJSON struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type threadFindingJSON struct {
	Title      string `json:"title"`
	NoIncident bool   `json:"no_incident"`
}

type runThreadsJSON struct {
	Threads    []runThreadJSON `json:"threads"`
	NextCursor *string         `json:"next_cursor"`
}

func runThreadJSONOf(t RunThread) runThreadJSON {
	out := runThreadJSON{
		Kind: t.Kind, ThreadID: httpapi.OptionalString(t.ThreadID), FiringID: httpapi.OptionalString(t.FiringID), RootKind: t.RootKind,
		At: httpapi.FormatTime(t.At), Text: t.Text, By: httpapi.OptionalString(t.By),
		TriggerID: httpapi.OptionalString(t.TriggerID), TriggerKind: httpapi.OptionalString(t.TriggerKind), Replies: t.Replies, Question: httpapi.OptionalString(t.Question),
	}
	if t.Reason != "" {
		text := ReasonText(t.Reason)
		out.Reason, out.ReasonText = &t.Reason, &text
	}
	if t.RunID != "" {
		out.Run = &threadRunJSON{ID: t.RunID, State: t.RunState}
	}
	if f := t.Finding; f != nil {
		out.Finding = &threadFindingJSON{Title: f.Title, NoIncident: f.NoIncident}
	}
	return out
}

func (h *Handler) runThreads(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	limit, ok := httpapi.LimitParam(c, defaultLimit, maxRunThreads)
	if !ok {
		return
	}
	show := c.DefaultQuery("show", ShowAll)
	if !slices.Contains(Shows, show) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "show must be one of all, findings, quiet or not_woken")
		return
	}
	found, next, err := h.service.RunThreads(c.Request.Context(), httpapi.Caller(c), id, show, c.Query("cursor"), limit)
	if err != nil {
		h.fail(c, "list the runs of a custom agent", err)
		return
	}
	body := runThreadsJSON{Threads: make([]runThreadJSON, len(found))}
	for i, t := range found {
		body.Threads[i] = runThreadJSONOf(t)
	}
	if next != "" {
		body.NextCursor = &next
	}
	c.JSON(http.StatusOK, body)
}
