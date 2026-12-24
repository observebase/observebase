package workspaces

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/extension/httpapi"
	"github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	maxBodyBytes     = 1 << 10
	defaultListLimit = 100
)

type Handler struct {
	service *Service
	db      *extension.DB
	core    *workspaces.Service
}

func NewHandler(service *Service, database *extension.DB, core *workspaces.Service) *Handler {
	return &Handler{service: service, db: database, core: core}
}

func (h *Handler) Register(api extension.Routes) {
	g := api.Group("/workspaces")
	g.GET("", extension.RoleInstallManager, extension.Read, h.list)
	g.POST("", extension.RoleInstallManager, extension.Write, h.create)
	g.PATCH("/:id", extension.RoleInstallManager, extension.Write, h.update)
	g.DELETE("/:id", extension.RoleInstallManager, extension.Write, h.delete)
	g.GET("/:id/members", extension.RoleInstallManager, extension.Read, h.listMembers)
	g.PUT("/:id/members/:user_id", extension.RoleInstallManager, extension.Write, h.setMember)
	g.DELETE("/:id/members/:user_id", extension.RoleInstallManager, extension.Write, h.removeMember)
	api.GET("/install/users", extension.RoleInstallManager, extension.Read, h.listInstallUsers)
}

type workspaceJSON struct {
	ID             string              `json:"id"`
	Slug           string              `json:"slug"`
	Name           string              `json:"name"`
	State          workspaces.State    `json:"state"`
	First          bool                `json:"first"`
	MemberCount    int                 `json:"member_count"`
	CreatedAt      string              `json:"created_at"`
	StateChangedAt string              `json:"state_changed_at"`
	AllowedActions []workspaces.Action `json:"allowed_actions"`
}

type workspaceListJSON struct {
	Workspaces []workspaceJSON `json:"workspaces"`
	httpapi.Page
}

func newWorkspaceJSON(w Workspace) workspaceJSON {
	first := w.ID == workspaces.First
	return workspaceJSON{
		ID:             w.ID.String(),
		Slug:           w.Slug,
		Name:           w.Name,
		State:          w.State,
		First:          first,
		MemberCount:    w.MemberCount,
		CreatedAt:      httpapi.FormatTime(w.CreatedAt),
		StateChangedAt: httpapi.FormatTime(w.StateChangedAt),
		AllowedActions: workspaces.AllowedActions(w.State, first),
	}
}

func (h *Handler) list(c *gin.Context) {
	window, ok := httpapi.OffsetPageParams(c, httpapi.MaxPageLimit)
	if !ok {
		return
	}
	rows, total, err := h.service.Page(c.Request.Context(), window.Limit, window.Start)
	if h.answered(c, "list workspaces", err) {
		return
	}
	out := workspaceListJSON{Workspaces: make([]workspaceJSON, 0, len(rows)), Page: window.Page(total)}
	for _, row := range rows {
		out.Workspaces = append(out.Workspaces, newWorkspaceJSON(row))
	}
	c.JSON(http.StatusOK, out)
}

type createRequest struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func (h *Handler) create(c *gin.Context) {
	var req createRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	id, err := h.service.Create(c.Request.Context(), httpapi.Caller(c), req.Slug, req.Name)
	if !h.answered(c, "create a workspace", err) {
		h.respond(c, http.StatusCreated, id)
	}
}

type updateRequest struct {
	Name  *string           `json:"name"`
	State *workspaces.State `json:"state"`
}

func (h *Handler) update(c *gin.Context) {
	id, ok := workspaceParam(c)
	if !ok {
		return
	}
	var req updateRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	if req.State != nil && *req.State != workspaces.Active && *req.State != workspaces.Suspended {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", ErrInvalidState.Error())
		return
	}
	err := h.service.Update(c.Request.Context(), httpapi.Caller(c), id, Change(req))
	if !h.answered(c, "update a workspace", err) {
		h.respond(c, http.StatusOK, id)
	}
}

func (h *Handler) delete(c *gin.Context) {
	id, ok := workspaceParam(c)
	if !ok {
		return
	}
	err := h.service.Delete(c.Request.Context(), httpapi.Caller(c), id)
	if !h.answered(c, "delete a workspace", err) {
		h.respond(c, http.StatusOK, id)
	}
}

func (h *Handler) respond(c *gin.Context, status int, id uuid.UUID) {
	w, err := h.service.Get(c.Request.Context(), id)
	if !h.answered(c, "read a workspace", err) {
		c.JSON(status, newWorkspaceJSON(w))
	}
}

func (h *Handler) answered(c *gin.Context, action string, err error) bool {
	var refused *NotAdmittedError
	switch {
	case errors.As(err, &refused):
		httpapi.AbortError(c, http.StatusConflict, refused.Code, refused.Message)
	case errors.Is(err, ErrInvalidSlug), errors.Is(err, workspaces.ErrInvalidName):
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ErrSlugTaken):
		httpapi.AbortError(c, http.StatusConflict, "slug_taken", err.Error())
	case errors.Is(err, ErrFirstWorkspace):
		httpapi.AbortError(c, http.StatusConflict, "first_workspace", err.Error())
	default:
		return h.core.Answered(c, action, err)
	}
	return true
}

func workspaceParam(c *gin.Context) (uuid.UUID, bool) {
	return uuidParam(c, "id")
}

func uuidParam(c *gin.Context, name string) (uuid.UUID, bool) {
	id, ok := httpapi.UUIDParam(c, name)
	return uuid.UUID(id.Bytes), ok
}

type memberJSON struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Email            string  `json:"email"`
	Role             string  `json:"role"`
	RoleSource       string  `json:"role_source"`
	RoleGroup        *string `json:"role_group"`
	RoleLocked       bool    `json:"role_locked"`
	State            string  `json:"state"`
	InstallSuperuser bool    `json:"install_superuser"`
	JoinedAt         string  `json:"joined_at"`
}

type memberListJSON struct {
	Members []memberJSON `json:"members"`
	httpapi.Page
}

type member struct {
	ID               uuid.UUID
	Email            string
	Name             string
	DeactivatedAt    *time.Time
	InstallSuperuser bool
	Role             string
	RoleSource       extension.RoleSource
	RoleGroup        *string
	JoinedAt         time.Time
}

func newMemberJSON(m member) memberJSON {
	return memberJSON{
		ID:               m.ID.String(),
		Name:             m.Name,
		Email:            m.Email,
		Role:             m.Role,
		RoleSource:       string(m.RoleSource),
		RoleGroup:        m.RoleGroup,
		RoleLocked:       m.RoleSource.Locked(),
		State:            userState(m.DeactivatedAt),
		InstallSuperuser: m.InstallSuperuser,
		JoinedAt:         httpapi.FormatTime(m.JoinedAt),
	}
}

func userState(deactivatedAt *time.Time) string {
	if deactivatedAt != nil {
		return "deactivated"
	}
	return "active"
}

const inOwnWorkspace = `m.state = 'active' AND m.workspace_id = current_setting('observebase.workspace_id')::uuid`

const selectMembers = `SELECT u.id, u.email, u.name, u.deactivated_at, u.install_admin_source IS NOT NULL, m.role, m.role_source, m.role_group, m.created_at
	FROM workspace_members m JOIN users u ON u.id = m.user_id WHERE ` + inOwnWorkspace

type listPage struct {
	limit, offset int
	after         []any
}

func pageOf(c *gin.Context) (listPage, bool) {
	page, ok := httpapi.PageParams(c, defaultListLimit)
	if !ok {
		return listPage{}, false
	}
	after, ok := httpapi.DecodeTimeCursor(page.Cursor)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "invalid cursor")
		return listPage{}, false
	}
	p := listPage{limit: page.Limit, offset: page.Offset, after: []any{nil, nil}}
	if after != nil {
		p.after = []any{after.Time, after.ID}
	}
	return p, true
}

func (p listPage) args() []any {
	return append(p.after, p.limit+1, p.offset)
}

func cut[T any](p listPage, rows []T, total int, key func(T) (time.Time, uuid.UUID)) ([]T, httpapi.Page) {
	if len(rows) <= p.limit {
		return rows, httpapi.NewPage("", total)
	}
	rows = rows[:p.limit]
	at, id := key(rows[p.limit-1])
	return rows, httpapi.NewPage(httpapi.EncodeTimeCursor(at, id.String()), total)
}

func (h *Handler) listMembers(c *gin.Context) {
	page, ok := pageOf(c)
	if !ok {
		return
	}
	id, ok := workspaceParam(c)
	if !ok {
		return
	}
	if _, err := h.service.Get(c.Request.Context(), id); h.answered(c, "read a workspace", err) {
		return
	}
	ctx := workspaces.In(c.Request.Context(), id)
	var rows []member
	var total int
	err := h.db.ReadWithin(ctx, readTimeout, func(q workspaces.Rows) (err error) {
		if rows, err = collect[member](ctx, q, selectMembers+` AND ($1::timestamptz IS NULL OR (m.created_at, u.id) > ($1, $2::uuid))
			ORDER BY m.created_at, u.id LIMIT $3 OFFSET $4`, page.args()...); err != nil {
			return err
		}
		total, err = count(ctx, q, `SELECT count(*) FROM workspace_members m WHERE `+inOwnWorkspace)
		return err
	})
	if h.answered(c, "list workspace members", err) {
		return
	}
	rows, next := cut(page, rows, total, func(m member) (time.Time, uuid.UUID) { return m.JoinedAt, m.ID })
	out := memberListJSON{Members: make([]memberJSON, 0, len(rows)), Page: next}
	for _, row := range rows {
		out.Members = append(out.Members, newMemberJSON(row))
	}
	c.JSON(http.StatusOK, out)
}

type memberRequest struct {
	Role string `json:"role"`
}

func (h *Handler) setMember(c *gin.Context) {
	userID, ok := uuidParam(c, "user_id")
	if !ok {
		return
	}
	var req memberRequest
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	role, ok := httpapi.ParseRole(req.Role)
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "role must be admin, editor, commenter or viewer")
		return
	}
	id, ok := workspaceParam(c)
	if !ok {
		return
	}
	ctx := workspaces.In(c.Request.Context(), id)
	if h.answered(c, "set a workspace member", h.core.SetMember(ctx, httpapi.Caller(c), id, userID, role)) {
		return
	}
	var row member
	err := h.db.ReadWithin(ctx, readTimeout, func(q workspaces.Rows) (err error) {
		row, err = one[member](ctx, q, selectMembers+` AND u.id = $1`, userID)
		return err
	})
	if !h.answered(c, "read a workspace member", err) {
		c.JSON(http.StatusOK, newMemberJSON(row))
	}
}

func (h *Handler) removeMember(c *gin.Context) {
	userID, ok := uuidParam(c, "user_id")
	if !ok {
		return
	}
	id, ok := workspaceParam(c)
	if !ok {
		return
	}
	if !h.answered(c, "remove a workspace member", h.core.RemoveMember(c.Request.Context(), httpapi.Caller(c), id, userID)) {
		c.Status(http.StatusNoContent)
	}
}

type installUserJSON struct {
	ID                     string  `json:"id"`
	Name                   string  `json:"name"`
	Email                  string  `json:"email"`
	State                  string  `json:"state"`
	InstallSuperuser       bool    `json:"install_superuser"`
	InstallSuperuserSource *string `json:"install_superuser_source"`
	WorkspaceCount         int     `json:"workspace_count"`
	CreatedAt              string  `json:"created_at"`
}

type installUserListJSON struct {
	Users []installUserJSON `json:"users"`
	httpapi.Page
}

type installUser struct {
	ID              uuid.UUID
	Email           string
	Name            string
	CreatedAt       time.Time
	DeactivatedAt   *time.Time
	SuperuserSource *string
	WorkspaceCount  int
}

func (h *Handler) listInstallUsers(c *gin.Context) {
	page, ok := pageOf(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	var rows []installUser
	var total int
	err := h.db.ReadAcrossWithin(ctx, readTimeout, func(q workspaces.Rows) (err error) {
		if rows, err = collect[installUser](ctx, q, `SELECT u.id, u.email, u.name, u.created_at, u.deactivated_at, u.install_admin_source,
			(SELECT count(*) FROM workspace_members m WHERE m.user_id = u.id AND m.state = 'active')
			FROM users u WHERE $1::timestamptz IS NULL OR (u.created_at, u.id) > ($1, $2::uuid)
			ORDER BY u.created_at, u.id LIMIT $3 OFFSET $4`, page.args()...); err != nil {
			return err
		}
		total, err = count(ctx, q, `SELECT count(*) FROM users`)
		return err
	})
	if h.answered(c, "list install users", err) {
		return
	}
	rows, next := cut(page, rows, total, func(u installUser) (time.Time, uuid.UUID) { return u.CreatedAt, u.ID })
	out := installUserListJSON{Users: make([]installUserJSON, 0, len(rows)), Page: next}
	for _, row := range rows {
		out.Users = append(out.Users, installUserJSON{
			ID:                     row.ID.String(),
			Name:                   row.Name,
			Email:                  row.Email,
			State:                  userState(row.DeactivatedAt),
			InstallSuperuser:       row.SuperuserSource != nil,
			InstallSuperuserSource: row.SuperuserSource,
			WorkspaceCount:         row.WorkspaceCount,
			CreatedAt:              httpapi.FormatTime(row.CreatedAt),
		})
	}
	c.JSON(http.StatusOK, out)
}
