package actionrequests

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxBodyBytes = 1 << 10

	defaultLimit = 50
	maxLimit     = 200
)

type sourceJSON struct {
	UID  string `json:"uid"`
	Name string `json:"name"`
	Host string `json:"host"`
}

type deciderJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type approvalJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ApprovedAt string `json:"approved_at"`
}

type ruleJSON struct {
	Approvers    int      `json:"approvers"`
	Approved     int      `json:"approved"`
	UserGroups   []string `json:"user_groups"`
	NotRequester bool     `json:"not_requester"`
}

type requestJSON struct {
	ID              string         `json:"id"`
	State           State          `json:"state"`
	Source          sourceJSON     `json:"source"`
	Tool            string         `json:"tool"`
	Destructive     bool           `json:"destructive"`
	Arguments       string         `json:"arguments"`
	Digest          string         `json:"digest"`
	Reason          string         `json:"reason"`
	RequestedBy     actor.JSON     `json:"requested_by"`
	CreatedAt       string         `json:"created_at"`
	ExpiresAt       string         `json:"expires_at"`
	Approvals       []approvalJSON `json:"approvals"`
	ApprovalRules   []ruleJSON     `json:"approval_rules"`
	DecidedBy       *deciderJSON   `json:"decided_by"`
	DecidedAt       *string        `json:"decided_at"`
	FinishedAt      *string        `json:"finished_at"`
	Failure         *string        `json:"failure"`
	Result          *string        `json:"result"`
	ResultTruncated bool           `json:"result_truncated"`
	AllowedActions  []Move         `json:"allowed_actions"`
}

type listJSON struct {
	ActionRequests []requestJSON `json:"action_requests"`
	NextCursor     *string       `json:"next_cursor"`
}

type Handler struct {
	requests *Service
	logger   *slog.Logger
}

func NewHandler(requests *Service, logger *slog.Logger) *Handler {
	return &Handler{requests: requests, logger: logger}
}

func (h *Handler) Register(api auth.Routes) {
	g := api.Group("/action-requests")
	g.GET("", auth.RoleViewer, auth.Read, h.list)
	g.GET("/:id", auth.RoleViewer, auth.Read, h.get)
	g.POST("/:id/approve", auth.RoleEditor, auth.BrowserOnly, auth.RequireUser, h.decide("approve an action", h.requests.Approve))
	g.POST("/:id/reject", auth.RoleViewer, auth.BrowserOnly, auth.RequireUser, h.decide("reject an action", h.requests.Reject))
}

func jsonOf(by auth.Principal, r Request) requestJSON {
	out := requestJSON{
		ID: r.ID.String(), State: r.State, Source: sourceJSON{UID: r.Action.SourceUID, Name: r.Action.SourceName, Host: r.Action.Host()},
		Tool: r.Action.Tool, Destructive: r.Action.Destructive, Arguments: r.Action.Arguments, Digest: r.Digest, Reason: r.Reason, RequestedBy: r.RequestedBy.JSON(),
		CreatedAt: httpapi.FormatTime(r.CreatedAt), ExpiresAt: httpapi.FormatTime(r.ExpiresAt),
		DecidedAt: httpapi.FormatOptionalTime(r.DecidedAt), FinishedAt: httpapi.FormatOptionalTime(r.FinishedAt),
		Failure: httpapi.OptionalString(r.Failure), Result: httpapi.OptionalString(r.Result), ResultTruncated: r.ResultCut,
		Approvals: make([]approvalJSON, len(r.Approvals)), ApprovalRules: make([]ruleJSON, len(r.Rules)), AllowedActions: r.AllowedTo(by),
	}
	for i, a := range r.Approvals {
		out.Approvals[i] = approvalJSON{ID: a.UserID, Name: a.Name, ApprovedAt: httpapi.FormatTime(a.At)}
	}
	for i, rule := range r.Rules {
		out.ApprovalRules[i] = ruleJSON{Approvers: rule.Approvers, Approved: rule.Approved, UserGroups: append([]string{}, rule.UserGroupNames...), NotRequester: rule.NotRequester}
	}
	if r.DecidedBy != nil {
		out.DecidedBy = &deciderJSON{ID: r.DecidedBy.ID, Name: r.DecidedBy.Name}
	}
	return out
}

func (h *Handler) list(c *gin.Context) {
	limit, ok := httpapi.LimitParam(c, defaultLimit, maxLimit)
	if !ok {
		return
	}
	after, ok := httpapi.DecodeTimeCursor(c.Query("cursor"))
	if !ok {
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "cursor is not valid")
		return
	}
	q := Query{After: after, Limit: limit}
	switch c.Query("state") {
	case "":
	case string(StateWaiting):
		q.OnlyWaiting = true
	default:
		httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "state must be waiting")
		return
	}
	if raw := c.Query("run_id"); raw != "" {
		id, err := db.ParseUUID(raw)
		if err != nil {
			httpapi.AbortError(c, http.StatusBadRequest, "invalid_request", "run_id must be a UUID")
			return
		}
		q.RunID = id
	}
	by := httpapi.Caller(c)
	page, err := h.requests.List(c.Request.Context(), by, q)
	if err != nil {
		h.fail(c, "list action requests", err)
		return
	}
	body := listJSON{ActionRequests: make([]requestJSON, len(page.Requests))}
	for i, r := range page.Requests {
		body.ActionRequests[i] = jsonOf(by, r)
	}
	if page.Next != nil {
		next := httpapi.EncodeTimeCursor(page.Next.Time, page.Next.ID.String())
		body.NextCursor = &next
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) get(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	by := httpapi.Caller(c)
	r, err := h.requests.Get(c.Request.Context(), by, id)
	if err != nil {
		h.fail(c, "read an action request", err)
		return
	}
	c.JSON(http.StatusOK, jsonOf(by, r))
}

type decision func(ctx context.Context, by auth.Principal, id pgtype.UUID, digest string) (Request, error)

func (h *Handler) decide(action string, apply decision) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := httpapi.UUIDParam(c, "id")
		if !ok {
			return
		}
		var body struct {
			Digest string `json:"digest"`
		}
		if !httpapi.DecodeBody(c, &body, maxBodyBytes) {
			return
		}
		by := httpapi.Caller(c)
		r, err := apply(c.Request.Context(), by, id, body.Digest)
		if err != nil {
			h.fail(c, action, err)
			return
		}
		h.logger.InfoContext(c.Request.Context(), action, slog.String("actor_id", by.ID), slog.String("action_request_id", r.ID.String()), slog.String("state", string(r.State)))
		c.JSON(http.StatusOK, jsonOf(by, r))
	}
}

func (h *Handler) fail(c *gin.Context, action string, err error) {
	var refusal *lifecycle.Refusal
	switch {
	case clientgone.Handle(c, h.logger, action, err):
	case errors.As(err, &refusal):
		lifecycle.AbortRefusal(c, refusal)
	case errors.Is(err, ErrNotFound):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", ErrNotFound.Error())
	case errors.Is(err, ErrForbidden):
		httpapi.AbortError(c, http.StatusForbidden, "forbidden", ErrForbidden.Error())
	case errors.Is(err, ErrNotApprover):
		httpapi.AbortError(c, http.StatusForbidden, "approval_not_counted", ErrNotApprover.Error())
	case errors.Is(err, ErrChanged):
		httpapi.AbortError(c, http.StatusConflict, "action_changed", ErrChanged.Error())
	case errors.Is(err, inboundmcp.ErrActionStale):
		httpapi.AbortError(c, http.StatusConflict, "action_stale", inboundmcp.ErrActionStale.Error())
	default:
		h.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
		httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
	}
}
