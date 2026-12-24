package auth

import (
	"context"
	"net/http"
	"testing"
)

func TestMeReportsWhichFeaturesAreOn(t *testing.T) {
	t.Parallel()
	for name, features := range map[string]Features{
		"public links": {PublicLinks: true}, "MCP server": {MCPServer: true}, "webhooks": {Webhooks: true}, "MCP sources": {MCPSources: true}, "none": {},
	} {
		e := newEnv(t, func(c *Config, _ *fakeIssuer) { c.Features = func(context.Context) Features { return features } })
		body := decode(t, e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{e.signIn("root@example.com")}}))
		got := Features{PublicLinks: body["public_links"] == true, MCPServer: body["mcp_server"] == true, Webhooks: body["webhooks"] == true, MCPSources: body["mcp_sources"] == true}
		if got != features {
			t.Errorf("only %s on: /me = %v", name, body)
		}
	}
}

func TestMeReportsWhetherTheBuiltInAgentIsOn(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{true, false} {
		e := newEnv(t, func(c *Config, _ *fakeIssuer) { c.BuiltinAgent = func(context.Context) bool { return on } })
		root := e.signIn("root@example.com")
		w := e.do(req{path: "/api/v1/me", cookies: []*http.Cookie{root}})
		if w.Code != http.StatusOK {
			t.Fatalf("on=%v /me = %d %s", on, w.Code, w.Body)
		}
		body := decode(t, w)
		if body["builtin_agent"] != on || body["studio"] != on {
			t.Errorf("on=%v /me builtin_agent = %v, studio = %v", on, body["builtin_agent"], body["studio"])
		}
		if body["role"] != "superuser" || body["email"] != "root@example.com" {
			t.Errorf("on=%v /me lost the principal fields: %v", on, body)
		}
	}
}
