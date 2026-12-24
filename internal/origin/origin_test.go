package origin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
)

func TestTheOriginFollowsThePrincipalAndUserAgent(t *testing.T) {
	t.Parallel()
	cases := []struct {
		p    auth.Principal
		ua   string
		want Origin
	}{
		{auth.Principal{Kind: auth.KindUser}, "observebase/1.0", Origin{Kind: Web}},
		{auth.Principal{Kind: auth.KindServiceAccount}, "observebase/1.0", Origin{Kind: CLI}},
		{auth.Principal{Kind: auth.KindServiceAccount}, "curl/8", Origin{Kind: API}},
	}
	for _, c := range cases {
		if got := ForPrincipal(c.p, c.ua); got != c.want {
			t.Errorf("ForPrincipal(%s, %q) = %+v, want %+v", c.p.Kind, c.ua, got, c.want)
		}
	}
}

func TestOnlyAnMCPOriginStoresItsClient(t *testing.T) {
	t.Parallel()
	cases := []struct {
		o            Origin
		kind, client pgtype.Text
	}{
		{Origin{}, pgtype.Text{}, pgtype.Text{}},
		{Origin{Kind: Web, Client: "x"}, pgtype.Text{String: "web", Valid: true}, pgtype.Text{String: "x"}},
		{Origin{Kind: MCP, Client: "cursor"}, pgtype.Text{String: "mcp", Valid: true}, pgtype.Text{String: "cursor", Valid: true}},
		{Origin{Kind: MCP}, pgtype.Text{String: "mcp", Valid: true}, pgtype.Text{}},
	}
	for _, c := range cases {
		kind, client := c.o.Columns()
		if kind != c.kind || client != c.client {
			t.Errorf("%+v.Columns() = %+v, %+v", c.o, kind, client)
		}
	}
	if got := From(With(context.Background(), Origin{Kind: MCP, Client: "zed"})); got != (Origin{Kind: MCP, Client: "zed"}) {
		t.Errorf("From = %+v", got)
	}
	if got := From(context.Background()); got != (Origin{}) {
		t.Errorf("From(empty) = %+v", got)
	}
}

func TestCleanClientDropsControlAndFormatCharactersAndCaps(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"  Claude\u200b Code\n ", "Claude Code"},
		{"bad\xffbyte", "badbyte"},
		{strings.Repeat("\u00e9", 70), strings.Repeat("\u00e9", MaxClientRunes)},
		{strings.Repeat("a", 63) + " b", strings.Repeat("a", 63)},
	}
	for _, c := range cases {
		if got := CleanClient(c.in); got != c.want {
			t.Errorf("CleanClient(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTheMiddlewareSetsTheOriginForASignedInCaller(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name      string
		principal *auth.Principal
		want      Origin
		scope     string
	}{
		{"cli key", &auth.Principal{Kind: auth.KindServiceAccount}, Origin{Kind: CLI}, "cli"},
		{"cli sign-in", &auth.Principal{Kind: auth.KindUser, CLISession: "s1"}, Origin{Kind: CLI}, "cli"},
		{"browser session", &auth.Principal{Kind: auth.KindUser}, Origin{Kind: Web}, "web"},
		{"anonymous", nil, Origin{}, ""},
	}
	for _, c := range cases {
		var got Origin
		var scope audit.Scope
		r := gin.New()
		r.Use(func(g *gin.Context) {
			ctx := audit.Open(g.Request.Context(), audit.Scope{})
			if c.principal != nil {
				ctx = auth.WithPrincipal(ctx, *c.principal)
			}
			g.Request = g.Request.WithContext(ctx)
		}, Middleware)
		r.GET("/", func(g *gin.Context) {
			got = From(g.Request.Context())
			scope, _ = audit.ScopeOf(g.Request.Context())
		})
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("User-Agent", "observebase/2.0")
		r.ServeHTTP(httptest.NewRecorder(), req)
		if got != c.want || scope.Origin.Kind != c.scope {
			t.Errorf("%s: origin %+v, scope origin %q", c.name, got, scope.Origin.Kind)
		}
	}
}
