package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const (
	SignInCallbackPath = "/api/v1/auth/sso/callback"
	ssoLoginPath       = "/api/v1/auth/sso/login"

	ssoStateField   = "RelayState"
	ssoPrefix       = "sso:"
	maxSSOBodyBytes = 1 << 20
)

type SignInAttempt struct {
	State string
	Nonce string
}

type SignInIdentity struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Groups        []string
	GroupsLeftOut bool
}

type SignInProvider interface {
	Label(ctx context.Context) (label string, offered bool)
	Begin(ctx context.Context, attempt SignInAttempt) (redirectURL string, err error)
	Finish(ctx context.Context, attempt SignInAttempt, answer *http.Request) (SignInIdentity, error)
}

func (s *Service) SignInWith(provider SignInProvider) {
	s.sso = provider
}

func (s *Service) LogSignIn(ctx context.Context) {
	_, sso := s.ssoLabel(ctx)
	switch {
	case !s.signInOn(ctx):
		s.logger.WarnContext(ctx, "no identity provider is set; an Admin signs in with a one-time link from observebase-server sign-in-link, and tools with service-account keys")
	case sso && !s.cfg.AllowAnyEmailDomain && len(s.cfg.AllowedEmailDomains) == 0:
		s.logger.WarnContext(ctx, "single sign-on refuses every account; set OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS")
	}
}

func (s *Service) mountSSO(authRoutes *gin.RouterGroup) {
	if s.sso == nil {
		return
	}
	authRoutes.GET("/sso/login", s.ssoLogin)
	authRoutes.POST("/sso/callback", s.ssoCallback)
}

func (s *Service) ssoLabel(ctx context.Context) (string, bool) {
	if s.sso == nil {
		return "", false
	}
	return s.sso.Label(ctx)
}

func (s *Service) loginWithoutOIDC(c *gin.Context) {
	if _, offered := s.ssoLabel(c.Request.Context()); !offered {
		refuseLogin(c, "sign_in_off")
		return
	}
	c.Redirect(http.StatusFound, ssoLoginPath+"?"+url.Values{"return_to": {c.Query("return_to")}}.Encode())
}

func ssoStateHash(state string) []byte {
	return opaquetoken.Hash(ssoPrefix + state)
}

func (s *Service) ssoLogin(c *gin.Context) {
	ctx := c.Request.Context()
	if _, offered := s.ssoLabel(ctx); !offered {
		refuseLogin(c, "sign_in_off")
		return
	}
	secrets, ok := s.startLogin(c, ssoStateHash)
	if !ok {
		return
	}
	redirectURL, err := s.sso.Begin(ctx, SignInAttempt{State: secrets.state, Nonce: secrets.nonce})
	if err != nil {
		s.logger.WarnContext(ctx, "single sign-on could not start", logattrs.Failure("sso_unavailable", err)...)
		refuseLogin(c, "unavailable")
		return
	}
	s.setSSOLoginCookie(c, secrets.state)
	c.Redirect(http.StatusFound, redirectURL)
}

func (s *Service) setSSOLoginCookie(c *gin.Context, state string) {
	cookie := BrowserCookie(s.loginCookie, state, int(loginStateTTL.Seconds()), s.secureCookies) //nolint:gosec // SameSite=None is set only together with Secure
	if s.secureCookies {
		cookie.SameSite = http.SameSiteNoneMode
	}
	http.SetCookie(c.Writer, cookie)
}

func (s *Service) ssoCallback(c *gin.Context) {
	ctx := c.Request.Context()
	if _, offered := s.ssoLabel(ctx); !offered {
		refuseLogin(c, "sign_in_off")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSSOBodyBytes)
	state := c.Request.PostFormValue(ssoStateField)
	if !s.takeLoginCookie(c, state) {
		s.refuse(c, &loginFailure{code: "state_mismatch"})
		return
	}
	stored, err := s.queries.ConsumeLoginState(ctx, ssoStateHash(state))
	if errors.Is(err, pgx.ErrNoRows) {
		s.refuse(c, &loginFailure{code: "state_mismatch"})
		return
	}
	if err != nil {
		s.refuse(c, &loginFailure{code: "internal", err: err})
		return
	}
	answered, err := s.sso.Finish(ctx, SignInAttempt{State: state, Nonce: stored.Nonce}, c.Request)
	if err != nil {
		s.refuse(c, &loginFailure{code: "invalid_token", err: err})
		return
	}
	if answered.Issuer == "" || answered.Subject == "" {
		s.refuse(c, &loginFailure{code: "invalid_token", reason: "identity_incomplete"})
		return
	}
	if failure := s.emailRefusal(answered.Email, answered.EmailVerified); failure != nil {
		s.refuse(c, failure)
		return
	}
	if failure := s.groupsRefusal(answered.Email, answered.EmailVerified, answered.GroupsLeftOut); failure != nil {
		s.refuse(c, failure)
		return
	}
	token, failure := s.signIn(ctx, identity{
		Issuer:        ssoPrefix + answered.Issuer,
		Subject:       answered.Subject,
		Email:         answered.Email,
		EmailVerified: answered.EmailVerified,
		Name:          displayName(answered.Name),
		Groups:        keptGroups(answered.Groups),
	})
	if failure != nil {
		s.refuse(c, failure)
		return
	}
	s.openSession(c, token, nil)
	c.Redirect(http.StatusSeeOther, stored.ReturnTo)
}
