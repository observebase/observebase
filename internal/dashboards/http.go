package dashboards

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/health/healthrule"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxBodyBytes     = spec.MaxBytes + 64<<10
	maxMoveBodyBytes = 1 << 10
	defaultLimit     = 50

	mergeAuto = "auto"

	maxDatasourceRunes = 64
	maxQueryRunes      = 200
	maxTags            = 10
)

var tagPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,39}$`)

type createRequest struct {
	Spec     json.RawMessage `json:"spec"`
	Summary  string          `json:"summary"`
	FolderID *string         `json:"folder_id"`
}

type moveRequest struct {
	FolderID *string `json:"folder_id"`
}

type versionRequest struct {
	Spec          json.RawMessage `json:"spec"`
	Summary       *string         `json:"summary"`
	ParentVersion *int            `json:"parent_version"`

	Merge           *string `json:"merge"`
	ProposeIfNeeded bool    `json:"propose_if_needed"`
}

type panelsRequest struct {
	spec.PanelPatch
	Summary         *string `json:"summary"`
	ParentVersion   *int    `json:"parent_version"`
	ProposeIfNeeded bool    `json:"propose_if_needed"`
	AcceptEmpty     bool    `json:"accept_empty"`
}

type restoreRequest struct {
	ParentVersion *int   `json:"parent_version"`
	Summary       string `json:"summary"`
}

func (s *Service) Register(api auth.Routes) {
	g := api.Group("/dashboards")
	g.POST("", auth.RoleViewer, auth.Write, s.createDashboard)
	g.GET("", auth.RoleViewer, auth.Read, s.listDashboards)
	g.GET("/tags", auth.RoleViewer, auth.Read, s.listTags)
	view := s.access.RequireDashboard(folders.NeedView)
	edit := s.access.RequireDashboard(folders.NeedEdit)
	content := s.access.RequireDashboard(folders.NeedContent)
	g.GET("/:id", auth.RoleViewer, auth.Read, view, s.getDashboard)
	g.PATCH("/:id", auth.RoleViewer, auth.Write, content, s.moveDashboard)
	g.DELETE("/:id", auth.RoleViewer, auth.Write, edit, s.deleteDashboard)
	g.POST("/:id/restore", auth.RoleViewer, auth.Write, s.undeleteDashboard)
	g.GET("/:id/versions", auth.RoleViewer, auth.Read, view, s.listVersions)
	g.GET("/:id/versions/:version", auth.RoleViewer, auth.Read, view, s.getVersion)
	g.POST("/:id/versions", auth.RoleViewer, auth.Write, view, s.addVersion)
	g.POST("/:id/panels", auth.RoleViewer, auth.Write, view, s.patchPanels)
	g.POST("/:id/versions/:version/restore", auth.RoleViewer, auth.Write, content, s.restoreVersion)
	g.POST("/:id/duplicate", auth.RoleViewer, auth.Write, view, s.duplicateDashboard)
	g.GET("/:id/diff", auth.RoleViewer, auth.Read, view, s.diff)
}

func (s *Service) createDashboard(c *gin.Context) {
	var req createRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) || !requireSpec(c, req.Spec) {
		return
	}
	folderID, ok := optionalFolderID(c, req.FolderID)
	if !ok {
		return
	}
	dash, ver, err := s.Create(c.Request.Context(), httpapi.Caller(c), folderID, req.Spec, req.Summary)
	dash, ver, err = s.Named(c.Request.Context(), httpapi.Caller(c), dash, ver, err)
	if err != nil {
		s.fail(c, "create dashboard", err)
		return
	}
	c.Header("Location", "/api/v1/dashboards/"+dash.ID)
	c.JSON(http.StatusCreated, NewDashboardVersionJSON(dash, ver))
}

func (s *Service) listDashboards(c *gin.Context) {
	paging, ok := httpapi.PageParams(c, defaultLimit)
	if !ok {
		return
	}
	params, ok := s.listFilters(c)
	if !ok {
		return
	}
	params.Limit, params.Offset, params.Cursor = paging.Limit, paging.Offset, paging.Cursor
	page, err := s.List(c.Request.Context(), httpapi.Caller(c), params)
	if err != nil {
		s.fail(c, "list dashboards", err)
		return
	}
	body := dashboardListJSON{Dashboards: make([]dashboardListItemJSON, 0, len(page.Items)), Page: httpapi.NewPage(page.NextCursor, page.Total)}
	for _, item := range page.Items {
		body.Dashboards = append(body.Dashboards, newDashboardListItemJSON(item))
	}
	c.JSON(http.StatusOK, body)
}

type tagCountJSON struct {
	Tag        string `json:"tag"`
	Dashboards int    `json:"dashboards"`
}

func newTagsJSON(tags []TagCount) []tagCountJSON {
	out := make([]tagCountJSON, 0, len(tags))
	for _, t := range tags {
		out = append(out, tagCountJSON(t))
	}
	return out
}

func (s *Service) listTags(c *gin.Context) {
	exclude, ok := excludeAuditQuery(c)
	if !ok {
		return
	}
	tags, err := s.Tags(c.Request.Context(), httpapi.Caller(c), exclude)
	if err != nil {
		s.fail(c, "list dashboard tags", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"tags": newTagsJSON(tags)})
}

func (s *Service) listFilters(c *gin.Context) (ListParams, bool) {
	var params ListParams
	madeBy, ok := httpapi.NonEmptyQuery(c, "made_by")
	if !ok {
		return params, false
	}
	datasource, ok := httpapi.NonEmptyQuery(c, "datasource")
	if !ok {
		return params, false
	}
	query, ok := httpapi.NonEmptyQuery(c, "q")
	if !ok {
		return params, false
	}
	if madeBy != "" {
		parsed, err := ParseMadeBy(madeBy, httpapi.Caller(c))
		if err != nil {
			s.fail(c, "list dashboards", err)
			return params, false
		}
		params.MadeBy = parsed
	}
	if !cleanText(datasource) || utf8.RuneCountInString(datasource) > maxDatasourceRunes {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "datasource must be 1 to 64 characters")
		return params, false
	}
	params.Datasource = datasource
	tags := c.QueryArray("tag")
	if len(tags) > maxTags || slices.ContainsFunc(tags, func(tag string) bool { return !tagPattern.MatchString(tag) }) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "tag must match the dashboard tag pattern, at most 10")
		return params, false
	}
	params.Tags = tags
	if query != "" {
		trimmed := strings.TrimSpace(query)
		if !cleanText(query) || utf8.RuneCountInString(query) > maxQueryRunes || trimmed == "" {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "q must be 1 to 200 characters")
			return params, false
		}
		params.Query = trimmed
	}
	return params, narrowingFilters(c, &params)
}

func narrowingFilters(c *gin.Context, params *ListParams) bool {
	return problemFilter(c, params) && excludeAuditFilter(c, params) && folderFilters(c, params)
}

func problemFilter(c *gin.Context, params *ListParams) bool {
	raw, ok := httpapi.NonEmptyQuery(c, "problem")
	if !ok {
		return false
	}
	if raw == "" {
		return true
	}
	problem, valid := healthrule.ValidFilter(raw)
	if !valid {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "problem must be any, no_data, query_failed, variable_failed, duplicate_title or unopened")
		return false
	}
	params.Problem = problem
	return true
}

func excludeAuditQuery(c *gin.Context) (exclude, ok bool) {
	switch c.DefaultQuery("exclude_audit", "false") {
	case "false":
		return false, true
	case "true":
		return true, true
	}
	httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "exclude_audit must be true or false")
	return false, false
}

func excludeAuditFilter(c *gin.Context, params *ListParams) bool {
	exclude, ok := excludeAuditQuery(c)
	params.ExcludeAudit = exclude
	return ok
}

func folderFilters(c *gin.Context, params *ListParams) bool {
	if raw, present := c.GetQuery("folder"); present {
		folder, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "folder must be a UUID")
			return false
		}
		params.Folder = folder
	}
	switch c.DefaultQuery("order", "updated") {
	case "updated":
	case "folder":
		params.ByFolder = true
	case "views":
		params.ByViews = true
	case "name":
		params.ByName = true
	default:
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "order must be updated, folder, views or name")
		return false
	}
	return true
}

func optionalFolderID(c *gin.Context, raw *string) (pgtype.UUID, bool) {
	if raw == nil {
		return pgtype.UUID{}, true
	}
	id, err := db.ParseUUID(*raw)
	if err != nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "folder_id must be a UUID")
		return pgtype.UUID{}, false
	}
	return id, true
}

func cleanText(v string) bool {
	return utf8.ValidString(v) && !strings.ContainsRune(v, 0)
}

func (s *Service) getDashboard(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	dash, ver, err := s.Get(c.Request.Context(), id)
	dash, ver, err = s.Named(c.Request.Context(), httpapi.Caller(c), dash, ver, err)
	if err != nil {
		s.fail(c, "get dashboard", err)
		return
	}
	access := folders.DashboardFrom(c)
	dash = dash.WithAccess(access)
	draft, err := s.DraftOf(c.Request.Context(), httpapi.Caller(c), access, id)
	if err != nil {
		s.fail(c, "get dashboard draft", err)
		return
	}
	audit.Conclude(c.Request.Context(), audit.Result{
		Outcome: audit.OutcomeSuccess,
		Target:  audit.Target{Kind: "dashboard", ID: c.Param("id")},
		Data:    map[string]any{"version": ver.Number},
	})
	c.JSON(http.StatusOK, dashboardViewJSON{DashboardVersionJSON: NewDashboardVersionJSON(dash, ver), Draft: newDraftJSON(draft)})
}

func (s *Service) moveDashboard(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	var req moveRequest
	if !httpapi.DecodeBody(c, &req, maxMoveBodyBytes) {
		return
	}
	if req.FolderID == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "folder_id is required")
		return
	}
	folderID, ok := optionalFolderID(c, req.FolderID)
	if !ok {
		return
	}
	dash, ver, err := s.Move(c.Request.Context(), httpapi.Caller(c), id, folderID)
	dash, ver, err = s.Named(c.Request.Context(), httpapi.Caller(c), dash, ver, err)
	if err != nil {
		s.fail(c, "move dashboard", err)
		return
	}
	c.JSON(http.StatusOK, NewDashboardVersionJSON(dash, ver))
}

func (s *Service) deleteDashboard(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if err := s.Delete(c.Request.Context(), httpapi.Caller(c), id); err != nil {
		s.fail(c, "delete dashboard", err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Service) undeleteDashboard(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	dash, ver, err := s.Undelete(c.Request.Context(), httpapi.Caller(c), id)
	if err != nil {
		s.fail(c, "restore dashboard", err)
		return
	}
	c.JSON(http.StatusOK, NewDashboardVersionJSON(dash, ver))
}

func (s *Service) listVersions(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	paging, ok := httpapi.PageParams(c, defaultLimit)
	if !ok {
		return
	}
	page, err := s.ListVersions(c.Request.Context(), id, paging)
	err = cmp.Or(err, s.withAgents(c.Request.Context(), httpapi.Caller(c), nil, pointersOf(page.Items)))
	if err != nil {
		s.fail(c, "list dashboard versions", err)
		return
	}
	body := versionListJSON{Versions: make([]versionMetaJSON, 0, len(page.Items)), Page: httpapi.NewPage(page.NextCursor, page.Total)}
	for _, v := range page.Items {
		body.Versions = append(body.Versions, newVersionMetaJSON(v))
	}
	c.JSON(http.StatusOK, body)
}

func (s *Service) getVersion(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	number, ok := versionParam(c, "version")
	if !ok {
		return
	}
	if c.GetHeader("If-None-Match") != "" {
		_, tag, ok := s.taggedVersion(c, id, number, s.store.versionWithoutSpec)
		if !ok || httpapi.NotModified(c, tag) {
			return
		}
	}
	body, tag, ok := s.taggedVersion(c, id, number, s.store.version)
	if ok {
		httpapi.TaggedJSON(c, tag, body)
	}
}

type versionReader func(ctx context.Context, id pgtype.UUID, number int) (Dashboard, Version, error)

func (s *Service) taggedVersion(c *gin.Context, id pgtype.UUID, number int, read versionReader) (body DashboardVersionJSON, tag string, ok bool) {
	ctx := c.Request.Context()
	dash, ver, err := read(ctx, id, number)
	dash, ver, err = s.Named(ctx, httpapi.Caller(c), dash, ver, err)
	if err == nil {
		body = NewDashboardVersionJSON(dash.WithAccess(folders.DashboardFrom(c)), ver)
		tag, err = s.versionTag(ctx, body)
	}
	if err != nil {
		s.fail(c, "get dashboard version", err)
		return DashboardVersionJSON{}, "", false
	}
	return body, tag, true
}

func (s *Service) versionTag(ctx context.Context, body DashboardVersionJSON) (string, error) {
	in, _ := workspace.From(ctx)
	body.Version.Spec = nil
	return httpapi.TagOf(struct {
		Release        string
		Workspace      uuid.UUID
		BodyBesideSpec DashboardVersionJSON
	}{s.release, in.ID, body})
}

func (s *Service) addVersion(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if !requireSaveAbility(c) {
		return
	}
	var req versionRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) || !requireSpec(c, req.Spec) {
		return
	}
	if req.Summary == nil || req.ParentVersion == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "spec, summary and parent_version are required")
		return
	}
	if !validVersion(*req.ParentVersion) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "parent_version must be a positive 32-bit integer")
		return
	}
	if req.Merge != nil && *req.Merge != mergeAuto {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", `merge must be "auto"`)
		return
	}
	res, err := s.Save(c.Request.Context(), httpapi.Caller(c), SaveInput{
		DashboardID:     id,
		Parent:          *req.ParentVersion,
		Spec:            req.Spec,
		Summary:         *req.Summary,
		Merge:           req.Merge != nil,
		ProposeIfNeeded: req.ProposeIfNeeded,
	})
	res, err = s.namedSave(c.Request.Context(), httpapi.Caller(c), res, err)
	if err != nil {
		s.fail(c, "add dashboard version", err)
		return
	}
	s.answerSave(c, res)
}

func requireSaveAbility(c *gin.Context) bool {
	access := folders.DashboardFrom(c)
	if access.Abilities.Edit || access.Abilities.Comment {
		return true
	}
	c.AbortWithStatusJSON(http.StatusForbidden, forbidden.NeedsAccess("comment", access.Folder.Title))
	return false
}

func (s *Service) answerSave(c *gin.Context, res SaveResult) {
	if res.Proposal != nil {
		c.Header("Location", "/api/v1/proposals/"+res.Proposal.ID)
		c.JSON(http.StatusAccepted, proposalCreatedJSON{ProposalID: res.Proposal.ID, Revision: res.Proposal.Revision, Opened: res.Proposal.Opened, Outcome: res.Outcome()})
		return
	}
	body := editedJSON(res.Dashboard, res.Version, res.Outcome())
	body.MergedFrom = res.MergedFrom
	if res.Replayed {
		c.Header("Idempotent-Replay", "true")
		c.JSON(http.StatusOK, body)
		return
	}
	c.Header("Location", versionLocation(res.Dashboard.ID, res.Version.Number))
	c.JSON(http.StatusCreated, body)
}

func (s *Service) patchPanels(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	if !requireSaveAbility(c) {
		return
	}
	var req panelsRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.Summary == nil || req.ParentVersion == nil {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "summary and parent_version are required")
		return
	}
	if !validVersion(*req.ParentVersion) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "parent_version must be a positive 32-bit integer")
		return
	}
	res, err := s.SavePatch(c.Request.Context(), httpapi.Caller(c), PatchInput{
		DashboardID:     id,
		Parent:          *req.ParentVersion,
		Patch:           req.PanelPatch,
		Summary:         *req.Summary,
		ProposeIfNeeded: req.ProposeIfNeeded,
		AcceptEmpty:     req.AcceptEmpty,
	})
	res, err = s.namedSave(c.Request.Context(), httpapi.Caller(c), res, err)
	if err != nil {
		s.fail(c, "patch dashboard panels", err)
		return
	}
	s.answerSave(c, res)
}

func (s *Service) restoreVersion(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	from, ok := versionParam(c, "version")
	if !ok {
		return
	}
	var req restoreRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.ParentVersion == nil || !validVersion(*req.ParentVersion) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "parent_version is required and must be a positive 32-bit integer")
		return
	}
	dash, ver, err := s.Restore(c.Request.Context(), httpapi.Caller(c), id, from, *req.ParentVersion, req.Summary)
	dash, ver, err = s.Named(c.Request.Context(), httpapi.Caller(c), dash, ver, err)
	if err != nil {
		s.fail(c, "restore dashboard version", err)
		return
	}
	c.Header("Location", versionLocation(dash.ID, ver.Number))
	c.JSON(http.StatusCreated, editedJSON(dash, ver, OutcomeCreated))
}

func (s *Service) diff(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	from, ok := optionalIntQuery(c, "from", 0)
	if !ok {
		return
	}
	to, ok := optionalIntQuery(c, "to", 1)
	if !ok {
		return
	}
	changes, fromN, toN, err := s.Diff(c.Request.Context(), id, from, to)
	if err != nil {
		s.fail(c, "diff dashboard versions", err)
		return
	}
	c.JSON(http.StatusOK, diffJSON{From: fromN, To: toN, Changes: changes})
}

type proposalRequiredJSON struct {
	Error   string            `json:"error"`
	Code    string            `json:"code"`
	Removed []spec.UnitChange `json:"removed"`
}

func (s *Service) Fail(c *gin.Context, action string, err error) {
	s.fail(c, action, err)
}

func (s *Service) fail(c *gin.Context, action string, err error) {
	ctx := c.Request.Context()
	var conflict *ConflictError
	var invalid *InvalidSpecError
	var patchErr *spec.PatchError
	var invalidInput *InvalidInputError
	var proposalRequired *ProposalRequiredError
	if clientgone.Handle(c, s.logger, action, err) || folders.AbortRestricted(c, err) {
		return
	}
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrFolderNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, folders.ErrNoAccess):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
	case errors.Is(err, folders.ErrMoveIntoPersonal):
		folders.AbortPersonalFolder(c, err.Error())
	case errors.Is(err, folders.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, forbidden.BodyOf(err))
	case errors.Is(err, ErrUserSessionRequired):
		httpapi.AbortError(c, http.StatusForbidden, "user_session_required", "accept_empty is for signed-in users; MCP clients and scripts fix the query instead")
	case errors.As(err, &conflict):
		c.AbortWithStatusJSON(http.StatusConflict, conflictJSON{Error: "dashboard has a newer version", Code: "version_conflict", LatestVersion: conflict.Latest, Conflicts: conflict.Conflicts})
	case errors.As(err, &proposalRequired):
		c.AbortWithStatusJSON(http.StatusConflict, proposalRequiredJSON{Error: proposalRequired.Error(), Code: "proposal_required", Removed: proposalRequired.Removed})
	case errors.As(err, &invalid):
		httpapi.AbortInvalidSpec(c, "spec is invalid", invalid.Issues)
	case errors.As(err, &patchErr):
		httpapi.AbortInvalidSpec(c, "patch is invalid", patchErr.Issues)
	case errors.As(err, &invalidInput):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", invalidInput.Message)
	case errors.Is(err, ErrInvalidCursor), errors.Is(err, ErrInvalidRange):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrBeingCreated):
		httpapi.AbortError(c, http.StatusConflict, "dashboard_being_created", "the agent is still creating this dashboard; try again when it finishes")
	default:
		s.logger.ErrorContext(ctx, action, logattrs.Failure("internal", err, failureAttrs(c)...)...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}

func failureAttrs(c *gin.Context) []any {
	principal := httpapi.Caller(c)
	attrs := []any{slog.String("principal_kind", string(principal.Kind)), slog.String("principal_id", principal.ID)}
	if id, parseErr := db.ParseUUID(c.Param("id")); parseErr == nil {
		attrs = append(attrs, slog.String("dashboard_id", id.String()))
	}
	return attrs
}

func requireSpec(c *gin.Context, raw json.RawMessage) bool {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "spec is required")
		return false
	}
	return true
}

func versionParam(c *gin.Context, name string) (int, bool) {
	n, ok := parseVersion(c.Param(name))
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", name+" must be a positive 32-bit integer")
		return 0, false
	}
	return n, true
}

func optionalIntQuery(c *gin.Context, name string, lowest int) (*int, bool) {
	raw, present := c.GetQuery(name)
	if !present {
		return nil, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lowest || n > maxInt32 || strconv.Itoa(n) != raw {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", name+" must be an integer of at least "+strconv.Itoa(lowest))
		return nil, false
	}
	return &n, true
}

func parseVersion(raw string) (int, bool) {
	n, err := strconv.Atoi(raw)
	if err != nil || !validVersion(n) || strconv.Itoa(n) != raw {
		return 0, false
	}
	return n, true
}

func validVersion(n int) bool {
	return n >= 1 && n <= maxInt32
}

func versionLocation(id string, number int) string {
	return "/api/v1/dashboards/" + id + "/versions/" + strconv.Itoa(number)
}
