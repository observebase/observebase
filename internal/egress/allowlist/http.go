package allowlist

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	maxBodyBytes = 4 << 10

	managedBySettings = "settings"
	managedByConfig   = "config"
)

type userJSON struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type entryJSON struct {
	Domain         string     `json:"domain"`
	AddedAt        *string    `json:"added_at"`
	AddedBy        *string    `json:"added_by"`
	FromConnection bool       `json:"from_connection"`
	UsedBy         []userJSON `json:"used_by"`
}

type listJSON struct {
	ManagedBy string      `json:"managed_by"`
	Domains   []entryJSON `json:"domains"`
}

func (s *Store) Register(api auth.Routes) {
	g := api.Group("/outbound-domains")
	g.GET("", auth.RoleEditor, auth.Read, auth.RequireUser, s.list)
	g.POST("", auth.RoleAdmin, auth.BrowserOnly, auth.RequireUser, s.add)
	g.DELETE("/:domain", auth.RoleAdmin, auth.BrowserOnly, auth.RequireUser, s.remove)
}

func (s *Store) refuseWhenLocked(c *gin.Context) bool {
	if !s.lock.Locked {
		return false
	}
	httpapi.AbortError(c, http.StatusConflict, "managed_by_config", "the outbound domains are set by OBSERVEBASE_OUTBOUND_DOMAINS and cannot be changed here")
	return true
}

func (s *Store) fail(c *gin.Context, action string, err error) {
	if clientgone.Handle(c, s.logger, action, err) {
		return
	}
	s.logger.ErrorContext(c.Request.Context(), action, logattrs.Failure("internal", err, slog.String("actor_id", httpapi.Caller(c).ID))...)
	httpapi.AbortError(c, http.StatusInternalServerError, "internal", "internal error")
}

func (s *Store) list(c *gin.Context) {
	if s.lock.Locked {
		entries := make([]entryJSON, 0, len(s.lock.Domains))
		for _, p := range s.lock.Domains {
			entries = append(entries, entryJSON{Domain: p.String(), UsedBy: []userJSON{}})
		}
		slices.SortFunc(entries, func(a, b entryJSON) int { return strings.Compare(a.Domain, b.Domain) })
		c.JSON(http.StatusOK, listJSON{ManagedBy: managedByConfig, Domains: entries})
		return
	}
	rows, err := s.db.Queries().ListOutboundDomains(c.Request.Context())
	if err != nil {
		s.fail(c, "list outbound domains", err)
		return
	}
	users, err := s.db.Queries().ListOutboundUsers(c.Request.Context())
	if err != nil {
		s.fail(c, "list outbound users", err)
		return
	}
	showUsers := httpapi.Caller(c).Role.AtLeast(auth.RoleAdmin)
	body := listJSON{ManagedBy: managedBySettings, Domains: make([]entryJSON, 0, len(rows))}
	for _, r := range rows {
		at := httpapi.FormatTime(r.CreatedAt.Time)
		entry := entryJSON{Domain: r.Domain, AddedAt: &at, FromConnection: r.ForConnection, UsedBy: []userJSON{}}
		if p, err := domains.ParsePattern(r.Domain); err == nil && showUsers {
			for _, u := range usersOf(users, p) {
				entry.UsedBy = append(entry.UsedBy, userJSON(u))
			}
		}
		if r.HasAuthor {
			name := r.CreatedByName
			entry.AddedBy = &name
		}
		body.Domains = append(body.Domains, entry)
	}
	c.JSON(http.StatusOK, body)
}

func (s *Store) add(c *gin.Context) {
	if s.refuseWhenLocked(c) {
		return
	}
	var req struct {
		Domain string `json:"domain"`
	}
	if !httpapi.DecodeBody(c, &req, maxBodyBytes) {
		return
	}
	pattern, err := domains.ParsePattern(req.Domain)
	if err != nil {
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "invalid_domain", err.Error())
		return
	}
	ctx := c.Request.Context()
	caller := httpapi.Caller(c)
	row, err := s.Add(ctx, caller, pattern)
	switch {
	case errors.Is(err, ErrTooMany):
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "too_many_domains", "at most 100 outbound domains can be allowed")
		return
	case errors.Is(err, ErrExists):
		s.claim(c, pattern)
		return
	case err != nil:
		s.fail(c, "allow outbound domain", err)
		return
	}
	s.logger.InfoContext(ctx, "allowed an outbound domain", slog.String("actor_id", caller.ID), slog.String("domain", row.Domain))
	at := httpapi.FormatTime(row.CreatedAt.Time)
	by := row.CreatedByName
	c.JSON(http.StatusCreated, entryJSON{Domain: row.Domain, AddedAt: &at, AddedBy: &by, FromConnection: row.ForConnection, UsedBy: []userJSON{}})
}

func (s *Store) claim(c *gin.Context, pattern domains.Pattern) {
	ctx := c.Request.Context()
	row, claimed, err := s.Claim(ctx, pattern)
	switch {
	case err != nil:
		s.fail(c, "allow outbound domain", err)
	case !claimed:
		httpapi.AbortError(c, http.StatusConflict, "domain_exists", "that domain is already allowed")
	default:
		s.logger.InfoContext(ctx, "kept a connection's outbound domain", slog.String("actor_id", httpapi.Caller(c).ID), slog.String("domain", row.Domain))
		at := httpapi.FormatTime(row.CreatedAt.Time)
		by := row.CreatedByName
		c.JSON(http.StatusOK, entryJSON{Domain: row.Domain, AddedAt: &at, AddedBy: &by, FromConnection: row.ForConnection, UsedBy: []userJSON{}})
	}
}

func (s *Store) remove(c *gin.Context) {
	if s.refuseWhenLocked(c) {
		return
	}
	pattern, err := domains.ParsePattern(c.Param("domain"))
	if err != nil {
		httpapi.AbortError(c, http.StatusUnprocessableEntity, "invalid_domain", err.Error())
		return
	}
	ctx := c.Request.Context()
	removed, err := s.Remove(ctx, httpapi.Caller(c), pattern)
	if err != nil {
		s.fail(c, "remove outbound domain", err)
		return
	}
	if !removed {
		httpapi.AbortError(c, http.StatusNotFound, "not_found", "domain is not allowed")
		return
	}
	s.logger.InfoContext(ctx, "removed an outbound domain", slog.String("actor_id", httpapi.Caller(c).ID), slog.String("domain", pattern.String()))
	c.Status(http.StatusNoContent)
}
