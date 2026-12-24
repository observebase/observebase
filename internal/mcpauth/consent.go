package mcpauth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	tooManyGrantsMessage  = "You have 20 connected agents. Disconnect one in Preferences, under Connected agents, then try again."
	wrongWorkspaceMessage = "This agent asked to connect to another workspace. Approve it from that workspace."
)

var errTooManyGrants = errors.New("too many connected agents")

type clientJSON struct {
	ID           string  `json:"id"`
	Name         *string `json:"name"`
	RegisteredAt string  `json:"registered_at"`
	RedirectHost string  `json:"redirect_host"`
	Local        bool    `json:"local"`
}

type userJSON struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Role  *string `json:"role"`
}

type requestJSON struct {
	ID            string     `json:"id"`
	Client        clientJSON `json:"client"`
	User          userJSON   `json:"user"`
	Workspace     *string    `json:"workspace"`
	ReplacesGrant bool       `json:"replaces_grant"`
	ExpiresAt     string     `json:"expires_at"`
}

type redirectJSON struct {
	RedirectTo string `json:"redirect_to"`
}

func (s *Server) Register(api auth.Routes) {
	api.GET("/oauth/requests/:id", auth.RoleSignedIn, auth.BrowserOnly, auth.RequireUser, s.getRequest)
	api.POST("/oauth/requests/:id/approve", auth.RoleViewer, auth.BrowserOnly, auth.RequireUser, s.approveRequest)
	api.POST("/oauth/requests/:id/deny", auth.RoleSignedIn, auth.BrowserOnly, auth.RequireUser, s.denyRequest)
	api.GET("/me/grants", auth.RoleViewer, auth.Read, auth.RequireUser, s.listMyGrants)
	api.PATCH("/me/grants/:id", auth.RoleViewer, auth.BrowserOnly, auth.RequireUser, s.updateMine)
	api.DELETE("/me/grants/:id", auth.RoleViewer, auth.BrowserOnly, auth.RequireUser, s.disconnectMine)
	api.GET("/grants", auth.RoleAdmin, auth.Read, auth.RequireUser, s.listAllGrants)
	api.DELETE("/grants/:id", auth.RoleAdmin, auth.BrowserOnly, auth.RequireUser, s.disconnectAny)
}

func requestID(c *gin.Context) (pgtype.UUID, bool) {
	id, err := db.ParseUUID(c.Param("id"))
	if err != nil {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "connection request not found")
		return pgtype.UUID{}, false
	}
	return id, true
}

func (s *Server) boundRequest(c *gin.Context, action string) (dbsqlc.GetOAuthRequestRow, []byte, bool) {
	id, ok := requestID(c)
	if !ok {
		return dbsqlc.GetOAuthRequestRow{}, nil, false
	}
	row, err := s.db.Queries().GetOAuthRequest(c.Request.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "connection request not found")
		return dbsqlc.GetOAuthRequestRow{}, nil, false
	}
	if err != nil {
		s.abortInternal(c, action, err)
		return dbsqlc.GetOAuthRequestRow{}, nil, false
	}
	browser := s.browser.hash(c.Request)
	if !sameBrowser(row.BrowserHash, browser) {
		s.logger.WarnContext(c.Request.Context(), "oauth request opened in another browser", slog.String("user_id", httpapi.Caller(c).ID), slog.String("client_id", row.ClientID))
		httpapi.AbortError(c, http.StatusForbidden, "browser_mismatch", otherBrowserMessage)
		return dbsqlc.GetOAuthRequestRow{}, nil, false
	}
	return row, browser, true
}

func (s *Server) getRequest(c *gin.Context) {
	caller := httpapi.Caller(c)
	userID, err := db.ParseUUID(caller.ID)
	if err != nil {
		s.abortInternal(c, "read connection request", err)
		return
	}
	row, _, ok := s.boundRequest(c, "read connection request")
	if !ok {
		return
	}
	replaces, err := s.db.Queries().HasLiveOAuthGrant(c.Request.Context(), dbsqlc.HasLiveOAuthGrantParams{ClientID: row.ClientID, UserID: userID})
	if err != nil {
		s.abortInternal(c, "read connection request", err)
		return
	}
	c.JSON(http.StatusOK, requestJSON{
		ID: row.ID.String(),
		Client: clientJSON{
			ID:           row.ClientID,
			Name:         displayName(row.ClientName),
			RegisteredAt: httpapi.FormatTime(row.ClientRegisteredAt.Time),
			RedirectHost: redirectHost(row.RedirectUri),
			Local:        isLoopback(row.RedirectUri),
		},
		User:          userJSON{ID: caller.ID, Name: caller.Name, Email: caller.Email, Role: present(string(caller.Delegated().Role))},
		Workspace:     present(s.requestSlug(row.Resource)),
		ReplacesGrant: replaces,
		ExpiresAt:     httpapi.FormatTime(row.ExpiresAt.Time),
	})
}

func present(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) requestSlug(resource string) string {
	slug, _ := s.resourceSlug(resource)
	return slug
}

func (s *Server) approvesHere(ctx context.Context, resource string) bool {
	slug := s.requestSlug(resource)
	if slug == "" {
		return true
	}
	named, served := s.served.BySlug(slug)
	current, _ := workspace.From(ctx)
	return served && named == current
}

func displayName(stored pgtype.Text) *string {
	if !stored.Valid {
		return nil
	}
	name := actor.ClientName(stored.String)
	return &name
}

func (s *Server) approveRequest(c *gin.Context) {
	caller := httpapi.Caller(c)
	userID, err := db.ParseUUID(caller.ID)
	if err != nil {
		s.abortInternal(c, "approve connection request", err)
		return
	}
	pending, browser, ok := s.boundRequest(c, "approve connection request")
	if !ok {
		return
	}
	if !s.approvesHere(c.Request.Context(), pending.Resource) {
		httpapi.AbortError(c, http.StatusConflict, "wrong_workspace", wrongWorkspaceMessage)
		return
	}
	var redirectTo, clientID string
	err = s.db.InTx(c.Request.Context(), func(q *dbsqlc.Queries) error {
		req, err := q.ConsumeOAuthRequest(c.Request.Context(), dbsqlc.ConsumeOAuthRequestParams{ID: pending.ID, BrowserHash: browser})
		if err != nil {
			return err
		}
		clientID = req.ClientID
		if err := takeGrantSlot(c.Request.Context(), q, userID, req.ClientID); err != nil {
			return err
		}
		code, hash, err := opaquetoken.New(opaquetoken.OAuthCodePrefix)
		if err != nil {
			return err
		}
		err = q.CreateOAuthCode(c.Request.Context(), dbsqlc.CreateOAuthCodeParams{
			CodeHash:      hash,
			ClientID:      req.ClientID,
			UserID:        userID,
			RedirectUri:   req.RedirectUri,
			CodeChallenge: req.CodeChallenge,
			Resource:      req.Resource,
			ExpiresAt:     pgtype.Timestamptz{Time: time.Now().Add(codeTTL), Valid: true},
		})
		if err != nil {
			return err
		}
		values := url.Values{"code": {code}, "iss": {s.issuer}}
		if req.State != "" {
			values.Set("state", req.State)
		}
		redirectTo = appendQuery(req.RedirectUri, values)
		return nil
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "connection request not found")
	case errors.Is(err, errTooManyGrants):
		httpapi.AbortError(c, http.StatusConflict, "too_many_grants", tooManyGrantsMessage)
	case err != nil:
		s.abortInternal(c, "approve connection request", err)
	default:
		s.logger.InfoContext(c.Request.Context(), "oauth request approved", slog.String("user_id", caller.ID), slog.String("client_id", clientID))
		c.JSON(http.StatusOK, redirectJSON{RedirectTo: redirectTo})
	}
}

func takeGrantSlot(ctx context.Context, q *dbsqlc.Queries, userID pgtype.UUID, clientID string) error {
	if err := q.LockOAuthUser(ctx, userID); err != nil {
		return err
	}
	slots, err := q.CountOAuthSlots(ctx, userID)
	if err != nil {
		return err
	}
	holds, err := q.HoldsOAuthSlot(ctx, dbsqlc.HoldsOAuthSlotParams{ClientID: clientID, UserID: userID})
	if err != nil {
		return err
	}
	if slots >= maxLiveGrantsPerUser && !holds {
		return errTooManyGrants
	}
	return nil
}

func (s *Server) denyRequest(c *gin.Context) {
	pending, browser, ok := s.boundRequest(c, "deny connection request")
	if !ok {
		return
	}
	req, err := s.db.Queries().ConsumeOAuthRequest(c.Request.Context(), dbsqlc.ConsumeOAuthRequestParams{ID: pending.ID, BrowserHash: browser})
	if errors.Is(err, pgx.ErrNoRows) {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "connection request not found")
		return
	}
	if err != nil {
		s.abortInternal(c, "deny connection request", err)
		return
	}
	values := url.Values{"error": {"access_denied"}, "iss": {s.issuer}}
	if req.State != "" {
		values.Set("state", req.State)
	}
	c.JSON(http.StatusOK, redirectJSON{RedirectTo: appendQuery(req.RedirectUri, values)})
}

func (s *Server) abortInternal(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, s.logger, action, err) {
		return
	}
	s.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}
