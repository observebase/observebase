package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/oauth2"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/loginstates"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/ratelimit"
)

const (
	loginStateTTL                = 10 * time.Minute
	maxLoginStates               = 10000
	loginsPerAddressPerMinute    = 30
	keyMissesPerAddressPerMinute = 30
	maxReturnToSize              = 2048

	maxDisplayNameRunes = 256
	maxEmailBytes       = 254
)

var oauthErrorPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

type loginFailure struct {
	code          string
	reason        string
	err           error
	attrs         []any
	target        audit.Target
	providerError string
}

func (f *loginFailure) providerErrorCode() string {
	if oauthErrorPattern.MatchString(f.providerError) {
		return f.providerError
	}
	var retrieveErr *oauth2.RetrieveError
	if errors.As(f.err, &retrieveErr) && oauthErrorPattern.MatchString(retrieveErr.ErrorCode) {
		return retrieveErr.ErrorCode
	}
	return ""
}

func (f *loginFailure) result() audit.Result {
	result := audit.Result{Action: "auth.login_failed", Outcome: f.outcome(), Reason: f.code, Target: f.target}
	if code := f.providerErrorCode(); code != "" {
		result.Data = map[string]any{"provider_error": code}
	}
	return result
}

func refuseLogin(c *gin.Context, code string) {
	audit.Conclude(c.Request.Context(), (&loginFailure{code: code}).result())
	c.Redirect(http.StatusFound, loginErrorPath(code))
}

func (f *loginFailure) outcome() audit.Outcome {
	switch f.code {
	case "internal", "unavailable", "exchange_failed":
		return audit.OutcomeFailed
	}
	return audit.OutcomeDenied
}

func (s *Service) login(c *gin.Context) {
	ctx := c.Request.Context()
	provider, err := s.provider(ctx)
	if errors.Is(err, errNoIssuer) {
		s.loginWithoutOIDC(c)
		return
	}
	if err != nil {
		s.logger.WarnContext(ctx, "oidc discovery failed", logattrs.Failure("oidc_unavailable", err)...)
		refuseLogin(c, "unavailable")
		return
	}

	secrets, ok := s.startLogin(c, opaquetoken.Hash)
	if !ok {
		return
	}
	s.setCookie(c, s.loginCookie, secrets.state, int(loginStateTTL.Seconds()))
	authURL := s.oauthConfig(provider).AuthCodeURL(secrets.state, oidc.Nonce(secrets.nonce), oauth2.S256ChallengeOption(secrets.verifier))
	c.Redirect(http.StatusFound, authURL)
}

type loginSecrets struct {
	state, nonce, verifier string
}

func (s *Service) startLogin(c *gin.Context, hashOf func(string) []byte) (loginSecrets, bool) {
	ctx := c.Request.Context()
	if !s.loginLimit.Allow(c.Request.Context(), loginAddress(c)) {
		refuseLogin(c, "too_many_sign_ins")
		return loginSecrets{}, false
	}

	returnTo := safeReturnTo(c.Query("return_to"))
	secrets, err := newLoginSecrets()
	if err != nil {
		s.logger.ErrorContext(ctx, "generate login state", logattrs.Failure("login_state_failed", err)...)
		refuseLogin(c, "internal")
		return loginSecrets{}, false
	}
	stateHash := hashOf(secrets.state)
	var stored int64
	err = loginstates.Draft{Kind: loginstates.KindOIDC, StateHash: stateHash}.Check()
	if err == nil {
		stored, err = s.queries.CreateLoginState(ctx, dbsqlc.CreateLoginStateParams{
			StateHash:      stateHash,
			Nonce:          secrets.nonce,
			CodeVerifier:   secrets.verifier,
			ReturnTo:       returnTo,
			ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(loginStateTTL), Valid: true},
			MaxOutstanding: maxLoginStates,
		})
	}
	if err == nil && stored == 0 {
		s.logger.WarnContext(ctx, "too many pending logins; refusing a new one", slog.Int("limit", maxLoginStates))
		refuseLogin(c, "unavailable")
		return loginSecrets{}, false
	}
	if err != nil {
		if clientgone.Handle(c, s.logger, "store login state", err) {
			return loginSecrets{}, false
		}
		s.logger.ErrorContext(ctx, "store login state", logattrs.Failure("login_state_failed", err)...)
		refuseLogin(c, "internal")
		return loginSecrets{}, false
	}
	return secrets, true
}

func loginAddress(c *gin.Context) string {
	addr, err := netip.ParseAddr(c.ClientIP())
	if err != nil {
		return ratelimit.ClientKey(netip.Addr{})
	}
	return ratelimit.ClientKey(addr)
}

func newLoginSecrets() (loginSecrets, error) {
	state, _, err := opaquetoken.New("")
	if err != nil {
		return loginSecrets{}, err
	}
	nonce, _, err := opaquetoken.New("")
	if err != nil {
		return loginSecrets{}, err
	}
	return loginSecrets{state: state, nonce: nonce, verifier: oauth2.GenerateVerifier()}, nil
}

func (s *Service) takeLoginCookie(c *gin.Context, state string) bool {
	cookie, err := c.Request.Cookie(s.loginCookie)
	s.clearCookie(c, s.loginCookie)
	return err == nil && state != "" && subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) == 1
}

func (s *Service) callback(c *gin.Context) {
	ctx := c.Request.Context()
	if !s.oidcOn() {
		refuseLogin(c, "sign_in_off")
		return
	}
	state := c.Query("state")
	if !s.takeLoginCookie(c, state) {
		s.refuse(c, &loginFailure{code: "state_mismatch"})
		return
	}
	stored, err := s.queries.ConsumeLoginState(ctx, opaquetoken.Hash(state))
	if errors.Is(err, pgx.ErrNoRows) {
		s.refuse(c, &loginFailure{code: "state_mismatch"})
		return
	}
	if err != nil {
		s.refuse(c, &loginFailure{code: "internal", err: err})
		return
	}
	if c.Query("error") != "" {
		s.refuse(c, &loginFailure{code: "access_denied", providerError: c.Query("error")})
		return
	}

	token, failure := s.completeLogin(c, stored)
	if failure != nil {
		s.refuse(c, failure)
		return
	}
	s.openSession(c, token, nil)
	c.Redirect(http.StatusFound, stored.ReturnTo)
}

func (s *Service) openSession(c *gin.Context, token string, data map[string]any) {
	ctx := c.Request.Context()
	s.concludeSignIn(ctx, token, data)
	if old, err := c.Request.Cookie(s.sessionCookie); err == nil && old.Value != "" {
		if err := s.queries.DeleteSession(ctx, opaquetoken.Hash(old.Value)); err != nil {
			s.logger.WarnContext(ctx, "delete previous session", logattrs.Failure("session_cleanup_failed", err)...)
		}
	}
	s.setCookie(c, s.sessionCookie, token, int(s.cfg.SessionTTL.Seconds()))
}

func (s *Service) concludeSignIn(ctx context.Context, token string, data map[string]any) {
	row, err := s.queries.GetSessionUser(ctx, dbsqlc.GetSessionUserParams{TokenHash: opaquetoken.Hash(token), Kind: sessionBrowser})
	if err != nil {
		s.logger.WarnContext(ctx, "read the new session for the audit trail", logattrs.Failure("session_lookup_failed", err)...)
		return
	}
	s.sessionPrincipalOf(ctx, row, audit.AuthSession)
	audit.Conclude(ctx, audit.Result{Action: "auth.login", Outcome: audit.OutcomeSuccess, Target: audit.Target{Kind: "session", ID: row.SessionID.String()}, Data: data})
}

func (s *Service) completeLogin(c *gin.Context, stored dbsqlc.ConsumeLoginStateRow) (string, *loginFailure) {
	ctx := c.Request.Context()
	provider, err := s.provider(ctx)
	if err != nil {
		return "", &loginFailure{code: "unavailable", err: err}
	}
	oauthToken, err := s.oauthConfig(provider).Exchange(s.backChannel(ctx), c.Query("code"), oauth2.VerifierOption(stored.CodeVerifier))
	if err != nil {
		return "", &loginFailure{code: "exchange_failed", err: err}
	}
	rawIDToken, _ := oauthToken.Extra("id_token").(string)
	if rawIDToken == "" {
		return "", &loginFailure{code: "invalid_token", reason: "id_token_missing"}
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: s.cfg.ClientID}).Verify(s.backChannel(ctx), rawIDToken)
	if err != nil {
		return "", &loginFailure{code: "invalid_token", err: err}
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(stored.Nonce)) != 1 {
		return "", &loginFailure{code: "invalid_token", reason: "nonce_mismatch"}
	}

	var claims struct {
		Email         string          `json:"email"`
		EmailVerified bool            `json:"email_verified"`
		Name          string          `json:"name"`
		Groups        json.RawMessage `json:"groups"`
		ClaimNames    json.RawMessage `json:"_claim_names"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return "", &loginFailure{code: "invalid_token", err: err}
	}
	if failure := s.emailRefusal(claims.Email, claims.EmailVerified); failure != nil {
		return "", failure
	}
	if failure := s.groupsRefusal(claims.Email, claims.EmailVerified, groupsLeftOut(claims.ClaimNames)); failure != nil {
		return "", failure
	}

	return s.signIn(ctx, identity{
		Issuer:        idToken.Issuer,
		Subject:       idToken.Subject,
		Email:         claims.Email,
		EmailVerified: claims.EmailVerified,
		Name:          displayName(claims.Name),
		Groups:        groupsClaim(claims.Groups),
	})
}

type identity struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Groups        []string
}

func (s *Service) signIn(ctx context.Context, id identity) (string, *loginFailure) {
	user, err := s.registerUser(ctx, id)
	if err != nil {
		return "", &loginFailure{code: "internal", err: err}
	}
	if user.DeactivatedAt.Valid {
		return "", &loginFailure{code: "account_deactivated", attrs: []any{slog.String("user_id", user.ID.String())}, target: audit.Target{Kind: "user", ID: user.ID.String()}}
	}
	token, hash, err := opaquetoken.New("")
	if err != nil {
		return "", &loginFailure{code: "internal", err: err}
	}
	err = s.queries.CreateSession(ctx, dbsqlc.CreateSessionParams{
		TokenHash: hash,
		UserID:    user.ID,
		ExpiresAt: s.sessionExpiry(),
	})
	if err != nil {
		return "", &loginFailure{code: "internal", err: err}
	}
	return token, nil
}

func (s *Service) sessionExpiry() pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: time.Now().Add(s.cfg.SessionTTL), Valid: true}
}

func displayName(raw string) string {
	return truncateRunes(strings.ReplaceAll(raw, "\x00", ""), maxDisplayNameRunes)
}

const firstUserIndex = "users_first_user_idx"

func (s *Service) registerUser(ctx context.Context, id identity) (dbsqlc.UpsertUserRow, error) {
	var user dbsqlc.UpsertUserRow
	attempt := func() error {
		return s.inTx(ctx, func(q *dbsqlc.Queries) error {
			if id.EmailVerified {
				if err := q.MoveLinkUserToProvider(ctx, dbsqlc.MoveLinkUserToProviderParams{OidcIssuer: id.Issuer, OidcSubject: id.Subject, LinkIssuer: linkIssuer, Email: id.Email}); err != nil {
					return err
				}
			}
			var err error
			user, err = s.settleUser(ctx, q, id)
			return err
		})
	}
	err := attempt()
	var pgErr *pgconn.PgError
	if isUniqueViolation(err) && errors.As(err, &pgErr) && pgErr.ConstraintName == firstUserIndex {
		err = attempt()
	}
	if err == nil && s.cfg.Multi && !user.DeactivatedAt.Valid {
		s.joinServedWorkspaces(ctx, user, id)
	}
	return user, err
}

func (s *Service) settleUser(ctx context.Context, q *dbsqlc.Queries, id identity) (dbsqlc.UpsertUserRow, error) {
	user, err := q.UpsertUser(ctx, dbsqlc.UpsertUserParams{
		OidcIssuer:  id.Issuer,
		OidcSubject: id.Subject,
		Email:       id.Email,
		Name:        id.Name,
		Groups:      id.Groups,
	})
	if err != nil || user.DeactivatedAt.Valid {
		return user, err
	}
	current := RoleSource(user.InstallSuperuserSource.String)
	if err := s.settleInstallSuperuser(ctx, q, user.ID, InstallSuperuserInputs{Email: user.Email, EmailTrusted: id.EmailVerified, FirstUser: user.FirstUser, Current: current}); err != nil {
		return user, err
	}
	if s.cfg.Multi {
		return user, nil
	}
	return user, s.joinWorkspace(ctx, q, user, id)
}

func (s *Service) joinWorkspace(ctx context.Context, q *dbsqlc.Queries, user dbsqlc.UpsertUserRow, id identity) error {
	if id.EmailVerified && (user.Inserted || s.cfg.Multi) {
		manual, err := q.AcceptInvite(ctx, dbsqlc.AcceptInviteParams{ID: user.ID, Email: id.Email})
		if errors.Is(err, pgx.ErrNoRows) {
			manual, err = q.AcceptInviteOfMember(ctx, dbsqlc.AcceptInviteOfMemberParams{ID: user.ID, Email: id.Email})
		}
		switch {
		case err == nil:
			s.logger.InfoContext(ctx, "invite accepted", slog.String("user_id", user.ID.String()), slog.String("role", manual.String))
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
	}
	return s.assignRole(ctx, q, user, id.Groups, id.EmailVerified)
}

func (s *Service) emailRefusal(email string, verified bool) *loginFailure {
	if failure := emailFailure(email); failure != nil {
		return failure
	}
	if s.cfg.AllowAnyEmailDomain || emailAllowed(email, verified, s.cfg.AllowedEmailDomains) {
		return nil
	}
	reason := "domain_not_allowed"
	if !verified {
		reason = "email_unverified"
	}
	return &loginFailure{code: "email_not_allowed", reason: reason, attrs: []any{slog.String("email_domain", emailDomain(email))}}
}

func (s *Service) groupsRefusal(email string, verified, leftOut bool) *loginFailure {
	listedAdmin := verified && s.cfg.RolePolicy.listsAdmin(email)
	if leftOut && !listedAdmin && len(s.cfg.RolePolicy.GroupRoles) > 0 {
		return &loginFailure{code: "groups_left_out"}
	}
	return nil
}

func emailFailure(email string) *loginFailure {
	switch {
	case email == "":
		return &loginFailure{code: "email_missing"}
	case len(email) > maxEmailBytes:
		return &loginFailure{code: "email_not_allowed", reason: "email_too_long"}
	case strings.ContainsFunc(email, unicode.IsControl):
		return &loginFailure{code: "email_not_allowed", reason: "email_invalid"}
	}
	return nil
}

func truncateRunes(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
	}
	return s
}

func (s *Service) refuse(c *gin.Context, f *loginFailure) {
	audit.Conclude(c.Request.Context(), f.result())
	if f.err != nil && clientgone.Handle(c, s.logger, "sign-in", f.err) {
		return
	}
	attrs := []any{slog.String("error_code", f.code)}
	if f.reason != "" {
		attrs = append(attrs, slog.String("reason", f.reason))
	}
	if f.err != nil {
		attrs = append(attrs, logattrs.Safe(f.err)...)
		if code := f.providerErrorCode(); code != "" {
			attrs = append(attrs, slog.String("oauth_error", code))
		}
	}
	attrs = append(attrs, f.attrs...)
	msg := "sign-in failed"
	if f.code == "email_not_allowed" || f.code == "account_deactivated" || f.code == "groups_left_out" {
		msg = "sign-in refused"
	}
	s.logger.WarnContext(c.Request.Context(), msg, attrs...)
	c.Redirect(http.StatusFound, loginErrorPath(f.code))
}

func (s *Service) logout(c *gin.Context) {
	if err := s.csrf.Check(c.Request); err != nil {
		rejectCrossOrigin(c)
		return
	}
	if cookie, err := c.Request.Cookie(s.sessionCookie); err == nil && cookie.Value != "" {
		if row, ok, err := s.sessionRow(c.Request); err == nil && ok {
			s.sessionPrincipalOf(c.Request.Context(), row, audit.AuthSession)
		}
		if err := s.queries.DeleteSession(c.Request.Context(), opaquetoken.Hash(cookie.Value)); err != nil {
			if clientgone.Handle(c, s.logger, "delete session", err) {
				return
			}
			s.logger.ErrorContext(c.Request.Context(), "delete session", logattrs.Failure("session_delete_failed", err)...)
			abortError(c, http.StatusInternalServerError, "internal", "internal error")
			return
		}
	}
	s.ClearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

func (s *Service) session(c *gin.Context) {
	p, ok, err := s.sessionPrincipal(c)
	if err != nil {
		if clientgone.Handle(c, s.logger, "resolve session", err) {
			return
		}
		s.logger.ErrorContext(c.Request.Context(), "resolve session", logattrs.Failure("session_lookup_failed", err)...)
		abortError(c, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	if !ok {
		signedOut := gin.H{"authenticated": false, "sign_in_off": !s.signInOn(c.Request.Context())}
		if label, offered := s.ssoLabel(c.Request.Context()); offered {
			signedOut["sso_label"] = label
			if !s.oidcOn() {
				signedOut["sso_only"] = true
			}
		}
		c.JSON(http.StatusOK, signedOut)
		return
	}
	c.JSON(http.StatusOK, sessionResponse{Authenticated: true, Principal: p, Preferences: s.preferencesOf(c.Request.Context(), p)})
}

type sessionResponse struct {
	Authenticated bool         `json:"authenticated"`
	Principal     Principal    `json:"principal"`
	Preferences   *Preferences `json:"preferences,omitempty"`
}

type meResponse struct {
	Principal
	Preferences  *Preferences `json:"preferences,omitempty"`
	BuiltinAgent bool         `json:"builtin_agent"`
	Studio       bool         `json:"studio"`
	Features

	GrantsAuditor bool `json:"grants_auditor,omitempty"`
}

func (s *Service) me(c *gin.Context) {
	ctx := c.Request.Context()
	p, _ := FromContext(ctx)
	builtinAgent := s.cfg.BuiltinAgent != nil && s.cfg.BuiltinAgent(ctx)
	me := meResponse{Principal: p, Preferences: s.preferencesOf(ctx, p), BuiltinAgent: builtinAgent, Studio: builtinAgent, GrantsAuditor: s.auditorOffered && p.InstallSuperuser}
	if s.cfg.Features != nil {
		me.Features = s.cfg.Features(ctx)
	}
	c.JSON(http.StatusOK, me)
}

func (s *Service) setCookie(c *gin.Context, name, value string, maxAge int) {
	http.SetCookie(c.Writer, BrowserCookie(name, value, maxAge, s.secureCookies))
}

func (s *Service) ClearSessionCookie(c *gin.Context) {
	s.clearCookie(c, s.sessionCookie)
}

func (s *Service) clearCookie(c *gin.Context, name string) {
	s.setCookie(c, name, "", -1)
}

func loginErrorPath(code string) string {
	return "/login?error=" + url.QueryEscape(code)
}

func safeReturnTo(v string) string {
	if !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") ||
		strings.Contains(v, `\`) || len(v) > maxReturnToSize || slices.ContainsFunc([]byte(v), isControlByte) {
		return "/"
	}
	if u, err := url.Parse(v); err != nil || u.Scheme != "" || u.Host != "" {
		return "/"
	}
	return v
}

func isControlByte(b byte) bool {
	return b < 0x20 || b == 0x7f
}

func emailDomain(email string) string {
	i := strings.LastIndex(email, "@")
	if i < 0 {
		return ""
	}
	domain := email[i+1:]
	if slices.ContainsFunc([]byte(domain), func(b byte) bool { return b >= utf8.RuneSelf }) {
		return ""
	}
	return strings.ToLower(domain)
}

func emailAllowed(email string, verified bool, domains []string) bool {
	if !verified {
		return false
	}
	domain := emailDomain(email)
	return domain != "" && slices.Contains(domains, domain)
}
