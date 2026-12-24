package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

func TestTheCodeFlowSignsInWithPKCEAndKeepsOnlyHashes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	l := e.startLogin("/d/abc?panel=1")
	q := l.authorize.Query()
	if got := l.authorize.Scheme + "://" + l.authorize.Host + l.authorize.Path; got != e.idp.issuer+"/authorize" {
		t.Errorf("authorize endpoint = %s", got)
	}
	if q.Get("response_type") != "code" || q.Get("client_id") != clientID || q.Get("redirect_uri") != "http://observebase.test/api/v1/auth/callback" ||
		q.Get("code_challenge_method") != "S256" || l.challenge == "" || l.nonce == "" || l.state == "" {
		t.Errorf("authorize query = %v", q)
	}
	if scopes := strings.Fields(q.Get("scope")); !slices.Equal(scopes, []string{"openid", "email", "profile", "groups"}) {
		t.Errorf("scopes = %v", scopes)
	}
	if c := l.cookie; c == nil || c.Value != l.state || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 600 || c.Path != "/" || c.Secure {
		t.Errorf("login cookie = %+v", c)
	}
	if got := e.one(`SELECT encode(state_hash, 'hex') FROM login_states WHERE kind = 'oidc'`); got != sha(l.state) {
		t.Errorf("stored state hash %s, want the SHA-256 of the state", got)
	}

	claims := e.claims(l, "ada@example.com")
	claims["groups"] = []any{"ops", "", 7, "dev\x01", strings.Repeat("g", 257)}
	code := e.idp.grant(l.challenge, claims)
	w := e.callback(l, code)
	session := cookie(w, "observebase_session")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/d/abc?panel=1" || session == nil {
		t.Fatalf("callback = %d %s %v", w.Code, w.Header().Get("Location"), session)
	}
	if c := cookie(w, "observebase_login"); c == nil || c.MaxAge >= 0 {
		t.Errorf("login cookie not cleared: %+v", c)
	}
	if got := e.one(`SELECT encode(token_hash, 'hex') FROM sessions`); got != sha(session.Value) {
		t.Errorf("session stored as %s, want only the SHA-256 of the token", got)
	}
	if n := e.one(`SELECT count(*)::text FROM login_states WHERE kind = 'oidc'`); n != "0" {
		t.Errorf("%s login states left after the callback", n)
	}
	if got := e.one(`SELECT m.role || ' ' || m.role_source || ' ' || array_to_string(u.groups, ',') FROM users u JOIN workspace_members m ON m.user_id = u.id`); got != "admin first_user ops" {
		t.Errorf("user = %s", got)
	}

	body := decode(t, e.do(req{path: "/api/v1/auth/session", cookies: []*http.Cookie{session}}))
	p, _ := body["principal"].(map[string]any)
	if body["authenticated"] != true || p["kind"] != "user" || p["role"] != "superuser" || p["name"] != "ada" || p["email"] != "ada@example.com" || p["groups"] != nil {
		t.Errorf("session = %v", body)
	}
	if w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{session}}); w.Code != http.StatusOK || decode(t, w)["id"] == "" {
		t.Errorf("/me = %d %s", w.Code, w.Body)
	}

	l2 := e.startLogin("//evil.example")
	w = e.do(req{path: "/api/v1/auth/callback?state=" + url.QueryEscape(l2.state) + "&code=" + e.idp.grant(l2.challenge, e.claims(l2, "ada@example.com")), cookies: []*http.Cookie{l2.cookie, session}})
	again := cookie(w, "observebase_session")
	if w.Header().Get("Location") != "/" || again == nil {
		t.Fatalf("second sign-in = %d %s", w.Code, w.Header().Get("Location"))
	}
	if n := e.one(`SELECT count(*)::text FROM sessions`); n != "1" {
		t.Errorf("%s sessions after signing in again, want the old one replaced", n)
	}

	w = e.do(req{method: http.MethodPost, path: "/api/v1/auth/logout", header: map[string]string{"Origin": "http://observebase.test"}, cookies: []*http.Cookie{again}})
	if w.Code != http.StatusNoContent || cookie(w, "observebase_session").MaxAge >= 0 {
		t.Fatalf("logout = %d", w.Code)
	}
	w = e.do(req{path: "/api/v1/probe", cookies: []*http.Cookie{again}})
	if w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" || decode(t, w)["code"] != "unauthenticated" {
		t.Errorf("probe after logout = %d %s", w.Code, w.Body)
	}

	e.flush()
	if ev := e.d.AuditEvents(t, "auth.login"); len(ev) != 2 || ev[0].Outcome != "success" || ev[0].TargetKind != "session" || ev[0].ActorKind != "user" {
		t.Errorf("auth.login events = %+v", ev)
	}
	e.logs.AssertAbsent(t, session.Value, again.Value, l.state, l.nonce, code, "client-secret-value", "at-secret")
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestTheCallbackRefusesEveryBrokenSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("first@example.com")
	gone := e.signIn("gone@example.com")
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE email = 'gone@example.com'`)
	if w := e.do(req{path: "/api/v1/probe", cookies: []*http.Cookie{gone}}); w.Code != http.StatusUnauthorized {
		t.Errorf("a deactivated user's session = %d", w.Code)
	}

	edit := func(key string, value any) func(login, map[string]any) string {
		return func(l login, c map[string]any) string {
			c[key] = value
			return e.idp.grant(l.challenge, c)
		}
	}
	cases := []struct {
		name  string
		code  string
		grant func(login, map[string]any) string
		call  func(login, string) *httptest.ResponseRecorder
	}{
		{"no login cookie", "state_mismatch", nil, func(l login, code string) *httptest.ResponseRecorder {
			l.cookie = nil
			return e.callback(l, code)
		}},
		{"unknown state", "state_mismatch", nil, func(l login, code string) *httptest.ResponseRecorder {
			e.d.Exec(t, `DELETE FROM login_states WHERE kind = 'oidc'`)
			return e.callback(l, code)
		}},
		{"provider refused", "access_denied", nil, func(l login, _ string) *httptest.ResponseRecorder {
			return e.do(req{path: "/api/v1/auth/callback?error=access_denied&state=" + url.QueryEscape(l.state), cookies: []*http.Cookie{l.cookie}})
		}},
		{"bad code", "exchange_failed", func(login, map[string]any) string { return "unknown" }, nil},
		{"wrong verifier", "exchange_failed", func(l login, c map[string]any) string { return e.idp.grant("other", c) }, nil},
		{"nonce mismatch", "invalid_token", edit("nonce", "other"), nil},
		{"wrong audience", "invalid_token", edit("aud", "someone-else"), nil},
		{"wrong issuer", "invalid_token", edit("iss", "https://evil.example"), nil},
		{"no email", "email_missing", edit("email", ""), nil},
		{"control character", "email_not_allowed", edit("email", "a\x01@example.com"), nil},
		{"long email", "email_not_allowed", edit("email", strings.Repeat("a", 250)+"@example.com"), nil},
		{"other domain", "email_not_allowed", edit("email", "eve@other.example"), nil},
		{"unverified", "email_not_allowed", edit("email_verified", false), nil},
		{"deactivated", "account_deactivated", edit("email", "gone@example.com"), nil},
	}
	for _, c := range cases {
		l := e.startLogin("/")
		claims := e.claims(l, "bob@example.com")
		if c.name == "deactivated" {
			claims["sub"] = "sub-gone@example.com"
		}
		code := e.idp.grant(l.challenge, claims)
		if c.grant != nil {
			code = c.grant(l, claims)
		}
		call := e.callback
		if c.call != nil {
			call = c.call
		}
		w := call(l, code)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/login?error="+c.code || cookie(w, "observebase_session") != nil {
			t.Errorf("%s: %d %s, want a redirect to /login?error=%s", c.name, w.Code, w.Header().Get("Location"), c.code)
		}
	}
	if n := e.one(`SELECT count(*)::text FROM users WHERE email <> 'gone@example.com' AND email <> 'first@example.com'`); n != "0" {
		t.Errorf("%s users were made by refused sign-ins", n)
	}

	e.idp.noIDToken = true
	l := e.startLogin("/")
	if w := e.callback(l, e.idp.grant(l.challenge, e.claims(l, "bob@example.com"))); w.Header().Get("Location") != "/login?error=invalid_token" {
		t.Errorf("no id_token = %s", w.Header().Get("Location"))
	}

	e.flush()
	failed := e.d.AuditEvents(t, "auth.login_failed")
	reasons := map[string]string{}
	total := 0.0
	for _, f := range failed {
		total += f.Data["count"].(float64)
		reasons[f.Reason] = f.Outcome
		if f.Reason == "access_denied" && f.Data["provider_error"] != "access_denied" {
			t.Errorf("provider refusal data = %v", f.Data)
		}
	}
	if int(total) != len(cases)+1 || len(reasons) != 7 || reasons["exchange_failed"] != "failed" || reasons["state_mismatch"] != "denied" {
		t.Errorf("%v refusals recorded with outcomes %v, want %d", total, reasons, len(cases)+1)
	}
	refusals := 0
	for _, r := range e.logs.Records(t) {
		if r["msg"] == "sign-in refused" {
			refusals++
		}
	}
	if refusals != 5 {
		t.Errorf("%d sign-in refused lines, want one per email or deactivation refusal", refusals)
	}
	e.logs.AssertAbsent(t, "client-secret-value", "at-secret", "eve@other.example")
}

func TestWithoutAnIssuerSignInIsOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, _ *fakeIssuer) { c.IssuerURL = "" })
	for _, path := range []string{"/api/v1/auth/login", "/api/v1/auth/callback?state=x&code=y"} {
		if w := e.do(req{path: path}); w.Header().Get("Location") != "/login?error=sign_in_off" {
			t.Errorf("%s = %d %s", path, w.Code, w.Header().Get("Location"))
		}
	}
	session := BrowserCookie("observebase_session", "anything", 60, true)
	if body := decode(t, e.do(req{path: "/api/v1/auth/session", cookies: []*http.Cookie{session}})); body["authenticated"] != false {
		t.Errorf("session = %v", body)
	}
	if w := e.do(req{path: "/api/v1/auth/session"}); w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("auth routes are cacheable: %v", w.Header())
	}
}

func TestAnUnreachableIssuerAnswersUnavailableWithoutLoggingItsAddress(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, idp *fakeIssuer) {
		c.IssuerURL = "http://127.0.0.1:1/realms/secret-realm"
	})
	if w := e.do(req{path: "/api/v1/auth/login"}); w.Header().Get("Location") != "/login?error=unavailable" {
		t.Fatalf("login = %d %s", w.Code, w.Header().Get("Location"))
	}
	r := e.logs.Find(t, "oidc discovery failed")
	e.logs.AssertSafeFailure(t, r, "oidc_unavailable", "secret-realm")
}

func TestTheInternalURLRewritesOnlyTheBackChannel(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, idp *fakeIssuer) {
		internal, _ := url.Parse(idp.srv.URL)
		idp.issuer = "http://idp.public.example"
		c.IssuerURL = idp.issuer
		c.InternalURL = internal
	})
	l := e.startLogin("/")
	if l.authorize.Host != "idp.public.example" {
		t.Fatalf("the browser is sent to %s, want the public issuer", l.authorize.Host)
	}
	e.signIn("ada@example.com")
}

func TestSignInGoesThroughTheProxyButNeverToAMetadataAddress(t *testing.T) {
	t.Parallel()
	for issuer, want := range map[string][]string{
		"http://203.0.113.10":    {"CONNECT 203.0.113.10:80"},
		"http://169.254.169.254": nil,
	} {
		proxy := egresstest.ServeProxy(t, "", func(string) int { return http.StatusForbidden })
		from, _ := url.Parse(issuer)
		for _, internal := range []*url.URL{nil, from} {
			client := newBackChannelClient(from, internal, egress.NewDialer(proxy.Parse(t, "", ""), egress.PrivateTargets{}, slog.New(slog.DiscardHandler)))
			resp, err := client.Get(issuer)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatalf("%s answered", issuer)
			}
			if blocked := errors.Is(err, egress.ErrBlockedAddress); blocked != (want == nil) {
				t.Errorf("%s: got %v", issuer, err)
			}
		}
		if got := slices.Compact(proxy.Targets()); !slices.Equal(got, want) {
			t.Errorf("%s: the proxy was asked for %v", issuer, got)
		}
	}
}

func TestTheGroupsScopeIsAskedOnlyWhenDiscoveryListsIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(_ *Config, idp *fakeIssuer) { idp.scopes = []string{"openid", "email"} })
	if scope := e.startLogin("/").authorize.Query().Get("scope"); scope != "openid email profile" {
		t.Errorf("scope = %q", scope)
	}
}

func TestSignInsArePerAddressRateLimited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for range loginsPerAddressPerMinute {
		e.startLogin("/")
	}
	if w := e.do(req{path: "/api/v1/auth/login"}); w.Header().Get("Location") != "/login?error=too_many_sign_ins" {
		t.Errorf("sign-in past the limit = %s", w.Header().Get("Location"))
	}
}

func TestAnInviteSetsTheRoleOfTheUserWhoSignsInWithItsEmail(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config, _ *fakeIssuer) {
		c.RolePolicy = RolePolicy{AdminEmails: []string{"Boss@Example.com"}, GroupRoles: []GroupRole{{Group: "ops", Role: RoleCommenter}, {Group: "leads", Role: RoleAdmin}}}
	})
	e.signIn("boss@example.com")
	e.d.Exec(t, `INSERT INTO workspace_members (workspace_id, state, email, role, invited_by_kind, invited_by_id, invited_by_name) VALUES ('00000000-0000-0000-0000-000000000001', 'invited', 'Vera@example.com', 'viewer', 'user', gen_random_uuid(), 'Boss')`)
	e.signIn("vera@example.com")
	e.signIn("olga@example.com", func(c map[string]any) { c["groups"] = []any{"ops", "leads"} })
	e.signIn("pat@example.com")
	got := e.one(`SELECT string_agg(u.email || ':' || m.role || ':' || m.role_source || ':' || coalesce(m.role_group, ''), ' ' ORDER BY u.email) FROM users u JOIN workspace_members m ON m.user_id = u.id`)
	want := "boss@example.com:admin:admin_emails: olga@example.com:admin:group:leads pat@example.com:editor:default: vera@example.com:viewer:manual:"
	if got != want {
		t.Errorf("users = %s\nwant  %s", got, want)
	}
	if n := e.one(`SELECT count(*)::text FROM workspace_members WHERE state = 'invited'`); n != "0" {
		t.Errorf("the invite was not used up")
	}
}

func TestASignInWhoseGroupsTheProviderLeftOutIsRefusedWhenGroupsSetRoles(t *testing.T) {
	t.Parallel()
	leftOut := func(c map[string]any) {
		c["_claim_names"] = map[string]any{"groups": "src1"}
		c["_claim_sources"] = map[string]any{"src1": map[string]any{"endpoint": "https://graph.example/groups"}}
	}
	mapped := newEnv(t, func(c *Config, _ *fakeIssuer) {
		c.RolePolicy = RolePolicy{AdminEmails: []string{"boss@example.com"}, GroupRoles: []GroupRole{{Group: "readers", Role: RoleViewer}}}
	})
	mapped.signIn("vera@example.com", func(c map[string]any) { c["groups"] = []any{"readers"} })
	l := mapped.startLogin("/")
	claims := mapped.claims(l, "vera@example.com")
	leftOut(claims)
	w := mapped.callback(l, mapped.idp.grant(l.challenge, claims))
	if w.Header().Get("Location") != "/login?error=groups_left_out" || cookie(w, "observebase_session") != nil {
		t.Errorf("a sign-in without its groups = %s, want it refused", w.Header().Get("Location"))
	}
	if role := mapped.one(`SELECT m.role FROM users u JOIN workspace_members m ON m.user_id = u.id WHERE u.email = 'vera@example.com'`); role != "viewer" {
		t.Errorf("the refused sign-in left the role %q, want viewer", role)
	}

	mapped.signIn("boss@example.com", leftOut)
	unmapped := newEnv(t)
	unmapped.signIn("ada@example.com", leftOut)
}

func TestCookieMutationsMustComeFromTheServersOwnOrigin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("ada@example.com")
	cases := []struct {
		header map[string]string
		want   int
	}{
		{map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{map[string]string{"Origin": "http://observebase.test"}, http.StatusOK},
		{map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
	}
	for _, c := range cases {
		w := e.do(req{method: http.MethodPost, path: "/api/v1/probe", header: c.header, cookies: []*http.Cookie{session}})
		if w.Code != c.want || c.want == http.StatusForbidden && decode(t, w)["code"] != "csrf_rejected" {
			t.Errorf("POST with %v = %d %s, want %d", c.header, w.Code, w.Body, c.want)
		}
	}
	if w := e.do(req{method: http.MethodPost, path: "/api/v1/auth/logout", header: map[string]string{"Sec-Fetch-Site": "cross-site"}, cookies: []*http.Cookie{session}}); w.Code != http.StatusForbidden {
		t.Errorf("cross-site logout = %d", w.Code)
	}
	if w := e.do(req{path: "/api/v1/probe", header: map[string]string{"Sec-Fetch-Site": "cross-site"}, cookies: []*http.Cookie{session}}); w.Code != http.StatusOK {
		t.Errorf("cross-site GET = %d", w.Code)
	}
	e.flush()
	if ev := e.d.AuditEvents(t, "auth.csrf_rejected"); len(ev) != 3 || ev[0].Outcome != "denied" {
		t.Errorf("csrf events = %+v", ev)
	}
}

func TestReturnToKeepsOnlyLocalPaths(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"/d/x?y=1#z":                    "/d/x?y=1#z",
		"":                              "/",
		"https://evil.example/":         "/",
		"//evil.example":                "/",
		`/\evil.example`:                "/",
		"/a\nb":                         "/",
		"/" + strings.Repeat("a", 2048): "/",
		"relative":                      "/",
		"/%zz":                          "/",
	}
	for in, want := range cases {
		if got := safeReturnTo(in); got != want {
			t.Errorf("safeReturnTo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCookiesAreHostPrefixedOnlyOverHTTPS(t *testing.T) {
	t.Parallel()
	secure := SecureCookies(&url.URL{Scheme: "https", Host: "observebase.example"})
	if !secure || CookieName("observebase_session", secure) != "__Host-observebase_session" || CookieName("observebase_session", false) != "observebase_session" {
		t.Error("cookie naming is wrong")
	}
	if c := BrowserCookie("n", "v", 5, true); !c.Secure || !c.HttpOnly || c.Path != "/" || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie = %+v", c)
	}
}
