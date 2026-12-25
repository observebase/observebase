package auth

import (
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/workspace"
)

type instanceResponse struct {
	PublicURL         string   `json:"public_url"`
	MCPURL            string   `json:"mcp_url"`
	OIDCIssuerURL     string   `json:"oidc_issuer_url"`
	OIDCProviderName  string   `json:"oidc_provider_name"`
	AllowedDomains    []string `json:"allowed_email_domains"`
	AnyEmailDomain    bool     `json:"any_email_domain"`
	SessionTTLSeconds int64    `json:"session_ttl_seconds"`
	Version           string   `json:"version"`
	WorkspaceMode     string   `json:"workspace_mode"`
}

func (s *Service) instance(c *gin.Context) {
	domains, anyDomain, providerName := []string{}, false, ""
	if s.signInOn(c.Request.Context()) {
		anyDomain, providerName = s.cfg.AllowAnyEmailDomain, s.cfg.ProviderName
		if !anyDomain {
			domains = append(domains, s.cfg.AllowedEmailDomains...)
		}
	}
	c.JSON(http.StatusOK, instanceResponse{
		PublicURL:         s.cfg.PublicURL.String(),
		MCPURL:            s.mcpURL(c).String(),
		OIDCIssuerURL:     s.issuerWithoutUserInfo(),
		OIDCProviderName:  providerName,
		AllowedDomains:    domains,
		AnyEmailDomain:    anyDomain,
		SessionTTLSeconds: int64(s.cfg.SessionTTL / time.Second),
		Version:           s.cfg.Version,
		WorkspaceMode:     s.workspaceMode(),
	})
}

func (s *Service) mcpURL(c *gin.Context) *url.URL {
	if named, ok := workspace.Named(c.Request.Context()); ok {
		return s.cfg.PublicURL.JoinPath(named.Base(), "mcp") //nolint:gosec // the segment is a stored workspace slug
	}
	return s.cfg.PublicURL.JoinPath("mcp")
}

func (s *Service) issuerWithoutUserInfo() string {
	u, err := url.Parse(s.cfg.IssuerURL)
	if err != nil {
		return ""
	}
	u.User = nil

	return u.String()
}

func (s *Service) workspaceMode() string {
	if s.cfg.Multi {
		return "multi"
	}
	return "single"
}
