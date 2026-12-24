package mcpauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/opaquetoken"
	"github.com/observebase/observebase/internal/workspace"
)

type secondWorkspace struct {
	id     workspace.Workspace
	client string
	user   auth.Principal
	both   *Server
}

func (e *env) secondWorkspace() secondWorkspace {
	e.t.Helper()
	b := workspace.Workspace{ID: uuid.New()}
	e.d.Exec(e.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, b.ID, "b-"+b.ID.String()[:8])
	user := e.user("Bea", auth.RoleEditor)
	e.d.Exec(e.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, b.ID, user.ID)
	public, err := url.Parse(publicURL)
	if err != nil {
		e.t.Fatal(err)
	}
	both := New(Config{PublicURL: public, Served: workspace.NewServed(workspace.Default(), b), Multi: true}, e.d.DB, e.srv.users)
	return secondWorkspace{id: b, client: e.register(clientName, callback), user: user, both: both}
}

func (s secondWorkspace) grant(e *env) (access, refresh, grantID string) {
	e.t.Helper()
	access, accessHash, err := opaquetoken.New(opaquetoken.OAuthAccessPrefix)
	if err != nil {
		e.t.Fatal(err)
	}
	refresh, refreshHash, err := opaquetoken.New(opaquetoken.OAuthRefreshPrefix)
	if err != nil {
		e.t.Fatal(err)
	}
	grantID = e.scalar(`INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at) VALUES ($1, $2, $3, $4, now() + interval '30 days') RETURNING id::text`, s.id.ID, s.client, s.user.ID, resourceURL)
	e.d.Exec(e.t, `INSERT INTO oauth_tokens (workspace_id, token_hash, grant_id, kind, expires_at) VALUES ($1, $2, $3, 'access', now() + interval '1 hour')`, s.id.ID, accessHash, grantID)
	e.d.Exec(e.t, `INSERT INTO oauth_tokens (workspace_id, token_hash, grant_id, kind, expires_at) VALUES ($1, $2, $3, 'refresh', now() + interval '30 days')`, s.id.ID, refreshHash, grantID)
	return access, refresh, grantID
}

func TestAnAccessTokenOfASecondWorkspaceOpensThatWorkspace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.secondWorkspace()
	access, _, grantID := s.grant(e)

	got, ok, err := s.both.Authenticate(t.Context(), "Bearer "+access)
	if err != nil || !ok {
		t.Fatalf("a server serving both workspaces: %v, %v", ok, err)
	}
	if got.Workspace.ID != s.id.ID || got.GrantID != grantID {
		t.Errorf("the token opened workspace %s grant %s, want %s grant %s", got.Workspace.ID, got.GrantID, s.id.ID, grantID)
	}
	if _, ok, err := e.srv.Authenticate(t.Context(), "Bearer "+access); ok || err != nil {
		t.Errorf("a server that does not serve the workspace accepted its token: %v, %v", ok, err)
	}
	e.user("Ana", auth.RoleEditor)
	mine := e.connect("Ana")
	if got, ok, err := s.both.Authenticate(t.Context(), "Bearer "+mine.tokens.AccessToken); err != nil || !ok || got.Workspace != workspace.Default() {
		t.Errorf("a token of the first workspace on a server serving both = %v, %v, %v", got.Workspace.ID, ok, err)
	}
}

func TestACodeAndARefreshTokenOfASecondWorkspaceExchangeThere(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.secondWorkspace()
	code, codeHash, err := opaquetoken.New(opaquetoken.OAuthCodePrefix)
	if err != nil {
		t.Fatal(err)
	}
	e.d.Exec(t, `INSERT INTO oauth_codes (workspace_id, code_hash, client_id, user_id, redirect_uri, code_challenge, resource, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, now() + interval '1 minute')`,
		s.id.ID, codeHash, s.client, s.user.ID, callback, challengeOf(verifier), resourceURL)

	if _, err := e.srv.exchangeCode(t.Context(), tokenForm{code: code, clientID: s.client, redirectURI: callback, verifier: verifier, resource: resourceURL}); !errors.Is(err, errInvalidGrant) {
		t.Errorf("a code of a workspace the server does not serve = %v, want invalid_grant", err)
	}
	resp, err := s.both.exchangeCode(t.Context(), tokenForm{code: code, clientID: s.client, redirectURI: callback, verifier: verifier, resource: resourceURL})
	if err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(`SELECT workspace_id::text FROM oauth_grants WHERE user_id = $1`, s.user.ID); got != s.id.ID.String() {
		t.Errorf("the grant made from the code landed in workspace %s", got)
	}
	if got := e.scalar(`SELECT count(*)::text FROM oauth_tokens WHERE workspace_id = $1`, s.id.ID); got != "2" {
		t.Errorf("%s tokens in the second workspace after the exchange, want 2", got)
	}

	if _, err := e.srv.refresh(t.Context(), tokenForm{refreshToken: resp.RefreshToken, clientID: s.client}); !errors.Is(err, errInvalidGrant) {
		t.Errorf("a refresh token of a workspace the server does not serve = %v, want invalid_grant", err)
	}
	if _, err := s.both.refresh(t.Context(), tokenForm{refreshToken: resp.RefreshToken, clientID: s.client}); err != nil {
		t.Fatalf("refresh on a server serving both: %v", err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM oauth_tokens WHERE workspace_id = $1`, s.id.ID); got != "4" {
		t.Errorf("%s tokens in the second workspace after the refresh, want 4", got)
	}
	if got := e.scalar(`SELECT count(*)::text FROM oauth_tokens WHERE workspace_id = $1`, workspace.DefaultID); got != "0" {
		t.Errorf("the first workspace holds %s of the second's tokens", got)
	}
}

func TestRevokingATokenOfASecondWorkspaceRevokesItsGrant(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.secondWorkspace()
	access, _, grantID := s.grant(e)
	revoke := func(srv *Server) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/revoke", nil)
		if err := srv.revokeToken(r, access, s.client); err != nil {
			t.Fatal(err)
		}
	}
	revoke(e.srv)
	if got := e.scalar(`SELECT coalesce(revoked_reason, 'live') FROM oauth_grants WHERE id = $1`, grantID); got != "live" {
		t.Errorf("a server that does not serve the workspace revoked its grant: %s", got)
	}
	revoke(s.both)
	if got := e.scalar(`SELECT coalesce(revoked_reason, 'live') FROM oauth_grants WHERE id = $1`, grantID); got != "client" {
		t.Errorf("the grant reads %s after its token was revoked", got)
	}
}

func TestPruneClientsKeepsAClientThatOnlyAnotherWorkspaceUses(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.secondWorkspace()
	s.grant(e)
	unused := e.register("Unused", callback)
	e.d.Exec(t, `UPDATE oauth_clients SET registered_at = now() - interval '2 days'`)

	if err := PruneJob(e.d.DB)(workspace.With(t.Context(), workspace.Default())); err != nil {
		t.Fatal(err)
	}
	if err := PruneClientsJob(e.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(`SELECT count(*)::text FROM oauth_clients WHERE id = $1`, s.client); got != "1" {
		t.Errorf("a client with a grant in another workspace was pruned")
	}
	if got := e.scalar(`SELECT count(*)::text FROM oauth_grants WHERE client_id = $1`, s.client); got != "1" {
		t.Errorf("pruning removed the grant of that client")
	}
	if got := e.scalar(`SELECT count(*)::text FROM oauth_clients WHERE id = $1`, unused); got != "0" {
		t.Errorf("a client no workspace uses survived the prune")
	}
}

type twoWorkspaces struct {
	*env
	second workspace.Workspace
	slug   string
}

func newTwoWorkspaces(t *testing.T) twoWorkspaces {
	t.Helper()
	return newTwoWorkspacesFrom(newEnv(t))
}

func newTwoWorkspacesFrom(e *env) twoWorkspaces {
	t := e.t
	t.Helper()
	second := workspace.Workspace{ID: uuid.New()}
	slug := "b-" + second.ID.String()[:8]
	e.d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, second.ID, slug)
	served := workspace.NewServed()
	served.Serve(workspace.Default(), "default")
	served.Serve(second, slug)
	public, err := url.Parse(publicURL)
	if err != nil {
		t.Fatal(err)
	}
	e.route(New(Config{PublicURL: public, Logger: e.srv.logger, Served: served, Multi: true}, e.d.DB, e.srv.users))
	return twoWorkspaces{env: e, second: second, slug: slug}
}

func (w twoWorkspaces) member(name string) auth.Principal {
	w.t.Helper()
	p := w.user(name, auth.RoleEditor)
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'editor')`, w.second.ID, p.ID)
	return p
}

func (w twoWorkspaces) pendingFor(clientID, resource string) (string, *http.Cookie) {
	w.t.Helper()
	q := authorizeQuery(clientID)
	q.Set("resource", resource)
	rec := w.authorize(q)
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/connect/") {
		w.t.Fatalf("authorize answered %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	return strings.TrimPrefix(rec.Header().Get("Location"), "/connect/"), browserCookie(w.t, rec)
}

func (w twoWorkspaces) exchange(clientID, code, resource string) tokenResponse {
	w.t.Helper()
	form := exchangeForm(clientID, code)
	form.Set("resource", resource)
	return decode[tokenResponse](w.t, w.form("/oauth/token", form), http.StatusOK)
}

func (w twoWorkspaces) on(slug string, id workspace.Workspace) context.Context {
	return workspace.WithNamed(w.t.Context(), workspace.Name{Slug: slug, Workspace: id})
}

func (w twoWorkspaces) opens(ctx context.Context, token string) (workspace.Workspace, bool) {
	w.t.Helper()
	access, ok, err := w.srv.Authenticate(ctx, "Bearer "+token)
	if err != nil {
		w.t.Fatal(err)
	}
	return access.Workspace, ok
}

func TestAGrantForAWorkspaceIsMadeThereAndRefusedOnAnotherWorkspacesURL(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t)
	w.member("Ana")
	client := w.register(clientName, callback)
	resource := publicURL + "/w/" + w.slug + "/mcp"
	id, cookie := w.pendingFor(client, resource)
	if got := w.scalar(`SELECT data->>'resource' FROM login_states WHERE id = $1`, id); got != resource {
		t.Errorf("the request stored resource %s", got)
	}

	shown := decode[map[string]any](t, w.api("Ana", http.MethodGet, "/oauth/requests/"+id, "", cookie), http.StatusOK)
	if shown["workspace"] != w.slug {
		t.Errorf("the request names workspace %v, want %s", shown["workspace"], w.slug)
	}
	refused := w.apiIn("default", "Ana", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie)
	wantBody(t, refused, http.StatusConflict, `{"code":"wrong_workspace","error":"`+wrongWorkspaceMessage+`"}`)
	if got := w.scalar(`SELECT count(*)::text FROM login_states WHERE id = $1`, id); got != "1" {
		t.Errorf("approving in the wrong workspace consumed the request")
	}

	approved := decode[redirectJSON](t, w.apiIn(w.slug, "Ana", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie), http.StatusOK)
	code := redirected(t, approved.RedirectTo).Get("code")
	if got := w.scalar(`SELECT workspace_id::text || ' ' || resource FROM oauth_codes WHERE code_hash = $1`, sha(code)); got != w.second.ID.String()+" "+resource {
		t.Errorf("the code is %s, want it in the second workspace for its resource", got)
	}
	tokens := w.exchange(client, code, resource)

	if got, ok := w.opens(w.on(w.slug, w.second), tokens.AccessToken); !ok || got != w.second {
		t.Errorf("on its workspace's URL = %v %v", got.ID, ok)
	}
	if _, ok := w.opens(w.on("default", workspace.Default()), tokens.AccessToken); ok {
		t.Error("a grant for the second workspace was accepted on the first workspace's URL")
	}
	if got, ok := w.opens(t.Context(), tokens.AccessToken); !ok || got != w.second {
		t.Errorf("on bare /mcp = %v %v", got.ID, ok)
	}
	if got, ok := w.opens(w.on("renamed", w.second), tokens.AccessToken); !ok || got != w.second {
		t.Errorf("after a rename of its workspace = %v %v", got.ID, ok)
	}
}

func TestABareConnectionIsPickedIntoAWorkspaceOnTheConsentScreen(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t)
	w.member("Ana")
	client := w.register(clientName, callback)
	id, cookie := w.pendingFor(client, resourceURL)

	shown := decode[map[string]any](t, w.api("Ana", http.MethodGet, "/oauth/requests/"+id, "", cookie), http.StatusOK)
	if workspaceNamed, present := shown["workspace"]; !present || workspaceNamed != nil {
		t.Errorf("a bare request names workspace %v", workspaceNamed)
	}
	approved := decode[redirectJSON](t, w.apiIn(w.slug, "Ana", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie), http.StatusOK)
	tokens := w.exchange(client, redirected(t, approved.RedirectTo).Get("code"), resourceURL)

	if got, ok := w.opens(t.Context(), tokens.AccessToken); !ok || got != w.second {
		t.Errorf("on bare /mcp = %v %v, want the picked workspace", got.ID, ok)
	}
	if got, ok := w.opens(w.on(w.slug, w.second), tokens.AccessToken); !ok || got != w.second {
		t.Errorf("on the picked workspace's URL = %v %v", got.ID, ok)
	}
	if _, ok := w.opens(w.on("default", workspace.Default()), tokens.AccessToken); ok {
		t.Error("the grant was accepted on another workspace's URL")
	}
	listed := decode[grantListJSON](t, w.apiIn(w.slug, "Ana", http.MethodGet, "/me/grants", ""), http.StatusOK)
	if len(listed.Grants) != 1 {
		t.Errorf("the picked workspace lists %d grants, want 1", len(listed.Grants))
	}
	if first := decode[grantListJSON](t, w.apiIn("default", "Ana", http.MethodGet, "/me/grants", ""), http.StatusOK); len(first.Grants) != 0 {
		t.Errorf("the first workspace lists %d grants, want none", len(first.Grants))
	}
}

func TestABareGrantFromSingleModeKeepsWorkingInMultiMode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.user("Ana", auth.RoleEditor)
	single := e.connect("Ana")
	w := newTwoWorkspacesFrom(e)
	if got, ok := w.opens(t.Context(), single.tokens.AccessToken); !ok || got != workspace.Default() {
		t.Errorf("on bare /mcp = %v %v", got.ID, ok)
	}
	if got, ok := w.opens(w.on("default", workspace.Default()), single.tokens.AccessToken); !ok || got != workspace.Default() {
		t.Errorf("on the first workspace's URL = %v %v", got.ID, ok)
	}
	if _, ok := w.opens(w.on(w.slug, w.second), single.tokens.AccessToken); ok {
		t.Error("a grant of the first workspace was accepted on the second's URL")
	}
}

func TestTheConsentRoutesAnswerAUserWithoutARoleInTheRequestsWorkspace(t *testing.T) {
	t.Parallel()
	w := newTwoWorkspaces(t)
	w.users["Nobody"] = auth.Principal{Kind: auth.KindUser, ID: w.user("Nobody", auth.RoleEditor).ID, Name: "Nobody", Email: "nobody@example.com"}
	client := w.register(clientName, callback)
	id, cookie := w.pendingFor(client, resourceURL)

	shown := decode[map[string]any](t, w.apiIn("no-such", "Nobody", http.MethodGet, "/oauth/requests/"+id, "", cookie), http.StatusOK)
	if user := shown["user"].(map[string]any); user["role"] != nil {
		t.Errorf("a user without a role is shown with role %v", user["role"])
	}
	if rec := w.apiIn("no-such", "Nobody", http.MethodPost, "/oauth/requests/"+id+"/approve", "", cookie); rec.Code != http.StatusForbidden {
		t.Errorf("approving without a role = %d %s", rec.Code, rec.Body)
	}
	denied := decode[redirectJSON](t, w.apiIn("no-such", "Nobody", http.MethodPost, "/oauth/requests/"+id+"/deny", "", cookie), http.StatusOK)
	if redirected(t, denied.RedirectTo).Get("error") != "access_denied" {
		t.Errorf("deny = %s", denied.RedirectTo)
	}
}

func TestTokensOpenNothingInAWorkspaceWhereTheMCPServerIsOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.secondWorkspace()
	access, refresh, _ := s.grant(e)
	e.user("Ana", auth.RoleEditor)
	mine := e.connect("Ana")
	onInSecond := false
	s.both.on = func(ctx context.Context) bool {
		w, _ := workspace.From(ctx)
		return w == workspace.Default() || onInSecond
	}
	opens := func(token string) bool {
		_, ok, err := s.both.Authenticate(t.Context(), "Bearer "+token)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	if opens(access) || !opens(mine.tokens.AccessToken) {
		t.Error("off in the second workspace: want its token refused and the first workspace's accepted")
	}
	if _, err := s.both.refresh(t.Context(), tokenForm{refreshToken: refresh, clientID: s.client}); !errors.Is(err, errInvalidGrant) {
		t.Errorf("a refresh there = %v, want invalid_grant", err)
	}
	onInSecond = true
	if !opens(access) {
		t.Error("the token does not open its workspace once the server is on there again")
	}
	if _, err := s.both.refresh(t.Context(), tokenForm{refreshToken: refresh, clientID: s.client}); err != nil {
		t.Errorf("a refresh once on again = %v", err)
	}
}

func TestARevokeReachesAWorkspaceWhereTheMCPServerIsOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.secondWorkspace()
	access, _, _ := s.grant(e)
	on := false
	s.both.on = func(context.Context) bool { return on }

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/oauth/revoke", http.NoBody)
	if err := s.both.revokeToken(r, access, s.client); err != nil {
		t.Fatal(err)
	}
	on = true
	if _, ok, err := s.both.Authenticate(t.Context(), "Bearer "+access); ok || err != nil {
		t.Errorf("a token revoked while the server was off opens its workspace once it is on: %v, %v", ok, err)
	}
}
