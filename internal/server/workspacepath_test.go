package server

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

type seenRequest struct {
	named   workspace.Name
	isNamed bool
	in      workspace.Workspace
	path    string
}

type pathWorld struct {
	h        http.Handler
	payments workspace.Workspace
	mu       sync.Mutex
	seen     seenRequest
}

func (p *pathWorld) note(r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	named, isNamed := workspace.Named(r.Context())
	in, _ := workspace.From(r.Context())
	p.seen = seenRequest{named: named, isNamed: isNamed, in: in, path: r.URL.Path}
}

func (p *pathWorld) last() seenRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen
}

type landing struct {
	home func(*http.Request) (string, bool)
}

func (l landing) Home(r *http.Request) (string, bool) { return l.home(r) }

func (landing) RememberWorkspace(w http.ResponseWriter, r *http.Request, slug string) {
	if session, err := r.Cookie("observebase_session"); err == nil && session.Value == "member" {
		w.Header().Add("Set-Cookie", "last="+slug)
	}
}

func newPathWorld(t *testing.T, multi bool, home func(*http.Request) (string, bool)) *pathWorld {
	t.Helper()
	p := &pathWorld{payments: workspace.Workspace{ID: uuid.New()}}
	served := workspace.NewServed()
	served.Serve(testWorkspace, "default")
	if multi {
		served.Serve(p.payments, "payments")
	}
	mount := func(rw http.ResponseWriter, r *http.Request) {
		p.note(r)
		rw.WriteHeader(http.StatusOK)
	}
	var land Landing
	if home != nil {
		land = landing{home: home}
	}
	p.h = newServer(t, Options{
		Served: served, Multi: multi, Landing: land, Auth: as(auth.RoleViewer),
		KeyWorkspace: func(*gin.Context) workspace.Workspace { return workspace.Nowhere() },
		API: []Registrar{routesFunc(func(r auth.Routes) {
			r.GET("/here", auth.RoleViewer, auth.Read, func(c *gin.Context) { p.note(c.Request); ok(c) })
			r.POST("/items", auth.RoleViewer, auth.Write, func(c *gin.Context) {
				p.note(c.Request)
				c.Header("Location", "/api/v1/items/1")
				c.Status(http.StatusCreated)
			})
			r.GET("/me/workspaces", auth.RoleSignedIn, auth.Read, func(c *gin.Context) { p.note(c.Request); ok(c) })
		})},
		Mounts: []Mount{
			{Path: "/mcp", Handler: http.HandlerFunc(mount), InWorkspace: true},
			{Path: "/rpc/v1/*rest", Handler: http.HandlerFunc(mount), InWorkspace: true},
			{Path: "/oauth/token", Handler: http.HandlerFunc(mount)},
			{Path: "/edition/:id", Handler: http.HandlerFunc(mount)},
		},
	})
	return p
}

func TestAWorkspaceBaseServesOnlyTheAPIMCPAndWebPages(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, true, nil)
	for _, target := range []string{
		"/w/payments/healthz", "/w/payments/readyz",
		"/w/payments/oauth/authorize", "/w/payments/oauth/token", "/w/payments/.well-known/oauth-authorization-server",
		"/w/payments/assets", "/w/payments/assets/app.js", "/w/payments/favicon.ico",
		"/w/payments/edition/1", "/w/payments/mcp/", "/w/payments/mcp/x",
		"/w/payments/api/v1/auth/login", "/w/payments/api/v1/auth", "/w/payments/api",
		"/w/Payments/api/v1/here", "/w/%70ayments/api/v1/here", "/w/payments//api/v1/here",
		"/w/payments/api/v1/../v1/here", "/w/payments/./api/v1/here", "/w/-x/api/v1/here", "/w/",
	} {
		rec := serve(p.h, http.MethodGet, target)
		if rec.Code != http.StatusNotFound || rec.Body.String() != string(notFoundBody) {
			t.Errorf("%s = %d %s, want the 404 body", target, rec.Code, rec.Body)
		}
	}
	for _, target := range []string{"/w/payments/api/v1/here", "/w/no-such/api/v1/here"} {
		if rec := serve(p.h, http.MethodGet, target); rec.Code != http.StatusOK {
			t.Errorf("%s = %d %s", target, rec.Code, rec.Body)
		}
	}
	if rec := serve(p.h, http.MethodGet, "/w/payments/mcp"); rec.Code != http.StatusOK {
		t.Errorf("/w/payments/mcp = %d", rec.Code)
	}
	if got := p.last(); !got.isNamed || got.named.Slug != "payments" || got.in != p.payments || got.path != "/mcp" {
		t.Errorf("the MCP mount under a base saw %+v", got)
	}
	if rec := serve(p.h, http.MethodGet, "/w/payments/rpc/v1/tasks/1"); rec.Code != http.StatusOK {
		t.Errorf("/w/payments/rpc/v1/tasks/1 = %d", rec.Code)
	}
	if got := p.last(); got.in != p.payments || got.path != "/rpc/v1/tasks/1" {
		t.Errorf("a wildcard mount under a base saw %+v", got)
	}
	for _, target := range []string{"/w/payments/d/abc", "/w/payments/", "/w/payments"} {
		if rec := serve(p.h, http.MethodGet, target); rec.Code == http.StatusNotFound {
			t.Errorf("web page %s = 404", target)
		}
	}
}

func TestAPathNamesItsWorkspaceAndAnUnknownSlugRunsNowhere(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, true, nil)
	serve(p.h, http.MethodGet, "/w/payments/api/v1/here")
	if got := p.last(); got.named.Workspace != p.payments || got.in != p.payments || got.path != "/api/v1/here" {
		t.Errorf("payments ran as %+v", got)
	}
	serve(p.h, http.MethodGet, "/w/no-such/api/v1/here")
	if got := p.last(); !got.isNamed || got.named.Slug != "no-such" || got.in != workspace.Nowhere() {
		t.Errorf("an unknown slug ran as %+v", got)
	}
	serve(p.h, http.MethodGet, "/api/v1/here")
	if got := p.last(); got.isNamed || got.in != workspace.Nowhere() {
		t.Errorf("an unnamed multi request ran as %+v", got)
	}
}

func TestARedirectUnderABaseStaysInTheWorkspace(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, true, nil)
	if rec := serve(p.h, http.MethodPost, "/w/payments/api/v1/items/"); rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/w/payments/api/v1/items" {
		t.Errorf("trailing-slash POST = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := serve(p.h, http.MethodPost, "/w/payments/api/v1/items"); rec.Code != http.StatusCreated || rec.Header().Get("Location") != "/w/payments/api/v1/items/1" {
		t.Errorf("a created item = %d at %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := serve(p.h, http.MethodPost, "/api/v1/items"); rec.Header().Get("Location") != "/api/v1/items/1" {
		t.Errorf("a created item at the root is at %q", rec.Header().Get("Location"))
	}
}

func TestAnInstallOperationDoesNotAnswerUnderABase(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, true, nil)
	if rec := serve(p.h, http.MethodGet, "/api/v1/me/workspaces"); rec.Code != http.StatusOK {
		t.Errorf("at the root = %d", rec.Code)
	}
	for _, target := range []string{"/w/payments/api/v1/me/workspaces", "/w/no-such/api/v1/me/workspaces"} {
		if rec := serve(p.h, http.MethodGet, target); rec.Code != http.StatusNotFound || rec.Body.String() != string(notFoundBody) {
			t.Errorf("%s = %d %s", target, rec.Code, rec.Body)
		}
	}
}

func TestSingleModeSendsTheFirstWorkspacesPagesToTheRoot(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, false, func(*http.Request) (string, bool) { return "default", true })
	rec := serve(p.h, http.MethodGet, "/w/default/d/abc?from=now-1h")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/d/abc?from=now-1h" {
		t.Errorf("a page of the first workspace = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := serve(p.h, http.MethodGet, "/w/other/d/abc"); rec.Code != http.StatusNotFound {
		t.Errorf("a page of another slug = %d", rec.Code)
	}
	if rec := serve(p.h, http.MethodGet, "/w/default/api/v1/here"); rec.Code != http.StatusOK {
		t.Errorf("the API under the first workspace's base = %d", rec.Code)
	}
	if got := p.last(); got.in != testWorkspace {
		t.Errorf("the first workspace's base ran in %v", got.in.ID)
	}
	if rec := serve(p.h, http.MethodGet, "/d/abc"); rec.Code == http.StatusFound {
		t.Error("single mode sent a root page home")
	}
}

func TestAMultiRootPageGoesToTheHomeWorkspace(t *testing.T) {
	t.Parallel()
	signedIn := func(r *http.Request) (string, bool) { return "payments", r.Header.Get("Cookie") != "" }
	p := newPathWorld(t, true, signedIn)
	rec := serve(p.h, http.MethodGet, "/d/abc?from=now-1h", "Cookie", "observebase_session=x")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/w/payments/d/abc?from=now-1h" {
		t.Errorf("a root page = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Vary") != "Cookie" {
		t.Errorf("the home redirect has Cache-Control %q and Vary %q", rec.Header().Get("Cache-Control"), rec.Header().Get("Vary"))
	}
	for _, target := range []string{"/login", "/connect/abc", "/cli-login/abc", "/p/tok", "/rca/tok", "/workspaces", "/workspaces/abc", "/w/payments/d/abc"} {
		if rec := serve(p.h, http.MethodGet, target, "Cookie", "observebase_session=x"); rec.Code == http.StatusFound {
			t.Errorf("%s was sent home", target)
		}
	}
	if rec := serve(p.h, http.MethodGet, "/d/abc"); rec.Code == http.StatusFound {
		t.Error("a request without a session was sent home")
	}
}

func TestAWorkspacePageIsRememberedForTheNextLanding(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, true, func(*http.Request) (string, bool) { return "", false })
	member := []string{"Cookie", "observebase_session=member"}
	if got := serve(p.h, http.MethodGet, "/w/payments/d/abc", member...).Header().Get("Set-Cookie"); got != "last=payments" {
		t.Errorf("a member's payments page set %q", got)
	}
	unknown := serve(p.h, http.MethodGet, "/w/no-such/d/abc", member...)
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"signed out": serve(p.h, http.MethodGet, "/w/payments/d/abc"),
		"non-member": serve(p.h, http.MethodGet, "/w/payments/d/abc", "Cookie", "observebase_session=outsider"),
	} {
		if rec.Code != unknown.Code || !maps.EqualFunc(rec.Header(), unknown.Header(), slices.Equal) || rec.Body.String() != unknown.Body.String() {
			t.Errorf("a %s payments page = %d %v, want the unknown slug's %d %v", name, rec.Code, rec.Header(), unknown.Code, unknown.Header())
		}
	}
	if got := unknown.Header().Get("Set-Cookie"); got != "" {
		t.Errorf("an unknown slug set %q", got)
	}
	for _, target := range []string{"/d/abc", "/w/payments/api/v1/here", "/w/payments/assets/app.js"} {
		if got := serve(p.h, http.MethodGet, target, member...).Header().Get("Set-Cookie"); got != "" {
			t.Errorf("%s set %q", target, got)
		}
	}
	if got := serve(p.h, http.MethodHead, "/w/payments/d/abc", member...).Header().Get("Set-Cookie"); got != "" {
		t.Errorf("a HEAD of a payments page set %q", got)
	}
	if got := serve(p.h, http.MethodGet, "/w/payments/d/abc", "Cookie", "observebase_session=member", "Sec-Fetch-Site", "cross-site").Header().Get("Set-Cookie"); got != "" {
		t.Errorf("a page opened from another site set %q", got)
	}
}

func TestTheBaseWriterFlushesThroughToTheConnection(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	w := &inBaseWriter{ResponseWriter: rec, base: "/w/x"}
	w.Header().Set("Location", "//elsewhere.test/x")
	w.Flush()
	if !rec.Flushed || rec.Code != http.StatusOK || rec.Header().Get("Location") != "//elsewhere.test/x" {
		t.Errorf("flushed %v, status %d, location %q", rec.Flushed, rec.Code, rec.Header().Get("Location"))
	}
}

func TestLeavingABaseNeverRedirectsOffTheServer(t *testing.T) {
	t.Parallel()
	p := newPathWorld(t, false, nil)
	rec := serve(p.h, http.MethodGet, `/w/default/\evil.test/x`)
	if location := rec.Header().Get("Location"); rec.Code != http.StatusFound || location != "/%5Cevil.test/x" {
		t.Errorf("a backslash page = %d to %q", rec.Code, location)
	}
}
