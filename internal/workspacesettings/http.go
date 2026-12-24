package workspacesettings

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const maxBodyBytes = 8 << 10

const (
	actionRename         audit.Action = "workspace.rename"
	actionSettingsUpdate audit.Action = "workspace.settings_update"
)

var limitFields = map[string]string{
	"datasources":        config.KeyLimitDatasources,
	"agent_runs_per_day": config.KeyLimitAgentRunsPerDay,
	"daily_spend_usd":    config.KeyLimitDailySpendUSD,
}

func MayChangeLimits(by auth.Principal) bool {
	return by.ManagesInstall
}

type Handler struct {
	store  *Store
	logger *slog.Logger
}

func NewHandler(store *Store, logger *slog.Logger) *Handler {
	return &Handler{store: store, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/workspace")
	g.GET("/settings", auth.RoleAdmin, auth.Read, h.get)
	g.PATCH("/settings", auth.RoleAdmin, auth.BrowserOnly, h.update)
	g.PATCH("", auth.RoleAdmin, auth.Write, h.rename)
}

type entryJSON struct {
	Key         string  `json:"key"`
	Value       string  `json:"value"`
	Default     string  `json:"default"`
	Source      string  `json:"source"`
	Environment *string `json:"environment"`
}

type limitsJSON struct {
	Datasources     int     `json:"datasources"`
	AgentRunsPerDay int     `json:"agent_runs_per_day"`
	DailySpendUSD   float64 `json:"daily_spend_usd"`
}

type settingsJSON struct {
	ID              string      `json:"id"`
	Slug            string      `json:"slug"`
	Name            string      `json:"name"`
	Settings        []entryJSON `json:"settings"`
	Limits          limitsJSON  `json:"limits"`
	CanChangeLimits bool        `json:"can_change_limits"`
}

func (h *Handler) view(ctx context.Context, by auth.Principal) (settingsJSON, error) {
	slug, name, err := h.store.Name(ctx)
	if err != nil {
		return settingsJSON{}, err
	}
	entries, err := h.store.Entries(ctx)
	if err != nil {
		return settingsJSON{}, err
	}
	effective, err := h.store.For(ctx)
	if err != nil {
		return settingsJSON{}, err
	}
	id := ""
	if w, ok := workspace.From(ctx); ok {
		id = w.ID.String()
	}
	out := settingsJSON{ID: id, Slug: slug, Name: name, Settings: make([]entryJSON, 0, len(entries)), CanChangeLimits: MayChangeLimits(by)}
	for _, e := range entries {
		item := entryJSON{Key: e.Key, Value: e.Value, Default: e.Default, Source: e.Source}
		if e.Source == SourceEnvironment {
			env := e.Environment
			item.Environment = &env
		}
		out.Settings = append(out.Settings, item)
	}
	out.Limits = limitsJSON{Datasources: effective.Limits.Datasources, AgentRunsPerDay: effective.Limits.AgentRunsPerDay, DailySpendUSD: effective.Limits.DailySpendUSD}
	return out, nil
}

func (h *Handler) get(c *gin.Context) {
	body, err := h.view(c.Request.Context(), httpapi.Caller(c))
	if err != nil {
		h.fail(c, "read the workspace settings", err)
		return
	}
	c.JSON(http.StatusOK, body)
}

type updateRequest struct {
	Settings map[string]*string  `json:"settings"`
	Limits   map[string]*float64 `json:"limits"`
}

func (h *Handler) update(c *gin.Context) {
	var req updateRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	if len(req.Limits) > 0 && !MayChangeLimits(caller) {
		httpapi.AbortError(c, http.StatusForbidden, "forbidden", "you may not change this workspace's limits")
		return
	}
	settings := make([]Change, 0, len(req.Settings))
	for key, value := range req.Settings {
		settings = append(settings, Change{Key: key, Value: value})
	}
	slices.SortFunc(settings, func(a, b Change) int { return compare(a.Key, b.Key) })
	limits := make([]Change, 0, len(req.Limits))
	for field, value := range req.Limits {
		key, known := limitFields[field]
		if !known {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "unknown limit "+strconv.Quote(field))
			return
		}
		change := Change{Key: key}
		if value != nil {
			text := strconv.FormatFloat(*value, 'f', -1, 64)
			change.Value = &text
		}
		limits = append(limits, change)
	}
	slices.SortFunc(limits, func(a, b Change) int { return compare(a.Key, b.Key) })
	applied, err := h.store.Apply(ctx, settings, limits)
	if h.refuse(c, err) {
		return
	}
	done, limitsDone := applied.Settings, applied.Limits
	audit.Conclude(ctx, audit.Result{
		Action:  actionSettingsUpdate,
		Outcome: audit.OutcomeSuccess,
		Target:  workspaceTarget(ctx),
		Data: map[string]any{
			"changed":        done.Set,
			"reset":          done.Reset,
			"limits_changed": append(slices.Clone(limitsDone.Set), limitsDone.Reset...),
		},
	})
	h.logger.InfoContext(ctx, "workspace settings changed", slog.String("actor_id", caller.ID), slog.Any("changed", done.Set), slog.Any("reset", done.Reset), slog.Any("limits", limitsDone.Set))
	h.get(c)
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func workspaceTarget(ctx context.Context) audit.Target {
	t := audit.Target{Kind: "workspace"}
	if w, ok := workspace.From(ctx); ok {
		t.ID = w.ID.String()
	}
	return t
}

func (h *Handler) refuse(c *gin.Context, err error) bool {
	var env *SetByEnvironmentError
	var invalid *InvalidValueError
	var unknown *UnknownSettingError
	switch {
	case err == nil:
		return false
	case errors.As(err, &env):
		httpapi.AbortError(c, http.StatusConflict, "set_by_environment", env.Error())
	case errors.As(err, &invalid):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "invalid_setting", invalid.Error())
	case errors.As(err, &unknown):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", unknown.Error())
	case errors.Is(err, ErrNothingToChange):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "send settings or limits to change")
	case errors.Is(err, ErrDailySpendOverCap):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "over_limit", err.Error())
	default:
		h.fail(c, "change the workspace settings", err)
	}
	return true
}

type renameRequest struct {
	Name string `json:"name"`
}

func (h *Handler) rename(c *gin.Context) {
	var req renameRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	ctx := c.Request.Context()
	name, err := h.store.Rename(ctx, req.Name)
	switch {
	case errors.Is(err, ErrNameInvalid):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "invalid_name", err.Error())
		return
	case err != nil:
		h.fail(c, "rename the workspace", err)
		return
	}
	audit.Conclude(ctx, audit.Result{Action: actionRename, Outcome: audit.OutcomeSuccess, Target: func() audit.Target { t := workspaceTarget(ctx); t.Name = name; return t }(), Data: map[string]any{"name": name}})
	h.logger.InfoContext(ctx, "workspace renamed", slog.String("actor_id", httpapi.Caller(c).ID))
	h.get(c)
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, h.logger, action, err) {
		return
	}
	h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}
