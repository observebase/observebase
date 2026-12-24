package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const testChallenge = "roZp3U1RTug-PMbMWN4Ihczk_WW2r3icDyJEBoCA56Q"

func TestOnlyALoopbackCallbackIsAccepted(t *testing.T) {
	t.Parallel()
	for _, good := range []string{"http://127.0.0.1:43123/callback", "http://[::1]:8/callback", "http://127.0.0.1:65535/callback"} {
		if got, ok := loopbackCallback(good); !ok || got != good {
			t.Errorf("%q refused", good)
		}
	}
	for _, bad := range []string{
		"",
		"https://127.0.0.1:1/callback",
		"HTTP://127.0.0.1:1/callback",
		"http://localhost:1/callback",
		"http://127.0.0.2:1/callback",
		"http://[::ffff:127.0.0.1]:1/callback",
		"http://127.0.0.1/callback",
		"http://127.0.0.1:0/callback",
		"http://127.0.0.1:65536/callback",
		"http://127.0.0.1:01/callback",
		"http://127.0.0.1:1/callback?x=1",
		"http://127.0.0.1:1/callback?",
		"http://127.0.0.1:1/callback#f",
		"http://u@127.0.0.1:1/callback",
		"http://127.0.0.1:1/other",
		"http://127.0.0.1:1/callback/",
		"http://127.0.0.1:1/%63allback",
		"http://evil.example/callback",
	} {
		if _, ok := loopbackCallback(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestACLISignInNeedsOneStateAPKCEChallengeAndAtMostOneLabel(t *testing.T) {
	t.Parallel()
	valid := func(edit func(url.Values)) url.Values {
		q := url.Values{"state": {"s1"}, "code_challenge": {testChallenge}, "code_challenge_method": {"S256"}, "label": {"laptop"}}
		edit(q)
		return q
	}
	in, problem := cliLoginOf(valid(func(url.Values) {}))
	if problem != "" || in.state != "s1" || in.challenge != testChallenge || in.label.String != "laptop" {
		t.Errorf("valid = %+v %q", in, problem)
	}
	if in.access != Read {
		t.Errorf("access when none is asked for = %q, want read", in.access)
	}
	for _, access := range []Class{Read, Write} {
		if in, problem := cliLoginOf(valid(func(q url.Values) { q.Set("access", string(access)) })); problem != "" || in.access != access {
			t.Errorf("access %s = %+v %q", access, in, problem)
		}
	}
	if in, problem := cliLoginOf(valid(func(q url.Values) { q.Del("label") })); problem != "" || in.label.Valid {
		t.Errorf("without a label = %+v %q", in, problem)
	}
	for name, edit := range map[string]func(url.Values){
		"no state":        func(q url.Values) { q.Del("state") },
		"two states":      func(q url.Values) { q.Add("state", "s2") },
		"an empty state":  func(q url.Values) { q.Set("state", "") },
		"a long state":    func(q url.Values) { q.Set("state", strings.Repeat("s", maxCLIStateBytes+1)) },
		"a control state": func(q url.Values) { q.Set("state", "s\n1") },
		"no challenge":    func(q url.Values) { q.Del("code_challenge") },
		"a bad challenge": func(q url.Values) { q.Set("code_challenge", "short") },
		"plain":           func(q url.Values) { q.Set("code_challenge_method", "plain") },
		"no method":       func(q url.Values) { q.Del("code_challenge_method") },
		"two labels":      func(q url.Values) { q.Add("label", "desk") },
		"two accesses":    func(q url.Values) { q["access"] = []string{"read", "write"} },
		"browser access":  func(q url.Values) { q.Set("access", "browser") },
		"an empty access": func(q url.Values) { q.Set("access", "") },
	} {
		if _, problem := cliLoginOf(valid(edit)); problem == "" {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestTheCLILabelDropsControlCharactersAndIsCut(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		"  my\x00 laptop\u200b ": "my laptop",
		strings.Repeat("é", 100): strings.Repeat("é", maxCLILabelRunes),
		"\x1b[31mred":            "[31mred",
		"plain-host.local":       "plain-host.local",
		"\t\u202e ":              "",
		"":                       "",
	} {
		got := cliLabel(raw)
		if got.String != want || got.Valid != (want != "") {
			t.Errorf("cliLabel(%q) = %+v, want %q", raw, got, want)
		}
	}
}

func TestARouteClassDecidesWhatACLISignInReaches(t *testing.T) {
	t.Parallel()
	user := Principal{Kind: KindUser, ID: "u1", Role: RoleAdmin, InstallSuperuser: true, ManagesInstall: true}
	readOnly, writing := user, user
	readOnly.CLISession, writing.CLISession, writing.CLIWrites = "s1", "s1", true
	callers := map[string]struct {
		p       Principal
		refused map[Class]string
	}{
		"a read-only sign-in":   {readOnly, map[Class]string{Write: "observebase login --browser --write", BrowserOnly: "in your browser"}},
		"a sign-in with writes": {writing, map[Class]string{BrowserOnly: "in your browser"}},
		"a browser session":     {user, nil},
		"a key":                 {Principal{Kind: KindServiceAccount, ID: "k1", Role: RoleAdmin}, nil},
	}
	for name, caller := range callers {
		for _, class := range []Class{Read, Write, BrowserOnly} {
			for _, floor := range []Role{RoleSignedIn, RoleViewer, RoleAdmin} {
				var ctx context.Context
				r := gin.New()
				group := r.Group("/", func(c *gin.Context) {
					c.Request = c.Request.WithContext(WithPrincipal(audit.Open(c.Request.Context(), audit.Scope{}), caller.p))
					ctx = c.Request.Context()
				})
				NewRoutes(group).GET("/", floor, class, func(c *gin.Context) { c.Status(http.StatusOK) })
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
				result, concluded := audit.Concluded(ctx)
				advice, refused := caller.refused[class]
				if !refused {
					if w.Code != http.StatusOK || concluded {
						t.Errorf("%s on a %s route with floor %s = %d, concluded %v", name, class, floor, w.Code, concluded)
					}
					continue
				}
				var body map[string]string
				_ = json.Unmarshal(w.Body.Bytes(), &body)
				if w.Code != http.StatusForbidden || body["code"] != CodeUserTokenScope || body["needed_sign_in"] != string(class) || !strings.Contains(body["error"], advice) {
					t.Errorf("%s on a %s route with floor %s = %d %s", name, class, floor, w.Code, w.Body)
				}
				if !concluded || result.Action != actionScopeRejected || result.Outcome != audit.OutcomeDenied || result.Reason != CodeUserTokenScope {
					t.Errorf("%s on a %s route concluded %v %+v", name, class, concluded, result)
				}
			}
		}
	}
}

func TestARouteWithoutAKnownClassIsRefused(t *testing.T) {
	t.Parallel()
	for _, class := range []Class{"", "admin"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("a route with the class %q was registered", class)
				}
			}()
			NewRoutes(gin.New().Group("/")).GET("/", RoleViewer, class, func(*gin.Context) {})
		}()
	}
}

func TestAUserTokenIsItsOwnCredentialKind(t *testing.T) {
	t.Parallel()
	if got := CredentialKind("Bearer obp_" + strings.Repeat("a", 43)); got != audit.AuthCLISession {
		t.Errorf("CredentialKind = %q", got)
	}
	if _, ok := cliToken("Bearer obk_" + strings.Repeat("a", 43)); ok {
		t.Error("a key read as a user token")
	}
}

type cliClient struct {
	verifier, challenge, redirect, state string
	access                               Class
}

func (c cliClient) writing() cliClient {
	c.access = Write
	return c
}

func newCLIClient(t *testing.T) cliClient {
	t.Helper()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	verifier := b64(secret)
	sum := sha256.Sum256([]byte(verifier))
	return cliClient{verifier: verifier, challenge: b64(sum[:]), redirect: "http://127.0.0.1:43123/callback", state: "st-" + verifier[:8]}
}

func (c cliClient) authorizePath() string {
	q := url.Values{"redirect_uri": {c.redirect}, "state": {c.state}, "code_challenge": {c.challenge}, "code_challenge_method": {"S256"}, "label": {"laptop"}}
	if c.access != "" {
		q.Set("access", string(c.access))
	}
	return "/api/v1/auth/cli/authorize?" + q.Encode()
}

type cliPending struct {
	id      string
	browser *http.Cookie
}

func (p cliPending) path(suffix string) string {
	return "/api/v1/auth/cli/requests/" + p.id + suffix
}

func (e *env) startCLI(session *http.Cookie, c cliClient, browser ...*http.Cookie) cliPending {
	e.t.Helper()
	w := e.do(req{path: c.authorizePath(), cookies: append([]*http.Cookie{session}, browser...)})
	loc := w.Header().Get("Location")
	if w.Code != http.StatusFound || !strings.HasPrefix(loc, "/cli-login/") {
		e.t.Fatalf("authorize = %d %s, location %s", w.Code, w.Body, loc)
	}
	p := cliPending{id: strings.TrimPrefix(loc, "/cli-login/"), browser: cookie(w, "observebase_cli_login")}
	if p.browser == nil && len(browser) > 0 {
		p.browser = browser[0]
	}
	return p
}

func (e *env) answerCLI(session *http.Cookie, p cliPending, answer string) url.Values {
	e.t.Helper()
	w := e.do(req{method: http.MethodPost, path: p.path("/" + answer), cookies: []*http.Cookie{session, p.browser}})
	if w.Code != http.StatusOK {
		e.t.Fatalf("%s = %d %s", answer, w.Code, w.Body)
	}
	to, _ := decode(e.t, w)["redirect_to"].(string)
	loc, err := url.Parse(to)
	if err != nil {
		e.t.Fatal(err)
	}
	return loc.Query()
}

func (e *env) approveCLI(session *http.Cookie, p cliPending) string {
	e.t.Helper()
	return e.answerCLI(session, p, "approve").Get("code")
}

func (e *env) exchangeCLI(c cliClient, code string, header ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	body, _ := json.Marshal(map[string]string{"code": code, "code_verifier": c.verifier, "redirect_uri": c.redirect})
	h := map[string]string{"Content-Type": "application/json"}
	if len(header) > 0 {
		h["Authorization"] = header[0]
	}
	return e.do(req{method: http.MethodPost, path: "/api/v1/auth/cli/token", body: string(body), header: h})
}

func (e *env) cliSignIn(session *http.Cookie) (token, id string) {
	e.t.Helper()
	return e.cliSignInAs(session, newCLIClient(e.t))
}

func (e *env) cliSignInAs(session *http.Cookie, c cliClient) (token, id string) {
	e.t.Helper()
	w := e.exchangeCLI(c, e.approveCLI(session, e.startCLI(session, c)))
	if w.Code != http.StatusOK {
		e.t.Fatalf("token = %d %s", w.Code, w.Body)
	}
	body := decode(e.t, w)
	token, _ = body["token"].(string)
	id, _ = body["id"].(string)
	return token, id
}

func TestACLISignInGivesAReadOnlyUserToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("root@example.com")
	rootID := e.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`)
	c := newCLIClient(t)
	pending := e.startCLI(session, c)
	if pending.browser == nil || pending.browser.Value == "" || !pending.browser.HttpOnly {
		t.Fatalf("browser binding cookie = %+v", pending.browser)
	}

	w := e.do(req{path: pending.path(""), cookies: []*http.Cookie{session, pending.browser}})
	shown := decode(t, w)
	user, _ := shown["user"].(map[string]any)
	if w.Code != http.StatusOK || shown["label"] != "laptop" || shown["access"] != "read" || shown["redirect_host"] != "127.0.0.1:43123" || user["email"] != "root@example.com" {
		t.Fatalf("request = %d %v", w.Code, shown)
	}
	answer := e.answerCLI(session, pending, "approve")
	if !strings.HasPrefix(answer.Get("code"), opaquetoken.CLICodePrefix) || answer.Get("state") != c.state {
		t.Fatalf("approve answered %v", answer)
	}
	if w := e.do(req{path: pending.path(""), cookies: []*http.Cookie{session, pending.browser}}); w.Code != http.StatusNotFound {
		t.Errorf("an answered request = %d", w.Code)
	}

	w = e.exchangeCLI(c, answer.Get("code"))
	issued := decode(t, w)
	token, _ := issued["token"].(string)
	id, _ := issued["id"].(string)
	if w.Code != http.StatusOK || !strings.HasPrefix(token, opaquetoken.CLITokenPrefix) || issued["name"] != "root" || issued["access"] != "read" || issued["expires_at"] == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("token = %d %v", w.Code, issued)
	}
	if got := e.one(`SELECT kind || ':' || label || ':' || cli_access || ':' || (expires_at <= now() + interval '1 hour')::text FROM sessions WHERE id = $1`, id); got != "cli:laptop:read:true" {
		t.Errorf("stored session = %s", got)
	}

	if w := e.do(req{path: "/api/v1/me", header: bearer(token)}); w.Code != http.StatusOK || decode(t, w)["id"] != rootID {
		t.Errorf("me with the user token = %d %s", w.Code, w.Body)
	}
	w = e.do(req{path: "/api/v1/me/cli-sessions", header: bearer(token)})
	listed, _ := decode(t, w)["sessions"].([]any)
	if w.Code != http.StatusOK || len(listed) != 1 || listed[0].(map[string]any)["current"] != true || listed[0].(map[string]any)["label"] != "laptop" {
		t.Errorf("cli sessions = %d %s", w.Code, w.Body)
	}
	if w := e.do(req{path: "/api/v1/probe", header: bearer(token)}); w.Code != http.StatusOK || decode(t, w)["id"] != rootID {
		t.Errorf("a read = %d %s", w.Code, w.Body)
	}
	if w := e.do(req{method: http.MethodPost, path: "/api/v1/probe", header: bearer(token)}); w.Code != http.StatusForbidden || decode(t, w)["needed_sign_in"] != "write" {
		t.Errorf("a change with a read-only sign-in = %d %s", w.Code, w.Body)
	}

	for name, r := range map[string]req{
		"the user token as a cookie":      {path: "/api/v1/me", cookies: []*http.Cookie{BrowserCookie("observebase_session", token, 60, false)}},
		"the browser session as a Bearer": {path: "/api/v1/me", header: bearer(session.Value)},
	} {
		if w := e.do(r); w.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}
	probe := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/me", nil)
	probe.Header.Set("Authorization", "Bearer "+token)
	if _, ok, err := e.svc.RequestPrincipal(probe); ok || err != nil {
		t.Errorf("RequestPrincipal took the user token: %v %v", ok, err)
	}
	if _, ok, err := e.svc.BearerPrincipal(t.Context(), "Bearer "+token); ok || err != nil {
		t.Errorf("BearerPrincipal took the user token: %v %v", ok, err)
	}

	e.flush()
	for action, want := range map[string]string{"auth.cli_authorize": "success", "auth.cli_approve": "success", "auth.cli_login": "success", "auth.scope_rejected": "denied"} {
		events := e.d.AuditEvents(t, action)
		if len(events) != 1 || events[0].Outcome != want || events[0].ActorID != rootID {
			t.Errorf("%s = %+v", action, events)
		}
	}
	if rejected := e.d.AuditEvents(t, "auth.scope_rejected"); len(rejected) == 1 && (rejected[0].Reason != CodeUserTokenScope || rejected[0].Origin != audit.OriginCLI) {
		t.Errorf("scope rejected reason = %q from %q", rejected[0].Reason, rejected[0].Origin)
	}
}

func TestACLISignInReadsServiceAccountsButNeverTheirKeys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.signIn("root@example.com")
	post := func(path, body string) map[string]any {
		w := e.do(req{method: http.MethodPost, path: path, body: body, cookies: []*http.Cookie{root}})
		if w.Code != http.StatusCreated {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body)
		}
		return decode(t, w)
	}
	id, _ := post("/api/v1/service-accounts", `{"name":"ci","role":"editor"}`)["id"].(string)
	secret, _ := post("/api/v1/service-accounts/"+id+"/keys", `{"name":"deploy"}`)["token"].(string)
	if !strings.HasPrefix(secret, opaquetoken.ServiceAccountKeyPrefix) {
		t.Fatal("the new key was not shown")
	}
	hash := e.one(`SELECT encode(token_hash, 'hex') FROM service_account_keys WHERE service_account_id = $1`, id)
	token, _ := e.cliSignIn(root)
	for _, path := range []string{"", "/" + id, "/" + id + "/keys"} {
		w := e.do(req{path: "/api/v1/service-accounts" + path, header: bearer(token)})
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), id) && !strings.Contains(w.Body.String(), "deploy") {
			t.Errorf("service-accounts%s = %d %s", path, w.Code, w.Body)
		}
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), hash) {
			t.Errorf("service-accounts%s returned the key or its hash", path)
		}
	}
}

func TestACLISignInWithWritesChangesThingsButNeverWhatTheBrowserKeeps(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("root@example.com")
	c := newCLIClient(t).writing()
	pending := e.startCLI(session, c)
	if w := e.do(req{path: pending.path(""), cookies: []*http.Cookie{session, pending.browser}}); decode(t, w)["access"] != "write" {
		t.Errorf("the request to approve = %d %s", w.Code, w.Body)
	}
	w := e.exchangeCLI(c, e.approveCLI(session, pending))
	issued := decode(t, w)
	token, _ := issued["token"].(string)
	if w.Code != http.StatusOK || issued["access"] != "write" {
		t.Fatalf("token = %d %s", w.Code, w.Body)
	}
	if w := e.do(req{path: "/api/v1/me/cli-sessions", header: bearer(token)}); decode(t, w)["sessions"].([]any)[0].(map[string]any)["access"] != "write" {
		t.Errorf("cli sessions = %d %s", w.Code, w.Body)
	}
	if w := e.do(req{method: http.MethodPost, path: "/api/v1/probe", header: bearer(token)}); w.Code != http.StatusOK {
		t.Errorf("a change = %d %s", w.Code, w.Body)
	}
	for name, r := range map[string]req{
		"a browser-only route":       {method: http.MethodPost, path: "/api/v1/admin-probe"},
		"creating a service account": {method: http.MethodPost, path: "/api/v1/service-accounts", body: `{"name":"bot","role":"admin"}`},
		"creating a key":             {method: http.MethodPost, path: "/api/v1/service-accounts/0190a0a0-0000-7000-8000-000000000001/keys", body: `{"name":"k"}`},
		"changing a service account": {method: http.MethodPatch, path: "/api/v1/service-accounts/0190a0a0-0000-7000-8000-000000000001", body: `{"role":"admin"}`},
	} {
		r.header = bearer(token)
		if w := e.do(r); w.Code != http.StatusForbidden || decode(t, w)["needed_sign_in"] != "browser" {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}
	if w := e.do(req{path: "/api/v1/auth/cli/authorize", header: bearer(token)}); w.Code != http.StatusUnauthorized {
		t.Errorf("starting another sign-in with the token = %d %s", w.Code, w.Body)
	}
	if w := e.exchangeCLI(c, "obl_"+strings.Repeat("a", 43), "Bearer "+token); w.Code != http.StatusBadRequest {
		t.Errorf("exchanging a code with the token = %d %s", w.Code, w.Body)
	}
	if strings.Contains(e.logs.String(), token) {
		t.Error("the token reached the server's log")
	}
}

func TestACLISignInActsWithItsUsersRoleOfTheMoment(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	session := e.signIn("ann@example.com")
	token, id := e.cliSignInAs(session, newCLIClient(t).writing())
	userID := e.one(`SELECT id::text FROM users WHERE email = 'ann@example.com'`)
	setRole := func(role string) {
		e.d.Exec(t, `UPDATE workspace_members SET role = $1 WHERE user_id = $2`, role, userID)
	}
	accounts := func() int {
		return e.do(req{path: "/api/v1/service-accounts", header: bearer(token)}).Code
	}
	stream := httptest.NewRequestWithContext(WithPrincipal(t.Context(), Principal{Kind: KindUser, ID: userID, CLISession: id}), http.MethodGet, "/api/v1/activity/stream", nil)
	stream.Header.Set("Authorization", "Bearer "+token)

	setRole("admin")
	if code := accounts(); code != http.StatusOK {
		t.Fatalf("an Admin route as an Admin = %d", code)
	}
	if p, ok, err := e.svc.RequestPrincipal(stream); err != nil || !ok || p.Role != RoleAdmin || p.CLISession != id || !p.CLIWrites {
		t.Errorf("an open stream as an Admin = %+v %v %v", p, ok, err)
	}
	setRole("viewer")
	if code := accounts(); code != http.StatusForbidden {
		t.Errorf("an Admin route after the role was lowered = %d", code)
	}
	if p, ok, err := e.svc.RequestPrincipal(stream); err != nil || !ok || p.Role != RoleViewer {
		t.Errorf("an open stream after the role was lowered = %+v %v %v", p, ok, err)
	}
	e.d.Exec(t, `DELETE FROM sessions WHERE id = $1`, id)
	if p, ok, err := e.svc.RequestPrincipal(stream); err != nil || ok {
		t.Errorf("an open stream after the sign-in ended = %+v %v %v", p, ok, err)
	}
	if code := accounts(); code != http.StatusUnauthorized {
		t.Errorf("a route after the sign-in ended = %d", code)
	}
}

func TestACLISignInApprovedBeforeTheMoveStillExchanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	c := newCLIClient(t)
	code, codeHash, err := opaquetoken.New(opaquetoken.CLICodePrefix)
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `INSERT INTO login_states (kind, user_id, redirect_uri, code_challenge, browser_hash, code_hash, data, expires_at)
		SELECT 'cli', id, $1, $2, sha256('browser'::bytea), $3, jsonb_build_object('state', $4::text, 'label', 'laptop'), now() + interval '1 minute' FROM users`,
		c.redirect, c.challenge, codeHash, c.state)
	if w := e.exchangeCLI(c, code); w.Code != http.StatusOK {
		t.Fatalf("exchange = %d %s", w.Code, w.Body)
	}
	if got := e.one(`SELECT label || ':' || cli_access FROM sessions WHERE kind = 'cli'`); got != "laptop:read" {
		t.Errorf("session label and access = %q, want the label carried in data and no writes", got)
	}
	if w := e.exchangeCLI(c, code); w.Code != http.StatusBadRequest {
		t.Errorf("second exchange = %d", w.Code)
	}
}

func TestACLISignInCodeWorksOnceForItsVerifierAndRedirect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	session := e.signIn("root@example.com")
	approved := func() (cliClient, string) {
		c := newCLIClient(t)
		return c, e.approveCLI(session, e.startCLI(session, c))
	}
	refused := func(name string, w *httptest.ResponseRecorder, code string) {
		t.Helper()
		if w.Code != http.StatusBadRequest || decode(t, w)["code"] != code {
			t.Errorf("%s = %d %s", name, w.Code, w.Body)
		}
	}

	c, code := approved()
	if w := e.exchangeCLI(c, code); w.Code != http.StatusOK {
		t.Fatalf("first use = %d %s", w.Code, w.Body)
	}
	refused("a reused code", e.exchangeCLI(c, code), "invalid_grant")

	c, code = approved()
	wrong := c
	wrong.verifier = newCLIClient(t).verifier
	refused("a wrong verifier", e.exchangeCLI(wrong, code), "invalid_grant")
	refused("the right verifier after a wrong one", e.exchangeCLI(c, code), "invalid_grant")

	c, code = approved()
	moved := c
	moved.redirect = "http://127.0.0.1:43124/callback"
	refused("another redirect", e.exchangeCLI(moved, code), "invalid_grant")

	c, code = approved()
	e.d.Exec(t, `UPDATE login_states SET expires_at = now() - interval '1 second' WHERE kind = 'cli' AND code_hash IS NOT NULL`)
	expired := e.exchangeCLI(c, code)
	refused("an expired code", expired, "invalid_grant")
	if got := decode(t, expired)["error"]; got != "the sign-in code expired; run observebase login --browser again" {
		t.Errorf("an expired code says %q", got)
	}

	c, code = approved()
	refused("a code sent with a token", e.exchangeCLI(c, code, "Bearer obk_"+strings.Repeat("a", 43)), "invalid_request")
	refused("a malformed code", e.exchangeCLI(c, "obl_short"), "invalid_grant")

	e.flush()
	denied := 0
	for _, ev := range e.d.AuditEvents(t, "auth.cli_login") {
		if ev.Outcome == "denied" {
			denied++
		}
	}
	if denied != 7 {
		t.Errorf("%d refused exchanges recorded, want 7", denied)
	}
}

func TestACLISignInCodeExpiresByTheDatabaseClock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.signIn("root@example.com")
	var user pgtype.UUID
	if err := user.Scan(e.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`)); err != nil {
		t.Fatal(err)
	}
	browser, codeHash := opaquetoken.Hash("browser"), opaquetoken.Hash("code")
	liveAfter := func(codeTTL float64) bool {
		t.Helper()
		var live bool
		err := e.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			id, err := q.CreateCLILoginRequest(t.Context(), dbsqlc.CreateCLILoginRequestParams{
				UserID: user, RedirectUri: "http://127.0.0.1:43123/callback", State: "s", CodeChallenge: testChallenge, Access: string(Read),
				BrowserHash: browser, TtlSeconds: cliRequestTTL.Seconds(), MaxPending: maxPendingCLILogins,
			})
			if err != nil {
				return err
			}
			if _, err := q.ApproveCLILoginRequest(t.Context(), dbsqlc.ApproveCLILoginRequestParams{
				ID: id, UserID: user, BrowserHash: browser, CodeHash: codeHash, TtlSeconds: codeTTL,
			}); err != nil {
				return err
			}
			pending, err := q.ConsumeCLILoginCode(t.Context(), codeHash)
			live = pending.Live
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return live
	}
	if liveAfter(0) {
		t.Error("a code that ends at the database's own now is still live")
	}
	if !liveAfter(cliCodeTTL.Seconds()) {
		t.Error("a fresh code is not live")
	}
}

func TestOnlyTheSignedInBrowserThatStartedACLISignInAnswersIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := newCLIClient(t)

	w := e.do(req{path: c.authorizePath()})
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || loc != "/api/v1/auth/login?return_to="+url.QueryEscape(c.authorizePath()) {
		t.Errorf("signed out = %d, location %s", w.Code, loc)
	}
	bad := c
	bad.redirect = "http://evil.example/callback"
	root := e.signIn("root@example.com")
	if w := e.do(req{path: bad.authorizePath(), cookies: []*http.Cookie{root}}); w.Code != http.StatusBadRequest || w.Header().Get("Location") != "" {
		t.Errorf("a foreign redirect = %d, location %s", w.Code, w.Header().Get("Location"))
	}
	noState := strings.Replace(c.authorizePath(), "state=", "x=", 1)
	if w := e.do(req{path: noState, cookies: []*http.Cookie{root}}); w.Code != http.StatusFound || !strings.HasPrefix(w.Header().Get("Location"), c.redirect+"?") || !strings.Contains(w.Header().Get("Location"), "error=invalid_request") {
		t.Errorf("no state = %d, location %s", w.Code, w.Header().Get("Location"))
	}
	if got := e.one(`SELECT count(*)::text FROM login_states WHERE kind = 'cli'`); got != "0" {
		t.Fatalf("%s requests stored before a valid signed-in start", got)
	}

	pending := e.startCLI(root, c)
	token, _ := e.cliSignInAs(root, newCLIClient(t).writing())
	withToken := map[string]string{"Authorization": "Bearer " + token}
	for name, r := range map[string]req{
		"authorize":                   {path: c.authorizePath(), cookies: []*http.Cookie{root}, header: withToken},
		"read":                        {path: pending.path(""), cookies: []*http.Cookie{root, pending.browser}, header: withToken},
		"approve":                     {method: http.MethodPost, path: pending.path("/approve"), cookies: []*http.Cookie{root, pending.browser}, header: withToken},
		"deny":                        {method: http.MethodPost, path: pending.path("/deny"), cookies: []*http.Cookie{root, pending.browser}, header: withToken},
		"read with only the token":    {path: pending.path(""), header: withToken},
		"approve with only the token": {method: http.MethodPost, path: pending.path("/approve"), header: withToken},
	} {
		if w := e.do(r); w.Code != http.StatusUnauthorized {
			t.Errorf("%s with a user token = %d %s", name, w.Code, w.Body)
		}
	}

	other := e.startCLI(e.signIn("root@example.com"), newCLIClient(t))
	for name, cookies := range map[string][]*http.Cookie{
		"no binding":      {root},
		"another binding": {root, other.browser},
		"another user":    {e.signIn("pat@example.com"), pending.browser},
		"no session":      {pending.browser},
	} {
		w := e.do(req{method: http.MethodPost, path: pending.path("/approve"), cookies: cookies})
		if w.Code == http.StatusOK {
			t.Errorf("%s approved", name)
		}
	}
	if w := e.do(req{method: http.MethodPost, path: pending.path("/approve"), cookies: []*http.Cookie{root, other.browser}}); w.Code != http.StatusForbidden || decode(t, w)["code"] != "browser_mismatch" {
		t.Errorf("another browser = %d %s", w.Code, w.Body)
	}

	denied := e.answerCLI(root, pending, "deny")
	if denied.Get("error") != "access_denied" || denied.Get("state") != c.state || denied.Get("code") != "" {
		t.Errorf("deny answered %v", denied)
	}
	if w := e.do(req{method: http.MethodPost, path: pending.path("/approve"), cookies: []*http.Cookie{root, pending.browser}}); w.Code != http.StatusNotFound {
		t.Errorf("approving a cancelled request = %d", w.Code)
	}
	e.flush()
	answers := map[string]int{}
	for _, ev := range e.d.AuditEvents(t, "auth.cli_approve") {
		answers[ev.Outcome+":"+ev.Reason]++
	}
	if answers["success:"] != 1 || answers["denied:access_denied"] != 1 {
		t.Errorf("approve events by outcome = %v", answers)
	}
}

func TestAUserHasAtMostFivePendingCLISignInsAndTwentyLiveSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.signIn("root@example.com")
	rootID := e.one(`SELECT id::text FROM users WHERE email = 'root@example.com'`)
	var pending []cliPending
	first := e.startCLI(root, newCLIClient(t))
	pending = append(pending, first)
	for range maxPendingCLILogins - 1 {
		pending = append(pending, e.startCLI(root, newCLIClient(t), first.browser))
	}
	c := newCLIClient(t)
	w := e.do(req{path: c.authorizePath(), cookies: []*http.Cookie{root, first.browser}})
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || !strings.HasPrefix(loc, c.redirect+"?") || !strings.Contains(loc, "error=too_many_pending") {
		t.Errorf("a sixth pending sign-in = %d, location %s", w.Code, loc)
	}
	e.approveCLI(root, pending[0])
	e.startCLI(root, c, first.browser)
	e.approveCLI(root, pending[1])

	e.d.Exec(t, `INSERT INTO sessions (token_hash, user_id, expires_at, kind, created_at)
		SELECT sha256(convert_to(g::text, 'UTF8')), $1, now() + interval '1 hour', 'cli', now() - g * interval '1 minute' FROM generate_series(1, 20) g`, rootID)
	e.cliSignIn(root)
	if got := e.one(`SELECT count(*)::text || ':' || count(*) FILTER (WHERE token_hash = sha256(convert_to('20', 'UTF8')))::text FROM sessions WHERE user_id = $1 AND kind = 'cli'`, rootID); got != "20:0" {
		t.Errorf("live:oldest after a 21st sign-in = %s", got)
	}
}

func TestAUserTokenEndsOnExpiryLogoutAndDeactivation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	root := e.signIn("root@example.com")
	pat := e.signIn("pat@example.com")
	me := func(token string) int {
		return e.do(req{path: "/api/v1/me", header: bearer(token)}).Code
	}

	expiring, expiringID := e.cliSignIn(root)
	e.d.Exec(t, `UPDATE sessions SET expires_at = now() WHERE id = $1`, expiringID)
	if code := me(expiring); code != http.StatusUnauthorized {
		t.Errorf("an expired user token = %d", code)
	}

	loggingOut, loggingOutID := e.cliSignIn(root)
	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/cli-sessions/" + loggingOutID, header: bearer(loggingOut)}); w.Code != http.StatusNoContent {
		t.Errorf("logout = %d %s", w.Code, w.Body)
	}
	if code := me(loggingOut); code != http.StatusUnauthorized {
		t.Errorf("a user token after logout = %d", code)
	}

	ended, endedID := e.cliSignIn(root)
	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/cli-sessions/" + endedID, cookies: []*http.Cookie{pat}}); w.Code != http.StatusNotFound {
		t.Errorf("another user ending it = %d", w.Code)
	}
	if w := e.do(req{method: http.MethodDelete, path: "/api/v1/me/cli-sessions/" + endedID, cookies: []*http.Cookie{root}}); w.Code != http.StatusNoContent {
		t.Errorf("ending it from the browser = %d %s", w.Code, w.Body)
	}
	if code := me(ended); code != http.StatusUnauthorized {
		t.Errorf("a user token ended from the browser = %d", code)
	}

	live, _ := e.cliSignIn(root)
	c := newCLIClient(t)
	code := e.approveCLI(root, e.startCLI(root, c))
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE email = 'root@example.com'`)
	if status := me(live); status != http.StatusUnauthorized {
		t.Errorf("a deactivated user's token = %d", status)
	}
	if w := e.exchangeCLI(c, code); w.Code != http.StatusBadRequest || decode(t, w)["code"] != "account_deactivated" {
		t.Errorf("a code allowed before deactivation = %d %s", w.Code, w.Body)
	}

	e.flush()
	var ends []string
	for _, ev := range e.d.AuditEvents(t, "auth.cli_logout") {
		if ev.Outcome == "success" && ev.TargetKind == "cli_session" {
			ends = append(ends, ev.TargetID+" from "+ev.Origin)
		}
	}
	if len(ends) != 2 || ends[0] != loggingOutID+" from cli" || ends[1] != endedID+" from web" {
		t.Errorf("ended sessions recorded = %v", ends)
	}
}
