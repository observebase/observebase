package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/logtest"
)

type fakeSSO struct {
	offered  bool
	beginErr error
	answers  map[string]SignInIdentity
	attempts []SignInAttempt
}

func (f *fakeSSO) Label(context.Context) (string, bool) { return "Example SSO", f.offered }

func (f *fakeSSO) Begin(_ context.Context, attempt SignInAttempt) (string, error) {
	f.attempts = append(f.attempts, attempt)
	return "https://sso.example/start?RelayState=" + url.QueryEscape(attempt.State), f.beginErr
}

func (f *fakeSSO) Finish(_ context.Context, attempt SignInAttempt, answer *http.Request) (SignInIdentity, error) {
	identity, known := f.answers[answer.PostFormValue("SAMLResponse")]
	if !known || attempt.Nonce != f.attempts[len(f.attempts)-1].Nonce {
		return SignInIdentity{}, errors.New("rejected secret-assertion")
	}
	return identity, nil
}

func newSSOEnv(t *testing.T, configure ...func(*Config, *fakeIssuer)) (*env, *fakeSSO) {
	t.Helper()
	return newSSOEnvOn(newEnv(t, configure...))
}

func newSSOEnvOn(e *env) (*env, *fakeSSO) {
	sso := &fakeSSO{offered: true, answers: map[string]SignInIdentity{}}
	e.svc.SignInWith(sso)
	e.router = gin.New()
	e.svc.Mount(e.router.Group("/api/v1"))
	return e, sso
}

func (e *env) startSSO(returnTo string) (state string, login *http.Cookie) {
	e.t.Helper()
	w := e.do(req{path: "/api/v1/auth/sso/login?return_to=" + url.QueryEscape(returnTo)})
	to, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != http.StatusFound || to.Host != "sso.example" {
		e.t.Fatalf("sso login = %d to %q, %v", w.Code, to, err)
	}
	return to.Query().Get("RelayState"), cookie(w, e.svc.loginCookie)
}

func (e *env) answerSSO(state, answer string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(req{
		method: http.MethodPost, path: SignInCallbackPath, cookies: cookies,
		header: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "https://sso.example", "Sec-Fetch-Site": "cross-site"},
		body:   url.Values{"RelayState": {state}, "SAMLResponse": {answer}}.Encode(),
	})
}

func TestSingleSignOnOpensTheSameSessionAsOIDCUnderItsOwnIdentity(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t, func(c *Config, _ *fakeIssuer) {
		c.RolePolicy = RolePolicy{GroupRoles: []GroupRole{{Group: "ops", Role: RoleAdmin}}}
	})
	e.signIn("root@example.com")
	e.signIn("pat@example.com")
	sso.answers["pat"] = SignInIdentity{Issuer: e.idp.issuer, Subject: "sub-pat@example.com", Email: "pat@example.com", EmailVerified: true, Name: "Pat\x00", Groups: []string{"ops", ""}}

	state, login := e.startSSO("/d/1")
	w := e.answerSSO(state, "pat", login)
	session := cookie(w, "observebase_session")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/d/1" || session == nil {
		t.Fatalf("callback = %d to %q", w.Code, w.Header().Get("Location"))
	}
	if got := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}})); got["name"] != "Pat" || got["role"] != "admin" || got["install_superuser"] == true {
		t.Errorf("me = %v", got)
	}
	if got := e.one(`SELECT string_agg(oidc_issuer, ' ' ORDER BY created_at) FROM users WHERE email = 'pat@example.com'`); got != e.idp.issuer+" sso:"+e.idp.issuer {
		t.Errorf("accounts of pat = %s, want one for each way to sign in", got)
	}
	if w := e.answerSSO(state, "pat", login); w.Header().Get("Location") != "/login?error=state_mismatch" {
		t.Errorf("the same answer again = %s", w.Header().Get("Location"))
	}

	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE oidc_issuer LIKE 'sso:%'`)
	state, login = e.startSSO("/")
	if w := e.answerSSO(state, "pat", login); w.Header().Get("Location") != "/login?error=account_deactivated" || cookie(w, "observebase_session") != nil {
		t.Errorf("a deactivated account = %s", w.Header().Get("Location"))
	}
}

func TestSingleSignOnRefusesEveryBrokenAnswer(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t)
	good := SignInIdentity{Issuer: "idp", Subject: "eve", Email: "eve@example.com", EmailVerified: true}
	with := func(edit func(*SignInIdentity)) SignInIdentity {
		id := good
		edit(&id)
		return id
	}
	sso.answers = map[string]SignInIdentity{
		"good":         good,
		"no issuer":    with(func(id *SignInIdentity) { id.Issuer = "" }),
		"no subject":   with(func(id *SignInIdentity) { id.Subject = "" }),
		"no email":     with(func(id *SignInIdentity) { id.Email = "" }),
		"unverified":   with(func(id *SignInIdentity) { id.EmailVerified = false }),
		"other domain": with(func(id *SignInIdentity) { id.Email = "eve@other.example" }),
	}
	for answer, want := range map[string]string{
		"forged": "invalid_token", "no issuer": "invalid_token", "no subject": "invalid_token",
		"no email": "email_missing", "unverified": "email_not_allowed", "other domain": "email_not_allowed",
		"good" + strings.Repeat("x", maxSSOBodyBytes): "state_mismatch",
	} {
		state, login := e.startSSO("/")
		w := e.answerSSO(state, answer, login)
		if got := w.Header().Get("Location"); w.Code != http.StatusFound || got != "/login?error="+want {
			t.Errorf("%.20s = %d to %s, want %s", answer, w.Code, got, want)
		}
	}

	state, login := e.startSSO("/")
	if w := e.answerSSO(state, "good"); w.Header().Get("Location") != "/login?error=state_mismatch" {
		t.Errorf("an answer in another browser = %s", w.Header().Get("Location"))
	}
	if w := e.do(req{path: "/api/v1/auth/callback?code=x&state=" + url.QueryEscape(state), cookies: []*http.Cookie{login}}); w.Header().Get("Location") != "/login?error=state_mismatch" {
		t.Errorf("a single sign-on's state at the OIDC callback = %s", w.Header().Get("Location"))
	}
	oidcLogin := e.startLogin("/")
	if w := e.answerSSO(oidcLogin.state, "good", oidcLogin.cookie); w.Header().Get("Location") != "/login?error=state_mismatch" {
		t.Errorf("an OIDC state at the single sign-on callback = %s", w.Header().Get("Location"))
	}
	if got := e.one(`SELECT count(*)::text FROM users`); got != "0" {
		t.Errorf("%s accounts after refused sign-ins", got)
	}
	e.logs.AssertAbsent(t, "secret-assertion", "eve@")
}

func TestSingleSignOnIsShownOnlyWhileItIsOfferedAndNeverStopsOIDC(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t)
	label := func() any { return decode(t, e.do(req{path: "/api/v1/auth/session"}))["sso_label"] }
	if got := label(); got != "Example SSO" {
		t.Errorf("label = %v", got)
	}
	sso.beginErr = errors.New("no metadata")
	if w := e.do(req{path: "/api/v1/auth/sso/login"}); w.Header().Get("Location") != "/login?error=unavailable" {
		t.Errorf("a provider that cannot start = %s", w.Header().Get("Location"))
	}
	sso.offered = false
	if got := label(); got != nil {
		t.Errorf("label while not offered = %v", got)
	}
	if w := e.do(req{path: "/api/v1/auth/sso/login"}); w.Header().Get("Location") != "/login?error=sign_in_off" {
		t.Errorf("login while not offered = %s", w.Header().Get("Location"))
	}
	if w := e.answerSSO("x", "y"); w.Header().Get("Location") != "/login?error=sign_in_off" {
		t.Errorf("callback while not offered = %s", w.Header().Get("Location"))
	}
	e.signIn("ada@example.com")

	open := newEnv(t)
	if w := open.do(req{path: "/api/v1/auth/sso/login"}); w.Code != http.StatusNotFound {
		t.Errorf("a server without single sign-on = %d", w.Code)
	}
}

func newSSOOnly(t *testing.T, sso *fakeSSO, configure ...func(*Config)) (*Service, *gin.Engine, *logtest.Capture) {
	t.Helper()
	logger, logs := logtest.New()
	cfg := Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.test"}, AllowedEmailDomains: []string{"example.com"}}
	for _, edit := range configure {
		edit(&cfg)
	}
	svc, err := New(cfg, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	svc.SignInWith(sso)
	router := gin.New()
	svc.Mount(router.Group("/api/v1"))
	return svc, router, logs
}

func TestTheSignInButtonStartsSingleSignOnOnAServerWithoutOIDC(t *testing.T) {
	t.Parallel()
	sso := &fakeSSO{offered: true}
	_, router, _ := newSSOOnly(t, sso)
	both, _ := newSSOEnv(t)
	to := func(path string) string {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Header().Get("Location")
	}
	if got := to("/api/v1/auth/login?return_to=%2Fd%2F1%3Fa%3Db"); got != "/api/v1/auth/sso/login?return_to=%2Fd%2F1%3Fa%3Db" {
		t.Errorf("sign in = %s", got)
	}
	for setup, handler := range map[string]http.Handler{"without OIDC": router, "with OIDC": both.router} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil))
		if got, want := decode(t, w)["sso_only"] == true, setup == "without OIDC"; got != want {
			t.Errorf("single sign-on is the only way in %s: %v, want %v", setup, got, want)
		}
	}
	if got := to("/api/v1/auth/callback?state=x&code=y"); got != "/login?error=sign_in_off" {
		t.Errorf("the OIDC callback = %s", got)
	}
	sso.offered = false
	if got := to("/api/v1/auth/login"); got != "/login?error=sign_in_off" {
		t.Errorf("sign in while single sign-on is not offered = %s", got)
	}
}

func TestTheServerSaysAtStartWhichSignInCannotWork(t *testing.T) {
	t.Parallel()
	const off, noDomains = "no identity provider is set; an Admin signs in with a one-time link from observebase-server sign-in-link, and tools with service-account keys", "single sign-on refuses every account; set OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS"
	for name, tc := range map[string]struct {
		offered   bool
		configure func(*Config)
		want      string
	}{
		"oidc":                         {false, func(c *Config) { c.IssuerURL = "https://idp.test" }, ""},
		"single sign-on":               {true, func(*Config) {}, ""},
		"single sign-on for everybody": {true, func(c *Config) { c.AllowedEmailDomains, c.AllowAnyEmailDomain = nil, true }, ""},
		"single sign-on for nobody":    {true, func(c *Config) { c.AllowedEmailDomains = nil }, noDomains},
		"neither":                      {false, func(*Config) {}, off},
	} {
		svc, _, logs := newSSOOnly(t, &fakeSSO{offered: tc.offered}, tc.configure)
		svc.LogSignIn(t.Context())
		var got string
		for _, r := range logs.Records(t) {
			got += r["msg"].(string)
		}
		if got != tc.want {
			t.Errorf("%s logs %q, want %q", name, got, tc.want)
		}
	}
}

func TestSingleSignOnAloneOpensAndKeepsASession(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t, func(c *Config, _ *fakeIssuer) { c.IssuerURL = "" })
	sso.answers["pat"] = SignInIdentity{Issuer: "idp", Subject: "pat", Email: "pat@example.com", EmailVerified: true, Name: "Pat"}
	sso.answers["eve"] = SignInIdentity{Issuer: "idp", Subject: "eve", Email: "eve@other.example", EmailVerified: true}
	state, login := e.startSSO("/d/1")
	session := cookie(e.answerSSO(state, "pat", login), "observebase_session")
	if session == nil {
		t.Fatal("no session")
	}
	me := func() int { return e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}).Code }
	if got := me(); got != http.StatusOK {
		t.Errorf("me = %d", got)
	}
	state, login = e.startSSO("/")
	if w := e.answerSSO(state, "eve", login); w.Header().Get("Location") != "/login?error=email_not_allowed" {
		t.Errorf("another domain = %s", w.Header().Get("Location"))
	}
	sso.offered = false
	if got := me(); got != http.StatusUnauthorized {
		t.Errorf("me with no way left to sign in = %d", got)
	}
}

func TestTheSingleSignOnCookieIsSentWithACrossSiteAnswerOnlyOverHTTPS(t *testing.T) {
	t.Parallel()
	for scheme, want := range map[string]http.SameSite{"https": http.SameSiteNoneMode, "http": http.SameSiteLaxMode} {
		e, _ := newSSOEnv(t, func(c *Config, _ *fakeIssuer) { c.PublicURL = &url.URL{Scheme: scheme, Host: "observebase.test"} })
		_, login := e.startSSO("/")
		if login == nil || login.SameSite != want || login.Secure != (scheme == "https") || !login.HttpOnly {
			t.Errorf("%s login cookie = %v", scheme, login)
		}
		oidcLogin := e.do(req{path: "/api/v1/auth/login"})
		if got := cookie(oidcLogin, e.svc.loginCookie); got.SameSite != http.SameSiteLaxMode {
			t.Errorf("%s OIDC login cookie = %v", scheme, got)
		}
	}
}

func TestSingleSignOnWithoutTheUsersGroupsIsRefusedOnlyWhenRolesNeedThem(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		policy RolePolicy
		want   string
	}{
		"groups give roles":     {RolePolicy{GroupRoles: []GroupRole{{Group: "ops", Role: RoleAdmin}}}, "/login?error=groups_left_out"},
		"a listed Admin":        {RolePolicy{GroupRoles: []GroupRole{{Group: "ops", Role: RoleAdmin}}, AdminEmails: []string{"pat@example.com"}}, "/"},
		"no role needs a group": {RolePolicy{}, "/"},
	} {
		e, sso := newSSOEnv(t, func(c *Config, _ *fakeIssuer) { c.RolePolicy = tc.policy })
		sso.answers["pat"] = SignInIdentity{Issuer: "idp", Subject: "pat", Email: "pat@example.com", EmailVerified: true, GroupsLeftOut: true}
		state, login := e.startSSO("/")
		if got := e.answerSSO(state, "pat", login).Header().Get("Location"); got != tc.want {
			t.Errorf("%s = %s, want %s", name, got, tc.want)
		}
	}
}
