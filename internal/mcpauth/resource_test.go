package mcpauth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/workspace"
)

func pureServer(t *testing.T) *Server {
	t.Helper()
	return pureServerOf(t, workspace.NewServed(workspace.Default()), false)
}

func pureServerOf(t *testing.T, served *workspace.Served, multi bool) *Server {
	t.Helper()
	u, err := url.Parse(publicURL)
	if err != nil {
		t.Fatal(err)
	}
	return New(Config{PublicURL: u, Served: served, Multi: multi}, nil, nil)
}

func resourceQuery(resources ...string) url.Values {
	q := url.Values{"response_type": {"code"}, "state": {state}, "code_challenge": {challengeOf(verifier)}, "code_challenge_method": {"S256"}}
	q["resource"] = resources
	return q
}

func named(slug string) context.Context {
	return workspace.WithNamed(context.Background(), workspace.Name{Slug: slug, Workspace: workspace.Workspace{ID: uuid.New()}})
}

func TestTheResourceMetadataURLNamesThePathTheRequestCameIn(t *testing.T) {
	t.Parallel()
	s := pureServer(t)
	if got := s.ResourceMetadataURL(context.Background()); got != "http://observebase.test/.well-known/oauth-protected-resource/mcp" {
		t.Errorf("at the root = %s", got)
	}
	if got := s.ResourceMetadataURL(named("payments")); got != "http://observebase.test/.well-known/oauth-protected-resource/w/payments/mcp" {
		t.Errorf("under a base = %s", got)
	}
}

func TestAWorkspacesResourceMetadataIsServedForAnySlugShapeWithoutALookup(t *testing.T) {
	t.Parallel()
	s := pureServer(t)
	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		return rec
	}
	for _, slug := range []string{"payments", "no-such-workspace"} {
		got := decode[map[string]any](t, get("/.well-known/oauth-protected-resource/w/"+slug+"/mcp"), http.StatusOK)
		if got["resource"] != "http://observebase.test/w/"+slug+"/mcp" || fmt.Sprint(got["authorization_servers"]) != "[http://observebase.test]" {
			t.Errorf("%s = %v", slug, got)
		}
	}
	for _, path := range []string{"/.well-known/oauth-protected-resource/w/Not_A_Slug/mcp", "/.well-known/oauth-protected-resource/w/payments/other"} {
		if rec := get(path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, rec.Code)
		}
	}
}

func TestAResourceIsTheBareMCPURLOrAWorkspacesUnderThePublicURL(t *testing.T) {
	t.Parallel()
	s := pureServer(t)
	for _, c := range []struct {
		raw, slug string
		ours      bool
	}{
		{raw: "http://observebase.test/mcp", ours: true},
		{raw: "HTTP://Observebase.test/mcp/", ours: true},
		{raw: "http://observebase.test/w/payments/mcp", slug: "payments", ours: true},
		{raw: "http://OBSERVEBASE.TEST/w/payments/mcp/", slug: "payments", ours: true},
		{raw: "http://observebase.test/w/Payments/mcp"},
		{raw: "http://observebase.test/w/payments/x/mcp"},
		{raw: "http://observebase.test/w//mcp"},
		{raw: "http://observebase.test/w/payments"},
		{raw: "https://other.example/w/payments/mcp"},
		{raw: "http://observebase.test/other/mcp"},
	} {
		if slug, ours := s.resourceSlug(c.raw); slug != c.slug || ours != c.ours {
			t.Errorf("%s = %q %v, want %q %v", c.raw, slug, ours, c.slug, c.ours)
		}
	}
}

func TestAuthorizeKeepsTheOneResourceTheClientNamed(t *testing.T) {
	t.Parallel()
	s := pureServerOf(t, workspace.NewServed(workspace.Default()), true)
	query := resourceQuery
	for _, c := range []struct {
		name      string
		resources []string
		want      string
	}{
		{name: "none", want: "http://observebase.test/mcp"},
		{name: "the bare URL", resources: []string{"http://observebase.test/mcp"}, want: "http://observebase.test/mcp"},
		{name: "a workspace's URL", resources: []string{"http://Observebase.test/w/payments/mcp/"}, want: "http://observebase.test/w/payments/mcp"},
		{name: "the same workspace twice", resources: []string{"http://observebase.test/w/payments/mcp", "http://observebase.test/w/payments/mcp/"}, want: "http://observebase.test/w/payments/mcp"},
	} {
		params, bad := s.checkAuthorizeParams(query(c.resources...))
		if bad != nil || params.resource != c.want {
			t.Errorf("%s = %q %v, want %q", c.name, params.resource, bad, c.want)
		}
	}
	for _, resources := range [][]string{
		{"https://other.example/mcp"},
		{"http://observebase.test/w/payments/mcp", "http://observebase.test/w/billing/mcp"},
		{"http://observebase.test/mcp", "http://observebase.test/w/payments/mcp"},
		{"http://observebase.test/w/Not_A_Slug/mcp"},
	} {
		if _, bad := s.checkAuthorizeParams(query(resources...)); bad != errInvalidTarget {
			t.Errorf("%v = %v, want invalid_target", resources, bad)
		}
	}
}

func TestSingleModeAuthorizeRefusesAWorkspaceItDoesNotServe(t *testing.T) {
	t.Parallel()
	served := workspace.NewServed(workspace.Default())
	served.Serve(workspace.Default(), "default")
	s := pureServerOf(t, served, false)
	for _, resource := range []string{"http://observebase.test/mcp", "http://observebase.test/w/default/mcp"} {
		if params, bad := s.checkAuthorizeParams(resourceQuery(resource)); bad != nil || params.resource != resource {
			t.Errorf("%s = %q %v", resource, params.resource, bad)
		}
	}
	if _, bad := s.checkAuthorizeParams(resourceQuery("http://observebase.test/w/other/mcp")); bad != errInvalidTarget {
		t.Errorf("another workspace's URL = %v, want invalid_target", bad)
	}
}

func TestMultiModeAuthorizeTakesAnySlugShapeWithoutALookup(t *testing.T) {
	t.Parallel()
	s := pureServerOf(t, workspace.NewServed(workspace.Default()), true)
	if params, bad := s.checkAuthorizeParams(resourceQuery("http://observebase.test/w/no-such-workspace/mcp")); bad != nil || params.resource != "http://observebase.test/w/no-such-workspace/mcp" {
		t.Errorf("an unknown slug = %q %v, want it stored", params.resource, bad)
	}
}
