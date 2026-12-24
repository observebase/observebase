package proxyhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxPreviewBodyBytes = spec.MaxBytes + 64<<10
	maxPanelIDLength    = 64
)

type previewRequest struct {
	DashboardID string          `json:"dashboard_id"`
	Version     int             `json:"version"`
	PanelID     string          `json:"panel_id"`
	Panel       json.RawMessage `json:"panel"`
	draftWindow
}

type draftWindow struct {
	From          *string             `json:"from"`
	To            *string             `json:"to"`
	Timezone      *string             `json:"tz"`
	MaxDataPoints *int                `json:"max_data_points"`
	Variables     map[string][]string `json:"variables"`
}

func init() {
	registerRoutes(func(h *Handler, api auth.Routes) {
		api.POST("/datasources/:uid/preview", auth.RoleViewer, auth.Read, h.preview)
	})
}

func (h *Handler) preview(c *gin.Context) {
	ctx := c.Request.Context()
	principal, _ := auth.FromContext(ctx)
	if principal.Kind != auth.KindUser {
		abortError(c, http.StatusForbidden, "user_session_required", "the draft preview is for signed-in users; MCP clients and scripts use query_range")
		return
	}
	release, ok := h.acquire(c)
	if !ok {
		return
	}
	defer release()
	var req previewRequest
	if !httpapi.DecodeBody(c, &req, maxPreviewBodyBytes) {
		return
	}
	id, message := req.validate()
	if message != "" {
		abortError(c, http.StatusBadRequest, string(queryproxy.CodeInvalidRequest), message)
		return
	}
	uid, ok := h.previewTarget(c, principal, id)
	if !ok {
		return
	}
	saved, err := h.dashboard(ctx, id, req.Version)
	if err != nil {
		h.previewFail(c, uid, err)
		return
	}
	d, draft, ok := h.placeDraft(c, saved.dashboard, req, uid)
	if !ok {
		return
	}
	p, err := parseParams(req.values(), true)
	if err != nil {
		h.previewFail(c, uid, err)
		return
	}
	now := time.Now()
	rng, opts, err := p.timeRange(d, now)
	if err == nil {
		rng, err = panelTimeRange(draft, rng, now, opts)
	}
	if err != nil {
		h.previewFail(c, uid, err)
		return
	}
	maxDataPoints := p.maxDataPoints
	if draft.MaxDataPoints > 0 {
		maxDataPoints = min(maxDataPoints, draft.MaxDataPoints)
	}
	al := align(rng, queryproxy.PanelKind(draft), maxDataPoints, opts.Location)
	ctx, cancel := context.WithTimeout(ctx, queryproxy.DraftLimits.Timeout+queryproxy.DraftGrace)
	defer cancel()
	user := queryproxy.UserFor(principal)
	selections, err := h.runner.Defaults(ctx, d, al.rng, p.selections, user)
	if err != nil {
		h.previewFail(c, uid, err)
		return
	}
	if h.refuseResolvedElsewhere(c, uid, d, draft, selections) {
		return
	}
	entry, err := h.render(ctx, queryproxy.Request{
		Dashboard:     d,
		PanelID:       req.PanelID,
		Range:         al.rng,
		Selections:    selections,
		MaxDataPoints: al.maxDataPoints,
		Limits:        queryproxy.DraftLimits,
		Exemplars:     true,
		User:          user,
		Zone:          al.zone,
	})
	if err != nil {
		h.previewFail(c, uid, err)
		return
	}
	writeData(c, entry, false, entry.executedAt, "")
}

func (h *Handler) previewTarget(c *gin.Context, principal auth.Principal, id pgtype.UUID) (string, bool) {
	if !h.requireComment(c, principal, id) {
		return "", false
	}
	uid := c.Param("uid")
	if _, found := h.datasourceFor(c); !found {
		return "", false
	}
	return uid, true
}

func (h *Handler) requireComment(c *gin.Context, principal auth.Principal, id pgtype.UUID) bool {
	access, err := h.access.Dashboard(c.Request.Context(), principal, id)
	switch {
	case err == nil && access.Abilities.Comment:
		return true
	case err == nil, errors.Is(err, folders.ErrForbidden):
		abortError(c, http.StatusForbidden, forbidden.Code, forbidden.RoleMessage)
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess):
		abortError(c, http.StatusNotFound, string(queryproxy.CodeNotFound), "dashboard not found")
	default:
		h.internalFailure(c, c.Param("uid"), err)
	}
	return false
}

func (h *Handler) placeDraft(c *gin.Context, saved *spec.Dashboard, req previewRequest, uid string) (d *spec.Dashboard, draft *spec.Panel, ok bool) {
	invalidRequest := func(message string) (*spec.Dashboard, *spec.Panel, bool) {
		abortError(c, http.StatusBadRequest, string(queryproxy.CodeInvalidRequest), message)
		return nil, nil, false
	}
	var head struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(req.Panel, &head) == nil && head.ID != req.PanelID {
		return invalidRequest("the panel's id must be " + req.PanelID)
	}
	d, err := spec.ApplyPanelPatch(saved, spec.PanelPatch{Upsert: []json.RawMessage{req.Panel}})
	var patchErr *spec.PatchError
	switch {
	case err == nil:
	case errors.As(err, &patchErr):
		httpapi.AbortInvalidSpec(c, "the draft panel is not valid", patchErr.Issues)
		return nil, nil, false
	default:
		h.internalFailure(c, uid, err)
		return nil, nil, false
	}
	entry, found := d.FindPanel(req.PanelID)
	if !found {
		return invalidRequest("the panel's id must be " + req.PanelID)
	}
	draft = entry.Panel
	switch {
	case !draft.Type.IsData() || len(draft.Queries) == 0:
		return invalidRequest("only data panels can be previewed")
	case slices.ContainsFunc(draft.Queries, spec.Query.IsDashboardSource):
		return invalidRequest("a panel that reuses another panel's results has no preview")
	case isOtherUID(draft.Datasource, uid):
		return invalidRequest(panelDatasourceMessage(uid))
	case slices.ContainsFunc(draft.Queries, func(q spec.Query) bool { return q.Datasource != "" && isOtherUID(q.Datasource, uid) }):
		return invalidRequest(queryDatasourceMessage(uid))
	}
	return d, draft, true
}

func isOtherUID(ref, uid string) bool {
	_, referenced := spec.DatasourceVariableName(ref)
	return !referenced && ref != uid
}

func panelDatasourceMessage(uid string) string {
	return "the panel's datasource must be " + uid
}

func queryDatasourceMessage(uid string) string {
	return "every query of the panel must use datasource " + uid
}

func (h *Handler) refuseResolvedElsewhere(c *gin.Context, uid string, d *spec.Dashboard, draft *spec.Panel, selections map[string]queryproxy.Selection) bool {
	message, err := resolvedElsewhere(d, draft, selections, uid)
	switch {
	case err != nil:
		h.previewFail(c, uid, err)
	case message != "":
		abortError(c, http.StatusBadRequest, string(queryproxy.CodeInvalidRequest), message)
	default:
		return false
	}
	return true
}

func resolvedElsewhere(d *spec.Dashboard, draft *spec.Panel, selections map[string]queryproxy.Selection, uid string) (message string, err error) {
	resolvesElsewhere := func(ref string) (bool, error) {
		resolved, err := queryproxy.ResolveDatasourceUID(d, ref, selections)
		return resolved != uid, err
	}
	if elsewhere, err := resolvesElsewhere(draft.Datasource); err != nil || elsewhere {
		return panelDatasourceMessage(uid), err
	}
	for i := range draft.Queries {
		if elsewhere, err := resolvesElsewhere(draft.QueryDatasource(i)); err != nil || elsewhere {
			return queryDatasourceMessage(uid), err
		}
	}
	return "", nil
}

func (r previewRequest) validate() (id pgtype.UUID, message string) {
	id, ok := parseID(r.DashboardID)
	switch {
	case !ok:
		return id, "dashboard_id must be a UUID"
	case !validVersion(r.Version):
		return id, "version must be a positive 32-bit integer"
	case utf8.RuneCountInString(r.PanelID) < 1 || utf8.RuneCountInString(r.PanelID) > maxPanelIDLength:
		return id, "panel_id must be from 1 to 64 characters"
	case !isJSONObject(r.Panel):
		return id, "panel must be a JSON object"
	}
	return id, r.draftWindow.validate()
}

func isJSONObject(raw json.RawMessage) bool {
	return bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{"))
}

func (r draftWindow) validate() string {
	for _, name := range slices.Sorted(maps.Keys(r.Variables)) {
		switch {
		case name == "":
			return "variables needs non-empty names"
		case len(r.Variables[name]) == 0:
			return "variables." + name + " needs at least one value"
		}
	}
	return ""
}

func (r draftWindow) values() url.Values {
	q := url.Values{}
	if r.From != nil {
		q.Set(paramFrom, *r.From)
	}
	if r.To != nil {
		q.Set(paramTo, *r.To)
	}
	if r.Timezone != nil {
		q.Set(paramTimezone, *r.Timezone)
	}
	if r.MaxDataPoints != nil {
		q.Set(paramMaxDataPoints, strconv.Itoa(*r.MaxDataPoints))
	}
	for name, values := range r.Variables {
		q[variablePrefix+name] = values
	}
	return q
}

func (h *Handler) previewFail(c *gin.Context, uid string, err error) {
	if status, code, _ := queryproxy.Classify(err); status > http.StatusInternalServerError {
		h.logPreviewFailure(c, uid, code, err)
	}
	h.fail(c, err)
}

func (h *Handler) internalFailure(c *gin.Context, uid string, err error) {
	h.logPreviewFailure(c, uid, "internal", err)
	h.fail(c, errInternal)
}

func (h *Handler) logPreviewFailure(c *gin.Context, uid, code string, err error) {
	h.logger.ErrorContext(c.Request.Context(), "draft preview failed", logattrs.Failure(code, err, slog.String("datasource_uid", uid))...)
}
