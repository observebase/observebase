package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/observebase/observebase/internal/egress"
)

const (
	backChannelTimeout = 10 * time.Second
	idleBackChannel    = 90 * time.Second
)

type issuerRewrite struct {
	from, to *url.URL
	base     http.RoundTripper
}

func (t issuerRewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == t.from.Scheme && r.URL.Host == t.from.Host {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = t.to.Scheme, t.to.Host, ""
	}
	return t.base.RoundTrip(r)
}

func newBackChannelClient(issuer, internal *url.URL, dial egress.DialFunc) *http.Client {
	transport := &http.Transport{DialContext: egress.OrDirect(dial), ForceAttemptHTTP2: true, IdleConnTimeout: idleBackChannel}
	client := &http.Client{Timeout: backChannelTimeout, Transport: transport}
	if internal != nil {
		client.Transport = issuerRewrite{from: issuer, to: internal, base: transport}
	}
	return client
}

func (s *Service) backChannel(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, s.client)
}

var errNoIssuer = errors.New("no OIDC issuer is configured")

func (s *Service) oidcOn() bool {
	return s.cfg.IssuerURL != ""
}

func (s *Service) signInOn(ctx context.Context) bool {
	if s.oidcOn() {
		return true
	}
	_, offered := s.ssoLabel(ctx)
	return offered
}

func (s *Service) provider(ctx context.Context) (*oidc.Provider, error) {
	if !s.oidcOn() {
		return nil, errNoIssuer
	}
	s.providerMu.Lock()
	p := s.oidcProvider
	s.providerMu.Unlock()
	if p != nil {
		return p, nil
	}
	v, err, _ := s.discovery.Do("discovery", func() (any, error) {
		fetched, err := oidc.NewProvider(s.backChannel(context.WithoutCancel(ctx)), s.cfg.IssuerURL)
		if err != nil {
			return nil, err
		}
		var metadata struct {
			ScopesSupported []string `json:"scopes_supported"`
		}
		if err := fetched.Claims(&metadata); err != nil {
			return nil, err
		}
		s.providerMu.Lock()
		s.oidcProvider = fetched
		s.groupsScope = supportsGroupsScope(metadata.ScopesSupported)
		s.providerMu.Unlock()
		return fetched, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*oidc.Provider), nil
}

func (s *Service) oauthConfig(p *oidc.Provider) *oauth2.Config {
	scopes := []string{oidc.ScopeOpenID, "email", "profile"}
	s.providerMu.Lock()
	if s.groupsScope {
		scopes = append(scopes, "groups")
	}
	s.providerMu.Unlock()
	return &oauth2.Config{
		ClientID:     s.cfg.ClientID,
		ClientSecret: s.cfg.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  s.cfg.PublicURL.String() + "/api/v1/auth/callback",
		Scopes:       scopes,
	}
}
