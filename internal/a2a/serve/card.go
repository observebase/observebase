package serve

import (
	"net/http"
	"net/url"
	"strings"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
)

const (
	bearerScheme = "bearer"
	oauthScheme  = "oauth2"
	jsonMode     = "application/json"
	textMode     = "text/plain"
)

type CardConfig struct {
	PublicURL string
	Workspace string
	Version   string
	Push      bool
}

func (c CardConfig) base() string {
	base := strings.TrimRight(c.PublicURL, "/")
	if c.Workspace == "" {
		return base
	}
	return base + "/w/" + url.PathEscape(c.Workspace)
}

func (c CardConfig) description() string {
	text := "Observer, the built-in observability agent of Observebase: answers questions, investigates incidents and builds verified dashboards from your metrics, logs and traces."
	if c.Workspace != "" {
		text += " Workspace: " + c.Workspace + "."
	}
	return text
}

func buildCard(c CardConfig) *wire.AgentCard {
	base := c.base()
	issuer := strings.TrimRight(c.PublicURL, "/")
	version := c.Version
	if version == "" {
		version = "0"
	}
	return &wire.AgentCard{
		Name:        "Observer",
		Description: c.description(),
		Version:     version,
		SupportedInterfaces: []*wire.AgentInterface{
			wire.NewAgentInterface(base+JSONRPCPath, wire.TransportProtocolJSONRPC),
			wire.NewAgentInterface(base+RESTPath, wire.TransportProtocolHTTPJSON),
		},
		Capabilities:       wire.AgentCapabilities{Streaming: true, PushNotifications: c.Push},
		DefaultInputModes:  []string{textMode, jsonMode},
		DefaultOutputModes: []string{textMode, jsonMode},
		Skills:             skills(),
		SecuritySchemes: wire.NamedSecuritySchemes{
			bearerScheme: wire.HTTPAuthSecurityScheme{
				Scheme:       "Bearer",
				BearerFormat: "API key",
				Description:  "A service-account key allowed to take A2A tasks.",
			},
			oauthScheme: wire.OAuth2SecurityScheme{
				Description:       "The Observebase OAuth issuer, as for MCP clients.",
				Oauth2MetadataURL: issuer + "/.well-known/oauth-authorization-server",
				Flows: wire.AuthorizationCodeOAuthFlow{
					AuthorizationURL: issuer + "/oauth/authorize",
					TokenURL:         issuer + "/oauth/token",
					Scopes:           map[string]string{},
					PKCERequired:     true,
				},
			},
		},
		SecurityRequirements: wire.SecurityRequirementsOptions{
			{bearerScheme: {}},
			{oauthScheme: {}},
		},
	}
}

func skills() []wire.AgentSkill {
	return []wire.AgentSkill{
		{
			ID:          "ask",
			Name:        "Ask",
			Description: "Answers a question about your systems from live metrics, logs and traces, with the queries that back the answer.",
			Tags:        []string{"observability", "question"},
			Examples:    []string{"What is the p99 latency of checkout over the last hour?"},
		},
		{
			ID:          "investigate",
			Name:        "Investigate",
			Description: "Investigates an alert or an anomaly and reports an answer with its evidence.",
			Tags:        []string{"observability", "incident", "root-cause"},
			Examples:    []string{"Why did the error rate of payments spike at 14:05?"},
		},
		{
			ID:          "build-dashboard",
			Name:        "Build a dashboard",
			Description: "Builds a verified dashboard for a service or a question and returns a link to it.",
			Tags:        []string{"observability", "dashboard"},
			Examples:    []string{"Build a dashboard for the cart service."},
		},
	}
}

func CardHandler(c CardConfig) http.Handler {
	return a2asrv.NewStaticAgentCardHandler(buildCard(c))
}
