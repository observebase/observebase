package serve_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/serve"
)

func fetchCard(t *testing.T, cfg serve.CardConfig) wire.AgentCard {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, a2a.CardPath, nil)
	serve.CardHandler(cfg).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	var card wire.AgentCard
	if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil {
		t.Fatal(err)
	}
	return card
}

func interfaces(card wire.AgentCard) map[wire.TransportProtocol]string {
	out := map[wire.TransportProtocol]string{}
	for _, i := range card.SupportedInterfaces {
		if i.ProtocolVersion != wire.Version {
			return nil
		}
		out[i.ProtocolBinding] = i.URL
	}
	return out
}

func TestTheSingleWorkspaceCardListsBothInterfacesUnderThePublicUrl(t *testing.T) {
	t.Parallel()
	card := fetchCard(t, serve.CardConfig{PublicURL: "https://observebase.example.com/", Version: "0.1.8"})
	got := interfaces(card)
	if len(got) != 2 || got[wire.TransportProtocolJSONRPC] != "https://observebase.example.com/a2a" || got[wire.TransportProtocolHTTPJSON] != "https://observebase.example.com/a2a/v1" {
		t.Fatalf("interfaces %+v", got)
	}
	if card.Version != "0.1.8" || card.Name != "Observer" {
		t.Fatalf("card %+v", card)
	}
}

func TestTheMultiWorkspaceCardListsBothInterfacesUnderTheWorkspace(t *testing.T) {
	t.Parallel()
	card := fetchCard(t, serve.CardConfig{PublicURL: "https://observebase.example.com", Workspace: "acme corp"})
	got := interfaces(card)
	if got[wire.TransportProtocolJSONRPC] != "https://observebase.example.com/w/acme%20corp/a2a" || got[wire.TransportProtocolHTTPJSON] != "https://observebase.example.com/w/acme%20corp/a2a/v1" {
		t.Fatalf("interfaces %+v", got)
	}
	if card.Version != "0" {
		t.Fatalf("version %q", card.Version)
	}
}

func TestTheCardAdvertisesStreamingPushAndTheThreeSkills(t *testing.T) {
	t.Parallel()
	card := fetchCard(t, serve.CardConfig{PublicURL: "https://observebase.example.com", Push: true})
	if !card.Capabilities.Streaming || !card.Capabilities.PushNotifications || card.Capabilities.ExtendedAgentCard {
		t.Fatalf("capabilities %+v", card.Capabilities)
	}
	var ids []string
	for _, s := range card.Skills {
		ids = append(ids, s.ID)
	}
	if len(ids) != 3 || ids[0] != "ask" || ids[1] != "investigate" || ids[2] != "build-dashboard" {
		t.Fatalf("skills %v", ids)
	}
}

func TestTheCardDeclaresBearerAndTheMcpOAuthIssuerEvenInMultiWorkspaceMode(t *testing.T) {
	t.Parallel()
	card := fetchCard(t, serve.CardConfig{PublicURL: "https://observebase.example.com", Workspace: "acme"})
	bearer, ok := card.SecuritySchemes["bearer"].(wire.HTTPAuthSecurityScheme)
	if !ok || bearer.Scheme != "Bearer" {
		t.Fatalf("bearer %+v", card.SecuritySchemes["bearer"])
	}
	oauth, ok := card.SecuritySchemes["oauth2"].(wire.OAuth2SecurityScheme)
	if !ok {
		t.Fatalf("oauth %+v", card.SecuritySchemes["oauth2"])
	}
	flow, ok := oauth.Flows.(wire.AuthorizationCodeOAuthFlow)
	if !ok || flow.AuthorizationURL != "https://observebase.example.com/oauth/authorize" || flow.TokenURL != "https://observebase.example.com/oauth/token" || !flow.PKCERequired {
		t.Fatalf("flow %+v", oauth.Flows)
	}
	if oauth.Oauth2MetadataURL != "https://observebase.example.com/.well-known/oauth-authorization-server" {
		t.Fatalf("metadata %q", oauth.Oauth2MetadataURL)
	}
	if len(card.SecurityRequirements) != 2 {
		t.Fatalf("requirements %+v", card.SecurityRequirements)
	}
}

func TestTheClientReadsTheCardAsOneOfItsSupportedBindings(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	serve.CardHandler(serve.CardConfig{PublicURL: "https://observebase.example.com", Push: true}).ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, a2a.CardPath, nil))
	card, err := a2a.ParseCard(rec.Body.Bytes(), false)
	if err != nil {
		t.Fatal(err)
	}
	if card.Binding != a2a.BindingJSONRPC || card.Endpoint != "https://observebase.example.com/a2a" || !card.Streaming || !card.PushNotifications || len(card.Skills) != 3 {
		t.Fatalf("card %+v", card)
	}
}
