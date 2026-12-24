package mcpauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMetadataDescribesThisServerAsIssuerAndItsMCPURLAsTheResource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if got := e.srv.Paths(); !slices.Equal(got, []string{
		"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource/w/:slug/mcp", "/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server",
		"/oauth/authorize", "/oauth/token", "/oauth/register", "/oauth/revoke",
	}) {
		t.Errorf("Paths = %v", got)
	}
	get := func(method, path string) *httptest.ResponseRecorder {
		return e.serve(httptest.NewRequestWithContext(t.Context(), method, path, nil))
	}
	rec := get(http.MethodGet, "/.well-known/oauth-authorization-server")
	wantBody(t, rec, http.StatusOK, `{
		"issuer":"http://observebase.test","authorization_endpoint":"http://observebase.test/oauth/authorize","token_endpoint":"http://observebase.test/oauth/token",
		"registration_endpoint":"http://observebase.test/oauth/register","revocation_endpoint":"http://observebase.test/oauth/revoke",
		"response_types_supported":["code"],"grant_types_supported":["authorization_code","refresh_token"],
		"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["none"],
		"revocation_endpoint_auth_methods_supported":["none"],"authorization_response_iss_parameter_supported":true}`)
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("metadata headers = %v", rec.Header())
	}
	if rec := get(http.MethodOptions, "/.well-known/oauth-authorization-server"); rec.Code != http.StatusNoContent {
		t.Errorf("OPTIONS = %d", rec.Code)
	}
	if rec := get(http.MethodPost, "/.well-known/oauth-authorization-server"); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD, OPTIONS" {
		t.Errorf("POST = %d %v", rec.Code, rec.Header())
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-protected-resource"} {
		got := decode[map[string]any](t, get(http.MethodGet, path), http.StatusOK)
		if got["resource"] != resourceURL || fmt.Sprint(got["authorization_servers"]) != "[http://observebase.test]" {
			t.Errorf("%s = %v", path, got)
		}
	}
}

func TestRegistrationStoresAPublicClientAndRefusesBadMetadata(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.post("/oauth/register", "application/json; charset=utf-8", `{"client_name":"  Probe Agent 7`+"\u200b"+` ","redirect_uris":["http://127.0.0.1:43110/callback","https://agent.example/cb"],"grant_types":["authorization_code"],"response_types":["code"]}`)
	got := decode[map[string]any](t, rec, http.StatusCreated)
	id, _ := got["client_id"].(string)
	issued, _ := got["client_id_issued_at"].(float64)
	if id == "" || time.Since(time.Unix(int64(issued), 0)) > time.Minute {
		t.Fatalf("registration = %v", got)
	}
	delete(got, "client_id")
	delete(got, "client_id_issued_at")
	want := map[string]any{"client_name": clientName, "redirect_uris": []any{callback, "https://agent.example/cb"}, "grant_types": []any{"authorization_code", "refresh_token"}, "response_types": []any{"code"}, "token_endpoint_auth_method": "none"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("registration = %v", got)
	}
	if stored := e.scalar(`SELECT name || ' ' || array_to_string(redirect_uris, ',') FROM oauth_clients WHERE id = $1`, id); stored != clientName+" "+callback+",https://agent.example/cb" {
		t.Errorf("stored client = %s", stored)
	}
	events := e.d.AuditEvents(t, "oauth.client_register")
	if len(events) != 1 || events[0].Outcome != "success" || events[0].TargetID != id {
		t.Errorf("audit = %+v", events)
	}
	unnamed := decode[map[string]any](t, e.post("/oauth/register", "application/json", `{"redirect_uris":["https://agent.example/cb"]}`), http.StatusCreated)
	if _, named := unnamed["client_name"]; named {
		t.Errorf("an unnamed client answered a name: %v", unnamed)
	}

	eleven := `["https://a.example/1"` + strings.Repeat(`,"https://a.example/1"`, 10) + `]`
	for _, tc := range []struct {
		name, contentType, body, code string
	}{
		{"form body", "application/x-www-form-urlencoded", `redirect_uris=https://a.example`, "invalid_client_metadata"},
		{"not JSON", "application/json", `{`, "invalid_client_metadata"},
		{"no redirect", "application/json", `{"redirect_uris":[]}`, "invalid_redirect_uri"},
		{"eleven redirects", "application/json", `{"redirect_uris":` + eleven + `}`, "invalid_redirect_uri"},
		{"plain http elsewhere", "application/json", `{"redirect_uris":["http://agent.example/cb"]}`, "invalid_redirect_uri"},
		{"fragment", "application/json", `{"redirect_uris":["https://agent.example/cb#x"]}`, "invalid_redirect_uri"},
		{"user info", "application/json", `{"redirect_uris":["https://u:p@agent.example/cb"]}`, "invalid_redirect_uri"},
		{"custom scheme", "application/json", `{"redirect_uris":["myapp://cb"]}`, "invalid_redirect_uri"},
		{"client credentials", "application/json", `{"redirect_uris":["https://agent.example/cb"],"grant_types":["client_credentials"]}`, "invalid_client_metadata"},
		{"token response", "application/json", `{"redirect_uris":["https://agent.example/cb"],"response_types":["token"]}`, "invalid_client_metadata"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/register", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", tc.contentType)
			r.RemoteAddr = "198.51.100." + strconv.Itoa(len(tc.name)) + ":1"
			got := decode[map[string]string](t, e.serve(r), http.StatusBadRequest)
			if got["error"] != tc.code || got["error_description"] == "" {
				t.Errorf("answer = %v, want %s", got, tc.code)
			}
		})
	}
	if n := e.scalar(`SELECT count(*)::text FROM oauth_clients`); n != "2" {
		t.Errorf("refused registrations stored clients: %s", n)
	}
	rec = e.serve(httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/oauth/register", nil))
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Methods") != "POST, OPTIONS" {
		t.Errorf("OPTIONS = %d %v", rec.Code, rec.Header())
	}
	rec = e.serve(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/register", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST, OPTIONS" {
		t.Errorf("GET = %d %v", rec.Code, rec.Header())
	}
	e.logs.AssertAbsent(t, clientName, callback)
}

func TestAuthorizeAnswersAPageUntilTheClientAndItsRedirectAreKnown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	client := e.register(clientName, callback)
	with := func(change func(url.Values)) url.Values {
		q := authorizeQuery(client)
		change(q)
		return q
	}
	for _, tc := range []struct {
		name string
		q    url.Values
		text string
	}{
		{"no client", with(func(q url.Values) { q.Del("client_id") }), "client_id and redirect_uri must each be given once"},
		{"two redirects", with(func(q url.Values) { q.Add("redirect_uri", callback) }), "client_id and redirect_uri must each be given once"},
		{"unknown client", with(func(q url.Values) { q.Set("client_id", "nope") }), "the client is not registered"},
		{"other redirect", with(func(q url.Values) { q.Set("redirect_uri", "https://evil.example/cb") }), "the redirect URI is not registered for this client"},
		{"other loopback host", with(func(q url.Values) { q.Set("redirect_uri", "http://localhost:43110/callback") }), "the redirect URI is not registered for this client"},
		{"other loopback path", with(func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:43110/other") }), "the redirect URI is not registered for this client"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.authorize(tc.q)
			want := "This connection link is not valid: " + tc.text + ". Start connecting again from your agent.\n"
			if rec.Code != http.StatusBadRequest || rec.Body.String() != want || rec.Header().Get("Location") != "" {
				t.Errorf("answer = %d %q", rec.Code, rec.Body)
			}
		})
	}
	rec := e.serve(httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/authorize", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Errorf("POST = %d %v", rec.Code, rec.Header())
	}

	t.Run("a loopback redirect matches on any port and an omitted one uses the only registered URI", func(t *testing.T) {
		for _, q := range []url.Values{with(func(q url.Values) { q.Set("redirect_uri", "http://127.0.0.1:9999/callback") }), with(func(q url.Values) { q.Del("redirect_uri") })} {
			if rec := e.authorize(q); rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/connect/") {
				t.Errorf("authorize %v = %d %v", q, rec.Code, rec.Header())
			}
		}
		stored := e.scalar(`SELECT string_agg(redirect_uri, ' ' ORDER BY redirect_uri) FROM login_states WHERE kind = 'oauth'`)
		if stored != callback+" http://127.0.0.1:9999/callback" {
			t.Errorf("stored redirects = %s", stored)
		}
	})
}

func TestAuthorizeSendsParameterErrorsBackToTheClient(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	client := e.register(clientName, callback)
	for _, tc := range []struct {
		name   string
		change func(url.Values)
		code   string
		state  string
	}{
		{"implicit flow", func(q url.Values) { q.Set("response_type", "token") }, "unsupported_response_type", state},
		{"no state", func(q url.Values) { q.Del("state") }, "", ""},
		{"long state", func(q url.Values) { q.Set("state", strings.Repeat("s", 1025)) }, "invalid_request", ""},
		{"two states", func(q url.Values) { q.Add("state", "x") }, "invalid_request", ""},
		{"plain PKCE", func(q url.Values) { q.Set("code_challenge_method", "plain") }, "invalid_request", state},
		{"short challenge", func(q url.Values) { q.Set("code_challenge", "abc") }, "invalid_request", state},
		{"no challenge", func(q url.Values) { q.Del("code_challenge") }, "invalid_request", state},
		{"other resource", func(q url.Values) { q.Set("resource", "https://other.example/mcp") }, "invalid_target", state},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := authorizeQuery(client)
			tc.change(q)
			rec := e.authorize(q)
			if rec.Code != http.StatusFound {
				t.Fatalf("answer = %d %s", rec.Code, rec.Body)
			}
			location := rec.Header().Get("Location")
			if tc.code == "" {
				if !strings.HasPrefix(location, "/connect/") {
					t.Errorf("a request without state was refused: %s", location)
				}
				return
			}
			got := redirected(t, location)
			if !strings.HasPrefix(location, callback+"?") || got.Get("error") != tc.code || got.Get("iss") != publicURL || got.Get("state") != tc.state || got.Get("error_description") == "" {
				t.Errorf("redirect = %s", location)
			}
		})
	}
	if n := e.scalar(`SELECT count(*)::text FROM login_states WHERE kind = 'oauth' AND data->>'state' IS NULL`); n != "1" {
		t.Errorf("requests without state = %s", n)
	}
	if n := e.scalar(`SELECT count(*)::text FROM login_states WHERE kind = 'oauth'`); n != "1" {
		t.Errorf("refused requests were stored: %s", n)
	}
}

func TestAConnectionRunsFromRegistrationToAnAuthenticatedAccessToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ana := e.user("Ana", auth.RoleEditor)
	client := e.register(clientName, callback)

	authorized := e.authorize(authorizeQuery(client))
	id := strings.TrimPrefix(authorized.Header().Get("Location"), "/connect/")
	cookie := browserCookie(t, authorized)
	if authorized.Code != http.StatusFound || cookie.Name != "observebase_connect" || !strings.HasPrefix(cookie.Value, "obw_") || !cookie.HttpOnly || cookie.Secure || cookie.MaxAge != 600 || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("authorize = %d %+v", authorized.Code, cookie)
	}
	if authorized.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("authorize headers = %v", authorized.Header())
	}
	stored := e.scalar(`SELECT encode(browser_hash, 'hex') || ' ' || (data->>'state') || ' ' || code_challenge || ' ' || (data->>'resource') FROM login_states WHERE id = $1`, id)
	if want := fmt.Sprintf("%x %s %s %s", sha(cookie.Value), state, challengeOf(verifier), resourceURL); stored != want {
		t.Errorf("stored request = %s, want %s", stored, want)
	}

	again := e.authorize(authorizeQuery(client), cookie)
	if browserCookie(t, again).Value != cookie.Value {
		t.Errorf("a second authorize in the same browser issued a new binding")
	}

	shown := decode[map[string]any](t, e.api("Ana", http.MethodGet, "/oauth/requests/"+id, "", cookie), http.StatusOK)
	recent(t, shown["expires_at"])
	recent(t, shown["client"].(map[string]any)["registered_at"])
	delete(shown, "expires_at")
	delete(shown["client"].(map[string]any), "registered_at")
	body, _ := json.Marshal(shown)
	want := fmt.Sprintf(`{"client":{"id":%q,"local":true,"name":%q,"redirect_host":"127.0.0.1:43110"},"id":%q,"replaces_grant":false,"user":{"email":"ana@example.com","id":%q,"name":"Ana","role":"editor"},"workspace":null}`, client, clientName, id, ana.ID)
	if string(body) != want {
		t.Errorf("request = %s\nwant      %s", body, want)
	}

	approved := decode[redirectJSON](t, e.api("Ana", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie), http.StatusOK)
	back := redirected(t, approved.RedirectTo)
	code := back.Get("code")
	if !strings.HasPrefix(approved.RedirectTo, callback+"?") || !strings.HasPrefix(code, "obc_") || back.Get("state") != state || back.Get("iss") != publicURL || len(back) != 3 {
		t.Fatalf("approve redirect = %s", approved.RedirectTo)
	}
	if n := e.scalar(`SELECT count(*)::text FROM login_states WHERE id = $1`, id); n != "0" {
		t.Errorf("an approved request stayed pending")
	}
	if rec := e.api("Ana", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("approving twice = %d", rec.Code)
	}

	rec := e.form("/oauth/token", exchangeForm(client, code))
	tokens := decode[tokenResponse](t, rec, http.StatusOK)
	if !strings.HasPrefix(tokens.AccessToken, "oba_") || !strings.HasPrefix(tokens.RefreshToken, "obr_") || tokens.TokenType != "Bearer" || tokens.ExpiresIn != 3600 {
		t.Fatalf("tokens = %+v", tokens)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Errorf("token headers = %v", rec.Header())
	}
	grant := e.scalar(`SELECT id::text FROM oauth_grants`)
	rows := e.scalar(`SELECT string_agg(kind || '=' || encode(token_hash, 'hex'), ' ' ORDER BY kind) FROM oauth_tokens WHERE grant_id = $1`, grant)
	if want := fmt.Sprintf("access=%x refresh=%x", sha(tokens.AccessToken), sha(tokens.RefreshToken)); rows != want {
		t.Errorf("stored tokens = %s, want %s", rows, want)
	}
	if got := e.scalar(`SELECT encode(code_hash, 'hex') || ' ' || (used_at IS NOT NULL) || ' ' || grant_id FROM oauth_codes`); got != fmt.Sprintf("%x true %s", sha(code), grant) {
		t.Errorf("stored code = %s", got)
	}
	everything := e.scalar(`SELECT concat_ws(' ', (SELECT string_agg(t::text, ' ') FROM oauth_tokens t), (SELECT string_agg(c::text, ' ') FROM oauth_codes c), (SELECT string_agg(g::text, ' ') FROM oauth_grants g))`)
	for _, secret := range []string{code, tokens.AccessToken, tokens.RefreshToken, cookie.Value} {
		if strings.Contains(everything, strings.SplitN(secret, "_", 2)[1]) {
			t.Errorf("a plaintext secret is stored")
		}
	}

	access, ok := e.bearer(tokens.AccessToken)
	if !ok || access.Principal.ID != ana.ID || access.Principal.Kind != auth.KindUser || access.Principal.Role != auth.RoleEditor || access.Principal.Email != "ana@example.com" ||
		access.Client != clientName || access.GrantID != grant || access.Mode != grantmode.Direct {
		t.Errorf("Authenticate = %+v %v", access, ok)
	}
	if used := e.scalar(`SELECT (last_used_at IS NOT NULL)::text FROM oauth_grants`); used != "true" {
		t.Errorf("an authenticated grant was not marked used")
	}
	if got := e.activity(grant); got != "mcp_client.connected::Ana" {
		t.Errorf("activity = %s", got)
	}
	for action, outcome := range map[string]string{"oauth.client_register": "success", "oauth.authorize": "success", "oauth.token": "success"} {
		events := e.d.AuditEvents(t, action)
		if len(events) == 0 || events[len(events)-1].Outcome != outcome {
			t.Errorf("%s audit = %+v", action, events)
		}
	}
	if tokenEvents := e.d.AuditEvents(t, "oauth.token"); tokenEvents[0].ActorID != ana.ID || tokenEvents[0].TargetID != grant || tokenEvents[0].Data["grant_type"] != "authorization_code" {
		t.Errorf("token audit = %+v", tokenEvents[0])
	}
	e.flush()
	e.logs.AssertAbsent(t, code, tokens.AccessToken, tokens.RefreshToken, cookie.Value, state, callback, "127.0.0.1:43110", clientName)
	approvedLog := e.logs.Find(t, "oauth request approved")
	if approvedLog["user_id"] != ana.ID || approvedLog["client_id"] != client {
		t.Errorf("approve log = %v", approvedLog)
	}
}

func TestConsentRoutesAnswerAnotherBrowser403AndNeitherShowNorConsumeTheRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	e.users["key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "00000000-0000-4000-8000-000000000001", Name: "ci", Role: auth.RoleAdmin}
	client := e.register(clientName, callback)
	id, cookie := e.pending(client)
	_, otherCookie := e.pending(e.register("Other", callback))
	if otherCookie.Value == cookie.Value {
		t.Fatal("two browsers share a binding")
	}
	mismatch := `{"error":"This connection was started in another browser. Approve only a connection you started yourself: start connecting again from your own agent.","code":"browser_mismatch"}`
	for _, method := range []string{http.MethodGet, http.MethodPost + " approve", http.MethodPost + " deny"} {
		verb, action, _ := strings.Cut(method, " ")
		path := "/oauth/requests/" + id
		if action != "" {
			path += "/" + action
		}
		t.Run(method, func(t *testing.T) {
			wantBody(t, e.api("Ana", verb, path, ""), http.StatusForbidden, mismatch)
			wantBody(t, e.api("Ana", verb, path, "", otherCookie), http.StatusForbidden, mismatch)
			wantBody(t, e.api("Ana", verb, path, "", &http.Cookie{Name: "observebase_connect", Value: "not-a-binding", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}), http.StatusForbidden, mismatch)
			wantBody(t, e.api("key", verb, path, "", cookie), http.StatusForbidden, `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`)
			wantBody(t, e.api("Ana", verb, strings.Replace(path, id, "00000000-0000-4000-8000-000000000009", 1), "", cookie), http.StatusNotFound, `{"error":"connection request not found","code":"not_found"}`)
		})
	}
	wantBody(t, e.api("Ana", http.MethodGet, "/oauth/requests/not-a-uuid", "", cookie), http.StatusNotFound, `{"error":"connection request not found","code":"not_found"}`)
	if n := e.scalar(`SELECT count(*)::text FROM login_states WHERE id = $1`, id); n != "1" {
		t.Fatalf("a refused browser consumed the request")
	}
	if e.approve("Ana", id, cookie) == "" {
		t.Error("the starting browser could not approve")
	}
	e.flush()
	warned := e.logs.Records(t)
	if !slices.ContainsFunc(warned, func(r map[string]any) bool {
		return r["msg"] == "oauth request opened in another browser" && r["client_id"] == client
	}) {
		t.Errorf("no warning for another browser: %s", e.logs)
	}
	e.logs.AssertAbsent(t, cookie.Value, otherCookie.Value, clientName)
}

func TestDenyingSendsAccessDeniedBackAndConsumesTheRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleViewer)
	client := e.register(clientName, callback)
	id, cookie := e.pending(client)
	got := decode[redirectJSON](t, e.api("Ana", http.MethodPost, "/oauth/requests/"+id+"/deny", "", cookie), http.StatusOK)
	back := redirected(t, got.RedirectTo)
	if !strings.HasPrefix(got.RedirectTo, callback+"?") || back.Get("error") != "access_denied" || back.Get("state") != state || back.Get("iss") != publicURL || back.Has("code") {
		t.Errorf("deny redirect = %s", got.RedirectTo)
	}
	if rec := e.api("Ana", http.MethodPost, "/oauth/requests/"+id+"/deny", "", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("denying twice = %d", rec.Code)
	}
	if n := e.scalar(`SELECT (SELECT count(*) FROM login_states) + (SELECT count(*) FROM oauth_codes)`); n != "0" {
		t.Errorf("a denied request left rows: %s", n)
	}
	q := authorizeQuery(client)
	q.Del("state")
	rec := e.authorize(q, cookie)
	stateless := strings.TrimPrefix(rec.Header().Get("Location"), "/connect/")
	got = decode[redirectJSON](t, e.api("Ana", http.MethodPost, "/oauth/requests/"+stateless+"/deny", "", cookie), http.StatusOK)
	if back := redirected(t, got.RedirectTo); back.Has("state") {
		t.Errorf("a request without state answered one: %s", got.RedirectTo)
	}
}

func TestTheTokenEndpointRefusesMalformedExchanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	client := e.register(clientName, callback)
	other := e.register("Other", callback)
	id, cookie := e.pending(client)
	code := e.approve("Ana", id, cookie)
	with := func(change func(url.Values)) url.Values {
		v := exchangeForm(client, code)
		change(v)
		return v
	}
	for _, tc := range []struct {
		name        string
		form        url.Values
		status      int
		code        string
		description string
	}{
		{"client secret", with(func(v url.Values) { v.Set("client_secret", "s") }), http.StatusUnauthorized, "invalid_client", "clients are public and authenticate with PKCE only"},
		{"two codes", with(func(v url.Values) { v.Add("code", code) }), http.StatusBadRequest, "invalid_request", "each parameter may be given only once"},
		{"no client", with(func(v url.Values) { v.Del("client_id") }), http.StatusBadRequest, "invalid_request", "client_id is required"},
		{"password grant", with(func(v url.Values) { v.Set("grant_type", "password") }), http.StatusBadRequest, "unsupported_grant_type", "grant_type must be authorization_code or refresh_token"},
		{"not a code", with(func(v url.Values) { v.Set("code", "abc") }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"unknown code", with(func(v url.Values) { v.Set("code", "obc_"+strings.Repeat("A", 43)) }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"other client", with(func(v url.Values) { v.Set("client_id", other) }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"other redirect", with(func(v url.Values) { v.Set("redirect_uri", "http://127.0.0.1:1/callback") }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"wrong verifier", with(func(v url.Values) { v.Set("code_verifier", strings.Repeat("w", 43)) }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"short verifier", with(func(v url.Values) { v.Set("code_verifier", "short") }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"verifier with a space", with(func(v url.Values) { v.Set("code_verifier", verifier[:44]+" ") }), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"other resource", with(func(v url.Values) { v.Set("resource", "https://other.example/mcp") }), http.StatusBadRequest, "invalid_target", "resource must be this server's MCP URL"},
		{"not a refresh token", refreshForm(client, "nope"), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
		{"unknown refresh token", refreshForm(client, "obr_"+strings.Repeat("A", 43)), http.StatusBadRequest, "invalid_grant", "the grant is invalid, expired or already used"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := e.form("/oauth/token", tc.form)
			wantBody(t, rec, tc.status, fmt.Sprintf(`{"error":%q,"error_description":%q}`, tc.code, tc.description))
			if tc.status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != `Basic realm="observebase"` {
				t.Errorf("401 headers = %v", rec.Header())
			}
		})
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/token", strings.NewReader(exchangeForm(client, code).Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Basic eDp5")
	wantBody(t, e.serve(r), http.StatusUnauthorized, `{"error":"invalid_client","error_description":"clients are public and authenticate with PKCE only"}`)
	wantBody(t, e.post("/oauth/token", "application/json", `{}`), http.StatusBadRequest, `{"error":"invalid_request","error_description":"Content-Type must be application/x-www-form-urlencoded"}`)
	wantBody(t, e.post("/oauth/token", "application/x-www-form-urlencoded", "code="+strings.Repeat("a", 65<<10)), http.StatusBadRequest, `{"error":"invalid_request","error_description":"the form body is invalid or too large"}`)
	if rec := e.serve(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/token", nil)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d", rec.Code)
	}

	e.d.Exec(t, `UPDATE oauth_codes SET expires_at = now() - interval '1 second'`)
	wantBody(t, e.form("/oauth/token", exchangeForm(client, code)), http.StatusBadRequest, `{"error":"invalid_grant","error_description":"the authorization code expired; start the connection again"}`)
	if n := e.scalar(`SELECT count(*)::text FROM oauth_grants`); n != "0" {
		t.Errorf("a refused exchange made a grant")
	}
	e.flush()
	if events := e.d.AuditEvents(t, "oauth.token"); len(events) != 0 {
		t.Errorf("refusals were recorded as exchanges: %+v", events)
	}
	e.logs.AssertAbsent(t, code, clientName, state)
}

func TestAReusedCodeRevokesTheGrantItMade(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	c := e.connect("Ana")
	wantBody(t, e.form("/oauth/token", exchangeForm(c.clientID, c.code)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"the authorization code was already used; start the connection again"}`)
	if _, ok := e.bearer(c.tokens.AccessToken); ok {
		t.Error("the grant of a reused code still authenticates")
	}
	if got := e.scalar(`SELECT revoked_reason FROM oauth_grants WHERE id = $1`, c.grantID); got != "code_reuse" {
		t.Errorf("revoked_reason = %s", got)
	}
	if got := e.activity(c.grantID); got != "mcp_client.connected::Ana mcp_client.disconnected:code_reuse:Ana" {
		t.Errorf("activity = %s", got)
	}
	wantBody(t, e.form("/oauth/token", exchangeForm(c.clientID, c.code)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"the authorization code was already used; start the connection again"}`)
	e.flush()
	if !strings.Contains(e.logs.String(), "oauth code reused; grant revoked") {
		t.Errorf("no warning for a reused code: %s", e.logs)
	}
	e.logs.AssertAbsent(t, c.code)
}

func TestARefreshRotatesAndAReusedRefreshTokenRevokesTheGrant(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	c := e.connect("Ana")
	form := refreshForm(c.clientID, c.tokens.RefreshToken)
	form.Set("resource", "HTTP://OBSERVEBASE.TEST/mcp/")
	next := decode[tokenResponse](t, e.form("/oauth/token", form), http.StatusOK)
	if next.AccessToken == c.tokens.AccessToken || next.RefreshToken == c.tokens.RefreshToken || next.ExpiresIn != 3600 {
		t.Fatalf("refresh = %+v", next)
	}
	for _, token := range []string{c.tokens.AccessToken, next.AccessToken} {
		if _, ok := e.bearer(token); !ok {
			t.Errorf("a live access token stopped authenticating")
		}
	}
	wantBody(t, e.form("/oauth/token", refreshForm(c.clientID, c.tokens.RefreshToken)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"this refresh token was already exchanged; use the refresh token that exchange returned"}`)
	other := refreshForm(c.clientID, next.RefreshToken)
	other.Set("resource", "https://other.example/mcp")
	wantBody(t, e.form("/oauth/token", other), http.StatusBadRequest, `{"error":"invalid_target","error_description":"resource must be this server's MCP URL"}`)
	wantBody(t, e.form("/oauth/token", refreshForm(e.register("Other", callback), next.RefreshToken)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"the grant is invalid, expired or already used"}`)

	e.d.Exec(t, `UPDATE oauth_tokens SET rotated_at = now() - interval '11 seconds' WHERE rotated_at IS NOT NULL`)
	wantBody(t, e.form("/oauth/token", refreshForm(c.clientID, c.tokens.RefreshToken)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"this connection was revoked because a refresh token was used twice; connect again","grant_state":"revoked","revoked_reason":"refresh_reuse"}`)
	for _, token := range []string{c.tokens.AccessToken, next.AccessToken} {
		if _, ok := e.bearer(token); ok {
			t.Errorf("an access token of a revoked grant authenticates")
		}
	}
	wantBody(t, e.form("/oauth/token", refreshForm(c.clientID, next.RefreshToken)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"this connection was revoked because a refresh token was used twice; connect again","grant_state":"revoked","revoked_reason":"refresh_reuse"}`)
	if got := e.activity(c.grantID); got != "mcp_client.connected::Ana mcp_client.disconnected:refresh_reuse:Ana" {
		t.Errorf("activity = %s", got)
	}
	e.flush()
	if events := e.d.AuditEvents(t, "oauth.token"); len(events) != 2 || events[1].Data["grant_type"] != "refresh_token" {
		t.Errorf("token audit = %+v", events)
	}
	e.logs.AssertAbsent(t, c.tokens.RefreshToken, next.RefreshToken, next.AccessToken)
}

func TestAnEndedGrantAuthenticatesNothingAndRefreshSaysWhy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		end  func(e *env, c connection)
		body string
	}{
		{"its user disconnected it", func(e *env, c connection) {
			if rec := e.api("Ana", http.MethodDelete, "/me/grants/"+c.grantID, ""); rec.Code != http.StatusNoContent {
				e.t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
			}
		}, `{"error":"invalid_grant","error_description":"the user disconnected this agent; connect again to ask for their approval","grant_state":"revoked","revoked_reason":"user"}`},
		{"an admin disconnected it", func(e *env, c connection) {
			if rec := e.api("Root", http.MethodDelete, "/grants/"+c.grantID, ""); rec.Code != http.StatusNoContent {
				e.t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
			}
		}, `{"error":"invalid_grant","error_description":"an admin disconnected this agent; connect again to ask for approval","grant_state":"revoked","revoked_reason":"admin"}`},
		{"its refresh token went unused", func(e *env, c connection) {
			e.d.Exec(e.t, `UPDATE oauth_grants SET expires_at = now() - interval '1 minute'`)
			e.d.Exec(e.t, `UPDATE oauth_tokens SET expires_at = now() - interval '1 minute'`)
		}, `{"error":"invalid_grant","error_description":"the refresh token expired after 30 days without use; connect again","grant_state":"expired"}`},
		{"it reached 90 days", func(e *env, c connection) {
			e.d.Exec(e.t, `UPDATE oauth_grants SET created_at = now() - interval '91 days', expires_at = now() - interval '1 day'`)
			e.d.Exec(e.t, `UPDATE oauth_tokens SET expires_at = now() - interval '1 day'`)
		}, `{"error":"invalid_grant","error_description":"the connection reached its 90 day limit; connect again","grant_state":"aged_out"}`},
		{"its user was deactivated", func(e *env, c connection) {
			e.d.Exec(e.t, `UPDATE users SET deactivated_at = now() WHERE name = 'Ana'`)
		}, `{"error":"invalid_grant","error_description":"the grant is invalid, expired or already used"}`},
		{"its user was removed", func(e *env, c connection) {
			e.d.Exec(e.t, `DELETE FROM users WHERE name = 'Ana'`)
		}, `{"error":"invalid_grant","error_description":"the grant is invalid, expired or already used"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.user("Ana", auth.RoleEditor)
			e.user("Root", auth.RoleAdmin)
			c := e.connect("Ana")
			tc.end(e, c)
			if access, ok := e.bearer(c.tokens.AccessToken); ok {
				t.Errorf("an ended grant authenticated %+v", access)
			}
			if tc.body != "" {
				wantBody(t, e.form("/oauth/token", refreshForm(c.clientID, c.tokens.RefreshToken)), http.StatusBadRequest, tc.body)
			}
		})
	}
}

func TestAuthenticateTakesOnlyALiveBearerAccessTokenForThisServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	c := e.connect("Ana")
	for _, header := range []string{"", "Bearer", "Basic " + c.tokens.AccessToken, "Bearer " + c.tokens.RefreshToken, "Bearer oba_short", "Bearer oba_" + strings.Repeat("A", 43)} {
		if _, ok, err := e.srv.Authenticate(t.Context(), header); ok || err != nil {
			t.Errorf("Authenticate(%q) = %v %v", header, ok, err)
		}
	}
	if _, ok, err := e.srv.Authenticate(t.Context(), "bearer "+c.tokens.AccessToken); !ok || err != nil {
		t.Errorf("a lower-case scheme was refused: %v", err)
	}
	u, _ := url.Parse("https://elsewhere.example")
	elsewhere := New(Config{PublicURL: u, Served: workspace.NewServed(workspace.Default())}, e.d.DB, nil)
	if _, ok, err := elsewhere.Authenticate(t.Context(), "Bearer "+c.tokens.AccessToken); ok || err != nil {
		t.Errorf("a token for another resource authenticated: %v", err)
	}
	e.d.Exec(t, `UPDATE oauth_tokens SET expires_at = now() - interval '1 second' WHERE kind = 'access'`)
	if _, ok := e.bearer(c.tokens.AccessToken); ok {
		t.Error("an expired access token authenticated")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := e.srv.Authenticate(canceled, "Bearer "+c.tokens.AccessToken); err == nil {
		t.Error("a failed read answered no error")
	}
}

func TestRevokeEndsOnlyTheClientsOwnGrant(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	c := e.connect("Ana")
	other := e.register("Other", callback)
	for _, tc := range []struct {
		name string
		form url.Values
	}{
		{"another client", url.Values{"token": {c.tokens.RefreshToken}, "client_id": {other}}},
		{"an unknown token", url.Values{"token": {"obr_" + strings.Repeat("B", 43)}, "client_id": {c.clientID}}},
		{"not a token", url.Values{"token": {"hello"}, "client_id": {c.clientID}}},
	} {
		if rec := e.form("/oauth/revoke", tc.form); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Errorf("%s = %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	if _, ok := e.bearer(c.tokens.AccessToken); !ok {
		t.Fatal("another client's revoke ended the grant")
	}
	wantBody(t, e.form("/oauth/revoke", url.Values{"token": {"a", "b"}}), http.StatusBadRequest, `{"error":"invalid_request","error_description":"each parameter may be given only once"}`)
	wantBody(t, e.post("/oauth/revoke", "text/plain", "token=x"), http.StatusBadRequest, `{"error":"invalid_request","error_description":"Content-Type must be application/x-www-form-urlencoded"}`)

	if rec := e.form("/oauth/revoke", url.Values{"token": {c.tokens.AccessToken}, "client_id": {c.clientID}}); rec.Code != http.StatusOK {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.bearer(c.tokens.AccessToken); ok {
		t.Error("a revoked grant authenticates")
	}
	wantBody(t, e.form("/oauth/token", refreshForm(c.clientID, c.tokens.RefreshToken)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"the client revoked this connection; connect again","grant_state":"revoked","revoked_reason":"client"}`)
	if rec := e.form("/oauth/revoke", url.Values{"token": {c.tokens.RefreshToken}, "client_id": {c.clientID}}); rec.Code != http.StatusOK {
		t.Errorf("revoking twice = %d", rec.Code)
	}
	if got := e.activity(c.grantID); got != "mcp_client.connected::Ana mcp_client.disconnected:client:Ana" {
		t.Errorf("activity = %s", got)
	}
	e.flush()
	if events := e.d.AuditEvents(t, "oauth.revoke"); len(events) != 1 || events[0].Outcome != "success" || events[0].TargetID != c.grantID {
		t.Errorf("revoke audit = %+v", events)
	}
	e.logs.AssertAbsent(t, c.tokens.AccessToken, c.tokens.RefreshToken, clientName)
}

func TestConnectedAgentRoutesListSetModeAndDisconnect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ana := e.user("Ana", auth.RoleViewer)
	e.user("Bo", auth.RoleEditor)
	e.user("Root", auth.RoleAdmin)
	e.users["key"] = auth.Principal{Kind: auth.KindServiceAccount, ID: "00000000-0000-4000-8000-000000000001", Name: "ci", Role: auth.RoleAdmin}
	first := e.connect("Ana")
	second := e.connectClient("Ana", e.register("", "https://agent.example/cb", callback))
	bos := e.connect("Bo")
	e.d.Exec(t, `UPDATE oauth_grants SET created_at = now() - interval '1 hour' WHERE id = $1`, first.grantID)

	list := decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants", ""), http.StatusOK)
	if len(list.Grants) != 2 || list.Grants[0].ID != second.grantID || list.Grants[1].ID != first.grantID || list.NextCursor != nil {
		t.Fatalf("mine = %+v", list)
	}
	g := list.Grants[1]
	if g.Client.ID != first.clientID || *g.Client.Name != clientName || g.Client.RedirectHost != "127.0.0.1:43110" || !g.Client.Local ||
		g.User != (grantUserJSON{ID: ana.ID, Name: "Ana", Email: "ana@example.com"}) || g.State != "active" || g.Mode != "direct" || g.Presence != "offline" || g.RevokedReason != nil || g.LastSeenAt != nil || g.LastUsedAt != nil {
		t.Errorf("grant = %+v", g)
	}
	if s := list.Grants[0].Client; s.Name != nil || s.RedirectHost != "agent.example" || s.Local {
		t.Errorf("unnamed client = %+v", s)
	}
	page := decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants?limit=1", ""), http.StatusOK)
	if len(page.Grants) != 1 || page.Grants[0].ID != second.grantID || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	page = decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants?limit=1&cursor="+*page.NextCursor, ""), http.StatusOK)
	if len(page.Grants) != 1 || page.Grants[0].ID != first.grantID || page.NextCursor != nil {
		t.Errorf("second page = %+v", page)
	}
	if list.TotalCount != 2 || page.TotalCount != 2 {
		t.Errorf("total_count = %d and %d, want 2", list.TotalCount, page.TotalCount)
	}
	jumped := decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants?limit=1&offset=1", ""), http.StatusOK)
	if len(jumped.Grants) != 1 || jumped.Grants[0].ID != first.grantID || jumped.NextCursor != nil || jumped.TotalCount != 2 {
		t.Errorf("offset page = %+v", jumped)
	}
	if past := decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants?limit=1&offset=5", ""), http.StatusOK); len(past.Grants) != 0 || past.TotalCount != 2 {
		t.Errorf("page past the end = %+v", past)
	}
	for _, query := range []string{"limit=0", "limit=251", "cursor=%25%25", "offset=1&cursor=x", "include_ended=yes"} {
		if rec := e.api("Ana", http.MethodGet, "/me/grants?"+query, ""); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
			t.Errorf("%s = %d %s", query, rec.Code, rec.Body)
		}
	}

	updated := decode[grantJSON](t, e.api("Ana", http.MethodPatch, "/me/grants/"+first.grantID, `{"mode":"propose"}`), http.StatusOK)
	if updated.ID != first.grantID || updated.Mode != "propose" {
		t.Errorf("updated = %+v", updated)
	}
	if access, _ := e.bearer(first.tokens.AccessToken); access.Mode != grantmode.Propose {
		t.Errorf("mode after PATCH = %s", access.Mode)
	}
	for _, tc := range []struct{ as, id, body, want string }{
		{"Ana", first.grantID, `{"mode":"auto"}`, `{"error":"mode must be direct or propose","code":"invalid_request"}`},
		{"Ana", bos.grantID, `{"mode":"propose"}`, `{"error":"connected agent not found","code":"not_found"}`},
		{"Ana", "not-a-uuid", `{"mode":"propose"}`, `{"error":"id must be a UUID","code":"invalid_request"}`},
		{"key", first.grantID, `{"mode":"direct"}`, `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`},
	} {
		rec := e.api(tc.as, http.MethodPatch, "/me/grants/"+tc.id, tc.body)
		var status int
		switch {
		case strings.Contains(tc.want, "not_found"):
			status = http.StatusNotFound
		case strings.Contains(tc.want, `"forbidden"`):
			status = http.StatusForbidden
		default:
			status = http.StatusBadRequest
		}
		wantBody(t, rec, status, tc.want)
	}

	wantBody(t, e.api("Ana", http.MethodDelete, "/me/grants/"+bos.grantID, ""), http.StatusNotFound, `{"error":"connected agent not found","code":"not_found"}`)
	if rec := e.api("Ana", http.MethodDelete, "/me/grants/"+second.grantID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
	}
	wantBody(t, e.api("Ana", http.MethodDelete, "/me/grants/"+second.grantID, ""), http.StatusNotFound, `{"error":"connected agent not found","code":"not_found"}`)
	wantBody(t, e.api("Ana", http.MethodPatch, "/me/grants/"+second.grantID, `{"mode":"direct"}`), http.StatusNotFound, `{"error":"connected agent not found","code":"not_found"}`)
	if got := e.activity(second.grantID); got != "mcp_client.connected::Ana mcp_client.disconnected:user:Ana" {
		t.Errorf("activity = %s", got)
	}
	live := decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants", ""), http.StatusOK)
	ended := decode[grantListJSON](t, e.api("Ana", http.MethodGet, "/me/grants?include_ended=true", ""), http.StatusOK)
	if len(live.Grants) != 1 || len(ended.Grants) != 2 || ended.Grants[0].State != "revoked" || *ended.Grants[0].RevokedReason != "user" {
		t.Errorf("live %+v ended %+v", live, ended)
	}

	wantBody(t, e.api("Ana", http.MethodGet, "/grants", ""), http.StatusForbidden, `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`)
	wantBody(t, e.api("key", http.MethodGet, "/grants", ""), http.StatusForbidden, `{"error":"service accounts cannot use this endpoint","code":"forbidden"}`)
	all := decode[grantListJSON](t, e.api("Root", http.MethodGet, "/grants", ""), http.StatusOK)
	if len(all.Grants) != 2 || all.Grants[0].ID != bos.grantID || all.Grants[1].ID != first.grantID {
		t.Errorf("all = %+v", all)
	}
	if rec := e.api("Root", http.MethodDelete, "/grants/"+bos.grantID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("admin disconnect = %d %s", rec.Code, rec.Body)
	}
	wantBody(t, e.api("Root", http.MethodDelete, "/grants/"+bos.grantID, ""), http.StatusNotFound, `{"error":"connected agent not found","code":"not_found"}`)
	if got := e.activity(bos.grantID); got != "mcp_client.connected::Bo mcp_client.disconnected:admin:Root" {
		t.Errorf("activity = %s", got)
	}
	if by := e.scalar(`SELECT revoked_by::text FROM oauth_grants WHERE id = $1`, bos.grantID); by != e.users["Root"].ID {
		t.Errorf("revoked_by = %s", by)
	}
	e.flush()
	e.logs.AssertAbsent(t, clientName, callback)
}

func TestApprovingA21stClientAnswers409AndKeepsTheRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ana := e.user("Ana", auth.RoleEditor)
	kept := e.connect("Ana")
	e.d.Exec(t, `WITH c AS (INSERT INTO oauth_clients (name, redirect_uris) SELECT 'c' || i, ARRAY['https://a.example/cb'] FROM generate_series(1, 19) i RETURNING id)
		INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) SELECT '00000000-0000-0000-0000-000000000001', id, $1, $2, now() + interval '1 day' FROM c`, ana.ID, resourceURL)
	id, cookie := e.pending(e.register("Twenty-first", callback))
	wantBody(t, e.api("Ana", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie), http.StatusConflict,
		`{"error":"You have 20 connected agents. Disconnect one in Preferences, under Connected agents, then try again.","code":"too_many_grants"}`)
	if n := e.scalar(`SELECT count(*)::text FROM login_states WHERE id = $1`, id); n != "1" {
		t.Error("a refused approval consumed the request")
	}

	again, cookie := e.pending(kept.clientID)
	shown := decode[requestJSON](t, e.api("Ana", http.MethodGet, "/oauth/requests/"+again, "", cookie), http.StatusOK)
	if !shown.ReplacesGrant {
		t.Error("a reconnection does not say it replaces a grant")
	}
	code := e.approve("Ana", again, cookie)
	replaced := decode[tokenResponse](t, e.form("/oauth/token", exchangeForm(kept.clientID, code)), http.StatusOK)
	if _, ok := e.bearer(kept.tokens.AccessToken); ok {
		t.Error("a replaced grant still authenticates")
	}
	if _, ok := e.bearer(replaced.AccessToken); !ok {
		t.Error("the new grant does not authenticate")
	}
	wantBody(t, e.form("/oauth/token", refreshForm(kept.clientID, kept.tokens.RefreshToken)), http.StatusBadRequest,
		`{"error":"invalid_grant","error_description":"a newer connection of this client replaced this one; use its tokens","grant_state":"revoked","revoked_reason":"replaced"}`)
}

func TestLimitsAnswer429WithRetryAfter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	client := e.register(clientName, callback)
	for range 20 {
		e.authorize(authorizeQuery(client))
	}
	rec := e.authorize(authorizeQuery(client))
	if rec.Code != http.StatusTooManyRequests || rec.Body.String() != "too many connection attempts, wait a minute\n" || rec.Header().Get("Retry-After") == "" {
		t.Errorf("21st authorize = %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	for range 9 {
		e.register(clientName, callback)
	}
	rec = e.post("/oauth/register", "application/json", `{"redirect_uris":["https://a.example/cb"]}`)
	wantBody(t, rec, http.StatusTooManyRequests, `{"error":"temporarily_unavailable","error_description":"too many requests"}`)
	if rec.Header().Get("Retry-After") == "" {
		t.Errorf("no Retry-After: %v", rec.Header())
	}
	for range 30 {
		e.form("/oauth/revoke", url.Values{"token": {"x"}})
	}
	wantBody(t, e.form("/oauth/revoke", url.Values{"token": {"x"}}), http.StatusTooManyRequests, `{"error":"temporarily_unavailable","error_description":"too many requests"}`)

	full := newEnv(t)
	full.d.Exec(t, `INSERT INTO oauth_clients (name, redirect_uris) SELECT 'c' || i, ARRAY['https://a.example/cb'] FROM generate_series(1, 1000) i`)
	wantBody(t, full.post("/oauth/register", "application/json", `{"redirect_uris":["https://a.example/cb"]}`), http.StatusTooManyRequests, `{"error":"temporarily_unavailable","error_description":"too many requests"}`)
}

func TestPruneJobRemovesOnlyStaleRows(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ana := e.user("Ana", auth.RoleEditor)
	live := e.connect("Ana")
	e.pending(live.clientID)
	stale := e.register("Stale", callback)
	e.d.Exec(t, `UPDATE oauth_clients SET registered_at = now() - interval '2 days' WHERE id = $1`, stale)
	e.d.Exec(t, `INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at, created_at, revoked_at, revoked_reason) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, now() + interval '1 day', now() - interval '40 days', now() - interval '31 days', 'user')`, live.clientID, ana.ID, resourceURL)
	e.d.Exec(t, `INSERT INTO oauth_codes (workspace_id, code_hash, client_id, user_id, redirect_uri, code_challenge, resource, expires_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, $4, $5, $6, now() - interval '11 minutes')`,
		sha("old code"), live.clientID, ana.ID, callback, challengeOf(verifier), resourceURL)
	e.d.Exec(t, `UPDATE oauth_tokens SET expires_at = now() - interval '1 second' WHERE kind = 'access'`)
	if err := PruneJob(e.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := PruneClientsJob(e.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := e.scalar(`SELECT concat_ws(' ', (SELECT count(*) FROM oauth_clients), (SELECT count(*) FROM oauth_grants), (SELECT count(*) FROM oauth_codes), (SELECT count(*) FROM oauth_tokens), (SELECT count(*) FROM login_states WHERE kind = 'oauth'))`)
	if got != "1 1 1 1 1" {
		t.Errorf("clients grants codes tokens requests = %s", got)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := PruneJob(e.d.DB)(canceled); err == nil {
		t.Error("a canceled prune answered no error")
	}
}

func TestASecurePublicURLBindsTheBrowserWithAHostPrefixedCookie(t *testing.T) {
	t.Parallel()
	e := newEnvAt(t, "https://observebase.example/")
	e.user("Ana", auth.RoleEditor)
	client := e.register(clientName, callback)
	q := authorizeQuery(client)
	q.Set("resource", "https://Observebase.example/mcp")
	rec := e.authorize(q)
	cookie := browserCookie(t, rec)
	if rec.Code != http.StatusFound || cookie.Name != "__Host-observebase_connect" || !cookie.Secure {
		t.Fatalf("authorize = %d %+v", rec.Code, cookie)
	}
	id := strings.TrimPrefix(rec.Header().Get("Location"), "/connect/")
	if rec := e.api("Ana", http.MethodGet, "/oauth/requests/"+id, "", &http.Cookie{Name: "observebase_connect", Value: cookie.Value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}); rec.Code != http.StatusForbidden {
		t.Errorf("the unprefixed cookie was accepted: %d", rec.Code)
	}
	code := e.approve("Ana", id, cookie)
	form := exchangeForm(client, code)
	form.Del("resource")
	tokens := decode[tokenResponse](t, e.form("/oauth/token", form), http.StatusOK)
	if _, ok := e.bearer(tokens.AccessToken); !ok {
		t.Error("a token of the https server does not authenticate")
	}
	if got := e.scalar(`SELECT resource FROM oauth_grants`); got != "https://observebase.example/mcp" {
		t.Errorf("grant resource = %s", got)
	}
}

func TestGrantStatesNameEveryEnding(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		facts grantFacts
		want  string
	}{
		{grantFacts{revoked: true, created: now, expires: now.Add(time.Hour), now: now}, GrantStateRevoked},
		{grantFacts{created: now, expires: now.Add(time.Hour), now: now}, GrantStateActive},
		{grantFacts{created: now.Add(-40 * 24 * time.Hour), expires: now.Add(-time.Minute), now: now}, GrantStateExpired},
		{grantFacts{created: now.Add(-grantMaxAge), expires: now, now: now}, GrantStateAgedOut},
	} {
		if got := grantStateOf(tc.facts); got != tc.want {
			t.Errorf("grantStateOf(%+v) = %s, want %s", tc.facts, got, tc.want)
		}
	}
	if got := (&endedGrant{state: GrantStateRevoked, revokedReason: "unknown"}).description(); got != "this connection was revoked; connect again" {
		t.Errorf("unknown reason = %s", got)
	}
	if got := (&endedGrant{}).Error(); got != "invalid_grant" {
		t.Errorf("Error = %s", got)
	}
}

func TestAFailingDatabaseAnswersServerErrorsAndLogsNoSecrets(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	e.user("Root", auth.RoleAdmin)
	c := e.connect("Ana")
	id, cookie := e.pending(c.clientID)
	e.d.Exec(t, `ALTER TABLE login_states RENAME TO broken_states`)
	rec := e.authorize(authorizeQuery(c.clientID), cookie)
	if back := redirected(t, rec.Header().Get("Location")); rec.Code != http.StatusFound || back.Get("error") != "server_error" || back.Get("state") != state {
		t.Errorf("authorize = %d %v", rec.Code, rec.Header())
	}
	internal := `{"error":"internal error","code":"internal"}`
	for _, path := range []string{"", "/approve", "/deny"} {
		method := http.MethodPost
		if path == "" {
			method = http.MethodGet
		}
		wantBody(t, e.api("Ana", method, "/oauth/requests/"+id+path, "", cookie), http.StatusInternalServerError, internal)
	}
	for _, table := range []string{"oauth_clients", "oauth_grants", "oauth_tokens", "oauth_codes"} {
		e.d.Exec(t, `ALTER TABLE `+table+` RENAME TO broken_`+strings.TrimPrefix(table, "oauth_"))
	}
	direct := httptest.NewRecorder()
	e.srv.ServeHTTP(direct, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/oauth/authorize?"+authorizeQuery(c.clientID).Encode(), nil))
	if direct.Code != http.StatusInternalServerError || direct.Body.String() != "the server could not read the connection request\n" {
		t.Errorf("authorize = %d %q", direct.Code, direct.Body)
	}
	serverError := `{"error":"server_error","error_description":"internal error"}`
	wantBody(t, e.post("/oauth/register", "application/json", `{"client_name":"x","redirect_uris":["https://a.example/cb"]}`), http.StatusInternalServerError, serverError)
	wantBody(t, e.form("/oauth/token", exchangeForm(c.clientID, c.code)), http.StatusInternalServerError, serverError)
	wantBody(t, e.form("/oauth/token", refreshForm(c.clientID, c.tokens.RefreshToken)), http.StatusInternalServerError, serverError)
	wantBody(t, e.form("/oauth/revoke", url.Values{"token": {c.tokens.AccessToken}, "client_id": {c.clientID}}), http.StatusInternalServerError, serverError)
	for _, call := range []struct{ as, method, path, body string }{
		{"Ana", http.MethodGet, "/me/grants", ""},
		{"Root", http.MethodGet, "/grants", ""},
		{"Ana", http.MethodPatch, "/me/grants/" + c.grantID, `{"mode":"propose"}`},
		{"Ana", http.MethodDelete, "/me/grants/" + c.grantID, ""},
		{"Root", http.MethodDelete, "/grants/" + c.grantID, ""},
	} {
		wantBody(t, e.api(call.as, call.method, call.path, call.body), http.StatusInternalServerError, internal)
	}
	if _, ok, err := e.srv.Authenticate(t.Context(), "Bearer "+c.tokens.AccessToken); ok || err == nil {
		t.Errorf("Authenticate = %v %v", ok, err)
	}
	if err := PruneJob(e.d.DB)(t.Context()); err == nil {
		t.Error("prune answered no error")
	}
	e.flush()
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "register oauth client"), "oauth_register_failed", c.code, c.tokens.AccessToken, c.tokens.RefreshToken, cookie.Value, state, callback, clientName)
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "create oauth request"), "oauth_request_failed")
	e.logs.AssertSafeFailure(t, e.logs.Find(t, "revoke oauth token"), "oauth_revoke_failed")
}
