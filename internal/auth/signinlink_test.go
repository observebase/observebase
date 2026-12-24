package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

func withoutProvider(c *Config, _ *fakeIssuer) {
	c.IssuerURL, c.ClientID, c.ClientSecret, c.AllowedEmailDomains, c.ProviderName = "", "", "", nil, ""
}

func (e *env) setupLink() string {
	e.t.Helper()
	link, made, err := e.svc.SetupLink(e.t.Context())
	if err != nil || !made || !link.Setup {
		e.t.Fatalf("SetupLink = %+v, %v, %v", link, made, err)
	}
	token, found := strings.CutPrefix(link.URL, "http://observebase.test/login#setup=")
	if !found {
		e.t.Fatalf("setup link = %s, want the token only in the fragment", link.URL)
	}
	return token
}

func (e *env) useLink(token, email string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(req{method: http.MethodPost, path: "/api/v1/auth/link", body: `{"token":"` + token + `","email":"` + email + `","name":"Ada"}`, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
}

func (e *env) firstAdmin() *http.Cookie {
	e.t.Helper()
	w := e.useLink(e.setupLink(), "ada@example.com")
	session := cookie(w, "observebase_session")
	if w.Code != http.StatusNoContent || session == nil || session.Value == "" {
		e.t.Fatalf("using the setup link = %d %s", w.Code, w.Body)
	}
	return session
}

func (e *env) refused(what string, w *httptest.ResponseRecorder) {
	e.t.Helper()
	if w.Code != http.StatusForbidden || decode(e.t, w)["code"] != "link_refused" || cookie(w, "observebase_session") != nil {
		e.t.Errorf("%s = %d %s, want 403 link_refused and no session", what, w.Code, w.Body)
	}
}

func TestASetupLinkMakesTheFirstAdminOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	token, unused := e.setupLink(), e.setupLink()

	if w := e.useLink(token, "not an address"); w.Code != http.StatusBadRequest || decode(t, w)["code"] != "invalid_email" {
		t.Errorf("a bad address = %d %s", w.Code, w.Body)
	}
	w := e.useLink(token, "ada@example.com")
	session := cookie(w, "observebase_session")
	if w.Code != http.StatusNoContent || session == nil {
		t.Fatalf("the link after a bad address = %d %s", w.Code, w.Body)
	}
	me := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}))
	if me["email"] != "ada@example.com" || me["name"] != "Ada" || me["role"] != "superuser" {
		t.Errorf("me = %v", me)
	}
	if role := e.one(`SELECT role || '/' || role_source FROM workspace_members`); role != "admin/first_user" {
		t.Errorf("membership = %s", role)
	}

	e.refused("the used link", e.useLink(token, "eve@example.com"))
	e.refused("another start's unused link once an account exists", e.useLink(unused, "eve@example.com"))
	if _, made, err := e.svc.SetupLink(t.Context()); made || err != nil {
		t.Errorf("a start with an account made a setup link: %v, %v", made, err)
	}
	if users := e.one(`SELECT count(*)::text FROM users`); users != "1" {
		t.Errorf("%s users", users)
	}

	e.flush()
	logins := e.d.AuditEvents(t, "auth.login")
	if len(logins) != 1 || logins[0].ActorKind != "user" || logins[0].Data["sign_in_link"] != true {
		t.Errorf("auth.login events = %+v", logins)
	}
	refusals := map[string]bool{}
	for _, event := range e.d.AuditEvents(t, "auth.login_failed") {
		refusals[event.Reason] = true
	}
	if !refusals["invalid_email"] || !refusals["link_refused"] {
		t.Errorf("auth.login_failed reasons = %v, want the bad address and the refused links", refusals)
	}
	for _, secret := range []string{token, unused} {
		e.logs.AssertAbsent(t, secret)
		if kept := e.one(`SELECT (SELECT count(*) FROM audit_events a WHERE a::text LIKE '%' || $1 || '%')::text || (SELECT count(*) FROM login_states l WHERE l::text LIKE '%' || $1 || '%')::text`, secret); kept != "00" {
			t.Errorf("the link's token is stored: %s", kept)
		}
	}
}

func TestSetupLinksOfServersStartedTogetherMakeOneAdmin(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	tokens := make([]string, 6)
	for i := range tokens {
		tokens[i] = e.setupLink()
	}
	codes := make([]int, len(tokens))
	var wg sync.WaitGroup
	for i, token := range tokens {
		wg.Go(func() { codes[i] = e.useLink(token, "ada@example.com").Code })
	}
	wg.Wait()
	made := 0
	for _, code := range codes {
		switch code {
		case http.StatusNoContent:
			made++
		case http.StatusForbidden:
		default:
			t.Errorf("a link used at the same time as others = %d", code)
		}
	}
	if users := e.one(`SELECT count(*)::text FROM users`); made != 1 || users != "1" {
		t.Errorf("%d links worked and made %s users, want one", made, users)
	}
}

func TestASignInLinkIsRefusedWhenItDoesNotApply(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	unknown, _, _ := opaquetoken.New(opaquetoken.SignInLinkPrefix)
	e.refused("an unknown link", e.useLink(unknown, "eve@example.com"))
	e.refused("no link", e.useLink("", "eve@example.com"))
	late := e.setupLink()
	e.d.Exec(t, `UPDATE login_states SET expires_at = now() - interval '1 second'`)
	e.refused("an expired link", e.useLink(late, "eve@example.com"))

	token := e.setupLink()
	provider := newEnvOn(t, e.d, e.idp)
	provider.refused("a link on a server with an identity provider", provider.useLink(token, "eve@example.com"))
	if _, made, err := provider.svc.SetupLink(t.Context()); made || err != nil {
		t.Errorf("a server with an identity provider made a setup link: %v, %v", made, err)
	}
	if _, err := provider.svc.SignInLinkFor(t.Context(), ""); !errors.Is(err, ErrProviderSignsIn) {
		t.Errorf("a sign-in link beside an identity provider: %v", err)
	}
	if w := e.do(req{path: "/api/v1/auth/link?token=" + token}); w.Code != http.StatusNotFound {
		t.Errorf("opening the route with a GET = %d", w.Code)
	}
	if w := e.do(req{method: http.MethodPost, path: "/api/v1/auth/link", body: `{"token":"` + token + `","email":"eve@example.com"}`, header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}}); w.Code != http.StatusForbidden || decode(t, w)["code"] != "csrf_rejected" {
		t.Errorf("another site using the link = %d %s", w.Code, w.Body)
	}
	if w := e.do(req{method: http.MethodPost, path: "/api/v1/auth/link", body: `{"token":1}`}); w.Code != http.StatusBadRequest {
		t.Errorf("a malformed body = %d", w.Code)
	}
	if users := e.one(`SELECT count(*)::text FROM users`); users != "0" {
		t.Errorf("%s users after refusals only", users)
	}
	if w := e.useLink(token, "ada@example.com"); w.Code != http.StatusNoContent {
		t.Errorf("the link after every refusal = %d %s", w.Code, w.Body)
	}
}

func TestSignInLinksShareTheSignInRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	for range loginsPerAddressPerMinute {
		e.useLink("", "")
	}
	token := e.setupLink()
	if w := e.useLink(token, "ada@example.com"); w.Code != http.StatusTooManyRequests || decode(t, w)["code"] != "too_many_sign_ins" {
		t.Errorf("a link past the limit = %d %s", w.Code, w.Body)
	}
}

func TestAnOperatorsLinkSignsAnExistingAdminInOnce(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	first, err := e.svc.SignInLinkFor(t.Context(), "")
	if err != nil || !first.Setup {
		t.Fatalf("with no account = %+v, %v; want a setup link", first, err)
	}
	old := e.firstAdmin()

	link, err := e.svc.SignInLinkFor(t.Context(), "")
	token, found := strings.CutPrefix(link.URL, "http://observebase.test/login#sign_in=")
	if err != nil || link.Setup || !found {
		t.Fatalf("SignInLinkFor = %+v, %v", link, err)
	}
	w := e.do(req{method: http.MethodPost, path: "/api/v1/auth/link", body: `{"token":"` + token + `"}`, cookies: []*http.Cookie{old}, header: map[string]string{"Sec-Fetch-Site": "same-origin"}})
	session := cookie(w, "observebase_session")
	if w.Code != http.StatusNoContent || session == nil {
		t.Fatalf("using the link = %d %s", w.Code, w.Body)
	}
	if me := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}})); me["email"] != "ada@example.com" {
		t.Errorf("me = %v", me)
	}
	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{old}}); w.Code != http.StatusUnauthorized {
		t.Errorf("the session it replaced = %d", w.Code)
	}
	e.refused("the link again", e.useLink(token, ""))

	e.d.Exec(t, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('https://old.example', 'grace', 'grace@example.com', 'Grace'), ('https://old.example', 'ed', 'ed@example.com', 'Ed')`)
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, id, CASE email WHEN 'grace@example.com' THEN 'admin' ELSE 'editor' END FROM users WHERE email <> 'ada@example.com'`, workspace.DefaultID)
	var unknown *UnknownLinkAdminError
	if _, err := e.svc.SignInLinkFor(t.Context(), ""); !errors.As(err, &unknown) || len(unknown.Admins) != 2 {
		t.Errorf("with two Admins and no name: %v", err)
	}
	if _, err := e.svc.SignInLinkFor(t.Context(), "ed@example.com"); !errors.As(err, &unknown) || !strings.Contains(err.Error(), `"ed@example.com" names no single active Admin`) {
		t.Errorf("for an Editor: %v", err)
	}
	link, err = e.svc.SignInLinkFor(t.Context(), "Grace@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `UPDATE users SET deactivated_at = now()`)
	_, token, _ = strings.Cut(link.URL, "#sign_in=")
	e.refused("the link of a deactivated Admin", e.useLink(token, ""))
	if _, err := e.svc.SignInLinkFor(t.Context(), ""); !errors.As(err, &unknown) || err.Error() != "no active Admin has an account on this server" {
		t.Errorf("with every Admin deactivated: %v", err)
	}
}

func TestAnAdminFromASetupLinkKeepsTheirAccountWhenAProviderIsSet(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	linkSession := e.firstAdmin()
	id := e.one(`SELECT id::text FROM users`)

	provider := newEnvOn(t, e.d, e.idp, func(c *Config, _ *fakeIssuer) { c.AllowAnyEmailDomain = true })
	if w := provider.do(req{path: "/api/v1/me", cookies: []*http.Cookie{linkSession}}); w.Code != http.StatusUnauthorized {
		t.Errorf("a link's session once a provider is set = %d, want 401", w.Code)
	}
	narrow := newEnvOn(t, e.d, e.idp, func(c *Config, _ *fakeIssuer) { c.AllowedEmailDomains = []string{"other.example"} })
	l := narrow.startLogin("/")
	if w := narrow.callback(l, narrow.idp.grant(l.challenge, narrow.claims(l, "ada@example.com"))); w.Header().Get("Location") != "/login?error=email_not_allowed" {
		t.Errorf("a verified address outside the allowed domains = %s", w.Header().Get("Location"))
	}
	provider.signIn("ada@example.com", func(claims map[string]any) { claims["email_verified"], claims["sub"] = false, "stranger" })
	if owner := e.one(`SELECT id::text FROM users WHERE oidc_issuer = $1`, linkIssuer); owner != id {
		t.Errorf("an unverified address took the account over")
	}
	session := provider.signIn("Ada@example.com")
	me := decode(t, provider.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}))
	if me["id"] != id || me["role"] != "superuser" {
		t.Errorf("me through the provider = %v, want account %s and still a Superuser", me, id)
	}
	provider.signIn("ada@example.com", func(claims map[string]any) { claims["sub"] = "someone-else" })
	if kept := e.one(`SELECT oidc_subject FROM users WHERE id::text = $1`, id); kept != "sub-Ada@example.com" {
		t.Errorf("a second provider account took the account over: %s", kept)
	}

	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}); w.Code != http.StatusUnauthorized {
		t.Errorf("a provider's session once the provider is gone = %d, want 401", w.Code)
	}
}

func TestSingleSignOnTurnsLinksOffWhileItIsOffered(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t, withoutProvider)
	sso.offered = false
	unused, session := e.setupLink(), e.firstAdmin()
	link, err := e.svc.SignInLinkFor(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	_, token, _ := strings.Cut(link.URL, "#sign_in=")
	me := func() int { return e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}).Code }
	signInOff := func() any { return decode(t, e.do(req{path: "/api/v1/auth/session"}))["sign_in_off"] }
	if me() != http.StatusOK || signInOff() != true {
		t.Errorf("before single sign-on: me = %d, sign_in_off = %v", me(), signInOff())
	}

	sso.offered = true
	if me() != http.StatusUnauthorized || signInOff() != false {
		t.Errorf("beside single sign-on: me = %d, sign_in_off = %v", me(), signInOff())
	}
	e.refused("a sign-in link beside single sign-on", e.useLink(token, ""))
	e.refused("a setup link beside single sign-on", e.useLink(unused, "eve@example.com"))
	if _, err := e.svc.SignInLinkFor(t.Context(), ""); !errors.Is(err, ErrProviderSignsIn) {
		t.Errorf("a sign-in link made beside single sign-on: %v", err)
	}
	e.d.Exec(t, `DELETE FROM login_states`)
	if _, made, err := e.svc.SetupLink(t.Context()); made || err != nil {
		t.Errorf("a setup link made beside single sign-on: %v, %v", made, err)
	}

	sso.offered = false
	if got := me(); got != http.StatusOK {
		t.Errorf("the link's session once single sign-on is gone = %d", got)
	}
}

func TestSingleSignOnTakesOverTheSetupAccountOnlyWithAVerifiedAllowedAddress(t *testing.T) {
	t.Parallel()
	links := newEnv(t, withoutProvider)
	links.firstAdmin()
	id := links.one(`SELECT id::text FROM users`)
	owner := func() string {
		return links.one(`SELECT oidc_issuer || ' ' || oidc_subject FROM users WHERE id::text = $1`, id)
	}
	untouched := owner()
	ada := func(subject, email string, verified bool) SignInIdentity {
		return SignInIdentity{Issuer: "idp", Subject: subject, Email: email, EmailVerified: verified}
	}
	answer := func(who SignInIdentity, configure func(*Config, *fakeIssuer)) (*env, *http.Cookie, string) {
		e, sso := newSSOEnvOn(newEnvOn(t, links.d, links.idp, withoutProvider, configure))
		sso.answers["who"] = who
		state, login := e.startSSO("/")
		w := e.answerSSO(state, "who", login)
		return e, cookie(w, "observebase_session"), w.Header().Get("Location")
	}
	domains := func(names ...string) func(*Config, *fakeIssuer) {
		return func(c *Config, _ *fakeIssuer) { c.AllowedEmailDomains = names }
	}
	anyDomain := func(c *Config, _ *fakeIssuer) { c.AllowAnyEmailDomain = true }

	for name, tc := range map[string]struct {
		who       SignInIdentity
		configure func(*Config, *fakeIssuer)
	}{
		"an unverified address":                  {ada("unverified", "ada@example.com", false), domains("example.com")},
		"a disallowed domain":                    {ada("elsewhere", "ada@example.com", true), domains("other.example")},
		"no domain allowed":                      {ada("nobody", "ada@example.com", true), domains()},
		"another allowed person":                 {ada("eve", "eve@example.com", true), domains("example.com")},
		"an unverified address that may sign in": {ada("stranger", "ada@example.com", false), anyDomain},
	} {
		if _, _, to := answer(tc.who, tc.configure); owner() != untouched {
			t.Fatalf("%s took the setup account over: %s, then to %s", name, owner(), to)
		}
	}
	if got := links.one(`SELECT string_agg(oidc_subject, ' ' ORDER BY oidc_subject) FROM users WHERE oidc_issuer = 'sso:idp'`); got != "eve stranger" {
		t.Errorf("accounts from the refused and allowed sign-ins = %s", got)
	}

	e, session, to := answer(ada("ada", "Ada@Example.com", true), domains("example.com"))
	if session == nil {
		t.Fatalf("the Admin's own sign-in went to %s", to)
	}
	me := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}))
	if me["id"] != id || me["role"] != "superuser" || owner() != "sso:idp ada" {
		t.Errorf("me = %v as %s, want account %s and still a Superuser", me, owner(), id)
	}
	answer(ada("late", "ada@example.com", true), domains("example.com"))
	if got := owner(); got != "sso:idp ada" {
		t.Errorf("a second provider account took the account over: %s", got)
	}
}

func TestTheFirstAdminOfAServerWithSeveralWorkspacesIsASuperuserWhereverTheirLinkWasMade(t *testing.T) {
	t.Parallel()
	for _, madeWithSeveral := range []bool{true, false} {
		several := newEnv(t, withoutProvider, func(c *Config, _ *fakeIssuer) { c.Multi = true })
		maker := newEnvOn(t, several.d, several.idp, withoutProvider, func(c *Config, _ *fakeIssuer) { c.Multi = madeWithSeveral })
		session := cookie(several.useLink(maker.setupLink(), "ada@example.com"), "observebase_session")
		if session == nil {
			t.Fatalf("a link made with several workspaces %v gave no session", madeWithSeveral)
		}
		me := decode(t, several.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}))
		if me["role"] != "superuser" || me["install_superuser"] != true {
			t.Errorf("made with several workspaces %v: me = %v", madeWithSeveral, me)
		}
		if role := several.one(`SELECT role FROM workspace_members`); role != "admin" {
			t.Errorf("made with several workspaces %v: membership = %s", madeWithSeveral, role)
		}
	}
}

func TestACLISignInNeedsAProvider(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withoutProvider)
	w := e.do(req{path: "/api/v1/auth/cli/authorize?redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcallback&state=s&code_challenge=" + strings.Repeat("a", 43) + "&code_challenge_method=S256", cookies: []*http.Cookie{e.firstAdmin()}})
	if location := w.Header().Get("Location"); !strings.HasPrefix(location, "http://127.0.0.1:9/callback?error=sign_in_off") {
		t.Errorf("starting a CLI sign-in = %d %s", w.Code, location)
	}
}

func TestACLISignInWorksOnlyWhileAProviderIsOffered(t *testing.T) {
	t.Parallel()
	e, sso := newSSOEnv(t, func(c *Config, _ *fakeIssuer) { c.IssuerURL = "" })
	sso.answers["pat"] = SignInIdentity{Issuer: "idp", Subject: "pat", Email: "pat@example.com", EmailVerified: true, Name: "Pat"}
	state, login := e.startSSO("/")
	answer := e.answerSSO(state, "pat", login)
	session := cookie(answer, "observebase_session")
	if session == nil {
		t.Fatalf("single sign-on gave no session and went to %s", answer.Header().Get("Location"))
	}
	token, _ := e.cliSignInAs(session, newCLIClient(t).writing())
	bearer := map[string]string{"Authorization": "Bearer " + token}
	me := func() int { return e.do(req{path: "/api/v1/me", header: bearer}).Code }
	openStream := func() bool {
		r := httptest.NewRequestWithContext(WithPrincipal(t.Context(), Principal{Kind: KindUser, CLISession: "admitted"}), http.MethodGet, "/api/v1/events", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		_, live, err := e.svc.RequestPrincipal(r)
		if err != nil {
			t.Fatal(err)
		}
		return live
	}
	for _, offered := range []bool{true, false, true} {
		sso.offered = offered
		want := http.StatusUnauthorized
		if offered {
			want = http.StatusOK
		}
		if got, live := me(), openStream(); got != want || live != offered {
			t.Errorf("single sign-on offered %v: me = %d, an open stream goes on = %v", offered, got, live)
		}
	}
}
